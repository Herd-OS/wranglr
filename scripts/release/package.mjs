import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { machine, tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { assetName, checksumRow, releaseEvent, targets, validateSource, verifyCheckout } from './inputs.mjs';

const args = process.argv.slice(2);
const installedPluginSmoke = args[0] === '--with-plugin-smoke';
if (installedPluginSmoke) args.shift();
const candidate = args[0] === '--candidate';
assert.equal(args.length, candidate ? 4 : 1, 'usage: package.mjs [--with-plugin-smoke] [--candidate TAG COMMIT] OUTPUT');
const source = candidate ? validateSource(args[1], args[2]) : releaseEvent();
verifyCheckout(process.cwd(), { ...source, candidate });

const target = process.env.RELEASE_TARGET;
assert.ok(targets.includes(target), 'unsupported runner target');
const [goos, goarch] = target.split('_');
const env = {
  ...process.env, CGO_ENABLED: '0', GOOS: goos, GOARCH: goarch,
  GOENV: 'off', GOFLAGS: '', GOTOOLCHAIN: 'local', GOWORK: 'off',
};
const run = (cmd, args, options = {}) => execFileSync(cmd, args, {
  env, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'], ...options,
});
assert.equal(machine(), goarch === 'amd64' ? 'x86_64' : 'arm64', 'unexpected runner CPU');
assert.equal(run('go', ['env', 'GOHOSTOS', 'GOHOSTARCH']).trim(), `${goos}\n${goarch}`, 'expected a native Go runner');

const version = source.tag.slice(1);
const manifest = JSON.parse(readFileSync('plugins/wranglr/.codex-plugin/plugin.json', 'utf8'));
assert.equal(manifest.version, version, 'release tag and plugin manifest version differ');
const pluginCheck = 'TestRequiredPluginVersionMatchesPackagedManifest';
const test = run('go', ['test', '-count=1', '-json', '-run', `^${pluginCheck}$`, '.']);
assert.ok(test.trimEnd().split('\n').some((line) => {
  const event = JSON.parse(line);
  return event.Action === 'pass' && event.Test === pluginCheck;
}), 'CLI plugin version check did not pass');

const directory = resolve(args.at(-1));
const name = assetName(source.tag, target);
const asset = join(directory, name);
mkdirSync(directory);
run('go', ['build', '-trimpath', '-buildvcs=true', '-ldflags', `-X 'main.cliVersion=wranglr ${version}'`, '-o', asset, '.']);
const stamp = run('go', ['version', '-m', asset]).split('\n').map((line) => line.trim());
for (const setting of ['CGO_ENABLED=0', `GOOS=${goos}`, `GOARCH=${goarch}`, 'vcs=git',
  `vcs.revision=${source.commit}`, 'vcs.modified=false']) {
  assert.ok(stamp.includes(`build\t${setting}`), `missing binary build setting ${setting}`);
}

const scratch = mkdtempSync(join(tmpdir(), 'wranglr-release-'));
try {
  const installed = join(scratch, 'wranglr');
  copyFileSync(asset, installed);
  const emptyPath = join(scratch, 'empty-path');
  mkdirSync(emptyPath);
  const smoke = (arg) => {
    const result = run(installed, [arg], { cwd: scratch, env: { PATH: emptyPath } });
    process.stdout.write(result);
    return result;
  };
  assert.match(smoke('--help'), /^Usage: wranglr /);
  assert.equal(smoke('--version'), `wranglr ${version}\n`, 'incorrect release CLI version');
  if (installedPluginSmoke) {
    const script = fileURLToPath(new URL('../plugin-check/git-smoke.mjs', import.meta.url));
    const report = join(scratch, 'managed-compose-smoke.json');
    run(process.execPath, [script, installed, report], {
      env: { PATH: process.env.PATH },
      timeout: 180_000,
    });
    const evidence = JSON.parse(readFileSync(report, 'utf8'));
    assert.equal(evidence.version, version, 'installed plugin smoke verified a different release');
    assert.equal(evidence.bytes, readFileSync(installed).length, 'installed plugin smoke verified a different binary size');
    assert.ok(Number.isSafeInteger(evidence.milliseconds) && evidence.milliseconds >= 0, 'missing managed kit copy timing');
    console.log(`Managed Compose kit installed and frozen from ${evidence.version} (${evidence.bytes} bytes, setup and copy ${evidence.milliseconds} ms).`);
  }
  const bytes = readFileSync(asset);
  assert.ok(bytes.equals(readFileSync(installed)), 'packaged bytes differ from the smoked binary');
  const sum = checksumRow(name, bytes);
  writeFileSync(join(directory, 'SHA256SUMS'), sum, { flag: 'wx' });
  console.log(`Native smoke passed for ${source.tag} at ${source.commit} (plugin ${manifest.version}).`);
  process.stdout.write(sum);
} finally {
  rmSync(scratch, { recursive: true, force: true });
}
