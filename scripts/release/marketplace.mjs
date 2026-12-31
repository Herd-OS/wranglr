import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { appendFileSync, lstatSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { digest, pluginAssetName, releaseEvent, repository, verifyCheckout } from './inputs.mjs';
import { github } from './publish.mjs';

export function verifyBinding(raw, source) {
  assert.ok(raw, 'missing marketplace binding from publish');
  const binding = JSON.parse(raw);
  for (const key of ['id', 'tag', 'commit']) {
    assert.equal(binding[key], source[key], `marketplace binding: wrong release ${key}`);
  }
  assert.equal(binding.archive, pluginAssetName(source.tag), 'marketplace binding: wrong archive name');
  assert.match(binding.sha256, /^[0-9a-f]{64}(?![\s\S])/, 'marketplace binding: invalid archive digest');
  assert.ok(Number.isSafeInteger(binding.artifact) && binding.artifact > 0, 'invalid Linux artifact ID');
  return binding;
}

export function verifyArtifact({ artifact, commit }, metadata, run) {
  assert.ok(metadata?.id === artifact && metadata.name === 'linux_amd64' && metadata.expired === false &&
    String(metadata.workflow_run?.id) === run && metadata.workflow_run?.head_sha === commit,
  `Linux artifact ${artifact} missing, expired or mismatched`);
}

export function readArchive(directory, { artifact, archive, sha256 }) {
  const path = join(directory, archive);
  assert.ok(lstatSync(path, { throwIfNoEntry: false })?.isFile(), `artifact ${artifact} missing regular ${archive}`);
  const bytes = readFileSync(path);
  assert.equal(digest(bytes), sha256, `artifact ${artifact}: wrong digest for ${archive}`);
  return bytes;
}

if (import.meta.main) {
  const source = releaseEvent();
  verifyCheckout(process.cwd(), source);
  const binding = verifyBinding(process.env.MARKETPLACE_BINDING, source);
  const input = process.argv[2];
  if (input === '--artifact-id') {
    const url = `https://api.github.com/repos/${repository}/actions/artifacts/${binding.artifact}`;
    verifyArtifact(binding, await github(url, process.env.GH_TOKEN), process.env.GITHUB_RUN_ID);
    appendFileSync(process.env.GITHUB_OUTPUT, `id=${binding.artifact}\n`);
  } else {
    const script = fileURLToPath(new URL('./marketplace.py', import.meta.url));
    execFileSync('python3', [script, source.tag, source.commit, binding.sha256], {
      input: readArchive(input, binding), stdio: ['pipe', 'inherit', 'inherit'],
    });
  }
}
