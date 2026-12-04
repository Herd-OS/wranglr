import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { cpSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { createInterface } from 'node:readline';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { assertCodexVersion, assertInstalled, codex, isolatedCodexEnv, selector } from './check.mjs';
import { expectedSkills, marketplace, plugin } from './validate.mjs';
import { managedKitSmoke } from './compose-smoke.mjs';

const checkout = fileURLToPath(new URL('../..', import.meta.url));
const url = 'https://github.com/wranglr-fixture/marketplace.git';
const manifestPath = `plugins/${plugin}/.codex-plugin/plugin.json`;

async function discoverSkills(cwd, env) {
  const child = spawn(codex, ['app-server', '--listen', 'stdio://'], {
    cwd, env, stdio: ['pipe', 'pipe', 'inherit'],
  });
  const lines = createInterface({ input: child.stdout });
  const exited = new Promise((resolve, reject) => {
    child.once('error', reject);
    child.once('close', resolve);
  });
  const timer = setTimeout(() => child.kill('SIGKILL'), 30_000);
  function send(message) {
    child.stdin.write(JSON.stringify(message) + '\n');
  }
  try {
    send({ id: 1, method: 'initialize', params: { clientInfo: { name: 'fixture', version: '1' } } });
    for await (const line of lines) {
      const { id, error, result } = JSON.parse(line);
      if (id !== 1 && id !== 2) continue;
      assert.equal(error, undefined, JSON.stringify(error));
      if (id === 1) {
        send({ method: 'initialized' });
        send({ id: 2, method: 'skills/list', params: { cwds: [cwd], forceReload: true } });
      } else {
        return result.data.find((entry) => entry.cwd === cwd)?.skills;
      }
    }
    throw new Error('Codex did not return its skills list');
  } finally {
    lines.close();
    child.stdin.end();
    try {
      await exited;
    } finally {
      clearTimeout(timer);
    }
  }
}

const scratch = realpathSync(mkdtempSync(join(tmpdir(), 'wranglr-marketplace-')));
try {
  const bare = join(scratch, 'marketplace.git');
  const source = join(scratch, 'source');
  const project = join(scratch, 'project');
  mkdirSync(source);
  mkdirSync(project);

  const env = {
    ...isolatedCodexEnv(scratch),
    GIT_CONFIG_NOSYSTEM: '1', GIT_CONFIG_GLOBAL: '/dev/null',
    GIT_CONFIG_COUNT: '2',
    GIT_CONFIG_KEY_0: `url.${pathToFileURL(bare)}.insteadOf`,
    GIT_CONFIG_VALUE_0: url,
    GIT_CONFIG_KEY_1: 'protocol.file.allow', GIT_CONFIG_VALUE_1: 'always',
    GIT_ALLOW_PROTOCOL: 'file', GIT_TERMINAL_PROMPT: '0',
    GIT_AUTHOR_NAME: 'Fixture', GIT_AUTHOR_EMAIL: 'fixture@example.invalid',
    GIT_COMMITTER_NAME: 'Fixture', GIT_COMMITTER_EMAIL: 'fixture@example.invalid',
    GIT_AUTHOR_DATE: '2000-01-01T00:00:00Z', GIT_COMMITTER_DATE: '2000-01-01T00:00:00Z',
  };
  const trackedHome = env.CODEX_HOME;
  const pinnedHome = join(scratch, 'pinned-codex');
  mkdirSync(pinnedHome, { mode: 0o700 });
  const sentinel = 'hide_agent_reasoning = true';
  for (const home of [trackedHome, pinnedHome]) {
    writeFileSync(join(home, 'config.toml'), `${sentinel}\n`);
  }

  const run = (cwd, cmd, ...args) => execFileSync(cmd, args, {
    cwd, env, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'], timeout: 30_000,
  }).trim();
  const git = (...args) => run(source, 'git', ...args);
  const cli = (...args) => {
    console.log(`codex ${args.join(' ')}`);
    return run(project, codex, ...args);
  };
  const version = cli('--version');
  assertCodexVersion(version);
  console.log(version);

  git('init', '-q', '--initial-branch=main');
  git('init', '-q', '--bare', '--initial-branch=main', bare);
  run(project, 'git', 'init', '-q');
  mkdirSync(join(source, '.agents/plugins'), { recursive: true });
  cpSync(join(checkout, '.agents/plugins/marketplace.json'), join(source, '.agents/plugins/marketplace.json'));
  cpSync(join(checkout, 'plugins'), join(source, 'plugins'), { recursive: true });
  const manifest = JSON.parse(readFileSync(join(source, manifestPath), 'utf8'));
  const stable = manifest.version;
  const [major, minor, patch] = stable.split('.');
  const next = `${major}.${minor}.${BigInt(patch) + 1n}`;
  const markerSkill = expectedSkills[0];
  const skillPath = join(source, 'plugins', plugin, 'skills', markerSkill, 'SKILL.md');
  const skillSource = readFileSync(skillPath, 'utf8');
  const marker = (pluginVersion) => `\nFixture revision for plugin ${pluginVersion}.\n`;
  function commitPlugin(pluginVersion) {
    writeFileSync(join(source, manifestPath), JSON.stringify({ ...manifest, version: pluginVersion }));
    writeFileSync(skillPath, skillSource + marker(pluginVersion));
    git('add', '.');
    git('commit', '-qm', `Fixture plugin ${pluginVersion}`);
    git('tag', `v${pluginVersion}`);
    git('push', '-q', '--tags', bare, 'main');
    return git('rev-parse', 'HEAD');
  }

  function add(ref) {
    const result = JSON.parse(cli('plugin', 'marketplace', 'add', '--json', '--ref', ref, url));
    assert.equal(result.marketplaceName, marketplace);
    const list = JSON.parse(cli('plugin', 'marketplace', 'list', '--json'));
    assert.deepEqual(list.marketplaces.find((entry) => entry.name === marketplace)?.marketplaceSource,
      { sourceType: 'git', source: url });
    return result.installedRoot;
  }
  const install = () => cli('plugin', 'add', '--json', selector);
  const remove = () => cli('plugin', 'marketplace', 'remove', '--json', marketplace);
  function refresh() {
    const result = JSON.parse(cli('plugin', 'marketplace', 'upgrade', marketplace, '--json'));
    assert.deepEqual(result.errors, []);
  }
  function checkSnapshot(root, revision) {
    assert.ok(root, 'missing Codex marketplace snapshot path');
    assert.equal(run(root, 'git', 'rev-parse', 'HEAD'), revision);
    console.log(`Marketplace snapshot revision ${revision}`);
  }
  async function checkInstall(pluginVersion, revision) {
    assertInstalled(JSON.parse(cli('plugin', 'list', '--json', '--marketplace', marketplace)));
    console.log('codex app-server --listen stdio:// (initialize, initialized, skills/list)');
    const skills = await discoverSkills(project, env);
    const root = join(env.CODEX_HOME, 'plugins', 'cache', marketplace, plugin, pluginVersion);
    assert.equal(JSON.parse(readFileSync(join(root, '.codex-plugin/plugin.json'), 'utf8')).version, pluginVersion);
    for (const name of expectedSkills) {
      const skill = skills.find((entry) => entry.pluginId === selector && entry.name === `${plugin}:${name}`);
      assert.ok(skill?.enabled, `expected enabled skill ${name}`);
      assert.equal(skill.path, join(root, 'skills', name, 'SKILL.md'));
      if (name === markerSkill) assert.equal(readFileSync(skill.path, 'utf8'), skillSource + marker(pluginVersion));
    }
    assert.ok(readFileSync(join(env.CODEX_HOME, 'config.toml'), 'utf8').split('\n').includes(sentinel),
      'unrelated Codex setting changed');
    console.log(`Installed ${selector} ${pluginVersion} at ${revision} with all four skills enabled.`);
  }

  const first = commitPlugin(stable);
  const tracked = add('main');
  checkSnapshot(tracked, first);
  install();
  await checkInstall(stable, first);

  env.CODEX_HOME = pinnedHome;
  const pinned = add(`v${stable}`);
  checkSnapshot(pinned, first);
  install();
  await checkInstall(stable, first);
  if (process.argv[2]) {
    const evidence = managedKitSmoke({ binary: resolve(process.argv[2]), codex, project, scratch, env, version: stable });
    if (process.argv[3]) writeFileSync(resolve(process.argv[3]), JSON.stringify(evidence), { flag: 'wx' });
    console.log(`Managed Compose kit installed and frozen from ${evidence.version} (${evidence.bytes} bytes, setup and copy ${evidence.milliseconds} ms).`);
  }
  const second = commitPlugin(next);

  env.CODEX_HOME = trackedHome;
  refresh();
  checkSnapshot(tracked, second);
  env.CODEX_HOME = pinnedHome;
  refresh();
  checkSnapshot(pinned, first);
  await checkInstall(stable, first);

  for (const [pluginVersion, revision] of [[next, second], [stable, first]]) {
    remove();
    checkSnapshot(add(`v${pluginVersion}`), revision);
    install();
    await checkInstall(pluginVersion, revision);
  }
} finally {
  rmSync(scratch, { recursive: true, force: true });
}
