import assert from 'node:assert/strict';
import { appendFileSync } from 'node:fs';
import {
  digest, isCommit, isPublished, nativeArtifactIDs, pluginAssetName, releaseEvent, repository, targets,
  verifiedAssets, verifyCheckout,
} from './inputs.mjs';

const api = `https://api.github.com/repos/${repository}`;
const uploads = `https://uploads.github.com/repos/${repository}`;

export async function github(url, token, body) {
  const response = await fetch(url, {
    method: body ? 'POST' : 'GET',
    headers: {
      Accept: 'application/vnd.github+json',
      Authorization: `Bearer ${token}`,
      'Cache-Control': 'no-cache',
      'X-GitHub-Api-Version': '2022-11-28',
      ...(body && { 'Content-Type': 'application/octet-stream' }),
    },
    body,
    redirect: 'error',
    signal: AbortSignal.timeout(120_000),
  });
  if (!response.ok) throw new Error(`GitHub returned HTTP ${response.status} for ${url}`);
  return response.json();
}

async function taggedCommit(request, tag) {
  const ref = await request(`${api}/git/ref/tags/${tag}`);
  assert.equal(ref.ref, `refs/tags/${tag}`);
  let object = ref.object;
  const seen = new Set();
  while (object?.type === 'tag') {
    assert.ok(isCommit(object.sha) && !seen.has(object.sha), 'invalid annotated tag chain');
    seen.add(object.sha);
    const annotated = await request(`${api}/git/tags/${object.sha}`);
    assert.equal(annotated.sha, object.sha, 'unexpected annotated tag object');
    object = annotated.object;
  }
  assert.ok(object?.type === 'commit' && isCommit(object.sha), 'release tag does not point to a commit');
  return object.sha;
}

export async function publish({ id, tag, commit }, assets, request) {
  const releaseURL = `${api}/releases/${id}`;
  const uploadURL = `${uploads}/releases/${id}/assets`;
  const accepted = new Map();
  let attempted = false;

  async function inventory() {
    const rows = [];
    for (let page = 1; ; page++) {
      const batch = await request(`${releaseURL}/assets?per_page=100&page=${page}`);
      assert.ok(Array.isArray(batch), 'invalid GitHub asset listing');
      rows.push(...batch);
      if (batch.length < 100) return rows;
    }
  }

  async function verifyRelease() {
    const release = await request(releaseURL);
    assert.ok(release.id === id && release.tag_name === tag && isPublished(release),
      'release ID, stable publication state or tag changed');
    const rows = await inventory();
    for (const name of assets.keys()) {
      const matches = rows.filter((asset) => asset.name === name);
      if (accepted.has(name)) {
        assert.equal(matches.length, 1, `expected one uploaded asset named ${name}`);
        assert.equal(matches[0].id, accepted.get(name), `uploaded asset ${name} changed`);
        assert.equal(matches[0].state, 'uploaded', `asset ${name} is not uploaded`);
      } else {
        assert.equal(matches.length, 0, `target asset already exists: ${name}`);
      }
    }
    assert.equal(await taggedCommit(request, tag), commit, 'tagged commit changed');
  }

  try {
    for (const [name, bytes] of assets) {
      await verifyRelease();
      attempted = true;
      const asset = await request(`${uploadURL}?name=${encodeURIComponent(name)}`, bytes);
      assert.ok(Number.isSafeInteger(asset.id) && asset.id > 0 && asset.name === name &&
        asset.state === 'uploaded' && asset.size === bytes.length && asset.digest === `sha256:${digest(bytes)}`,
      `unexpected upload receipt for ${name}`);
      accepted.set(name, asset.id);
    }
    await verifyRelease();
    console.log(`Attached ${[...accepted.keys()].join(', ')} to release ${id} (${tag}, ${commit}).`);
  } catch (error) {
    if (attempted) {
      console.error(`Release ${id} (${tag}) may be partial. Owner inspection required; do not retry automatically.`);
      try {
        const rows = await inventory();
        console.error(JSON.stringify(rows.map(({ id, name, state }) => ({ id, name, state }))));
      } catch (inspectionError) {
        console.error(`Could not inspect release assets: ${inspectionError.message}`);
      }
    }
    throw error;
  }
}

if (import.meta.main) {
  const source = releaseEvent();
  verifyCheckout(process.cwd(), source);
  assert.equal(process.argv.length, 3, 'usage: publish.mjs --artifact-ids | ARTIFACT_DIRECTORY');
  const input = process.argv[2];
  const idsOnly = input === '--artifact-ids';
  const assets = idsOnly ? undefined : verifiedAssets(input, source.tag);
  const token = process.env.GH_TOKEN;
  assert.ok(token, 'missing publisher credential');
  const request = (url, body) => github(url, token, body);
  if (idsOnly) {
    const run = process.env.GITHUB_RUN_ID;
    assert.match(run ?? '', /^[1-9][0-9]*(?![\s\S])/, 'invalid workflow run ID');
    const listing = await request(`${api}/actions/runs/${run}/artifacts?per_page=3`);
    console.log(`ids=${nativeArtifactIDs(listing).join(',')}`);
  } else {
    await publish(source, assets, request);
    if (process.env.GITHUB_OUTPUT) {
      const ids = process.env.NATIVE_ARTIFACT_IDS.split(',');
      const artifact = Number(ids[targets.indexOf('linux_amd64')]);
      const archive = pluginAssetName(source.tag);
      const binding = { ...source, artifact, archive, sha256: digest(assets.get(archive)) };
      // GitHub Actions compares strings case-insensitively. Emit a canonical boolean here.
      const optedIn = process.env.WRANGLR_PUBLISH_PLUGIN_MARKETPLACE === 'true';
      appendFileSync(process.env.GITHUB_OUTPUT, `marketplace=${JSON.stringify(binding)}\nopted_in=${optedIn}\n`);
    }
  }
}
