import { readFileSync, readdirSync, realpathSync, statSync } from 'node:fs';
import { dirname, isAbsolute, join, relative, sep } from 'node:path';
import { readCompatibility } from './compatibility.mjs';
import MarkdownIt from 'markdown-it';
import { parse as parseYaml } from 'yaml';

export const plugin = 'wranglr';
export const marketplace = 'wranglr-local';
export const expectedSkills = ['wranglr-execution', 'wranglr-review', 'wranglr-lead', 'wranglr-setup'];
const markdown = new MarkdownIt();
// Inspect every destination, including file URLs that the renderer would suppress.
markdown.validateLink = () => true;

function nonblank(value) {
  return typeof value === 'string' && value.trim() !== '';
}

function inside(root, target) {
  const path = relative(root, target);
  return path !== '..' && !path.startsWith('..' + sep) && !isAbsolute(path);
}

function localTarget(boundary, directory, path, kind) {
  if (!nonblank(path) || isAbsolute(path) || /[\\:\0]/.test(path)) {
    throw new Error(`invalid local path ${JSON.stringify(path)} in ${directory}`);
  }
  // Let the filesystem follow symlinks before interpreting parent segments.
  const target = `${directory}${sep}${path}`;

  let resolved;
  try {
    resolved = realpathSync.native(target);
  } catch (error) {
    throw new Error(`${target}: missing or inaccessible local target`, { cause: error });
  }
  if (!inside(boundary, resolved)) {
    throw new Error(`${target} escapes ${boundary} (resolves to ${resolved})`);
  }
  const stat = statSync(resolved);
  if ((kind === 'file' && !stat.isFile()) || (kind === 'directory' && !stat.isDirectory())) {
    throw new Error(`${target}: expected a ${kind}`);
  }
  return target;
}

function parseFile(path, parse) {
  try {
    return parse(readFileSync(path, 'utf8'));
  } catch (error) {
    throw new Error(`${path}: ${error.message}`, { cause: error });
  }
}

