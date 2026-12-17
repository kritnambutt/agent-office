// Records what the TypeScript office says about the 3D office's toys, for the Go port's tests
// (internal/toys/testdata/toys.json): where a car may drive, which throws count, and how the jukebox
// takes a pasted link.
//
//   node --import tsx scripts/go-toys-vectors.ts
import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { paved } from '../src/shared/garage.js';
import { throwOk } from '../src/shared/hoop.js';
import { checkStreamUrl, trackTitle } from '../src/shared/jukebox.js';

// A deterministic spread of points over the whole map, and a fine grid round the building.
let seed = 7;
const rnd = () => ((seed = (seed * 1103515245 + 12345) % 2 ** 31) / 2 ** 31);
const r2 = (n: number) => Math.round(n * 100) / 100;
const points: [number, number, boolean][] = [];
for (let i = 0; i < 1500; i++) {
  const x = r2((rnd() - 0.5) * 900);
  const z = r2((rnd() - 0.5) * 900);
  points.push([x, z, paved(x, z)]);
}
for (let x = -60; x <= 60; x += 2.5) for (let z = -40; z <= 80; z += 2.5) points.push([x, z, paved(x, z)]);

const throws: [number[], boolean][] = [];
for (let i = 0; i < 800; i++) {
  const t = [(rnd() - 0.5) * 50, rnd() * 10 - 2, (rnd() - 0.5) * 40, (rnd() - 0.5) * 24, (rnd() - 0.5) * 24, (rnd() - 0.5) * 24].map(r2);
  throws.push([t, throwOk({ x: t[0], y: t[1], z: t[2], vx: t[3], vy: t[4], vz: t[5] })]);
}

const links = [
  '', '   ', 'radio', 'ftp://x.org/a.mp3', 'https://Example.COM', 'https://example.com:443/a.mp3', 'http://example.com:80',
  'http://example.com:8000/stream', 'https://radio.example/live?x=1&y=2', 'https://example.com/a%20b.mp3', 'https://example.com/dir/',
  ' https://example.com/tune.ogg#t=10 ', 'https://user:pw@example.com/x', 'HTTPS://EXAMPLE.com/Path', 'https://example.com/caf%C3%A9.mp3',
  `https://example.com/${'a'.repeat(2100)}`, 'javascript:alert(1)', 'https://', 'mailto:a@b.c',
];
const jukebox = links.map((l) => {
  const r = checkStreamUrl(l);
  return { link: l, ...r, ...('url' in r ? { title: trackTitle({ track: 'stream', url: r.url }) } : {}) };
});

const out = path.join(import.meta.dirname, '..', 'internal', 'toys', 'testdata');
mkdirSync(out, { recursive: true });
writeFileSync(path.join(out, 'toys.json'), JSON.stringify({ points, throws, jukebox }) + '\n');
