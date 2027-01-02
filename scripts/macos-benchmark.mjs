import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';

// The checkout-free admission job carries this same predicate.
function admitted(event, repository, pr) {
  return event === 'pull_request' && !!repository && pr?.draft === true &&
    pr.head?.repo?.full_name === repository && pr.base?.repo?.full_name === repository &&
    pr.head.ref === 'fix/issue-126-native-macos-ci' && pr.base.ref === 'main';
}

const env = process.env;
let pr;
try {
  pr = JSON.parse(readFileSync(env.GITHUB_EVENT_PATH, 'utf8')).pull_request;
} catch {
  // Missing or malformed events never enable measurement.
}
if (!admitted(env.GITHUB_EVENT_NAME, env.GITHUB_REPOSITORY, pr)) process.exit(3);

const command = (file, ...args) => execFileSync(file, args, { encoding: 'utf8' }).trim();
const checkout = command('git', 'rev-parse', '--verify', 'HEAD');
const expected = env.GITHUB_SHA;
const inputs = {
  lane: process.argv[2], checkout, expected,
  workflow: env.GITHUB_WORKFLOW, job: env.GITHUB_JOB,
  run: env.GITHUB_RUN_ID, attempt: env.GITHUB_RUN_ATTEMPT,
  os: env.RUNNER_OS, arch: env.RUNNER_ARCH, image: env.ImageOS, version: env.ImageVersion,
  go: command('go', 'version'), node: process.version, npm: command('npm', '--version'),
  lock: createHash('sha256').update(readFileSync('scripts/plugin-check/package-lock.json')).digest('hex'),
  actionsCache: 'disabled',
};
console.log('benchmark inputs', JSON.stringify(inputs));
if (Object.values(inputs).some(value => !value) || !/^[a-f0-9]{40}$/.test(checkout) || checkout !== expected) {
  console.error('invalid benchmark inputs');
  process.exit(2);
}
