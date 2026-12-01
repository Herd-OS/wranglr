import assert from 'node:assert/strict';
import { cpSync, mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { assertInstalled } from './check.mjs';
import { validatePackage } from './validate.mjs';

const checkout = fileURLToPath(new URL('../..', import.meta.url));
const marketplace = '.agents/plugins/marketplace.json';
const bundle = 'plugins/wranglr';
const manifest = `${bundle}/.codex-plugin/plugin.json`;
const skills = `${bundle}/skills`;
const lead = `${skills}/wranglr-lead`;
const skill = `${lead}/SKILL.md`;
const policy = `${lead}/agents/openai.yaml`;

function fixture(t) {
  const root = mkdtempSync(join(tmpdir(), 'wranglr-validator-test-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  for (const path of ['README.md', 'docs/designs/wranglr.md', marketplace, bundle]) {
    mkdirSync(join(root, dirname(path)), { recursive: true });
    cpSync(join(checkout, path), join(root, path), { recursive: true, verbatimSymlinks: true });
  }
  return root;
}

function replace(root, path, before, after) {
  const target = join(root, path);
  const source = readFileSync(target, 'utf8');
  const edited = source.replace(before, after);
  assert.notEqual(edited, source, `expected edited text in ${path}`);
  writeFileSync(target, edited);
}

test('accepts a nested list and fence, local links and an external link', (t) => {
  const root = fixture(t);
  writeFileSync(join(root, `${lead}/example.md`), [
    '10. Parent',
    '    - Child',
    '      ~~~~sh',
    '      [Not a link](missing.md)',
    '      ~~~~',
    '    - [Planner][planner]',
    '11. [External](https://wranglr.invalid/never-fetch)',
    '',
    '[planner]: templates/planner.md',
  ].join('\n'));
  assert.doesNotThrow(() => validatePackage(root));
});

const rejectedEdits = [
  ['malformed frontmatter YAML', skill, 'name: wranglr-lead', 'name: [broken', /invalid YAML frontmatter/],
  ['malformed policy YAML', policy, 'false', '[broken', /openai\.yaml/],
  ['malformed marketplace JSON', marketplace, '{', '[', /marketplace\.json/],
  ['malformed plugin JSON', manifest, '{', '[', /plugin\.json/],
  ['whitespace-only name', skill, 'name: wranglr-lead', 'name: "  "', /nonblank strings/],
  ['whitespace-only description', skill, /description: .*/, 'description: "  "', /nonblank strings/],
  ['duplicate skill name', skill, 'name: wranglr-lead', 'name: wranglr-setup', /duplicate skill name/],
  ['missing invocation policy', policy, 'allow_implicit_invocation: false', 'other: false', /allow_implicit_invocation/],
  ['implicit invocation', policy, 'false', 'true', /allow_implicit_invocation/],
  ['string invocation policy', policy, 'false', '"false"', /allow_implicit_invocation/],
  ['unfinished placeholder', skill, '# Wranglr Lead', '# Wranglr Lead\n\n[TODO: add instructions]', /unfinished scaffold/],
  ['missing local link', skill, 'templates/planner.md', 'templates/missing.md', /missing or inaccessible/],
  ['missing named template', skill, '[planner template](templates/planner.md)', '`templates/missing.md`', /missing or inaccessible/],
  ['file expected for link', skill, 'templates/planner.md', 'templates', /expected a file/],
  ['package link escapes', skill, 'templates/planner.md', '../../../../README.md', /escapes/],
  ['repository link escapes', 'README.md', 'docs/designs/wranglr.md', '../README.md', /escapes/],
  ['missing marketplace source', marketplace, './plugins/wranglr', './plugins/missing', /missing or inaccessible/],
  ['marketplace source escapes', marketplace, './plugins/wranglr', '../wranglr', /escapes/],
  ['missing manifest skills directory', manifest, './skills/', './missing/', /missing or inaccessible/],
  ['manifest skills path escapes', manifest, './skills/', '../../', /escapes/],
];

for (const [label, path, before, after, error] of rejectedEdits) {
  test(`rejects ${label}`, (t) => {
    const root = fixture(t);
    replace(root, path, before, after);
    assert.throws(() => validatePackage(root), error);
  });
}

for (const [label, source, error] of [
  ['unclosed fence at EOF', '~~~go\nfunc main() {}', /unclosed code fence/],
  ['unclosed empty fence', '```\n', /unclosed code fence/],
  ['unclosed nested fence', '- Parent\n  ```sh\n  example\n- Next\n', /unclosed code fence/],
  ['misnested list item', '- Parent\n - Child\n', /list nesting/],
  ['list parsed as a separate list', '10. Parent\n   - Child\n', /indentation/],
]) {
  test(`rejects ${label}`, (t) => {
    const root = fixture(t);
    writeFileSync(join(root, `${lead}/example.md`), source);
    assert.throws(() => validatePackage(root), error);
  });
}

test('rejects a missing policy file', (t) => {
  const root = fixture(t);
  rmSync(join(root, policy));
  assert.throws(() => validatePackage(root), /missing or inaccessible/);
});

test('rejects a package reference that escapes via symlink', (t) => {
  const root = fixture(t);
  symlinkSync(join(root, 'README.md'), join(root, lead, 'escape.md'));
  replace(root, skill, 'templates/planner.md', 'escape.md');
  assert.throws(() => validatePackage(root), /escapes .+ via a symlink/);
});

test('rejects a marketplace source that escapes via symlink', (t) => {
  const root = fixture(t);
  const outside = mkdtempSync(join(tmpdir(), 'wranglr-validator-outside-'));
  t.after(() => rmSync(outside, { recursive: true, force: true }));
  symlinkSync(outside, join(root, 'outside'), 'dir');
  replace(root, marketplace, './plugins/wranglr', './outside');
  assert.throws(() => validatePackage(root), /escapes .+ via a symlink/);
});

test('requires the exact selector and installed state in native JSON', () => {
  const expected = {
    pluginId: 'wranglr@wranglr-local',
    name: 'wranglr',
    marketplaceName: 'wranglr-local',
    installed: true,
  };
  assert.doesNotThrow(() => assertInstalled({ installed: [expected], available: [] }));
  for (const list of [
    { installed: [], available: [{ ...expected, installed: false }] },
    { installed: [{ ...expected, installed: false }] },
    { installed: [{ ...expected, pluginId: 'different@wranglr-local' }] },
    { installed: [{ ...expected, marketplaceName: 'different' }] },
    { installed: [{ ...expected, pluginId: 'wranglr@different', marketplaceName: 'different' }] },
  ]) {
    assert.throws(() => assertInstalled(list), /did not report .* as installed/);
  }
});
