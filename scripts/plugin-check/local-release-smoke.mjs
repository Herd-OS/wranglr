import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { assertCodexVersion, assertInstalled, assertInstalledFiles, codex, isolatedCodexEnv, selector } from './check.mjs';
import { managedKitSmoke } from './compose-smoke.mjs';
import { marketplace, validatePackage } from './validate.mjs';

const [source, binary, report] = process.argv.slice(2).map((arg) => resolve(arg));
const { version } = validatePackage(source);
const skillRoot = join(source, 'wranglr', 'skills', 'wranglr-setup');
const skill = readFileSync(join(skillRoot, 'SKILL.md'), 'utf8');
const cookbook = readFileSync(join(skillRoot, 'references', 'cookbook.md'), 'utf8');
const workflow = cookbook.split('### Stage, review and install')[1]?.split('Installed managed kits')[0] ?? '';
assert.match(skill, /one exact preview and ask \*\*Install and verify\*\* or \*\*Stop\*\*/);
assert.match(workflow, /One unambiguous yes covers all these\s+effects/);
assert.ok(workflow.includes('setup-compose ATTEMPT install --owner-confirmed PREVIEW_ID REVISION REVIEW_TOKEN'));
assert.ok(workflow.includes('setup-proof ATTEMPT personal --owner-confirmed PREVIEW_ID REVISION'));
assert.match(workflow, /Type `\/exit` now to save verification/);
const scratch = realpathSync(mkdtempSync(join(tmpdir(), 'wranglr-local-release-')));
try {
  const env = isolatedCodexEnv(scratch);
  const project = join(scratch, 'project');
  mkdirSync(project);
  const run = (cmd, ...args) => execFileSync(cmd, args, {
    cwd: project, env, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'], timeout: 30_000,
  });
  run('git', 'init', '-q');
  run('git', '-c', 'user.name=Wranglr Smoke', '-c', 'user.email=smoke@example.invalid',
    'commit', '--allow-empty', '-qm', 'Setup proof source');
  assertCodexVersion(run(codex, '--version'));
  run(codex, 'plugin', 'marketplace', 'add', '--json', source);
  assertInstalledFiles(env, source, JSON.parse(run(codex, 'plugin', 'add', '--json', selector)));
  assertInstalled(JSON.parse(run(codex, 'plugin', 'list', '--json', '--marketplace', marketplace)));
  const evidence = managedKitSmoke({ binary, codex, project, scratch, env, version });
  writeFileSync(report, JSON.stringify(evidence), { flag: 'wx' });
} finally {
  rmSync(scratch, { recursive: true, force: true });
}
