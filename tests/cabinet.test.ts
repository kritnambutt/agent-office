import test, { type TestContext } from 'node:test';
import assert from 'node:assert/strict';
import { SCORES_KEPT, WELL_COLS, WELL_ROWS, checkFrame, levelFor, type CabinetFrame } from '../src/shared/cabinet.js';
import { Blocks } from '../src/client/features/cabinet/blocks.js';

const game = (n: number) => `game${String(n).padStart(8, '0')}`;
const entry = (n: number, score: number, name = 'Ada') => ({ game: game(n), name, color: '#ef476f', score, lines: 1, level: 1 });
/** Whether the table changed, and which game took first place. */
const news = (r: { changed: boolean; first: { game: string } | null }) => ({ changed: r.changed, first: r.first?.game ?? null });

test('frames from a browser are checked before anyone else sees them', () => {
  const g = new Blocks();
  const f = g.frame();
  assert.deepEqual(checkFrame(JSON.parse(JSON.stringify(f))), f);
  assert.equal(checkFrame({ ...f, cells: f.cells.slice(1) }), null);
  assert.equal(checkFrame({ ...f, cells: `<${f.cells.slice(1)}` }), null);
  assert.equal(checkFrame({ ...f, score: -1 }), null);
  assert.equal(checkFrame({ ...f, state: 'won' }), null);
  assert.equal(checkFrame('nope'), null);
});

/** Game internals, for setting up a well by hand. */
type Inside = { well: Uint8Array; piece: { kind: number; rot: number; x: number; y: number }; spawn(kind?: number): void };
const inside = (g: Blocks) => g as unknown as Inside;
const HIDDEN = 2;

test('a new game shows its piece at the top of the well and a ghost at the bottom', () => {
  const f = new Blocks().frame();
  assert.equal(f.cells.length, WELL_COLS * WELL_ROWS);
  assert.equal(f.state, 'play');
  const rows = Array.from({ length: WELL_ROWS }, (_, r) => f.cells.slice(r * WELL_COLS, (r + 1) * WELL_COLS));
  assert.match(rows[0], /[1-7]/);
  assert.match(rows[WELL_ROWS - 1], /8/);
});

test('dropping an I into a four-deep gap clears four lines', () => {
  const g = new Blocks();
  const { well } = inside(g);
  for (let r = HIDDEN + WELL_ROWS - 4; r < HIDDEN + WELL_ROWS; r++) for (let c = 1; c < WELL_COLS; c++) well[r * WELL_COLS + c] = 3;
  // Upright, its blocks are the third column of its box: that's column 0 of the well.
  inside(g).piece = { kind: 1, rot: 1, x: -2, y: 1 };
  let landed = -1;
  g.onLand = (lines) => (landed = lines);
  g.hardDrop();
  assert.equal(landed, 4);
  assert.equal(g.lines, 4);
  // 17 rows down at 2 points a row, and 800 for four lines at level 1.
  assert.equal(g.score, 17 * 2 + 800);
  assert.equal(g.pieces, 1);
  assert.ok(!/[1-7]/.test(g.frame().cells.slice(-4 * WELL_COLS).replace(/8/g, '0')), 'the bottom four rows are empty again');
});

test('a piece turned against the wall is kicked out from it', () => {
  const g = new Blocks();
  // A T pointing right, flat against the left wall.
  inside(g).piece = { kind: 3, rot: 1, x: -1, y: 8 };
  g.rotate(1);
  assert.deepEqual(inside(g).piece, { kind: 3, rot: 2, x: 0, y: 8 });
});

test('a paused game stands still, and a piece with no room to come in ends it', () => {
  const g = new Blocks();
  const y = inside(g).piece.y;
  g.pause(true);
  g.update(5);
  assert.equal(inside(g).piece.y, y);
  g.pause(false);
  g.update(1.01);
  assert.equal(inside(g).piece.y, y + 1);
  inside(g).well.fill(5, 0, (HIDDEN + 2) * WELL_COLS);
  inside(g).spawn();
  assert.equal(g.state, 'over');
});
const CELLS = '0'.repeat(WELL_COLS * WELL_ROWS);
const frame = (f: Partial<CabinetFrame> = {}): CabinetFrame => ({ cells: CELLS, next: 1, hold: 0, score: 0, lines: 0, level: 1, pieces: 0, state: 'play', ...f });

/** Game internals, for a bot to look at the well and put the piece where it wants it. */
type Engine = {
  well: Uint8Array;
  piece: { kind: number; rot: number; x: number; y: number };
  fits(p: Engine['piece'], dx?: number, dy?: number): boolean;
  at(p: Engine['piece'], dx?: number, dy?: number): [number, number][];
};

/** How good a well looks to the bot: few holes, low and flat, lines cleared. */
function rate(well: Uint8Array): number {
  const rows: Uint8Array[] = [];
  for (let r = 0; r < well.length / WELL_COLS; r++) rows.push(well.subarray(r * WELL_COLS, (r + 1) * WELL_COLS));
  const left = rows.filter((row) => !row.every(Boolean));
  const cleared = rows.length - left.length;
  const heights = Array.from({ length: WELL_COLS }, (_, c) => {
    const top = left.findIndex((row) => row[c]);
    return top < 0 ? 0 : left.length - top;
  });
  let holes = 0;
  for (let c = 0; c < WELL_COLS; c++) for (let r = left.length - heights[c]; r < left.length; r++) if (!left[r][c]) holes++;
  let bumps = 0;
  for (let c = 1; c < WELL_COLS; c++) bumps += Math.abs(heights[c] - heights[c - 1]);
  return -0.51 * heights.reduce((a, b) => a + b, 0) + 0.76 * cleared - 0.36 * holes - 0.18 * bumps;
}

/** Turns and slides the falling piece to where it leaves the best well, and says how far it has to fall there. */
function aim(g: Blocks): number {
  const e = g as unknown as Engine;
  const { kind, y } = e.piece;
  let best = { p: e.piece, fall: 0, rating: -Infinity };
  for (let rot = 0; rot < 4; rot++) {
    for (let x = -3; x < WELL_COLS; x++) {
      const p = { kind, rot, x, y };
      if (!e.fits(p)) continue;
      let fall = 0;
      while (e.fits(p, 0, fall + 1)) fall++;
      const well = e.well.slice();
      for (const [cx, cy] of e.at(p, 0, fall)) well[cy * WELL_COLS + cx] = kind;
      const rating = rate(well);
      if (rating > best.rating) best = { p, fall, rating };
    }
  }
  e.piece = best.p;
  return best.fall;
}

/** Math.random, but the same every run. */
function seeded(seed: number) {
  return () => {
    seed = (seed + 0x6d2b79f5) | 0;
    let x = Math.imul(seed ^ (seed >>> 15), 1 | seed);
    x = (x + Math.imul(x ^ (x >>> 7), 61 | x)) ^ x;
    return ((x ^ (x >>> 14)) >>> 0) / 2 ** 32;
  };
}
