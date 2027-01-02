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
    date: 'test "$*" = +%s\nif test -e "$TRACE.start"; then echo 109; else touch "$TRACE.start"; echo 100; fi',
    gofmt: 'echo "gofmt $*" >> "$TRACE"',
    mktemp: 'mkdir "$TRACE.out"\necho "$TRACE.out"',
    go: `case "$1" in
  vet) echo "go $*" >> "$TRACE"; exit 0 ;;
  version) echo 'go version go1.27.4 darwin/arm64'; exit 0 ;;
  build)
    test "$*" = "build -o $TRACE.out/wranglr ."
    echo build >> "$TRACE"
    if test "$FAIL" = build; then exit 31; fi
    cat > "$3" <<'CLI'
#!/bin/sh
echo "cli $# $*" >> ../trace
case "$*" in
  --version) echo 'wranglr 0.0.0-dev' ;;
  '--help extra') echo 'wranglr --help' >&2; exit 2 ;;
  'compose-v2 inventory') echo wranglr.toml >&2; exit 1 ;;
  *) exit 99 ;;
esac
CLI
    chmod +x "$3"
    exit 0 ;;
esac
echo "\${WRANGLR_PLUGIN_SMOKE:+plugin=$WRANGLR_PLUGIN_SMOKE }go $*" >> "$TRACE"
if test "$FAIL" = clean && test "$1" = clean; then exit 32; fi
if test "$FAIL" = suite && { test "$1" = run || test "$2" = -timeout; }; then exit 42; fi`,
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
  function check(lane = 'serial', fail = '', status = 0) {
    env.FAIL = fail;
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
    for (const [fail, status] of [['', 0], ['suite', 42], ['clean', 32], ['build', 31]]) {
      if (lane === '1' && fail === 'build') continue;
      const { stdout, trace } = check(lane, fail, status);
      const expected = [...before, 'go clean -testcache'];
      if (fail !== 'clean') expected.push(suite);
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
    env.ACTUAL = 'b'.repeat(40);
    const wrong = check(lane, '', 2);
    assert.deepEqual(wrong.trace, []);
    const pair = JSON.parse(wrong.stdout.replace(/^benchmark inputs /, ''));
    assert.equal(pair.checkout, env.ACTUAL);
    assert.equal(pair.expected, revision);
    env.ACTUAL = revision;
    delete env.ImageVersion;
    assert.deepEqual(check(lane, '', 2).trace, []);
  });
}
