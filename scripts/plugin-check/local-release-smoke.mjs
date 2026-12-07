import { execFileSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { assertCodexVersion, assertInstalled, codex, isolatedCodexEnv, selector } from './check.mjs';
import { managedKitSmoke } from './compose-smoke.mjs';
import { marketplace, plugin, validatePackage } from './validate.mjs';

const [source, binary, report] = process.argv.slice(2).map((arg) => resolve(arg));
validatePackage(source, { checkReadme: false });
const { version } = JSON.parse(readFileSync(join(source, 'plugins', plugin, '.codex-plugin/plugin.json'), 'utf8'));
const scratch = realpathSync(mkdtempSync(join(tmpdir(), 'wranglr-local-release-')));
try {
  const env = isolatedCodexEnv(scratch);
  const project = join(scratch, 'project');
  mkdirSync(project);
  const run = (cmd, ...args) => execFileSync(cmd, args, {
    cwd: project, env, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'], timeout: 30_000,
  });
  run('git', 'init', '-q');
  assertCodexVersion(run(codex, '--version'));
  run(codex, 'plugin', 'marketplace', 'add', '--json', source);
  run(codex, 'plugin', 'add', '--json', selector);
  assertInstalled(JSON.parse(run(codex, 'plugin', 'list', '--json', '--marketplace', marketplace)));
  const evidence = managedKitSmoke({ binary, codex, project, scratch, env, version });
  writeFileSync(report, JSON.stringify(evidence), { flag: 'wx' });
} finally {
  rmSync(scratch, { recursive: true, force: true });
}