function checkMarkdown(path, boundary, body, packaged) {
  const env = {};
  const tokens = markdown.parse(body, env);
  const lines = body.split('\n');
  const indentationByList = [];
  const checkLink = (url) => {
    if (url.startsWith('//') || /^(?!file:)[a-z][a-z\d+.-]*:/i.test(url)) {
      return;
    }
    const target = decodeURIComponent(url.split(/[?#]/, 1)[0]);
    if (target) {
      const kind = /(?:^|\/)(?:\.{1,2})?$/.test(target) ? 'directory' : 'file';
      localTarget(boundary, dirname(path), target, kind);
    }
  };
  function checkInline(token) {
    if (token.type === 'link_open') checkLink(token.attrGet('href'));
    if (token.type === 'image') checkLink(token.attrGet('src'));
    if (packaged && token.type === 'code_inline' &&
        /^(?:\.{1,2}\/|(?:references|templates|assets)\/)[^\s]+$/.test(token.content)) {
      checkLink(token.content);
    }
    for (const child of token.children ?? []) checkInline(child);
  }

  for (const token of tokens) {
    if (token.type === 'fence') {
      const [start, end] = token.map;
      const bodyLines = token.content ? token.content.replace(/\n$/, '').split('\n').length : 0;
      if (end - start === bodyLines + 1) {
        throw new Error(`${path}:${start + 1}: unclosed code fence`);
      }
    }
    if (token.type === 'bullet_list_open' || token.type === 'ordered_list_open') {
      indentationByList.push(undefined);
    }
    if (token.type === 'list_item_open') {
      const line = token.map[0];
      const indent = lines[line].replace(/^(?: {0,3}>[ \t]?)+/, '').match(/^\s*/)[0].length;
      const prior = indentationByList.at(-1);
      // CommonMark can parse an under-indented child as a sibling.
      if (prior !== undefined && indent > prior) {
        throw new Error(`${path}:${line + 1}: inconsistent list nesting`);
      }
      indentationByList[indentationByList.length - 1] = indent;
    }
    if (token.type === 'bullet_list_close' || token.type === 'ordered_list_close') {
      indentationByList.pop();
    }
    // A change in list marker can instead start a separate sibling list.
    if ((token.type === 'bullet_list_open' || token.type === 'ordered_list_open') &&
        token.map[0] > 0) {
      const line = token.map[0];
      const marker = /^(\s*)(?:[-+*]|\d{1,9}[.)])([ \t]+)\S/;
      const current = lines[line].match(marker);
      const previous = lines[line - 1].match(marker);
      if (current && previous && current[1].length > previous[1].length &&
          current[1].length < previous[0].length - 1) {
        throw new Error(`${path}:${line + 1}: insufficient indentation for nested list`);
      }
    }
    if (token.type === 'inline') checkInline(token);
  }

  for (const { href } of Object.values(env.references ?? {})) checkLink(href);
}

function validateSkill(path, bundle, names) {
  const source = readFileSync(path, 'utf8').replaceAll('\r\n', '\n');
  const frontmatter = source.match(/^---[ \t]*\n([\s\S]*?)^---[ \t]*(?:\n|$)/m);
  if (frontmatter?.index !== 0) {
    throw new Error(`${path}: missing YAML frontmatter`);
  }
  let metadata;
  try {
    metadata = parseYaml(frontmatter[1]);
  } catch (error) {
    throw new Error(`${path}: invalid YAML frontmatter: ${error.message}`, { cause: error });
  }
  if (!nonblank(metadata?.name) || !nonblank(metadata.description)) {
    throw new Error(`${path}: name and description must be nonblank strings`);
  }
  if (names.has(metadata.name)) throw new Error(`${path}: duplicate skill name ${metadata.name}`);
  names.add(metadata.name);
  const skill = dirname(path);
  const policyPath = localTarget(bundle, skill, 'agents/openai.yaml', 'file');
  const config = parseFile(policyPath, parseYaml);
  if (config?.policy?.allow_implicit_invocation !== false) {
    throw new Error(`${policyPath}: set policy.allow_implicit_invocation to false`);
  }
  checkPlaceholder(path, source);
  checkPlaceholder(policyPath, readFileSync(policyPath, 'utf8'));
  return source.slice(frontmatter[0].length);
}

function checkPlaceholder(path, text) {
  if (/\[(?:TODO|TBD|FIXME)\b[^\]]*\]|\b(?:TODO|TBD|FIXME)\s*:|\{\{[^{}\n]+\}\}|^\s*(?:TODO|TBD|FIXME)\s*$/m.test(text)) {
    throw new Error(`${path}: unfinished scaffold placeholder`);
  }
}

export function validatePackage(marketplaceRoot, { readmeRoot } = {}) {
  const root = realpathSync.native(marketplaceRoot);
  const marketplacePath = localTarget(root, root, '.agents/plugins/marketplace.json', 'file');
  const index = parseFile(marketplacePath, JSON.parse);
  const entry = index?.plugins?.[0];
  if (index?.name !== marketplace || !Array.isArray(index.plugins) || index.plugins.length !== 1 ||
      entry?.name !== plugin || entry.source?.source !== 'local') {
    throw new Error(`${marketplacePath}: expected the local ${plugin}@${marketplace} entry`);
  }
  // Codex resolves a local marketplace source from the marketplace root.
  const bundle = realpathSync.native(localTarget(root, root, entry.source.path, 'directory'));
  if (bundle === root) throw new Error(`${marketplacePath}: expected a self-contained plugin directory`);
  readCompatibility(bundle);
  if (readdirSync(join(bundle, '.codex-plugin')).join() !== 'plugin.json') {
    throw new Error(`${bundle}: expected only plugin.json inside .codex-plugin`);
  }
  const manifestPath = localTarget(bundle, bundle, '.codex-plugin/plugin.json', 'file');
  const manifest = parseFile(manifestPath, JSON.parse);
  if (manifest?.name !== plugin || !nonblank(manifest.version)) {
    throw new Error(`${manifestPath}: expected ${plugin} with a nonblank version`);
  }
  // This package ships only skills. The allowlist keeps future manifest paths
  // from bypassing the target checks or adding runtime dependencies.
  for (const key of Object.keys(manifest)) {
    if (!['name', 'version', 'description', 'skills'].includes(key)) {
      throw new Error(`${manifestPath}: unsupported manifest field ${key}`);
    }
  }
  const skills = realpathSync.native(localTarget(bundle, bundle, manifest.skills, 'directory'));
  const names = new Set();
  const checkedSkills = new Set();
  for (const entry of readdirSync(skills, { withFileTypes: true })) {
    if (!entry.isDirectory() && !entry.isSymbolicLink()) continue;
    const path = localTarget(bundle, skills, join(entry.name, 'SKILL.md'), 'file');
    checkMarkdown(path, bundle, validateSkill(path, bundle, names), true);
    checkedSkills.add(path);
  }
  if (names.size !== expectedSkills.length || expectedSkills.some((name) => !names.has(name))) {
    throw new Error(`${skills}: expected skills ${expectedSkills.join(', ')}`);
  }

  for (const entry of readdirSync(bundle, { recursive: true, withFileTypes: true })) {
    if (entry.isSymbolicLink()) localTarget(bundle, entry.parentPath, entry.name);
    if (!entry.name.endsWith('.md') || entry.isDirectory()) continue;
    const path = localTarget(bundle, entry.parentPath, entry.name, 'file');
    if (checkedSkills.has(path)) continue;
    const body = readFileSync(path, 'utf8');
    checkPlaceholder(path, body);
    checkMarkdown(path, bundle, body, true);
  }
  if (readmeRoot !== undefined) {
    const boundary = realpathSync.native(readmeRoot);
    const readme = localTarget(boundary, boundary, 'README.md', 'file');
    checkMarkdown(readme, boundary, readFileSync(readme, 'utf8'), false);
  }
  return manifest;
}
