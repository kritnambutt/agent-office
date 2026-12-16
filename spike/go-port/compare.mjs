#!/usr/bin/env node
// Checks Go terminal emulators against xterm.js on recorded traces.
//
//   node compare.mjs [--emu charm,unixshells] [--detail] traces/*.jsonl
//
// At checkpoints through each trace it compares, cell by cell:
//   direct   the Go emulator's own screen with xterm.js's screen,
//   replay   xterm.js fed the Go snapshot with xterm.js fed the trace (what a browser would show),
//   baseline xterm.js fed xterm.js's own snapshot (what the office gets today), for scale.
import { execFileSync } from 'node:child_process';
import { mkdtempSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import headless from '@xterm/headless';
import serialize from '@xterm/addon-serialize';
import { readTrace, grid } from './xterm.mjs';

const here = import.meta.dirname;
const args = process.argv.slice(2);
let emus = ['charm', 'unixshells', 'charm+fix'];
let detail = false;
const traces = [];
for (let i = 0; i < args.length; i++) {
  if (args[i] === '--emu') emus = args[++i].split(',');
  else if (args[i] === '--detail') detail = true;
  else traces.push(args[i]);
}

const bin = path.join(mkdtempSync(path.join(tmpdir(), 'vtcheck-')), 'vtcheck');
execFileSync('go', ['build', '-o', bin, '.'], { cwd: path.join(here, 'vtcheck'), stdio: 'inherit' });
// charm+fix: the same emulator with vtcheck/charm-vt.patch applied
const fixed = `${bin}-fix`;
execFileSync('./patched.sh', [fixed], { cwd: path.join(here, 'vtcheck'), stdio: 'inherit' });

function xterm(cols, rows) {
  const t = new headless.Terminal({ cols, rows, scrollback: 3000, allowProposedApi: true });
  const ser = new serialize.SerializeAddon();
  t.loadAddon(ser);
  let title = '';
  t.onTitleChange((s) => (title = s));
  return { t, ser, title: () => title, write: (s) => new Promise((r) => t.write(s, r)) };
}

async function replay(cols, rows, snap) {
  const x = xterm(cols, rows);
  await x.write(snap);
  return grid(x);
}

const ch = (c) => (c[1] === 0 ? '' : c[0] || ' ');
// A space shows no foreground colour unless it is underlined, struck or inverse, so that is not a difference.
const full = (c) => [ch(c), c[1], ch(c) === ' ' && !/[urs]/.test(c[4]) ? '-' : c[2], c[3], c[4]].join('|');

function diff(a, b) {
  let n = 0;
  let chars = 0;
  let cells = 0;
  const bad = [];
  for (let y = 0; y < a.rows; y++) {
    for (let x = 0; x < a.cols; x++) {
      const p = a.screen[y][x];
      const q = b.screen[y]?.[x] ?? ['', 1, 'd', 'd', ''];
      n++;
      if (ch(p) === ch(q)) chars++;
      if (full(p) === full(q)) cells++;
      else if (bad.length < 6) bad.push(`(${x},${y}) want ${JSON.stringify(full(p))} got ${JSON.stringify(full(q))}`);
    }
  }
  const sa = (a.scrollback ?? []).slice(-3000);
  const sb = (b.scrollback ?? []).slice(-3000);
  let sl = 0;
  for (let i = 1; i <= Math.min(sa.length, sb.length); i++) if (sa[sa.length - i].trimEnd() === sb[sb.length - i].trimEnd()) sl++; // trailing spaces don't show
  return {
    chars: chars / n,
    cells: cells / n,
    cursor: a.cursor.join() === b.cursor.join(),
    alt: a.alt === b.alt,
    title: a.title === b.title,
    scroll: sa.length ? sl / sa.length : sb.length ? 0 : 1,
    scrollLen: [sa.length, sb.length],
    bad,
  };
}

function checkpoints(n) {
  if (n <= 60) return Array.from({ length: n }, (_, i) => i + 1);
  const pts = new Set([n]);
  for (let i = 1; i <= 40; i++) pts.add(Math.round((i * n) / 40));
  return [...pts].sort((a, b) => a - b);
}

const pct = (v) => `${(v * 100).toFixed(1)}%`;
const summary = [];

for (const file of traces) {
  const tr = readTrace(file);
  const at = checkpoints(tr.chunks.length);
  // xterm.js reference grids and its own snapshots at each checkpoint
  const x = xterm(tr.cols, tr.rows);
  const ref = [];
  const own = [];
  let done = 0;
  for (const p of at) {
    for (; done < p; done++) await x.write(tr.chunks[done]);
    ref.push(grid(x));
    own.push(x.ser.serialize({ scrollback: 3000 }));
  }
  const base = [];
  for (let i = 0; i < at.length; i++) base.push(diff(ref[i], await replay(tr.cols, tr.rows, own[i])));
  const rows = [{ emu: 'xterm.js (today)', mode: 'baseline', d: base }];
  for (const emu of emus) {
    const [exe, name] = emu === 'charm+fix' ? [fixed, 'charm'] : [bin, emu];
    const out = JSON.parse(execFileSync(exe, ['-emu', name, '-trace', file, '-at', at.join(',')], { maxBuffer: 1 << 30 }).toString());
    const direct = [];
    const rep = [];
    for (let i = 0; i < at.length; i++) {
      direct.push(diff(ref[i], out[i].grid));
      rep.push(diff(ref[i], await replay(tr.cols, tr.rows, out[i].snap)));
    }
    rows.push({ emu, mode: 'direct', d: direct }, { emu, mode: 'replay', d: rep });
  }
  for (const r of rows) {
    const avg = (k) => r.d.reduce((s, d) => s + d[k], 0) / r.d.length;
    const min = (k) => Math.min(...r.d.map((d) => d[k]));
    const all = (k) => r.d.filter((d) => d[k]).length;
    const exact = r.d.filter((d) => d.cells === 1).length;
    const line = {
      trace: path.basename(file, '.jsonl'),
      emu: r.emu,
      mode: r.mode,
      points: at.length,
      exact: `${exact}/${at.length}`,
      chars: `${pct(avg('chars'))} (min ${pct(min('chars'))})`,
      cells: `${pct(avg('cells'))} (min ${pct(min('cells'))})`,
      cursor: `${all('cursor')}/${at.length}`,
      scroll: pct(avg('scroll')),
    };
    summary.push(line);
    if (detail) {
      const worst = r.d.map((d, i) => [d.cells, i]).sort((a, b) => a[0] - b[0])[0];
      const ws = r.d.map((d, i) => [d.scroll, i]).sort((a, b) => a[0] - b[0])[0];
      if (ws && ws[0] < 1) console.log(`${line.trace} ${r.emu} ${r.mode} scrollback worst @${at[ws[1]]}:`, r.d[ws[1]].scrollLen, pct(ws[0]));
      if (worst && worst[0] < 1) console.log(`${line.trace} ${r.emu} ${r.mode} worst @${at[worst[1]]}:`, r.d[worst[1]].bad.join('\n  '), 'scroll', r.d[worst[1]].scrollLen);
    }
  }
}
console.table(summary);
