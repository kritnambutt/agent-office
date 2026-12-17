// Writes internal/workers/testdata/dropnames.json: the names src/server/drops.ts gives files dropped
// into a terminal. The Go office's tests check internal/workers does the same. Run again only if the
// Node side changes:
//   node --import tsx scripts/go-drops-vectors.ts
import { writeFileSync } from 'node:fs';
import path from 'node:path';
import { dropName } from '../src/server/drops.js';

const cases: [string, string][] = [
  ['my notes.txt', 'text/plain'],
  ['C:\\Users\\x\\Résumé (final).PDF', 'application/pdf'],
  ['/tmp/a/b/.env', ''],
  ['', 'image/png'],
  ['image', 'image/jpeg; charset=binary'],
  ['shot.', 'image/webp'],
  ['...weird---name...', 'text/plain'],
  ['naïve café.md', 'text/markdown'],
  ['😀😀.png', 'image/png'],
  ['x'.repeat(100) + '.tar.gz', 'application/gzip'],
  ['a.' + 'b'.repeat(20), ''],
  ['ｆｕｌｌｗｉｄｔｈ.txt', 'text/plain'],
];
const out = cases.map(([name, type]) => ({ name, type, want: dropName(name, type) }));
writeFileSync(path.join(import.meta.dirname, '../internal/workers/testdata/dropnames.json'), JSON.stringify(out, null, 1) + '\n');
