import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { closeSync, existsSync, mkdirSync, mkdtempSync, openSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { delimiter, join } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { assetName, checksumRow, digest, pluginAssetName, targets } from './inputs.mjs';

const tag = 'v0.1.0';
const target = process.platform === 'darwin' ? 'darwin_arm64' : 'linux_amd64';
const indexPath = '.agents/plugins/marketplace.json';
const manifestPath = 'wranglr/.codex-plugin/plugin.json';
const contractPath = 'wranglr/wranglr-compatibility.json';
const contract = readFileSync(new URL(`../../plugins/${contractPath}`, import.meta.url));
const plugin = pluginAssetName(tag);
const main = `package main
import (_ "embed"; "fmt"; "os"; "strings")
//go:embed plugins/${manifestPath}
var embeddedManifest []byte
//go:embed plugins/${contractPath}
var embeddedContract []byte
var cliVersion = "wranglr 0.0.0-dev"
var pluginVersion = strings.TrimPrefix(cliVersion, "wranglr ")
func main() {
    if os.Args[1] == "--help" { fmt.Println("Usage: wranglr [command]"); return }
    if os.Args[1] == "fixture-contract" { os.Stdout.Write(embeddedContract); return }
    if os.Args[1] == "fixture-manifest" { os.Stdout.Write(embeddedManifest); return }
    fmt.Println(cliVersion)
}
`;

test('release workflow gates the marketplace job on exact publisher opt-in', () => {
  const workflow = readFileSync(new URL('../../.github/workflows/release.yml', import.meta.url), 'utf8');
  const publish = workflow.split('\n  publish:\n')[1].split(/^  \S/m)[0];
  const [header, steps] = publish.split('\n    steps:\n');
  assert.match(header, /^    outputs:\n(?:      .*\n)*      opted_in: \$\{\{ steps\.assets\.outputs\.opted_in \}\}$/m);
  const assets = steps.split(/^      - id: assets\n/m)[1].split(/^      - /m)[0];
  const [command, env] = assets.split('\n        env:\n');
  assert.equal(command, '        run: node scripts/release/publish.mjs "$RUNNER_TEMP/wranglr-artifacts"');
  assert.ok(env.split(/^        \S/m)[0].split('\n').includes(
    '          WRANGLR_PUBLISH_PLUGIN_MARKETPLACE: ${{ vars.WRANGLR_PUBLISH_PLUGIN_MARKETPLACE }}'));

  // With no status function in the job condition, Actions requires publish to succeed.
  const marketplace = workflow.split('\n  marketplace:\n')[1].split(/^  \S|^    steps:/m)[0];
  assert.match(marketplace, /^    needs: publish$/m);
  assert.match(marketplace, /^    if: github\.repository == 'Herd-OS\/wranglr' && needs\.publish\.outputs\.opted_in == 'true'$/m);
});

test('release and publisher entry points enforce tag, binary and native row checks', (t) => {
  const root = mkdtempSync(join(tmpdir(), 'wranglr-release-entrypoints-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const cwd = join(root, 'source');
  const event = join(root, 'event.json');
  const env = {
    PATH: process.env.PATH, HOME: root, GIT_CONFIG_NOSYSTEM: '1', GIT_CONFIG_GLOBAL: '/dev/null',
    GIT_AUTHOR_NAME: 'Fixture', GIT_AUTHOR_EMAIL: 'fixture@example.invalid',
    GIT_COMMITTER_NAME: 'Fixture', GIT_COMMITTER_EMAIL: 'fixture@example.invalid',
    GITHUB_EVENT_PATH: event, GITHUB_EVENT_NAME: 'release', GITHUB_REPOSITORY: 'Herd-OS/wranglr',
    RELEASE_TARGET: target, GOPROXY: 'off', GOSUMDB: 'off',
  };
  env.GOCACHE = process.env.GOCACHE ?? execFileSync('go', ['env', 'GOCACHE'], {
    encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'],
  }).trim();
  const run = (cmd, args, overrides, stdout = 'pipe') => execFileSync(cmd, args, {
    cwd, env: { ...env, ...overrides }, encoding: 'utf8', stdio: ['ignore', stdout, 'pipe'],
  })?.trim();
  const git = (...args) => run('git', args);
  const script = (name, args, overrides) => run(process.execPath,
    [fileURLToPath(new URL(name, import.meta.url)), ...args], overrides);
  function setEvent(tagName = tag) {
    writeFileSync(event, JSON.stringify({
      action: 'published', repository: { full_name: env.GITHUB_REPOSITORY },
      release: { id: 123, tag_name: tagName, draft: false, prerelease: false, published_at: '2026-12-03T00:00:00Z' },
    }));
  }
  function commit(message) {
    git('add', '.');
    git('commit', '-qm', message);
    env.GITHUB_SHA = git('rev-parse', 'HEAD');
  }
  function rejectPackage(label, reason, overrides) {
    const output = join(root, label);
    assert.throws(() => script('./package.mjs', [output], overrides), reason);
    assert.ok(!existsSync(join(output, 'SHA256SUMS')), `${label} produced a checksum`);
    return output;
  }

  mkdirSync(join(cwd, 'plugins/wranglr/.codex-plugin'), { recursive: true });
  mkdirSync(join(cwd, 'plugins/.agents/plugins'), { recursive: true });
  writeFileSync(join(cwd, 'plugins', indexPath), JSON.stringify({
    name: 'wranglr-local',
    plugins: [{
      name: 'wranglr',
      source: { source: 'local', path: './wranglr' },
      policy: { installation: 'AVAILABLE', authentication: 'ON_INSTALL' },
      category: 'Developer Tools',
    }],
  }, null, 4) + '\n');
  writeFileSync(join(cwd, 'go.mod'), 'module example.invalid/release-fixture\n\ngo 1.27.4\n');
  writeFileSync(join(cwd, 'main.go'), main);
  writeFileSync(join(cwd, 'main_test.go'), `package main
import ("bytes"; "encoding/json"; "os"; "testing")
func TestRequiredPluginVersionMatchesPackagedManifest(t *testing.T) {
    data, err := os.ReadFile(os.Getenv("WRANGLR_PACKAGED_MANIFEST"))
    if err != nil { t.Fatal(err) }
    var manifest struct { Version string }
    if err := json.Unmarshal(data, &manifest); err != nil || pluginVersion != manifest.Version {
        t.Fatal("compiled plugin version mismatch")
    }
    if !bytes.Equal(data, embeddedManifest) { t.Fatal("embedded plugin bytes mismatch") }
}
`);
  writeFileSync(join(cwd, 'plugins', contractPath), contract);
  const sourceManifest = '{"version":"0.0.1","name":"wranglr"}';
  writeFileSync(join(cwd, 'plugins', manifestPath), sourceManifest);
  git('init', '-q');
  commit('fixture source');
  git('checkout', '-q', '--detach');
  setEvent();

  const options = { cwd, env, stdio: ['ignore', 'pipe', 'pipe'] };
  const committedIndex = execFileSync('git', ['show', `${env.GITHUB_SHA}:plugins/${indexPath}`], options);
  for (const [kind, tagArgs] of [['lightweight', [tag]], ['annotated', ['-fa', '-m', 'fixture tag', tag]]]) {
    git('tag', ...tagArgs);
    const output = join(root, kind);
    script('./package.mjs', [output]);
    const name = assetName(tag, target);
    assert.deepEqual(readFileSync(join(output, 'SHA256SUMS')), Buffer.concat([
      checksumRow(name, readFileSync(join(output, name))), checksumRow(plugin, readFileSync(join(output, plugin))),
    ]));
    assert.deepEqual(execFileSync('tar', ['-xOzf', join(output, plugin), contractPath], options), contract);
    assert.deepEqual(execFileSync(join(output, name), ['fixture-contract'], options), contract);
    const archivedIndex = execFileSync('tar', ['-xOzf', join(output, plugin), indexPath], options);
    assert.deepEqual(archivedIndex, committedIndex);
    assert.equal(JSON.parse(archivedIndex).plugins[0].source.path, './wranglr');
    assert.deepEqual(JSON.parse(run('tar', ['-xOzf', join(output, plugin), manifestPath])),
      { version: tag.slice(1), name: 'wranglr' });
    assert.equal(readFileSync(join(cwd, 'plugins', manifestPath), 'utf8'), sourceManifest);
  }
  setEvent('v00.1.0');
  assert.ok(!existsSync(rejectPackage('malformed', /expected a stable/)));
  setEvent();
  assert.ok(!existsSync(rejectPackage('wrong-host', /unexpected runner CPU|expected a native Go runner/, {
    RELEASE_TARGET: targets.find((entry) => entry !== target),
  })));

  const bundles = join(root, 'artifacts');
  const pluginArchive = readFileSync(join(root, 'annotated', plugin));
  const binaries = targets.map((platform, index) => [assetName(tag, platform), Buffer.from([0x00, 0xff, index, 0xc1])]);
  for (const [index, [name, bytes]] of binaries.entries()) {
    const platform = targets[index];
    const dir = join(bundles, platform);
    mkdirSync(dir, { recursive: true });
    writeFileSync(join(dir, name), bytes);
    const archive = platform === 'linux_amd64' ? pluginArchive : Buffer.from('distinct Darwin fixture');
    writeFileSync(join(dir, plugin), archive);
    writeFileSync(join(dir, 'SHA256SUMS'), Buffer.concat([checksumRow(name, bytes), checksumRow(plugin, archive)]));
  }
  assert.throws(() => script('./publish.mjs', [bundles]), /missing publisher credential/);
  const transport = join(root, 'transport.mjs');
  const requests = join(root, 'requests');
  writeFileSync(transport, `
import { appendFileSync } from 'node:fs';
import { createHash } from 'node:crypto';
const assets = [];
const api = 'https://api.github.com/repos/Herd-OS/wranglr';
const release = api + '/releases/123';
globalThis.fetch = async (url, { method, body }) => {
  const bytes = body === undefined ? undefined : Buffer.from(body);
  appendFileSync(process.env.REQUESTS, JSON.stringify({ method, url, body: bytes?.toString('base64') }) + '\\n');
  let data;
  if (url === release) {
    data = { id: 123, tag_name: 'v0.1.0', draft: false, prerelease: false, published_at: '2026-12-03T00:00:00Z' };
  } else if (url === release + '/assets?per_page=100&page=1') {
    data = process.env.FAIL_FINAL && assets.length === 4 ? assets.slice(1) : assets;
  } else if (url === api + '/git/ref/tags/v0.1.0') {
    data = { ref: 'refs/tags/v0.1.0', object: { type: 'commit', sha: process.env.GITHUB_SHA } };
  } else if (url === api + '/actions/artifacts/2') {
    data = { id: 2, name: 'linux_amd64', expired: false, workflow_run: { id: 7, head_sha: process.env.GITHUB_SHA } };
    Object.assign(data, JSON.parse(process.env.ARTIFACT_OVERRIDE ?? '{}'));
  } else if (url === api + '/actions/runs/7/artifacts?per_page=3') {
    const artifacts = ['darwin_arm64', 'linux_amd64'].map((name, index) => ({ name, id: index + 1, expired: false }));
    if (process.env.DUPLICATE) artifacts.push({ ...artifacts[0], id: 3 });
    data = { total_count: artifacts.length, artifacts };
  } else if (url.startsWith('https://uploads.github.com/repos/Herd-OS/wranglr/releases/123/assets?name=')) {
    data = { id: assets.length + 1, name: new URL(url).searchParams.get('name'), state: 'uploaded',
      size: bytes.length, digest: 'sha256:' + createHash('sha256').update(bytes).digest('hex') };
    assets.push(data);
  } else {
    throw new Error('Unexpected fixture request ' + url);
  }
  return { ok: true, json: async () => data };
};
`);
  const publish = (input, overrides, stdout) => run(process.execPath,
    ['--import', transport, fileURLToPath(new URL('./publish.mjs', import.meta.url)), input],
    { GH_TOKEN: 'fixture-token', GITHUB_RUN_ID: '7', REQUESTS: requests, ...overrides }, stdout);
  const outputPath = join(root, 'ids');
  const output = openSync(outputPath, 'w');
  try {
    publish('--artifact-ids', {}, output);
  } finally {
    closeSync(output);
  }
  assert.equal(readFileSync(outputPath, 'utf8'), 'ids=1,2\n');
  assert.throws(() => publish('--artifact-ids', { DUPLICATE: '1' }), /exactly two native workflow artifacts/);
  const published = join(root, 'published');
  const handoff = { GITHUB_OUTPUT: published, NATIVE_ARTIFACT_IDS: readFileSync(outputPath, 'utf8').trim().slice(4) };
  writeFileSync(published, '');
  assert.throws(() => publish(bundles, { ...handoff, FAIL_FINAL: '1' }), /expected one uploaded asset/);
  assert.equal(readFileSync(published, 'utf8'), '');

  const expectedBinding = JSON.stringify({
    tag, commit: env.GITHUB_SHA, id: 123, artifact: 2, archive: plugin, sha256: digest(pluginArchive),
  });
  const readRequests = () => readFileSync(requests, 'utf8').trim().split('\n').map((line) => JSON.parse(line));
  const releaseAssets = [...binaries, [plugin, pluginArchive]];
  const summary = Buffer.concat(releaseAssets.map(([name, bytes]) => checksumRow(name, bytes)));
  const uploads = [...releaseAssets, ['SHA256SUMS', summary]].map(([name, body]) => ({
    method: 'POST',
    url: `https://uploads.github.com/repos/Herd-OS/wranglr/releases/123/assets?name=${name}`,
    body: body.toString('base64'),
  }));
  for (const [value, expected] of [[undefined, false], ['false', false], ['True', false], ['true', true]]) {
    writeFileSync(requests, '');
    writeFileSync(published, '');
    const optIn = value === undefined ? {} : { WRANGLR_PUBLISH_PLUGIN_MARKETPLACE: value };
    publish(bundles, { ...handoff, ...optIn });
    assert.deepEqual(readRequests().filter(({ method }) => method !== 'GET'), uploads, `opt-in: ${value}`);
    assert.equal(readFileSync(published, 'utf8'), `marketplace=${expectedBinding}\nopted_in=${expected}\n`);
  }
  // Exercise the actual Linux tar layout and the successful publisher's retained output.
  if (target === 'linux_amd64') {
    const remote = join(root, 'marketplace.git');
    git('init', '-q', '--bare', remote);
    git('remote', 'add', 'origin', remote);
    git('push', '-q', 'origin', `refs/tags/${tag}`);
    const retained = join(root, 'retained');
    const binding = readFileSync(published, 'utf8').split('\n')[0].slice('marketplace='.length);
    const marketplace = (input, metadata = {}) => run(process.execPath,
      ['--import', transport, fileURLToPath(new URL('./marketplace.mjs', import.meta.url)), input],
      { GITHUB_RUN_ID: '7', REQUESTS: requests, GITHUB_OUTPUT: retained, MARKETPLACE_BINDING: binding,
        ARTIFACT_OVERRIDE: JSON.stringify(metadata) });
    const lookup = [{ method: 'GET', url: 'https://api.github.com/repos/Herd-OS/wranglr/actions/artifacts/2' }];
    const refs = git('--git-dir', remote, 'show-ref');
    for (const invalid of [{ expired: true }, { id: 3 }, { name: 'darwin_arm64' },
      { workflow_run: { id: 8, head_sha: env.GITHUB_SHA } }, { workflow_run: { id: 7, head_sha: '0'.repeat(40) } }]) {
      writeFileSync(requests, '');
      writeFileSync(retained, '');
      assert.throws(() => marketplace('--artifact-id', invalid), (error) => {
        assert.match(error.stderr, /Linux artifact 2 missing, expired or mismatched/);
        assert.equal(error.stdout, '');
        return true;
      });
      assert.deepEqual(readRequests(), lookup);
      assert.equal(readFileSync(retained, 'utf8'), '');
      assert.equal(git('--git-dir', remote, 'show-ref'), refs);
      assert.equal(git('status', '--porcelain'), '');
    }
    writeFileSync(requests, '');
    marketplace('--artifact-id');
    assert.deepEqual(readRequests(), lookup);
    assert.equal(readFileSync(retained, 'utf8'), 'id=2\n');
    assert.throws(() => marketplace(join(bundles, 'darwin_arm64')), /wrong digest/);
    assert.match(marketplace(join(bundles, 'linux_amd64')), /: published$/);
    assert.match(marketplace(join(bundles, 'linux_amd64')), /: already complete$/);
    const stable = git('--git-dir', remote, 'rev-parse', 'refs/heads/plugin-stable');
    assert.equal(git('--git-dir', remote, 'rev-parse', `refs/tags/plugin-${tag}`), stable);
    for (const path of [indexPath, manifestPath, contractPath]) {
      assert.deepEqual(execFileSync('git', ['--git-dir', remote, 'show', `${stable}:${path}`], options),
        execFileSync('tar', ['-xOzf', join(bundles, 'linux_amd64', plugin), path], options));
    }
  }
  const sums = join(bundles, target, 'SHA256SUMS');
  const good = readFileSync(sums);
  for (const [row, reason] of [
    [Buffer.concat([good, good]), /invalid checksum row/],
    ['corrupt\n', /invalid checksum row/],
    [null, /unexpected artifact contents/],
  ]) {
    if (row === null) rmSync(sums);
    else writeFileSync(sums, row);
    writeFileSync(requests, '');
    assert.throws(() => publish(bundles), reason);
    assert.equal(readFileSync(requests, 'utf8'), '');
  }

  const wrapper = join(root, 'tool');
  mkdirSync(wrapper);
  writeFileSync(join(wrapper, 'go'), `#!/bin/bash
if [ "$1" = version ] && [ -n "$STAMP_FROM" ]; then
  "$REAL_GO" "$@" | sed "s/\${STAMP_FROM}/\${STAMP_TO}/"
  exit $?
fi
if [ "$1" = build ]; then
  args=()
  while [ "$#" -gt 0 ]; do
    if [ "$1" = -overlay ] && [ "$OMIT_BUILD_OVERLAY" = 1 ]; then
      shift 2 || exit $?
      continue
    fi
    if [ "$1" = -o ]; then output=$2; fi
    args+=("$1")
    shift
  done
  "$REAL_GO" "\${args[@]}" || exit $?
  if [ -n "$APPEND_STALE_MANIFEST" ]; then
    cat "$APPEND_STALE_MANIFEST" >> "$output" || exit $?
  fi
  exit 0
fi
exec "$REAL_GO" "$@"
`, { mode: 0o755 });
  const wrappedGo = {
    PATH: [wrapper, env.PATH].join(delimiter),
    REAL_GO: run('sh', ['-c', 'command -v go']),
  };
  rejectPackage('missing-build-overlay', /binary lacks the exact packaged plugin manifest/, {
    ...wrappedGo, OMIT_BUILD_OVERLAY: '1',
  });
  rejectPackage('stale-manifest', /binary still contains the checkout plugin manifest/, {
    ...wrappedGo, APPEND_STALE_MANIFEST: join(cwd, 'plugins', manifestPath),
  });
  for (const [from, to] of [[env.GITHUB_SHA, '0'.repeat(40)], ['vcs.modified=false', 'vcs.modified=true']]) {
    rejectPackage(`stamp-${to}`, new RegExp(`missing binary build setting .*${from}`), {
      ...wrappedGo, STAMP_FROM: from, STAMP_TO: to,
    });
  }

  writeFileSync(join(cwd, 'main.go'), main.replace('var pluginVersion =', 'var _ =') + '\nconst pluginVersion = "0.2.0"\n');
  commit('wrong compiled plugin expectation');
  assert.ok(!existsSync(rejectPackage('moved', /peeled tag differs from the event commit/)));
  assert.throws(() => script('./publish.mjs', [bundles]), /peeled tag differs from the event commit/);
  git('tag', '-f', tag);
  rejectPackage('plugin-expectation', /compiled plugin version mismatch/);
  writeFileSync(join(cwd, 'main.go'), main.replace('fmt.Println(cliVersion)', 'fmt.Println("wrong version")'));
  commit('incorrect reported CLI version');
  git('tag', '-f', tag);
  rejectPackage('linked-version', /incorrect release CLI version/);
  writeFileSync(join(cwd, 'main.go'), main.replace(`//go:embed plugins/${contractPath}`, ''));
  commit('omit the compatibility metadata from the compiled CLI');
  git('tag', '-f', tag);
  rejectPackage('missing-contract', /binary lacks the exact packaged plugin contract/);
});
