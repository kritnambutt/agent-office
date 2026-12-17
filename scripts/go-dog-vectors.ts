// Records how the TypeScript office gets the dog round the office floor, for the Go port's tests
// (internal/dog/testdata/nav.json): which spots are clear, the nearest clear one, routes round the
// furniture (built out 0, 1 and 2 rows), where a leg has it, and the names it takes.
//
//   node --import tsx scripts/go-dog-vectors.ts
import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { FLOOR } from '../src/shared/layout.js';
import { cleanDogName, dogAt } from '../src/shared/dog.js';
import { nearestWalkable, route, walkable, type Pt } from '../src/shared/nav.js';

let seed = 11;
const rnd = () => ((seed = (seed * 1103515245 + 12345) % 2 ** 31) / 2 ** 31);
const r2 = (n: number) => Math.round(n * 100) / 100;
const spot = (wing: number): Pt => [r2(FLOOR.minX - 1 + rnd() * (FLOOR.maxX - FLOOR.minX + 2)), r2(FLOOR.minZ - 1 - wing * 4.6 + rnd() * (FLOOR.maxZ - FLOOR.minZ + 2 + wing * 4.6))];

const spots: [number, Pt, boolean, Pt][] = [];
const routes: [number, Pt, Pt, Pt[]][] = [];
for (const wing of [0, 1, 2]) {
  for (let i = 0; i < 300; i++) {
    const p = spot(wing);
    spots.push([wing, p, walkable(p[0], p[1], wing), nearestWalkable(p, wing)]);
  }
  for (let i = 0; i < 150; i++) {
    const a = spot(wing);
    const b = spot(wing);
    routes.push([wing, a, b, route(a, b, wing)]);
  }
}
const legs: [Pt[], number, number | null, number, { x: number; z: number; heading: number; moving: boolean }][] = [];
for (let i = 0; i < 100; i++) {
  const pts: Pt[] = Array.from({ length: 1 + Math.floor(rnd() * 4) }, () => [r2((rnd() - 0.5) * 30), r2((rnd() - 0.5) * 20)]);
  if (i % 7 === 0 && pts.length > 1) pts[1] = [...pts[0]];
  const speed = [0, 1.3, 3.4][i % 3];
  const face = i % 2 ? r2(rnd() * 6) : null;
  const t = r2(rnd() * 12 - 1);
  legs.push([pts, speed, face, t, dogAt({ path: pts, speed, face: face ?? undefined }, t)]);
}
const names = ['', '  ', 'Rex', '  Rex  ', 'Re\u0000x\u001f', 'a'.repeat(30), ' ' + 'b'.repeat(23) + '  c', '🐶'.repeat(13), 'Fido\u007f'].map((n) => [n, cleanDogName(n)]);
const out = path.join('internal', 'dog', 'testdata');
mkdirSync(out, { recursive: true });
writeFileSync(path.join(out, 'nav.json'), JSON.stringify({ spots, routes, legs, names }) + '\n');
