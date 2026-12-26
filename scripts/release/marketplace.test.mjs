import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { digest, pluginAssetName } from './inputs.mjs';
import { readArchive, verifyArtifact, verifyBinding } from './marketplace.mjs';

test('only the retained Linux artifact and exact named published archive are usable', (t) => {
  const root = mkdtempSync(join(tmpdir(), 'wranglr-binding-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const source = { tag: 'v1.0.0', id: 7, commit: '1'.repeat(40) };
  const bytes = Buffer.from([0xff, 0, 0xc1]);
  const binding = { ...source, artifact: 42, archive: pluginAssetName(source.tag), sha256: digest(bytes) };
  const check = (overrides) => verifyBinding(JSON.stringify({ ...binding, ...overrides }), source);
  assert.deepEqual(check({}), binding);
  assert.throws(() => verifyBinding('', source), /missing marketplace binding/);
  for (const invalid of [{ tag: 'v2.0.0' }, { id: 8 }, { commit: '2'.repeat(40) }, { artifact: 0 },
    { archive: '../archive' }, { sha256: 'bad' }]) {
    assert.throws(() => check(invalid));
  }
  const artifact = { id: 42, name: 'linux_amd64', expired: false, workflow_run: { id: 27, head_sha: source.commit } };
  verifyArtifact(binding, artifact, '27');
  for (const invalid of [null, { ...artifact, expired: true }, { ...artifact, id: 43 },
    { ...artifact, name: 'darwin_arm64' }, { ...artifact, workflow_run: { id: 28, head_sha: source.commit } }]) {
    assert.throws(() => verifyArtifact(binding, invalid, '27'), /artifact 42/);
  }
  assert.throws(() => readArchive(root, binding), /missing regular/);
  writeFileSync(join(root, binding.archive), bytes);
  assert.deepEqual(readArchive(root, binding), bytes);
  writeFileSync(join(root, binding.archive), 'substituted');
  assert.throws(() => readArchive(root, binding), /wrong digest/);
});

test('marketplace delivery archive and local bare Git publication fixtures', () => {
  const script = fileURLToPath(new URL('./marketplace_test.py', import.meta.url));
  execFileSync('python3', ['-B', script], { stdio: 'inherit' });
});
