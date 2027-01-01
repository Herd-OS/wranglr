import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { delimiter, dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { readCompatibility } from './compatibility.mjs';
import { marketplace, plugin, validatePackage } from './validate.mjs';

export const selector = `${plugin}@${marketplace}`;
export const codex = fileURLToPath(new URL('node_modules/.bin/codex', import.meta.url));
const packageJSON = JSON.parse(readFileSync(new URL('package.json', import.meta.url), 'utf8'));

export function assertCodexVersion(version) {
  assert.equal(version.trim(), `codex-cli ${packageJSON.devDependencies['@openai/codex']}`);
}

export function isolatedCodexEnv(scratch) {
  const env = { PATH: [dirname(process.execPath), '/usr/bin', '/bin'].join(delimiter) };
  for (const key of ['HOME', 'CODEX_HOME', 'XDG_CONFIG_HOME', 'XDG_DATA_HOME', 'XDG_CACHE_HOME',
    'XDG_STATE_HOME', 'XDG_RUNTIME_DIR', 'TMPDIR']) {
    env[key] = join(scratch, key);
    mkdirSync(env[key], { mode: 0o700 });
  }
  return env;
}

export function assertInstalled(list) {
  const installed = Array.isArray(list?.installed) && list.installed.some((entry) =>
    entry.pluginId === selector && entry.name === plugin &&
    entry.marketplaceName === marketplace && entry.installed === true);
  assert.ok(installed, `Codex did not report ${selector} as installed`);
}

export function assertInstalledFiles(env, source, result) {
  const { version } = validatePackage(source);
  const root = join(realpathSync(env.CODEX_HOME), 'plugins/cache', marketplace, plugin, version);
  assert.equal(result.installedPath, root);
  assert.equal(result.version, version);
  assert.deepEqual(readCompatibility(root), readCompatibility(join(source, plugin)));
}

function smoke(checkout, marketplaceRoot) {
  const scratch = mkdtempSync(join(tmpdir(), 'wranglr-plugin-'));
  try {
    const env = isolatedCodexEnv(scratch);
    const run = (...args) => execFileSync(codex, args, {
      cwd: checkout,
      env,
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'pipe'],
      timeout: 30_000,
    });
    assertCodexVersion(run('--version'));
    run('plugin', 'marketplace', 'add', '--json', marketplaceRoot);
    assertInstalledFiles(env, marketplaceRoot, JSON.parse(run('plugin', 'add', '--json', selector)));
    assertInstalled(JSON.parse(run('plugin', 'list', '--json', '--marketplace', marketplace)));
    console.log(`Codex installed ${selector} from the local checkout.`);
  } finally {
    rmSync(scratch, { recursive: true, force: true });
  }
}

if (import.meta.main) {
  const checkout = resolve(fileURLToPath(new URL('../..', import.meta.url)));
  const marketplaceRoot = join(checkout, 'plugins');
  validatePackage(marketplaceRoot, { readmeRoot: checkout });
  console.log('Plugin metadata, Markdown, and local references passed.');
  smoke(checkout, marketplaceRoot);
}
