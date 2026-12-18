// Sets package.json's version from a release tag: node scripts/set-version.mjs v1.2.3
// The release workflow stamps the build with it and records it on main once published,
// so nobody bumps package.json by hand before a release.
import { readFileSync, writeFileSync } from 'node:fs';
import { pathToFileURL } from 'node:url';

export function setVersion(text, tag) {
  const match = /^v(\d+\.\d+\.\d+)$/.exec(tag ?? '');
  if (!match) throw new Error('Expected a desktop tag like v1.2.3, got ' + tag);
  const next = text.replace(/^(  "version": )"[^"]*"/m, `$1"${match[1]}"`);
  if (JSON.parse(next).version !== match[1]) throw new Error('package.json has no top-level version');
  return next;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const file = process.argv[3] ?? 'package.json';
  writeFileSync(file, setVersion(readFileSync(file, 'utf8'), process.argv[2]));
}
