import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { machine, tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { assetName, checksumRow, pluginAssetName, releaseEvent, targets, validateSource, verifyCheckout } from './inputs.mjs';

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
const versionFlags = (pkg) => `-X '${pkg}.cliVersion=wranglr ${version}'`;
const directory = resolve(args.at(-1));
const name = assetName(source.tag, target);
const asset = join(directory, name);
const plugin = pluginAssetName(source.tag);
const scratch = mkdtempSync(join(tmpdir(), 'wranglr-release-'));
try {
  const paths = ['plugins/.agents/plugins/marketplace.json', 'plugins/wranglr'];
  const staging = join(scratch, 'staging');
  mkdirSync(staging);
  const archive = run('git', ['archive', '--format=tar', source.commit, ...paths], { encoding: 'buffer' });
  const sourceArchive = join(scratch, 'source.tar');
  writeFileSync(sourceArchive, archive);
  run('tar', ['-xf', sourceArchive, '-C', staging]);
  const stagedRoot = join(staging, 'plugins');
  const manifestPath = 'wranglr/.codex-plugin/plugin.json';
  const manifest = join(stagedRoot, manifestPath);
  const metadata = JSON.parse(readFileSync(manifest, 'utf8'));
  writeFileSync(manifest, JSON.stringify({ ...metadata, version }, null, 2) + '\n');

  mkdirSync(directory);
  run('tar', ['-czf', join(directory, plugin), '-C', stagedRoot, '.agents', 'wranglr'], {
    env: { ...env, COPYFILE_DISABLE: '1' },
  });
  const marketplace = join(scratch, 'marketplace');
  mkdirSync(marketplace);
  run('tar', ['-xzf', join(directory, plugin), '-C', marketplace]);
  const pluginCheck = 'TestRequiredPluginVersionMatchesPackagedManifest';
  const testPackage = run('go', ['list', '-f', '{{.ImportPath}}', '.']).trim();
  const test = run('go', ['test', '-count=1', '-json', '-ldflags', versionFlags(testPackage), '-run', `^${pluginCheck}$`, '.'], {
    env: { ...env, WRANGLR_PACKAGED_MANIFEST: join(marketplace, manifestPath) },
  });
  assert.ok(test.trimEnd().split('\n').some((line) => {
    const event = JSON.parse(line);
    return event.Action === 'pass' && event.Test === pluginCheck;
  }), 'CLI plugin version check did not pass');

  run('go', ['build', '-trimpath', '-buildvcs=true', '-ldflags', versionFlags('main'), '-o', asset, '.']);
  const stamp = run('go', ['version', '-m', asset]).split('\n').map((line) => line.trim());
  for (const setting of ['CGO_ENABLED=0', `GOOS=${goos}`, `GOARCH=${goarch}`, 'vcs=git',
    `vcs.revision=${source.commit}`, 'vcs.modified=false']) {
    assert.ok(stamp.includes(`build\t${setting}`), `missing binary build setting ${setting}`);
  }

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
    const script = fileURLToPath(new URL('../plugin-check/local-release-smoke.mjs', import.meta.url));
    const report = join(scratch, 'managed-compose-smoke.json');
    run(process.execPath, [script, marketplace, installed, report], {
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
  const sum = Buffer.concat([checksumRow(name, bytes), checksumRow(plugin, readFileSync(join(directory, plugin)))]);
  writeFileSync(join(directory, 'SHA256SUMS'), sum, { flag: 'wx' });
  console.log(`Native smoke passed for ${source.tag} at ${source.commit} (plugin ${version}).`);
  process.stdout.write(sum);
} finally {
  rmSync(scratch, { recursive: true, force: true });
}
