import assert from 'node:assert/strict';
import { lstatSync, readFileSync } from 'node:fs';
import { join } from 'node:path';

const compatibility = 'wranglr-compatibility.json';

export function readCompatibility(bundle) {
  const path = join(bundle, compatibility);
  const info = lstatSync(path);
  assert.ok(info.isFile() && info.size <= 65536, `invalid compatibility file at ${path}`);
  const bytes = readFileSync(path);
  const text = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true }).decode(bytes);
  // JSON.parse alone collapses duplicate properties. Require one string pair.
  const value = JSON.parse(text);
  assert.ok(/^\s*\{\s*"(?:[^"\\]|\\.)*"\s*:\s*"(?:[^"\\]|\\.)*"\s*\}\s*$/.test(text) &&
    typeof value?.contract === 'string' && /^wranglr-cli-skills-v[1-9][0-9]{0,8}(?![\s\S])/.test(value.contract),
    `invalid compatibility metadata at ${path}`);
  return bytes;
}
