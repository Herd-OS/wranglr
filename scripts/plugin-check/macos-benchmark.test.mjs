import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { parse } from 'yaml';

const root = fileURLToPath(new URL('../../', import.meta.url));
const workflow = parse(readFileSync(join(root, '.github/workflows/macos-benchmark.yml'), 'utf8'));
const repository = 'example/project';
const revision = 'a'.repeat(40);
const head = { ref: 'fix/issue-126-native-macos-ci', repo: { full_name: repository } };
const base = { ref: 'main', repo: { full_name: repository } };
const draft = { draft: true, head, base };
const ordinary = 'go test -timeout 20m ./...';
const shared = ['gofmt -l .', 'go vet ./...'];
const smoke = ['plugin=1 go test -count=1 -run ^TestPluginInstallSmoke$ .', 'build',
  'cli 1 --version', 'cli 2 --help extra', 'cli 2 compose-v2 inventory'];

function fixture(t) {
  const dir = mkdtempSync(join(tmpdir(), 'macos-benchmark-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const env = {
    PATH: [dir, dirname(process.execPath), '/usr/bin', '/bin'].join(':'),
    GITHUB_EVENT_PATH: join(dir, 'event'), GITHUB_OUTPUT: join(dir, 'output'),
    GITHUB_EVENT_NAME: 'pull_request', GITHUB_REPOSITORY: repository, GITHUB_SHA: revision,
    GITHUB_RUN_ID: '789', GITHUB_RUN_ATTEMPT: '2', GITHUB_JOB: 'job', GITHUB_WORKFLOW: 'workflow',
    ImageOS: 'macos', ImageVersion: '123', RUNNER_OS: 'macOS', RUNNER_ARCH: 'ARM64',
    TRACE: join(dir, 'trace'), ACTUAL: revision, WRANGLR_PLUGIN_SMOKE: 'unexpected',
  };
  const commands = {
    git: 'test "$*" = "rev-parse --verify HEAD"\necho "$ACTUAL"',
    npm: 'test "$*" = --version\necho 11.20.0',
    date: `test "$*" = +%s
if test -e "$TRACE.start"; then
  phase=end; value=109
else
  touch "$TRACE.start"
  phase=start; value=100
fi
echo "clock $phase" >> "$TRACE"
if test "$FAIL_CLOCK" = "$phase"; then exit 33; fi
echo "$value"`,
    gofmt: 'echo "gofmt $*" >> "$TRACE"',
    mktemp: 'mkdir "$TRACE.out"\necho "$TRACE.out"',
    go: `case "$1" in
  vet) echo "go $*" >> "$TRACE"; exit 0 ;;
  version) echo 'go version go1.27.4 darwin/arm64'; exit 0 ;;
  build)
    test "$*" = "build -o $TRACE.out/wranglr ."
    echo build >> "$TRACE"
    cat > "$3" <<'CLI'
#!/bin/sh
echo "cli $# $*" >> ../trace
read -r fail < ../fail
case "$*" in
  --version) name=version; message='wranglr 0.0.0-dev'; status=0 ;;
  '--help extra') name=help; message='wranglr --help'; status=2 ;;
  'compose-v2 inventory') name=inventory; message=wranglr.toml; status=1 ;;
  *) exit 99 ;;
esac
if test "$fail" = "$name-output"; then message=wrong; fi
if test "$name" = version; then
  echo "$message"
  if test "$fail" = "$name-noise"; then echo noise >&2; fi
else
  echo "$message" >&2
  if test "$fail" = "$name-noise"; then echo noise; fi
fi
if test "$fail" = "$name-status"; then exit 9; fi
exit "$status"
CLI
    chmod +x "$3"
    if test "$FAIL" = build; then exit 31; fi
    exit 0 ;;
esac
echo "\${WRANGLR_PLUGIN_SMOKE:+plugin=$WRANGLR_PLUGIN_SMOKE }go $*" >> "$TRACE"
if test "$1" = clean && { test "$FAIL" = clean || test "$FAIL" = clean-suite; }; then exit 32; fi
if test "$1" = run || test "$2" = -timeout; then
  if test "$FAIL" = suite || test "$FAIL" = clean-suite; then exit 42; fi
fi`,
  };
  for (const [name, body] of Object.entries(commands)) {
    writeFileSync(join(dir, name), '#!/bin/sh\nset -eu\n' + body + '\n', { mode: 0o700 });
  }
  function run(args) {
    const result = spawnSync('/bin/sh', args, { cwd: root, env, encoding: 'utf8', timeout: 10000 });
    assert.ifError(result.error);
    assert.equal(result.signal, null);
    return result;
  }
  function check(lane = 'serial', fail = '', status = 0, failClock = '') {
    env.FAIL = fail;
    env.FAIL_CLOCK = failClock;
    writeFileSync(join(dir, 'fail'), fail + '\n');
    writeFileSync(env.TRACE, '');
    rmSync(env.TRACE + '.start', { force: true });
    const args = lane === 'serial' ? [] : ['--native-shard-' + lane];
    const result = run(['scripts/check-cli', ...args]);
    assert.equal(result.status, status, JSON.stringify(result));
    const trace = readFileSync(env.TRACE, 'utf8').trim().split('\n').filter(Boolean);
    return { ...result, trace };
  }
  function admission(ok) {
    writeFileSync(env.GITHUB_OUTPUT, '');
    const before = Date.now();
    const result = run(['-ec', workflow.jobs.admission.steps[0].run]);
    assert.equal(result.status, 0, result.stderr);
    assert.equal(readFileSync(env.GITHUB_OUTPUT, 'utf8'), `admitted=${ok}\n`);
    const timing = JSON.parse(result.stdout.replace(/^benchmark admission /, ''));
    assert.equal(timing.ok, ok);
    assert.ok(timing.start >= before && timing.elapsedMs >= 0 && timing.start + timing.elapsedMs <= Date.now());
  }
  writeFileSync(env.GITHUB_EVENT_PATH, JSON.stringify({ pull_request: draft }));
  return { env, check, admission };
}

test('native benchmark admission and serial measurement agree on exact draft scope', t => {
  const { env, admission, check } = fixture(t);
  admission(true);
  for (const [event, pr] of [
    ['push', draft], ['pull_request_target', draft], ['pull_request', null], ['pull_request', {}],
    ['pull_request', { ...draft, draft: false }], ['pull_request', { ...draft, draft: 'true' }],
    ['pull_request', { ...draft, head: null }], ['pull_request', { ...draft, base: { ref: 'main' } }],
    ['pull_request', { ...draft, head: { ...head, repo: { full_name: 'fork/project' } } }],
    ['pull_request', { ...draft, base: { ...base, repo: { full_name: 'other/project' } } }],
    ...['other', head.ref.toUpperCase()].map(ref => ['pull_request', { ...draft, head: { ...head, ref } }]),
    ...['next', 'Main'].map(ref => ['pull_request', { ...draft, base: { ...base, ref } }]),
    ['pull_request', undefined],
  ]) {
    env.GITHUB_EVENT_NAME = event;
    writeFileSync(env.GITHUB_EVENT_PATH, pr === undefined ? '{' : JSON.stringify({ pull_request: pr }));
    // The graph test requires every shard and verifier to consume this exact output.
    admission(false);
    const result = check();
    assert.equal(result.stdout, '');
    assert.deepEqual(result.trace, [...shared, ordinary, ...smoke]);
  }
  assert.deepEqual(check('serial', 'suite', 42).trace, [...shared, ordinary]);
});

for (const lane of ['serial', '0', '1']) {
  test(`native benchmark execution and evidence on ${lane}`, t => {
    const { env, check } = fixture(t);
    const before = lane === '1' ? [] : shared;
    const suite = lane === 'serial' ? ordinary :
      `go run ./scripts/goshard -index ${lane} -inventory -plan-output ${env.GITHUB_OUTPUT}`;
    for (const [fail, status] of [['', 0], ['suite', 42], ['clean', lane === 'serial' ? 0 : 32], ['build', 31]]) {
      if (lane === '1' && fail === 'build') continue;
      const { stdout, stderr, trace } = check(lane, fail, status);
      const expected = [...before, 'go clean -testcache'];
      if (fail === 'clean') {
        assert.match(stderr, /invalid benchmark measurement .*reason=cache/);
        if (lane === 'serial') expected.push(ordinary, ...smoke);
      } else {
        expected.push('clock start', suite, 'clock end');
      }
      if (lane !== '1' && !fail) expected.push(...smoke);
      if (fail === 'build') expected.push(...smoke.slice(0, 2));
      assert.deepEqual(trace, expected);
      const [inputs, ...timing] = stdout.trim().split('\n');
      assert.deepEqual(JSON.parse(inputs.replace(/^benchmark inputs /, '')), {
        lane, checkout: revision, expected: revision, workflow: 'workflow', job: 'job', run: '789', attempt: '2',
        os: 'macOS', arch: 'ARM64', image: 'macos', version: '123', go: 'go version go1.27.4 darwin/arm64',
        node: process.version, npm: '11.20.0', actionsCache: 'disabled',
        lock: createHash('sha256').update(readFileSync(join(root, 'scripts/plugin-check/package-lock.json'))).digest('hex'),
      });
      assert.deepEqual(timing, fail === 'clean' ? [] : [
        `benchmark suite lane=${lane} testcache=cleared start=100`,
        `benchmark suite lane=${lane} elapsed=9 exit=${fail === 'suite' ? 42 : 0}`,
      ]);
    }
    for (const phase of ['start', 'end']) {
      for (const [fail, suiteStatus] of [['', 0], ['suite', 42]]) {
        if (phase === 'start' && lane !== 'serial' && fail) continue;
        const { stdout, stderr, trace } = check(lane, fail, lane === 'serial' ? suiteStatus : 33, phase);
        const expected = [...before, 'go clean -testcache', 'clock start'];
        if (phase === 'end') expected.push(suite, 'clock end');
        else if (lane === 'serial') expected.push(ordinary);
        if (lane === 'serial' && !fail) expected.push(...smoke);
        assert.deepEqual(trace, expected);
        assert.match(stderr, new RegExp(`invalid benchmark measurement lane=${lane} reason=clock`));
        assert.deepEqual(stdout.match(/^benchmark suite .*$/gm) ?? [], phase === 'start' ? [] : [
          `benchmark suite lane=${lane} testcache=cleared start=100`,
        ]);
      }
    }
    if (lane === 'serial') {
      const failed = check(lane, 'clean-suite', 42);
      assert.deepEqual(failed.trace, [...shared, 'go clean -testcache', ordinary]);
      assert.doesNotMatch(failed.stdout, /benchmark suite/);
    }
    env.ACTUAL = 'b'.repeat(40);
    const invalidStatus = lane === 'serial' ? 0 : 2;
    const invalidTrace = lane === 'serial' ? [...shared, ordinary, ...smoke] : [];
    const wrong = check(lane, '', invalidStatus);
    assert.deepEqual(wrong.trace, invalidTrace);
    assert.match(wrong.stderr, /invalid benchmark measurement .*reason=inputs/);
    const pair = JSON.parse(wrong.stdout.replace(/^benchmark inputs /, ''));
    assert.equal(pair.checkout, env.ACTUAL);
    assert.equal(pair.expected, revision);
    env.ACTUAL = revision;
    delete env.ImageVersion;
    const missing = check(lane, '', invalidStatus);
    assert.deepEqual(missing.trace, invalidTrace);
    assert.match(missing.stderr, /invalid benchmark measurement .*reason=inputs/);
    assert.doesNotMatch(missing.stdout, /benchmark suite/);
    if (lane === 'serial') {
      const failed = check(lane, 'suite', 42);
      assert.deepEqual(failed.trace, [...shared, ordinary]);
      assert.doesNotMatch(failed.stdout, /benchmark suite/);
    }
  });

  if (lane === '1') continue;
  test(`CLI smoke rejects incorrect status and output on ${lane}`, t => {
    const { check } = fixture(t);
    for (const [index, name] of ['version', 'help', 'inventory'].entries()) {
      for (const fault of ['status', 'output', 'noise']) {
        const status = name === 'version' && fault === 'status' ? 9 : 1;
        const { trace } = check(lane, `${name}-${fault}`, status);
        assert.deepEqual(trace.slice(trace.indexOf('build')), smoke.slice(1, 3 + index));
      }
    }
  });
}
