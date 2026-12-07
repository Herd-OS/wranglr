import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import {
  assetName, checksumRow, digest, nativeArtifactIDs, pluginAssetName, releaseEvent, targets, validateSource, verifiedAssets, verifyCheckout,
} from './inputs.mjs';
import { publish } from './publish.mjs';

const tag = 'v0.1.0';
const commit = '1'.repeat(40);
const id = 123;
const published = { id, tag_name: tag, draft: false, prerelease: false, published_at: '2026-12-03T00:00:00Z' };
const scratch = (t) => {
  const root = mkdtempSync(join(tmpdir(), 'wranglr-release-test-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  return root;
};

test('stable release events bind to the official repository, ID, tag and event commit', (t) => {
  const repository = 'Herd-OS/wranglr';
  const file = join(scratch(t), 'event.json');
  const env = {
    GITHUB_EVENT_PATH: file, GITHUB_EVENT_NAME: 'release', GITHUB_REPOSITORY: repository, GITHUB_SHA: commit,
  };
  const payload = { action: 'published', repository: { full_name: repository }, release: published };
  writeFileSync(file, JSON.stringify(payload));
  assert.deepEqual(releaseEvent(env), { id, tag, commit });
  assert.deepEqual(validateSource('v12.3.45', commit), { tag: 'v12.3.45', commit });
  for (const bad of ['v00.1.0', 'v0.01.0', 'v0.1.00', 'v0.1.0-rc.1', 'v0.1.0+build', '0.1.0',
    'v0.1', 'v0.1.0\n', ' v0.1.0', 'v0.1.0$(echo bad)']) {
    assert.throws(() => validateSource(bad, commit), /stable/);
  }
  assert.throws(() => releaseEvent({ ...env, GITHUB_SHA: commit + '\n' }), /commit SHA/);
  assert.throws(() => releaseEvent({ ...env, GITHUB_REPOSITORY: 'fork/wranglr' }), /official/);
  assert.throws(() => releaseEvent({ ...env, GITHUB_EVENT_NAME: 'push' }), /published stable/);
  for (const [overrides, message] of [
    [{ action: 'created' }, /published stable/],
    [{ repository: { full_name: 'fork/wranglr' } }, /official/],
    [{ release: { ...published, draft: true } }, /published stable/],
    [{ release: { ...published, prerelease: true } }, /published stable/],
    [{ release: { ...published, published_at: null } }, /published stable/],
    ...['123', 0, -1, 1.5, Number.MAX_SAFE_INTEGER + 1].map((id) => [{ release: { ...published, id } }, /release ID/]),
  ]) {
    writeFileSync(file, JSON.stringify({ ...payload, ...overrides }));
    assert.throws(() => releaseEvent(env), message);
  }
});

test('detached checkout binds both tag types and rejects moved, missing, and mismatched refs', (t) => {
  const cwd = scratch(t);
  const env = {
    PATH: process.env.PATH, HOME: cwd, GIT_CONFIG_NOSYSTEM: '1', GIT_CONFIG_GLOBAL: '/dev/null',
    GIT_AUTHOR_NAME: 'Fixture', GIT_AUTHOR_EMAIL: 'fixture@example.invalid',
    GIT_COMMITTER_NAME: 'Fixture', GIT_COMMITTER_EMAIL: 'fixture@example.invalid',
  };
  const git = (...args) => execFileSync('git', args, {
    cwd, env, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'],
  }).trim();
  git('init', '-q');
  git('commit', '--allow-empty', '-qm', 'first');
  const first = git('rev-parse', 'HEAD');
  git('tag', tag);
  git('tag', '-a', '-m', 'annotated tag', 'v0.1.1');
  git('commit', '--allow-empty', '-qm', 'second');
  const second = git('rev-parse', 'HEAD');

  assert.throws(() => verifyCheckout(cwd, { tag, commit: second }), /detached/);
  git('checkout', '-q', '--detach', first);
  verifyCheckout(cwd, { tag, commit: first });
  verifyCheckout(cwd, { tag: 'v0.1.1', commit: first });
  assert.throws(() => verifyCheckout(cwd, { tag, commit: second }), /HEAD differs/);
  git('tag', '-f', tag, second);
  assert.throws(() => verifyCheckout(cwd, { tag, commit: first }), /peeled tag differs/);
  assert.throws(() => verifyCheckout(cwd, { tag: 'v0.1.2', commit: first }), /refs\/tags\/v0\.1\.2/);
  verifyCheckout(cwd, { tag, commit: first, candidate: true });
  writeFileSync(join(cwd, 'untracked'), '');
  assert.throws(() => verifyCheckout(cwd, { tag: 'v0.1.1', commit: first }), /clean/);
});

test('artifact inventory rejects duplicates before the download action can select the latest', () => {
  const darwin = { id: 42, name: 'darwin_arm64', expired: false };
  const linux = { id: 43, name: 'linux_amd64', expired: false };
  const ids = (artifacts, total_count = artifacts.length) => nativeArtifactIDs({ total_count, artifacts });
  assert.deepEqual(ids([linux, darwin]), [42, 43]);
  assert.throws(() => ids([linux, darwin], 3), /exactly two/);
  assert.throws(() => ids([linux, darwin, { ...linux, id: 44 }]), /exactly two/);
  assert.throws(() => ids([linux, { ...linux, id: 44 }]), /named darwin_arm64/);
  assert.throws(() => ids([linux, { ...darwin, expired: true }]), /invalid workflow artifact/);
  assert.throws(() => ids([linux, { ...darwin, id: linux.id }]), /duplicate workflow artifact ID/);
});

test('artifact assembly verifies each executable and archive before selecting the Linux plugin', (t) => {
  const root = scratch(t);
  const plugin = pluginAssetName(tag);
  const names = ['darwin_arm64', 'linux_amd64'].map((target) => {
    const dir = join(root, target);
    const name = assetName(tag, target);
    mkdirSync(dir);
    writeFileSync(join(dir, name), target);
    writeFileSync(join(dir, plugin), `archive ${target}`);
    writeFileSync(join(dir, 'SHA256SUMS'), Buffer.concat([checksumRow(name, target), checksumRow(plugin, `archive ${target}`)]));
    return name;
  });
  const assets = verifiedAssets(root, tag);
  assert.deepEqual([...assets.keys()], [...names, plugin, 'SHA256SUMS']);
  assert.equal(assets.get(plugin).toString(), 'archive linux_amd64');
  assert.equal(assets.get('SHA256SUMS').toString(),
    '6399fb33634d3c7090258603773f07997e0736dceae7096977e8365e93a7a350  wranglr_v0.1.0_darwin_arm64\n' +
    '6e42b235a426c6ab149ad1b1f5ae3c0894409575c45d47698630034658cf0963  wranglr_v0.1.0_linux_amd64\n' +
    checksumRow(plugin, 'archive linux_amd64').toString());
  const linux = join(root, 'linux_amd64');
  const sums = join(linux, 'SHA256SUMS');
  const correct = readFileSync(sums, 'utf8');
  for (const bad of ['', correct + correct, correct.replace(/^./, '0'), correct.replace('amd64', 'arm64')]) {
    writeFileSync(sums, bad);
    assert.throws(() => verifiedAssets(root, tag), /invalid checksum row/);
  }
  writeFileSync(sums, correct);
  writeFileSync(join(linux, names[1]), 'changed after smoke');
  assert.throws(() => verifiedAssets(root, tag), /invalid checksum row/);
  writeFileSync(join(linux, names[1]), 'linux_amd64');
  writeFileSync(join(linux, plugin), 'changed plugin archive');
  assert.throws(() => verifiedAssets(root, tag), /invalid checksum rows/);
  writeFileSync(join(linux, plugin), 'archive linux_amd64');
  writeFileSync(join(linux, 'extra'), '');
  assert.throws(() => verifiedAssets(root, tag), /unexpected artifact contents/);
  rmSync(join(linux, 'extra'));
  rmSync(sums);
  assert.throws(() => verifiedAssets(root, tag), /unexpected artifact contents/);
  writeFileSync(sums, correct);
  mkdirSync(join(root, 'duplicate-target'));
  assert.throws(() => verifiedAssets(root, tag), /one artifact directory per native target/);
});

test('documented installer verifies one row from the aggregate before replacing a binary', (t) => {
  const root = scratch(t);
  const home = join(root, 'home');
  mkdirSync(home);
  const readme = readFileSync(new URL('../../README.md', import.meta.url), 'utf8');
  const section = readme.split('### Wranglr binary\n')[1];
  const block = section.match(/```sh\n([\s\S]*?)\n```/)[1].replace('tag=vX.Y.Z', `tag=${tag}`);
  const script = join(root, 'install.sh');
  writeFileSync(script, block);
  const native = process.platform === 'darwin' ? 'darwin_arm64' : 'linux_amd64';
  const name = assetName(tag, native);
  const other = assetName(tag, targets.find((entry) => entry !== native));
  const payload = "#!/bin/sh\nprintf '%s\\n' 'wranglr 0.1.0'\n";
  writeFileSync(join(root, name), payload);
  const sums = join(root, 'SHA256SUMS');
  const good = checksumRow(name, payload).toString();
  const otherRow = checksumRow(other, 'not downloaded').toString();
  const install = () => execFileSync('sh', [script], {
    cwd: root, env: { HOME: home, PATH: process.env.PATH, TMPDIR: root }, stdio: ['ignore', 'pipe', 'pipe'],
  });
  writeFileSync(sums, otherRow + good);
  install();
  const installed = join(home, '.local/bin/wranglr');
  assert.equal(readFileSync(installed, 'utf8'), payload);
  const replacement = payload + '# changed\n';
  writeFileSync(join(root, name), replacement);
  const replacementRow = checksumRow(name, replacement).toString();
  for (const bad of [otherRow, otherRow + replacementRow.repeat(2), otherRow + good]) {
    writeFileSync(sums, bad);
    assert.throws(install);
    assert.equal(readFileSync(installed, 'utf8'), payload);
  }
});

test('publisher attaches by validated release ID and stops on movement, existing assets or upload ambiguity', async (t) => {
  const releases = 'https://api.github.com/repos/Herd-OS/wranglr/releases/123';
  const upload = 'https://uploads.github.com/repos/Herd-OS/wranglr/releases/123/assets';
  const git = 'https://api.github.com/repos/Herd-OS/wranglr/git';
  const annotated = '2'.repeat(40);
  const assets = new Map([
    ['wranglr_v0.1.0_darwin_arm64', Buffer.from('darwin')],
    ['wranglr_v0.1.0_linux_amd64', Buffer.from('linux')],
    ['SHA256SUMS', Buffer.from('sums')],
  ]);
  for (const [scenario, expected, writes, inventoryReads] of [
    ['success', null, 3],
    ['existing on page two', /already exists/, 0],
    ['draft', /publication state/, 0],
    ['prerelease', /publication state/, 0],
    ['wrong ID', /release ID/, 0],
    ['moved lightweight', /tagged commit changed/, 0],
    ['moved', /tagged commit changed/, 1, 2],
    ['ambiguous', /502/, 1, 1],
    ['wrong size', /unexpected upload receipt/, 1, 1],
    ['wrong digest', /unexpected upload receipt/, 1, 1],
    ['wrong state', /unexpected upload receipt/, 1, 1],
    ['asset lost after final upload', /expected one uploaded asset/, 3, 4],
  ]) {
    await t.test(scenario, async (t) => {
      const notices = t.mock.method(console, 'error', () => {});
      const attempted = [];
      let readsAfterUpload = 0;
      const rows = [];
      const request = async (url, body) => {
        if (body) {
          const name = [...assets.keys()][attempted.length];
          assert.equal(url, `${upload}?name=${name}`);
          assert.deepEqual(body, assets.get(name));
          attempted.push(name);
          const asset = {
            id: attempted.length, name, size: body.length, digest: `sha256:${digest(body)}`,
            state: scenario === 'ambiguous' ? 'starter' : 'uploaded',
          };
          rows.push(asset);
          if (scenario === 'ambiguous') throw new Error('502');
          if (scenario === 'wrong size') return { ...asset, size: 0 };
          if (scenario === 'wrong digest') return { ...asset, digest: 'sha256:incorrect' };
          if (scenario === 'wrong state') return { ...asset, state: 'starter' };
          return asset;
        }
        if (url === releases) {
          return { ...published, id: scenario === 'wrong ID' ? id + 1 : id, draft: scenario === 'draft',
            prerelease: scenario === 'prerelease' };
        }
        if (url === `${releases}/assets?per_page=100&page=1`) {
          if (rows.length) readsAfterUpload++;
          if (scenario === 'existing on page two') return Array.from({ length: 100 }, (_, i) => ({ name: `other-${i}` }));
          if (scenario === 'asset lost after final upload' && rows.length === 3) return rows.slice(0, 2);
          return rows;
        }
        if (url === `${releases}/assets?per_page=100&page=2`) return [{ name: 'SHA256SUMS' }];
        if (url === `${git}/ref/tags/${tag}`) {
          const type = scenario === 'moved lightweight' ? 'commit' : 'tag';
          return { ref: `refs/tags/${tag}`, object: { type, sha: annotated } };
        }
        assert.equal(url, `${git}/tags/${annotated}`);
        return {
          sha: annotated, object: { type: 'commit', sha: scenario === 'moved' && rows.length ? annotated : commit },
        };
      };
      const result = publish({ id, tag, commit }, assets, request);
      if (expected) await assert.rejects(result, expected);
      else await result;
      assert.equal(attempted.length, writes);
      if (inventoryReads !== undefined) {
        assert.equal(readsAfterUpload, inventoryReads, 'release was not inspected after the rejecting check');
        assert.ok(notices.mock.calls.some(({ arguments: [message] }) => message.includes('Owner inspection required')));
      } else {
        assert.equal(notices.mock.callCount(), 0);
      }
    });
  }
});
