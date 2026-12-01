import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { delimiter, dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { marketplace, plugin, validatePackage } from './validate.mjs';

const selector = `${plugin}@${marketplace}`;

export function assertInstalled(list) {
  const installed = Array.isArray(list?.installed) && list.installed.some((entry) =>
    entry.pluginId === selector && entry.name === plugin &&
    entry.marketplaceName === marketplace && entry.installed === true);
  assert.ok(installed, `Codex did not report ${selector} as installed`);
}

function smoke(checkout) {
  const scratch = mkdtempSync(join(tmpdir(), 'wranglr-plugin-'));
  try {
    const env = { PATH: [dirname(process.execPath), '/usr/bin', '/bin'].join(delimiter) };
    for (const key of ['HOME', 'CODEX_HOME', 'XDG_CONFIG_HOME', 'XDG_DATA_HOME', 'XDG_CACHE_HOME',
      'XDG_STATE_HOME', 'XDG_RUNTIME_DIR', 'TMPDIR']) {
      env[key] = join(scratch, key);
      mkdirSync(env[key], { mode: 0o700 });
    }
    const codex = fileURLToPath(new URL('node_modules/.bin/codex', import.meta.url));
    const run = (...args) => execFileSync(codex, args, {
      cwd: checkout,
      env,
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'pipe'],
      timeout: 30_000,
    });
    assert.equal(run('--version').trim(), 'codex-cli 0.172.0');
    const added = JSON.parse(run('plugin', 'marketplace', 'add', '--json', checkout));
    assert.equal(added.marketplaceName, marketplace);
    const installed = JSON.parse(run('plugin', 'add', '--json', selector));
    assert.equal(installed.pluginId, selector);
    assert.equal(installed.marketplaceName, marketplace);
    assertInstalled(JSON.parse(run('plugin', 'list', '--json', '--marketplace', marketplace)));
    console.log(`Codex installed ${selector} from the local checkout.`);
  } finally {
    rmSync(scratch, { recursive: true, force: true });
  }
}

if (import.meta.main) {
  const checkout = resolve(fileURLToPath(new URL('../..', import.meta.url)));
  validatePackage(checkout);
  console.log('Plugin metadata, Markdown, and local references passed.');
  smoke(checkout);
}
