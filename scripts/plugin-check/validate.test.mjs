import assert from 'node:assert/strict';
import { mkdirSync, mkdtempSync, readFileSync, renameSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import test from 'node:test';
import { assertInstalled } from './check.mjs';
import { validatePackage } from './validate.mjs';

const indexPath = '.agents/plugins/marketplace.json';
const marketplace = `plugins/${indexPath}`;
const bundle = 'plugins/wranglr';
const manifest = `${bundle}/.codex-plugin/plugin.json`;
const skills = `${bundle}/skills`;
const lead = `${skills}/wranglr-lead`;
const skill = `${lead}/SKILL.md`;
const policy = `${lead}/agents/openai.yaml`;
const plannerLink = '[Planner fixture](templates/planner.md)';
const pluginManifest = { name: 'wranglr', version: '0.0.0-fixture', skills: './skills/' };

function fixture(t) {
  const root = mkdtempSync(join(tmpdir(), 'wranglr-validator-test-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const files = {
    'README.md': '[Reference fixture](reference.md)\n',
    'reference.md': '# Reference fixture\n',
    [marketplace]: JSON.stringify({
      name: 'wranglr-local',
      plugins: [{ name: 'wranglr', source: { source: 'local', path: './wranglr' } }],
    }),
    [`${bundle}/wranglr-compatibility.json`]: '{"contract":"wranglr-cli-skills-v7"}',
    [manifest]: JSON.stringify(pluginManifest),
    [`${lead}/templates/planner.md`]: '# Planner fixture\n',
  };
  for (const name of ['wranglr-lead', 'wranglr-setup', 'wranglr-execution', 'wranglr-review']) {
    const directory = `${skills}/${name}`;
    const body = name === 'wranglr-lead' ? plannerLink : '# Skill fixture';
    files[`${directory}/SKILL.md`] = `---\nname: ${name}\ndescription: Fixture skill\n---\n\n${body}\n`;
    files[`${directory}/agents/openai.yaml`] = 'policy:\n  allow_implicit_invocation: false\n';
  }
  for (const [path, content] of Object.entries(files)) {
    const target = join(root, path);
    mkdirSync(dirname(target), { recursive: true });
    writeFileSync(target, content);
  }
  return root;
}

function validateCheckout(root) {
  return validatePackage(join(root, 'plugins'), { readmeRoot: root });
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
  assert.deepEqual(validateCheckout(root), pluginManifest);
});

test('resolves a legacy archive from its own index without a README or ancestor fallback', (t) => {
  const root = fixture(t);
  rmSync(join(root, 'README.md'));
  mkdirSync(join(root, dirname(indexPath)), { recursive: true });
  renameSync(join(root, marketplace), join(root, indexPath));
  replace(root, indexPath, './wranglr', './plugins/wranglr');
  assert.deepEqual(validatePackage(root), pluginManifest);
  assert.throws(() => validatePackage(join(root, 'plugins')), {
    message: /plugins[\\/]\.agents[\\/]plugins[\\/]marketplace\.json: missing or inaccessible/,
  });
});

test('rejects an index symlink that points outside the marketplace root', (t) => {
  const root = fixture(t);
  renameSync(join(root, marketplace), join(root, 'marketplace.json'));
  symlinkSync(join(root, 'marketplace.json'), join(root, marketplace));
  assert.throws(() => validateCheckout(root), /escapes/);
});

test('checks README links against the explicitly supplied README root', (t) => {
  const root = fixture(t);
  const readmeRoot = join(root, 'docs');
  mkdirSync(readmeRoot);
  renameSync(join(root, 'README.md'), join(readmeRoot, 'README.md'));
  symlinkSync(join(root, 'reference.md'), join(readmeRoot, 'reference.md'));
  assert.throws(() => validatePackage(join(root, 'plugins'), { readmeRoot }), /escapes/);
  assert.deepEqual(validatePackage(join(root, 'plugins')), pluginManifest);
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
  ['unfinished placeholder', skill, plannerLink, `${plannerLink}\n\n[TODO: add instructions]`, /unfinished scaffold/],
  ['missing local link', skill, 'templates/planner.md', 'templates/missing.md', /missing or inaccessible/],
  ['missing path component before a parent segment', skill, 'templates/planner.md', 'missing/../templates/planner.md', /missing or inaccessible/],
  ['missing named template', skill, plannerLink, '`templates/missing.md`', /missing or inaccessible/],
  ['file expected for link', skill, 'templates/planner.md', 'templates', /expected a file/],
  ['package link escapes', skill, 'templates/planner.md', '../../../../README.md', /escapes/],
  ['repository link escapes', 'README.md', 'reference.md', '../', /escapes/],
  ['missing marketplace source', marketplace, './wranglr', './missing', /missing or inaccessible/],
  ['marketplace source escapes', marketplace, './wranglr', '../', /escapes/],
  ['missing manifest skills directory', manifest, './skills/', './missing/', /missing or inaccessible/],
  ['manifest skills path escapes', manifest, './skills/', '../../', /escapes/],
];

for (const [label, path, before, after, error] of rejectedEdits) {
  test(`rejects ${label}`, (t) => {
    const root = fixture(t);
    replace(root, path, before, after);
    assert.throws(() => validateCheckout(root), error);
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
    assert.throws(() => validateCheckout(root), error);
  });
}

test('rejects a missing policy file', (t) => {
  const root = fixture(t);
  rmSync(join(root, policy));
  assert.throws(() => validateCheckout(root), /missing or inaccessible/);
});

test('rejects a package reference that escapes via symlink', (t) => {
  const root = fixture(t);
  symlinkSync(join(root, 'README.md'), join(root, lead, 'escape.md'));
  replace(root, skill, 'templates/planner.md', 'escape.md');
  assert.throws(() => validateCheckout(root), /escapes/);
});

test('rejects a marketplace source that escapes via symlink', (t) => {
  const root = fixture(t);
  const outside = mkdtempSync(join(tmpdir(), 'wranglr-validator-outside-'));
  t.after(() => rmSync(outside, { recursive: true, force: true }));
  symlinkSync(outside, join(root, 'plugins/outside'), 'dir');
  replace(root, marketplace, './wranglr', './outside');
  assert.throws(() => validateCheckout(root), /escapes/);
});

test('rejects a parent segment after an in-package symlink that reaches outside the package', (t) => {
  const root = fixture(t);
  mkdirSync(join(root, 'plugins/templates'));
  writeFileSync(join(root, 'plugins/templates/planner.md'), '# Outside the package\n');
  symlinkSync(join(root, bundle), join(root, lead, 'jump'), 'dir');
  replace(root, skill, 'templates/planner.md', 'jump/../templates/planner.md');
  assert.throws(() => validateCheckout(root), /escapes/);
});

test('accepts parent segments when the actual targets stay inside the package', (t) => {
  const root = fixture(t);
  const deep = join(root, lead, 'templates/deep');
  mkdirSync(deep);
  symlinkSync(deep, join(root, lead, 'jump'), 'dir');
  writeFileSync(join(root, lead, 'example.md'), [
    '[Planner](templates/../templates/planner.md)',
    '[Manifest](jump/../../../../.codex-plugin/plugin.json)',
  ].join('\n'));
  assert.doesNotThrow(() => validateCheckout(root));
});

test('uses the actual marketplace source reached after a symlink and parent segment', (t) => {
  const root = fixture(t);
  const deep = join(root, 'plugins/sibling/deep');
  mkdirSync(deep, { recursive: true });
  renameSync(join(root, bundle), join(dirname(deep), 'wranglr'));
  symlinkSync(deep, join(root, 'plugins/jump'), 'dir');
  replace(root, marketplace, './wranglr', './jump/../wranglr');
  assert.doesNotThrow(() => validateCheckout(root));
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

test('compatibility metadata must be a single bounded plugin-root contract', (t) => {
  const root = fixture(t);
  const path = join(root, bundle, 'wranglr-compatibility.json');
  for (const value of ['{}', 'null', '{"contract":true}', '{"contract":"wranglr-cli-skills-v01"}',
    '{"contract":"wranglr-cli-skills-v1","contract":"wranglr-cli-skills-v2"}',
    '{"contract":"wranglr-cli-skills-v1","extra":0}', ' '.repeat(65537), Buffer.from([255])]) {
    writeFileSync(path, value);
    assert.throws(() => validatePackage(join(root, 'plugins')));
  }
  rmSync(path);
  assert.throws(() => validatePackage(join(root, 'plugins')), /wranglr-compatibility/);
});
