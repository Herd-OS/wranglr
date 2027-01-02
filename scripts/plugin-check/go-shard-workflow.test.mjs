import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { Document, isAlias, isMap, isScalar, parseDocument, Scalar, visit } from 'yaml';

const source = readFileSync(new URL('../../.github/workflows/checks.yml', import.meta.url), 'utf8');
const install = 'npm --prefix scripts/plugin-check ci --ignore-scripts --no-audit --no-fund';
const cli = 'PATH="$PWD/scripts/plugin-check/node_modules/.bin:$PATH" ./scripts/check-cli';
const commands = [
  [install, cli + ' --shard-0'],
  ['go run ./scripts/goshard -index 1 -plan-output "$GITHUB_OUTPUT"'],
];
const setup = [
  { uses: 'actions/checkout@1af3b93b6815bc44a9784bd300feb67ff0d1eeb3', with: { 'persist-credentials': false } },
  { uses: 'actions/setup-go@44694675825211faa026b3c33043df3e48a5fa00', with: { 'go-version-file': 'go.mod', cache: false } },
  { uses: 'actions/setup-node@2028fbc5c25fe9cf00d9f06a71cc4710d4507903', with: { 'node-version': '26.13.1', 'package-manager-cache': false } },
];
const always = '${{ always() }}';
const gateNames = {
  linux: 'go (ubuntu-latest)',
  macos: 'go (macos-latest)',
};
const gatePredicate = new RegExp(
  String.raw`^[ \t\n]*test[ \t]+"\$FIRST"[ \t]+=[ \t]+success` +
  String.raw`[ \t]*&&[ \t\n]*test[ \t]+"\$SECOND"[ \t]+=[ \t]+success` +
  String.raw`[ \t]*&&[ \t\n]*test[ \t]+-n[ \t]+"\$PLAN_A"` +
  String.raw`[ \t]*&&[ \t\n]*test[ \t]+"\$PLAN_A"[ \t]+=[ \t]+"\$PLAN_B"(?=[ \t]*(?:\n|$)|[ \t]+#)`,
);
// A comment on the predicate's line needs a blank before its #.
const gateSuffix = /^(?:[ \t]+(?:#[^\n]*)?)?(?:\n[ \t]*(?:#[^\n]*)?)*$/;

function decode(text) {
  const doc = parseDocument(text, { uniqueKeys: true });
  for (const diagnostic of [...doc.errors, ...doc.warnings]) throw diagnostic;

  // Check nodes before conversion can resolve aliases or stringify complex keys.
  const shared = new Map([
    [doc.getIn(['jobs', 'macos-0', 'steps'], true), doc.getIn(['jobs', 'linux-0', 'steps'], true)],
    [doc.getIn(['jobs', 'macos-1', 'steps'], true), doc.getIn(['jobs', 'linux-1', 'steps'], true)],
    [doc.getIn(['jobs', 'macos', 'steps', 0, 'run'], true), doc.getIn(['jobs', 'linux', 'steps', 0, 'run'], true)],
  ]);
  visit(doc, (key, node) => {
    const where = `workflow offset ${node?.range?.[0]}`;
    assert.ok(!isAlias(node) || (shared.has(node) && node.resolve(doc) === shared.get(node)), `${where}: unsupported alias`);
    assert.ok(!node?.tag, `${where}: unsupported tag`);
    if (isMap(node)) {
      for (const pair of node.items) {
        assert.ok(isScalar(pair.key) && typeof pair.key.value === 'string', `${where}: expected string key`);
        assert.notEqual(pair.key.value, '<<', `${where}: unsupported merge`);
      }
    }
  });
  // Mutations must affect only the selected platform, even for aliased steps.
  return JSON.parse(JSON.stringify(doc.toJS()));
}

function mapping(value, path) {
  assert.ok(value && typeof value === 'object' && !Array.isArray(value), `${path}: expected mapping`);
}

function absent(value, path, ...keys) {
  for (const key of keys) assert.ok(!Object.hasOwn(value, key), `${path}.${key} must be absent`);
}

function failurePolicy(value, path) {
  if (Object.hasOwn(value, 'continue-on-error')) {
    assert.equal(value['continue-on-error'], false, `${path}.continue-on-error`);
  }
}

function executionEnvironment(value, path) {
  if (Object.hasOwn(value, 'env')) {
    mapping(value.env, `${path}.env`);
    absent(value.env, `${path}.env`, 'BASH_ENV', 'ENV', 'SHELLOPTS', 'BASHOPTS', 'PATH', 'GOFLAGS', 'GOENV');
  }
}

function gateScripts(text) {
  const workflow = decode(text);
  mapping(workflow, 'workflow');
  absent(workflow, 'workflow', 'defaults');
  executionEnvironment(workflow, 'workflow');
  const { jobs } = workflow;
  mapping(jobs, 'jobs');
  for (const [id, job] of Object.entries(jobs)) {
    mapping(job, id);
    const name = Object.hasOwn(job, 'name') ? job.name : id;
    assert.ok(typeof name === 'string' && !name.includes('${{'), `${id}.name must be static`);
    for (const [gate, protectedName] of Object.entries(gateNames)) {
      if (id === gate) continue;
      assert.notEqual(name, protectedName, `${id}.name duplicates ${gate}`);
      if (Object.hasOwn(job.strategy ?? {}, 'matrix')) {
        assert.ok(!protectedName.startsWith(`${name} (`), `${id}.name matrix suffix could duplicate ${gate}`);
      }
    }
  }

  return Object.keys(gateNames).map(platform => [platform, platformScript(workflow, platform)]);
}

function platformScript(workflow, platform) {
  const { jobs } = workflow;
  const children = [platform + '-0', platform + '-1'];
  const inputs = {
    FIRST: '${{ needs.' + platform + '-0.result }}',
    SECOND: '${{ needs.' + platform + '-1.result }}',
    PLAN_A: '${{ needs.' + platform + '-0.outputs.plan }}',
    PLAN_B: '${{ needs.' + platform + '-1.outputs.plan }}',
  };
  for (const id of [...children, platform]) {
    const job = jobs[id];
    mapping(job, id);
    absent(job, id, 'strategy', 'defaults', 'container');
    executionEnvironment(job, id);
    failurePolicy(job, id);
    assert.equal(job['timeout-minutes'], 25, `${id}.timeout-minutes`);
    assert.equal(job['runs-on'], id !== platform && platform === 'macos' ? 'macos-latest' : 'ubuntu-latest', `${id}.runs-on`);
    assert.ok(Array.isArray(job.steps) && job.steps.length, `${id}.steps`);
    for (const [index, step] of job.steps.entries()) {
      const path = `${id}.steps[${index}]`;
      mapping(step, path);
      failurePolicy(step, path);
      absent(step, path, 'shell', 'working-directory');
      executionEnvironment(step, path);
      if (id !== platform) absent(step, path, 'if');
      if (Object.hasOwn(step, 'run')) {
        absent(step, path, 'uses');
        assert.equal(typeof step.run, 'string', `${path}.run`);
        if (id !== platform && step.run !== install) {
          const { GOTOOLCHAIN } = { ...workflow.env, ...job.env, ...step.env };
          assert.equal(GOTOOLCHAIN, 'local', `${path} effective GOTOOLCHAIN must be local`);
        }
      } else {
        assert.equal(typeof step.uses, 'string', `${path}.uses`);
      }
    }
    if (id === platform) continue;
    absent(job, id, 'needs', 'if');
    const runs = job.steps.filter(step => Object.hasOwn(step, 'run')).map(step => step.run);
    const index = children.indexOf(id);
    assert.deepEqual(runs, commands[index], `${id}.steps run sequence`);
    const actions = index === 0 ? setup : setup.slice(0, 2);
    assert.deepEqual(job.steps.slice(0, actions.length), actions, `${id} pinned setup`);
    assert.equal(job.steps.length, actions.length + runs.length, `${id}.steps count`);
    absent(job, id, 'name');
    assert.equal(job.outputs?.plan, '${{ steps.shard.outputs.plan }}', `${id}.outputs.plan`);
    const last = job.steps.at(-1);
    assert.equal(last.id, 'shard', `${id} final step.id`);
    assert.equal(last.run, commands[index].at(-1), `${id} final step.run`);
    assert.equal(job.steps.filter(step => step.id === 'shard').length, 1, `${id} duplicate shard id`);
  }

  const gate = jobs[platform];
  assert.equal(gate.name, gateNames[platform], `${platform}.name`);
  assert.ok(Array.isArray(gate.needs), `${platform}.needs`);
  assert.deepEqual([...gate.needs].sort(), children, `${platform}.needs`);
  assert.equal(gate.if, always, `${platform}.if`);
  assert.equal(gate.steps.length, 1, `${platform}.steps count`);
  const [step] = gate.steps;
  assert.equal(step.name, 'Require both shards and identical plans', `${platform} verification step`);
  assert.equal(step.if, always, `${platform}.steps[0].if`);
  assert.equal(typeof step.run, 'string', `${platform}.steps[0].run`);
  for (const [key, binding] of Object.entries(inputs)) {
    assert.equal(step.env?.[key], binding, `${platform}.steps[0].env.${key}`);
  }
  assert.equal(Object.keys(step.env).length, Object.keys(inputs).length,
    `${platform}.steps[0].env must contain exactly the four gate bindings`);
  const effectiveEnv = { ...workflow.env, ...gate.env, ...step.env };
  assert.deepEqual(effectiveEnv, inputs, `${platform}.steps[0] effective env must contain exactly the four gate bindings`);
  assert.ok(!step.run.includes('${{'), `${platform}.steps[0].run must not contain Actions expressions`);
  // Require the predicate before any other command, then exercise the entire script.
  assert.match(step.run, gatePredicate, `${platform}.steps[0].run must start with the gate predicate`);
  return step.run;
}

function checkWorkflow(text) {
  for (const [platform, script] of gateScripts(text)) {
    checkPredicate(platform, script);
  }
}

function checkPredicate(platform, script) {
  const cwd = mkdtempSync(join(tmpdir(), 'go-shard-'));
  try {
    function check(overrides, expected) {
      const env = { FIRST: 'success', SECOND: 'success', PLAN_A: 'abc', PLAN_B: 'abc', ...overrides };
      const label = `${platform} verification ${JSON.stringify(env)}`;
      const result = spawnSync('/bin/sh', ['-ec', script], {
        cwd, env, timeout: 2000, killSignal: 'SIGKILL', encoding: 'utf8',
      });
      if (result.error) throw new Error(label, { cause: result.error });
      assert.equal(result.signal, null, label);
      assert.equal(result.stderr, '', `${label} shell diagnostics: ${result.stderr}`);
      assert.equal(result.status, expected, `${label} expected status ${expected}, got ${result.status}`);
    }
    check({}, 0);
    for (const key of ['FIRST', 'SECOND']) {
      for (const result of ['failure', 'skipped', 'cancelled', '', 'timed_out']) {
        check({ [key]: result }, 1);
      }
    }
    check({ PLAN_A: '' }, 1);
    check({ PLAN_B: '' }, 1);
    check({ PLAN_A: '', PLAN_B: '' }, 1);
    check({ PLAN_B: 'different' }, 1);
    assert.match(script.replace(gatePredicate, ''), gateSuffix,
      `${platform}.steps[0].run must end after the gate predicate except for whitespace or comments`);
  } finally {
    rmSync(cwd, { recursive: true, force: true });
  }
}

test('native Go shard workflows and verification shell', () => checkWorkflow(source));

for (const style of [Scalar.QUOTE_SINGLE, Scalar.QUOTE_DOUBLE]) {
  for (const flow of [false, true]) {
    test(`${style} workflow with ${flow ? 'inline' : 'block'} needs`, () => {
      const workflow = decode(source);
      workflow.jobs.linux.needs.reverse();
      workflow.jobs.linux['continue-on-error'] = false;
      workflow.jobs['linux-0'].steps.at(-1)['continue-on-error'] = false;
      const go = workflow.jobs['macos-1'];
      go.env = { ...go.env, CI_LABEL: 'checks' };
      delete go.env.GOTOOLCHAIN;
      const execution = go.steps.at(-1);
      execution.env = { ...execution.env, GOTOOLCHAIN: 'local' };
      const [step] = workflow.jobs.linux.steps;
      step.run = step.run.replaceAll(' &&', '\t&&').replace('&&\n', flow ? '&& ' : '&&\n\n  ');
      const doc = new Document(workflow);
      doc.getIn(['jobs', 'linux', 'needs']).flow = flow;
      checkWorkflow(doc.toString({ defaultKeyType: style, defaultStringType: style, lineWidth: 0 }));
    });
  }
}

function rejectChange(name, change, reason) {
  test(`reject ${name}`, () => {
    const workflow = decode(source);
    const before = JSON.stringify(workflow);
    const { linux, macos, 'linux-0': first, 'linux-1': second } = workflow.jobs;
    change({ workflow, linux, macos, first, second, step: linux.steps[0] });
    // JSON is flow-style YAML. Round-trip through the same parser and assertions.
    const changed = JSON.stringify(workflow);
    assert.notEqual(changed, before, 'mutation missed workflow');
    assert.throws(() => checkWorkflow(changed), reason);
  });
}

rejectChange('wrong Linux name', ({ linux }) => { linux.name = 'linux'; }, /linux\.name/);
rejectChange('wrong macOS name', ({ macos }) => { macos.name = 'mac'; }, /macos\.name/);
for (const id of ['linux', 'macos']) {
  rejectChange(`duplicate ${id} check`, ({ workflow }) => {
    workflow.jobs.extra = { name: workflow.jobs[id].name };
  }, /extra\.name duplicates/);
}
rejectChange('dynamic check name', ({ workflow }) => {
  workflow.jobs.extra = { name: 'go (${{ matrix.os }})', strategy: { matrix: { os: ['ubuntu-latest'] } } };
}, /extra\.name must be static/);
rejectChange('matrix suffix on an explicit name', ({ workflow }) => {
  workflow.jobs.extra = { name: 'go', strategy: { matrix: { os: ['ubuntu-latest'] } } };
}, /extra\.name matrix suffix could duplicate linux/);
rejectChange('matrix suffix on a fallback name', ({ workflow }) => {
  workflow.jobs.go = { strategy: { matrix: { os: ['ubuntu-latest'] } } };
}, /go\.name matrix suffix could duplicate linux/);
rejectChange('renamed shard', ({ first }) => { first.name = 'other'; }, /linux-0\.name/);
for (const needs of [['linux-0'], ['linux-1', 'linux-1'], ['linux-0', 'linux-1', 'go']]) {
  rejectChange(`needs ${needs}`, ({ linux }) => { linux.needs = needs; }, /linux\.needs/);
}
rejectChange('cross-platform dependency', ({ macos }) => { macos.needs = ['macos-0', 'linux-1']; }, /macos\.needs/);
rejectChange('producer dependency', ({ second }) => { second.needs = 'linux-0'; }, /linux-1\.needs/);
rejectChange('aggregate matrix', ({ macos }) => { macos.strategy = { matrix: { os: ['macos-latest'] } }; }, /macos\.strategy/);
rejectChange('quoted timeout', ({ linux }) => { linux['timeout-minutes'] = '25'; }, /linux\.timeout-minutes/);
rejectChange('producer guard', ({ first }) => { first.if = false; }, /linux-0\.if/);
rejectChange('shard guard', ({ second }) => { second.steps.at(-1).if = null; }, /linux-1\.steps\[\d+\]\.if/);
for (const [key, reason] of [['linux', /linux\.if/], ['step', /linux\.steps\[0\]\.if/]]) {
  rejectChange(`changed ${key} guard`, fields => { fields[key].if = '${{ success() }}'; }, reason);
  rejectChange(`relocated ${key} guard`, fields => {
    const target = fields[key];
    target.env = { ...target.env, if: target.if };
    delete target.if;
  }, reason);
}
for (const id of ['linux-0', 'linux-1', 'linux', 'macos-0', 'macos-1', 'macos']) {
  rejectChange(`masked ${id} job`, ({ workflow }) => {
    workflow.jobs[id]['continue-on-error'] = true;
  }, /continue-on-error/);
  rejectChange(`masked ${id} step`, ({ workflow }) => {
    workflow.jobs[id].steps.at(-1)['continue-on-error'] = true;
  }, /continue-on-error/);
}
rejectChange('workflow defaults', ({ workflow }) => { workflow.defaults = { run: { shell: 'bash' } }; }, /workflow\.defaults/);
rejectChange('job defaults', ({ macos }) => { macos.defaults = { run: { shell: 'bash' } }; }, /macos\.defaults/);
rejectChange('checked job container', ({ linux }) => { linux.container = 'node:26'; }, /linux\.container/);
rejectChange('workflow Bash startup', ({ workflow }) => {
  workflow.env = { ...workflow.env, BASH_ENV: './startup.sh' };
}, /workflow\.env\.BASH_ENV/);
rejectChange('job Go flags', ({ second }) => {
  second.env = { ...second.env, GOFLAGS: '-tags=other' };
}, /linux-1\.env\.GOFLAGS/);
rejectChange('step Go flags', ({ first }) => {
  first.steps.at(-1).env = { GOFLAGS: '-tags=other' };
}, /linux-0\.steps\[\d+\]\.env\.GOFLAGS/);
rejectChange('gate step Bash startup', ({ step }) => {
  step.env.BASH_ENV = './startup.sh';
}, /linux\.steps\[0\]\.env\.BASH_ENV/);
rejectChange('shell override', ({ step }) => { step.shell = 'bash {0}'; }, /linux\.steps\[0\]\.shell/);
rejectChange('directory override', ({ first }) => {
  first.steps.at(-1)['working-directory'] = 'scripts';
}, /linux-0\.steps\[\d+\]\.working-directory/);
rejectChange('serial macOS', ({ workflow }) => { workflow.jobs['macos-0'].steps.at(-1).run = cli; }, /macos-0\.steps run sequence/);
rejectChange('wrong macOS runner', ({ workflow }) => { workflow.jobs['macos-1']['runs-on'] = 'ubuntu-latest'; }, /macos-1\.runs-on/);
rejectChange('wrong macOS index', ({ workflow }) => {
  workflow.jobs['macos-1'].steps.at(-1).run = commands[1][0].replace('-index 1', '-index 0');
}, /macos-1\.steps run sequence/);
rejectChange('Linux plan in macOS gate', ({ linux, macos }) => {
  macos.steps[0].env.PLAN_B = linux.steps[0].env.PLAN_B;
}, /macos\.steps\[0\]\.env/);
rejectChange('macOS success guard', ({ macos }) => { macos.if = '${{ success() }}'; }, /macos\.if/);
rejectChange('ignored failure', ({ first }) => { first.steps.at(-1).run += ' || true'; }, /linux-0\.steps run sequence/);
rejectChange('duplicate shard index', ({ second }) => {
  second.steps.at(-1).run = second.steps.at(-1).run.replace('-index 1', '-index 0');
}, /linux-1\.steps run sequence/);
rejectChange('wrong shard id', ({ first }) => { first.steps.at(-1).id = 'other'; }, /linux-0 final step.id/);
rejectChange('wrong output', ({ second }) => {
  second.outputs.plan = '${{ steps.other.outputs.plan }}';
}, /linux-1\.outputs\.plan/);
rejectChange('crossed results', ({ step }) => {
  [step.env.FIRST, step.env.SECOND] = [step.env.SECOND, step.env.FIRST];
}, /linux\.steps\[0\]\.env/);
rejectChange('duplicate plan', ({ step }) => { step.env.PLAN_B = step.env.PLAN_A; }, /linux\.steps\[0\]\.env/);
rejectChange('success after blank line', ({ step }) => {
  step.run += '\n\nexit 0\n';
}, /linux verification .*expected status 1, got 0/);
rejectChange('quiet rejection before the predicate', ({ step }) => {
  step.run = 'if [ "$FIRST" = failure ]; then exit 1; fi\n' + step.run;
}, /linux\.steps\[0\]\.run must start with the gate predicate/);
rejectChange('Actions expression in a shell comment', ({ step }) => {
  step.run += '\n# ${{ github.ref }}\n';
}, /linux\.steps\[0\]\.run must not contain Actions expressions/);
rejectChange('execution error on rejection', ({ step }) => {
  step.run += '\nif [ "$FIRST" = failure ]; then exit 127; fi\n';
}, /linux verification .*expected status 1, got 127/);

for (const [path, key] of [
  [['jobs', 'linux'], 'if'],
  [['jobs', 'linux', 'steps', 0], 'if'],
  [['jobs', 'linux', 'steps', 0, 'env'], 'FIRST'],
  [['jobs', 'linux-0', 'outputs'], 'plan'],
]) {
  test(`reject duplicate ${path.join('.')}.${key} with equivalent quoting`, () => {
    const doc = new Document(decode(source));
    const map = doc.getIn(path);
    const duplicate = doc.createPair(key, map.get(key));
    duplicate.key.type = Scalar.QUOTE_DOUBLE;
    map.items.push(duplicate);
    assert.throws(() => gateScripts(doc.toString()), { code: 'DUPLICATE_KEY' });
  });
}

test('reject merge, alias and tagged fields in checked mappings', () => {
  const doc = new Document(decode(source));
  const gate = doc.getIn(['jobs', 'linux']);
  gate.set('<<', doc.createNode({ 'continue-on-error': true }));
  assert.throws(() => gateScripts(doc.toString()), /unsupported merge/);
  gate.delete('<<');

  const guard = gate.get('if', true);
  guard.tag = 'tag:yaml.org,2002:str';
  assert.throws(() => gateScripts(doc.toString()), /unsupported tag/);
  delete guard.tag;
  // Emit the anchor before the alias even if the candidate orders steps first.
  const steps = gate.get('steps');
  gate.delete('steps');
  steps.setIn([0, 'if'], doc.createAlias(guard, 'always'));
  gate.set('steps', steps);
  assert.throws(() => gateScripts(doc.toString()), /unsupported alias/);
});

// BEGIN RECOVERY NEGATIVE CONTROLS
rejectChange('recovery control quiet tool failure after the predicate', ({ step }) => {
  step.run += '\ntest "$?" -eq 0\n';
}, /linux\.steps\[0\]\.run must end after the gate predicate except for whitespace or comments/);
rejectChange('recovery control extra gate binding', ({ linux }) => {
  linux.env = { ...linux.env, CI_LABEL: 'gate' };
}, /linux\.steps\[0\] effective env must contain exactly the four gate bindings/);
rejectChange('recovery control conflicting Go toolchain', ({ second }) => {
  const execution = second.steps.at(-1);
  execution.env = { ...execution.env, GOTOOLCHAIN: 'auto' };
}, /linux-1\.steps\[\d+\] effective GOTOOLCHAIN must be local/);
// END RECOVERY NEGATIVE CONTROLS
