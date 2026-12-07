import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { readFileSync, readdirSync } from 'node:fs';
import { join } from 'node:path';

export const repository = 'Herd-OS/wranglr';
export const targets = ['darwin_arm64', 'linux_amd64'];
export const assetName = (tag, target) => `wranglr_${tag}_${target}`;
export const pluginAssetName = (tag) => `wranglr-plugin_${tag}.tar.gz`;
export const digest = (bytes) => createHash('sha256').update(bytes).digest('hex');

export function validateSource(tag, commit) {
  assert.ok(typeof tag === 'string' && /^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?![\s\S])/.test(tag),
    'expected a stable vMAJOR.MINOR.PATCH tag');
  assert.ok(isCommit(commit), 'expected a full event commit SHA');
  return { tag, commit };
}

export function isCommit(value) {
  return typeof value === 'string' && /^[0-9a-f]{40}(?![\s\S])/.test(value);
}

export function isPublished(release) {
  return release?.draft === false && release.prerelease === false &&
    typeof release.published_at === 'string' && Number.isFinite(Date.parse(release.published_at));
}

export function releaseEvent(env = process.env) {
  const event = JSON.parse(readFileSync(env.GITHUB_EVENT_PATH, 'utf8'));
  assert.ok(env.GITHUB_REPOSITORY === repository && event.repository?.full_name === repository,
    'expected the official Wranglr repository');
  const release = event.release;
  assert.ok(env.GITHUB_EVENT_NAME === 'release' && event.action === 'published' && isPublished(release),
    'expected a published stable release event');
  assert.ok(Number.isSafeInteger(release.id) && release.id > 0, 'invalid release ID');
  return { ...validateSource(release.tag_name, env.GITHUB_SHA), id: release.id };
}

export function verifyCheckout(cwd, { tag, commit, candidate }) {
  const git = (...args) => execFileSync('git', args, {
    cwd, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'],
  }).trim();
  assert.equal(git('rev-parse', '--abbrev-ref', 'HEAD'), 'HEAD', 'checkout must be detached');
  assert.equal(git('rev-parse', 'HEAD'), commit, 'HEAD differs from the event commit');
  if (!candidate) {
    assert.equal(git('rev-parse', '--verify', `refs/tags/${tag}^{commit}`), commit,
      'peeled tag differs from the event commit');
  }
  assert.equal(git('status', '--porcelain', '--untracked-files=all'), '', 'checkout must be clean');
}

export function checksumRow(name, bytes) {
  return Buffer.from(`${digest(bytes)}  ${name}\n`);
}

export function nativeArtifactIDs({ total_count, artifacts }) {
  assert.ok(total_count === targets.length && Array.isArray(artifacts) && artifacts.length === targets.length,
    'expected exactly two native workflow artifacts');
  const ids = targets.map((target) => {
    const matches = artifacts.filter((artifact) => artifact.name === target);
    assert.equal(matches.length, 1, `expected one workflow artifact named ${target}`);
    const { id, expired } = matches[0];
    assert.ok(Number.isSafeInteger(id) && id > 0 && expired === false, `invalid workflow artifact for ${target}`);
    return id;
  });
  assert.equal(new Set(ids).size, targets.length, 'duplicate workflow artifact ID');
  return ids;
}

export function verifiedAssets(directory, tag) {
  const bundles = readdirSync(directory, { withFileTypes: true });
  assert.deepEqual(bundles.filter((entry) => entry.isDirectory()).map((entry) => entry.name).sort(),
    targets, 'expected one artifact directory per native target');
  assert.equal(bundles.length, targets.length, 'unexpected artifact directory entries');
  const assets = new Map();
  const sums = [];
  const plugin = pluginAssetName(tag);
  let pluginBytes;
  for (const target of targets) {
    const name = assetName(tag, target);
    const bundle = join(directory, target);
    const entries = readdirSync(bundle, { withFileTypes: true });
    assert.equal(entries.length, 3, `unexpected artifact contents for ${target}`);
    for (const expected of [name, plugin, 'SHA256SUMS']) {
      assert.ok(entries.some((entry) => entry.name === expected && entry.isFile()),
        `expected regular artifact file ${expected} for ${target}`);
    }
    const bytes = readFileSync(join(bundle, name));
    const archive = readFileSync(join(bundle, plugin));
    const sum = readFileSync(join(bundle, 'SHA256SUMS'));
    const binaryRow = checksumRow(name, bytes);
    assert.ok(sum.equals(Buffer.concat([binaryRow, checksumRow(plugin, archive)])), `invalid checksum rows for ${target}`);
    assets.set(name, bytes);
    sums.push(binaryRow);
    // Both runners install their archive; publish one copy of the shared plugin.
    if (target === 'linux_amd64') pluginBytes = archive;
  }
  assets.set(plugin, pluginBytes);
  sums.push(checksumRow(plugin, pluginBytes));
  assets.set('SHA256SUMS', Buffer.concat(sums));
  return assets;
}
