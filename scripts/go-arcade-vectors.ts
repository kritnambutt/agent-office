// Records what the TypeScript office makes of arcade frames, for the Go port's tests
// (internal/arcade/testdata/arcade.json): which frames are frames, the level lines make, and the
// most cleared lines can score.
//
//   node --import tsx scripts/go-arcade-vectors.ts
import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { checkFrame, levelFor } from '../src/shared/cabinet.js';
import { clearPoints } from '../src/server/cabinet.js';

const cells = '0'.repeat(200);
const ok = { cells, next: 3, hold: 0, score: 1200, lines: 12, level: 2, pieces: 40, state: 'play' };
const frames: unknown[] = [
  ok,
  { ...ok, state: 'paused' },
  { ...ok, state: 'over' },
  { ...ok, state: 'won' },
  { ...ok, cells: cells.slice(1) },
  { ...ok, cells: '9' + cells.slice(1) },
  { ...ok, cells: '12345678' + cells.slice(8) },
  { ...ok, next: 0 },
  { ...ok, next: 7 },
  { ...ok, next: 8 },
  { ...ok, hold: 7 },
  { ...ok, hold: -1 },
  { ...ok, hold: 1.5 },
  { ...ok, score: 99_999_999 },
  { ...ok, score: 100_000_000 },
  { ...ok, level: 0 },
  { ...ok, level: 99 },
  { ...ok, level: 100 },
  { ...ok, pieces: '4' },
  { ...ok, lines: -1 },
  { ...ok, extra: 'x' },
  null,
  'frame',
  [],
  {},
];
const checks = frames.map((f) => ({ frame: f, ok: checkFrame(f) }));
const levels = [0, 1, 9, 10, 11, 99, 100, 989, 990, 1000, 5000].map((n) => [n, levelFor(n)]);
const clears: number[][] = [];
for (const before of [0, 5, 9, 38, 985])
  for (let lines = 0; lines <= 13; lines++)
    for (const pieces of [0, 1, 2, 3, 4, 7]) {
      const p = clearPoints(before, lines, pieces);
      clears.push([before, lines, pieces, Number.isFinite(p) ? p : -1]);
    }
const out = path.join('internal', 'arcade', 'testdata');
mkdirSync(out, { recursive: true });
writeFileSync(path.join(out, 'arcade.json'), JSON.stringify({ checks, levels, clears }, null, 1) + '\n');
