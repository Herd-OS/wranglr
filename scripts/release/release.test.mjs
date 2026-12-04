import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { assetName, checksumRow, digest, releaseEvent, validateSource, verifiedAssets, verifyCheckout } from './inputs.mjs';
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
  for (const bad of ['v00.1.0', 'v0.01.0', 'v0.1.00', 'v0.1.0-rc.1', 'v0.1.0+build', '0.1.0',
    'v0.1', 'v0.1.0\n', ' v0.1.0', 'v0.1.0$(echo bad)']) {
    assert.throws(() => validateSource(bad, commit), /stable/);
  }
  assert.throws(() => releaseEvent({ ...env, GITHUB_SHA: commit + '\n' }), /commit SHA/);
  for (const [overrides, message] of [
    [{ action: 'created' }, /published stable/],
    [{ repository: { full_name: 'fork/wranglr' } }, /official/],
    [{ release: { ...published, draft: true } }, /published stable/],
    [{ release: { ...published, prerelease: true } }, /published stable/],
    [{ release: { ...published, id: '123' } }, /release ID/],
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
  mkdirSync(join(cwd, 'plugins/wranglr/.codex-plugin'), { recursive: true });
  writeFileSync(join(cwd, 'plugins/wranglr/.codex-plugin/plugin.json'), '{"version":"0.1.1"}');
  git('add', '.');
  git('commit', '-qm', 'first');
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
  assert.throws(() => execFileSync(process.execPath, [
    fileURLToPath(new URL('./package.mjs', import.meta.url)), '--candidate', tag, first, join(cwd, 'output'),
  ], {
    cwd, env: { ...env, RELEASE_TARGET: process.platform === 'darwin' ? 'darwin_arm64' : 'linux_amd64' },
    stdio: ['ignore', 'pipe', 'pipe'],
  }), /release tag and plugin manifest version differ/);
  writeFileSync(join(cwd, 'untracked'), '');
  assert.throws(() => verifyCheckout(cwd, { tag: 'v0.1.1', commit: first }), /clean/);
});

test('artifact assembly requires exactly one native-matching row per executable', (t) => {
  const root = scratch(t);
  const names = ['darwin_arm64', 'linux_amd64'].map((target) => {
    const dir = join(root, target);
    const name = assetName(tag, target);
    mkdirSync(dir);
    writeFileSync(join(dir, name), target);
    writeFileSync(join(dir, 'SHA256SUMS'), checksumRow(name, target));
    return name;
  });
  const assets = verifiedAssets(root, tag);
  assert.deepEqual([...assets.keys()], [...names, 'SHA256SUMS']);
  assert.equal(assets.get('SHA256SUMS').toString(),
    '6399fb33634d3c7090258603773f07997e0736dceae7096977e8365e93a7a350  wranglr_v0.1.0_darwin_arm64\n' +
    '6e42b235a426c6ab149ad1b1f5ae3c0894409575c45d47698630034658cf0963  wranglr_v0.1.0_linux_amd64\n');
  const linux = join(root, 'linux_amd64');
  const sums = join(linux, 'SHA256SUMS');
  const correct = checksumRow(names[1], 'linux_amd64').toString();
  for (const bad of ['', correct + correct, correct.replace(/^./, '0'), correct.replace('amd64', 'arm64')]) {
    writeFileSync(sums, bad);
    assert.throws(() => verifiedAssets(root, tag), /invalid checksum row/);
  }
  writeFileSync(sums, correct);
  writeFileSync(join(linux, names[1]), 'changed after smoke');
  assert.throws(() => verifiedAssets(root, tag), /invalid checksum row/);
  writeFileSync(join(linux, names[1]), 'linux_amd64');
  writeFileSync(join(linux, 'extra'), '');
  assert.throws(() => verifiedAssets(root, tag), /unexpected artifact contents/);
  rmSync(join(linux, 'extra'));
  rmSync(sums);
  assert.throws(() => verifiedAssets(root, tag), /unexpected artifact contents/);
  writeFileSync(sums, correct);
  mkdirSync(join(root, 'duplicate-target'));
  assert.throws(() => verifiedAssets(root, tag), /one artifact directory per native target/);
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
  for (const [scenario, expected, writes] of [
    ['success', null, 3],
    ['existing', /already exists/, 0],
    ['draft', /publication state/, 0],
    ['wrong ID', /release ID/, 0],
    ['moved', /tagged commit changed/, 1],
    ['ambiguous', /502/, 1],
  ]) {
    await t.test(scenario, async () => {
      const attempted = [];
      let inspected = false;
      const rows = scenario === 'existing' ? [{ name: 'SHA256SUMS' }] : [];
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
          return asset;
        }
        if (url === releases) {
          return { ...published, id: scenario === 'wrong ID' ? id + 1 : id, draft: scenario === 'draft',
            upload_url: `${upload}{?name,label}` };
        }
        if (url === `${releases}/assets?per_page=100&page=1`) {
          if (scenario === 'ambiguous' && rows.length) inspected = true;
          return rows;
        }
        if (url === `${git}/ref/tags/${tag}`) {
          return { ref: `refs/tags/${tag}`, object: { type: 'tag', sha: annotated } };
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
      if (scenario === 'ambiguous') assert.ok(inspected, 'ambiguous upload was not inspected');
    });
  }
});
