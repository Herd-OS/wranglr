import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { closeSync, cpSync, existsSync, mkdirSync, openSync, readFileSync, readdirSync, realpathSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { basename, delimiter, dirname, join } from 'node:path';
import { performance } from 'node:perf_hooks';

const assets = ['compose.json', 'compose.toml', 'cookbook.md', 'wranglr-compose', 'wranglr.toml'];
const stopInputs = ['compose.toml', 'wranglr-compose', 'wranglr.toml'];
const quote = (value) => "'" + value.replaceAll("'", "'\"'\"'") + "'";

export function managedKitSmoke({ binary, codex, project, scratch, env, version }) {
  const root = join(scratch, 'managed-smoke');
  const bin = join(root, 'bin');
  const empty = join(root, 'empty');
  mkdirSync(bin, { recursive: true });
  mkdirSync(empty);
  const config = join(root, 'config');
  const state = join(root, 'state');
  const settings = join(root, 'settings.toml');
  const expectedExecutable = join(realpathSync(dirname(binary)), basename(binary));
  const installLog = join(root, 'installed.log');
  const authHome = join(env.XDG_DATA_HOME, 'wranglr-isolated-codex');
  const authFile = join(authHome, 'auth.json');
  const supported = process.platform === 'linux' && process.arch === 'x64';
  writeFileSync(settings, `image = "sha256:${'a'.repeat(64)}"
engine_version = "29.0.0"
compose_version = "2.40.1"
setup_check = "smoke check"
[[checks]]
name = "smoke check"
argv = ["/bin/true", "literal ; $arg"]
failure_exits = []
`);
  const fixture = join(root, 'codex.mjs');
  writeFileSync(fixture, `
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { readFileSync, writeFileSync } from 'node:fs';
const args = process.argv.slice(2);
if (args[0] === 'login') {
  assert.ok(${supported});
  assert.equal(process.env.CODEX_HOME, ${JSON.stringify(authHome)});
  assert.equal(process.cwd(), process.env.CODEX_HOME);
  const prefix = ['login', '-c', 'cli_auth_credentials_store="file"'];
  if (args.length === 3) {
    assert.deepEqual(args, prefix);
    writeFileSync(${JSON.stringify(authFile)}, 'fake release smoke credential', { mode: 0o600 });
  } else {
    assert.deepEqual(args, [...prefix, 'status']);
    assert.equal(readFileSync(${JSON.stringify(authFile)}, 'utf8'), 'fake release smoke credential');
    console.error('Logged in using ChatGPT');
  }
  process.exit(0);
}
if (args[0] === '--version' || args[0] === 'app-server') {
  assert.deepEqual(args, args[0] === '--version' ? ['--version'] : ['app-server', '--listen', 'stdio://']);
  const child = spawnSync(${JSON.stringify(codex)}, args, { stdio: 'inherit' });
  if (child.error) throw child.error;
  process.exit(child.status ?? 1);
}
const prompt = args.at(-1);
assert.deepEqual(args, ['-c', 'approvals_reviewer="auto_review"', '--cd', ${JSON.stringify(realpathSync(project))}, '--', prompt]);
assert.match(prompt, /^\\$wranglr:wranglr-setup\\n/);
const encoded = (label) => {
  const start = prompt.indexOf(label) + label.length;
  assert.ok(start >= label.length);
  const match = prompt.slice(start).match(/^"(?:[^"\\\\]|\\\\.)*"/);
  assert.ok(match, label);
  return JSON.parse(match[0]);
};
const attempt = encoded('Private setup attempt: ');
const executable = encoded('Wranglr executable: ');
assert.equal(executable, ${JSON.stringify(expectedExecutable)});
assert.equal(process.env.CODEX_HOME, ${JSON.stringify(env.CODEX_HOME)});
if (!${supported}) {
  assert.match(prompt, /no managed login binding/);
  writeFileSync(${JSON.stringify(installLog)}, 'Setup TUI launched.');
  process.exit(0);
}
assert.equal(encoded('Managed proof credential path: '), ${JSON.stringify(authFile)});
const runSetupCompose = (action, ...inputs) => {
  const child = spawnSync(executable, ['setup-compose', attempt, action, ...inputs],
    {encoding:'utf8', timeout:30000, stdio:['ignore','pipe','pipe']});
  if (child.error) throw child.error;
  assert.equal(child.status, 0, action + ' failed:\\n' + child.stdout + child.stderr);
  return child.stdout;
};
const staged = runSetupCompose('stage', ${JSON.stringify(settings)});
const preview = staged.match(/^Preview ID: ([a-f0-9]{64})$/m);
assert.ok(preview, staged);
const rejected = spawnSync(executable, ['setup-compose', attempt, 'install', '--owner-confirmed'], {encoding:'utf8', stdio:['ignore','pipe','pipe']});
assert.notEqual(rejected.status,0);
assert.match(rejected.stderr,/PREVIEW_ID/);
const installed = runSetupCompose('install', '--owner-confirmed', preview[1]);
writeFileSync(${JSON.stringify(installLog)}, staged + installed);
const occupied = spawnSync(executable, ['setup-compose', attempt, 'install', '--owner-confirmed', preview[1]], {encoding:'utf8', stdio:['ignore','pipe','pipe']});
assert.notEqual(occupied.status,0);
assert.match(occupied.stderr,/occupied/);
`);
  writeFileSync(join(bin, 'codex'), `#!/bin/sh\nexec ${quote(process.execPath)} ${quote(fixture)} "$@"\n`, { mode: 0o755 });
  // PATH contains a credential-free Codex shim and system Git. Any Docker
  // invocation fails the smoke even on a runner with Docker installed.
  writeFileSync(join(bin, 'docker'), `#!/bin/sh\n: > ${quote(join(root, 'docker-called'))}\nexit 98\n`, { mode: 0o755 });
  const options = {
    cwd: project, env: { ...env, PATH: [bin, env.PATH].join(delimiter), XDG_CONFIG_HOME: config, XDG_STATE_HOME: state },
    encoding: 'utf8', timeout: 60_000, stdio: ['ignore', 'pipe', 'pipe'],
  };
  assert.equal(execFileSync(binary, ['--version'], options).trim(), `wranglr ${version}`);
  const choice = join(root, 'setup-choice');
  writeFileSync(choice, '1\n', { mode: 0o600 });
  const before = performance.now();
  const stdin = openSync(choice, 'r');
  let setup;
  try {
    setup = spawnSync(binary, ['setup'], { ...options, stdio: [stdin, 'pipe', 'pipe'] });
  } finally {
    closeSync(stdin);
  }
  if (setup.error) throw setup.error;
  const elapsed = Math.round(performance.now() - before);
  assert.equal(setup.status, 1, setup.stdout + setup.stderr);
  assert.ok(existsSync(installLog), `Setup did not complete its smoke checks.\n${setup.stdout}${setup.stderr}`);
  assert.match(setup.stderr, /no verification saved/);
  assert.equal(existsSync(join(root, 'docker-called')), false);
  const bytes = readFileSync(binary);
  if (!supported) {
    assert.equal(existsSync(authHome), false);
    return { version, bytes: bytes.length, milliseconds: elapsed };
  }
  assert.match(readFileSync(installLog, 'utf8'), /Installed managed Compose/, setup.stderr);
  assert.equal(readFileSync(authFile, 'utf8'), 'fake release smoke credential');
  const projects = join(config, 'wranglr', 'projects');
  const [id, ...others] = readdirSync(projects);
  assert.ok(id && others.length === 0);
  assert.equal(existsSync(join(state, 'wranglr', 'verification', id, 'verified.json')), false);
  const installed = join(projects, id);
  assert.deepEqual(readdirSync(installed).sort(), assets);
  const runner = join(installed, 'wranglr-compose');
  assert.ok(bytes.length > 0 && bytes.length <= 512 * 1024 * 1024);
  assert.deepEqual(readFileSync(runner), bytes);
  assert.equal(statSync(runner).mode & 0o777, statSync(binary).mode & 0o777);
  assert.ok(statSync(runner).mode & 0o111);
  for (const name of assets) assert.ok(statSync(join(installed, name)).isFile());

  const frozen = join(root, 'frozen');
  cpSync(installed, frozen, { recursive: true });
  rmSync(installed, { recursive: true });
  const entry = join(frozen, 'wranglr-compose');
  const isolated = { cwd: frozen, env: { PATH: empty, HOME: empty, CODEX_HOME: empty }, encoding: 'utf8', timeout: 30_000, stdio: ['ignore', 'pipe', 'pipe'] };
  const inventory = JSON.parse(execFileSync(entry, ['compose-v2', 'inventory'], isolated));
  assert.equal(inventory.Runner, 'compose-v2');
  assert.deepEqual(inventory.Inputs.sort(), assets);
  assert.deepEqual(inventory.StopInputs.sort(), stopInputs);
  rmSync(join(frozen, 'compose.json'));
  assert.notEqual(spawnSync(entry, ['compose-v2', 'inventory'], isolated).status, 0);
  return { version, bytes: bytes.length, milliseconds: elapsed };
}
