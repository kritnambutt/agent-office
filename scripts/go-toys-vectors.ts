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
import { checkImageUrl, sanitizePlacement } from '../src/shared/decor.js';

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

const walls = ['north', 'south', 'east', 'west', 'up', undefined];
const placements: [unknown, unknown][] = [];
for (let i = 0; i < 600; i++) {
  const p: Record<string, unknown> = {
    url: i % 37 === 0 ? 'ftp://x/y.png' : i % 41 === 0 ? '' : 'https://Pics.Example/a b.png?x=1',
    wall: walls[Math.floor(rnd() * walls.length)],
    u: r2((rnd() - 0.5) * 44),
    y: r2(rnd() * 8 - 1),
    w: i % 53 === 0 ? 0 : r2(rnd() * 5),
    h: i % 59 === 0 ? 'x' : r2(rnd() * 5),
    frame: [0, 1, 2, 3, 7, 1.5, -1, '2'][i % 8],
  };
  if (i % 3 === 0) p.title = i % 6 === 0 ? `  Sunset\u0007 over\tthe bay ${'é'.repeat(i % 90)}  ` : '   ';
  placements.push([p, sanitizePlacement(p)]);
}
const images = links.map((l) => [l, checkImageUrl(l)]);

const out = path.join(import.meta.dirname, '..', 'internal', 'toys', 'testdata');
mkdirSync(out, { recursive: true });
writeFileSync(path.join(out, 'toys.json'), JSON.stringify({ points, throws, jukebox, placements, images }) + '\n');
