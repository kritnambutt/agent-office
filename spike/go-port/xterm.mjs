#!/usr/bin/env node
// The xterm.js side of the comparison: the same @xterm/headless + serialize addon the PTY host uses.
//
//   node xterm.mjs grid  <trace.jsonl>              screen of xterm.js fed the trace, as JSON
//   node xterm.mjs snap  <trace.jsonl>              the office's snapshot of it (what a browser gets)
//   node xterm.mjs replay <cols> <rows> <snap-file> screen of a fresh xterm.js fed a snapshot
//   node xterm.mjs text  <trace.jsonl>              the visible screen as plain text
import { readFileSync } from 'node:fs';
import headless from '@xterm/headless';
import serialize from '@xterm/addon-serialize';

const SCROLLBACK = 3000; // src/server/ptys.ts

export function readTrace(file) {
  const [head, ...rest] = readFileSync(file, 'utf8').trim().split('\n');
  return { ...JSON.parse(head), chunks: rest.map((l) => Buffer.from(JSON.parse(l).d, 'base64').toString('utf8')) };
}

function term(cols, rows) {
  const t = new headless.Terminal({ cols, rows, scrollback: SCROLLBACK, allowProposedApi: true });
  const ser = new serialize.SerializeAddon();
  t.loadAddon(ser);
  let title = '';
  t.onTitleChange((s) => (title = s));
  return { t, ser, title: () => title };
}

const write = (t, s) => new Promise((r) => t.write(s, r));

function color(cell, fg) {
  const mode = fg ? cell.getFgColorMode() : cell.getBgColorMode();
  const v = fg ? cell.getFgColor() : cell.getBgColor();
  if (fg ? cell.isFgDefault() : cell.isBgDefault()) return 'd';
  if (fg ? cell.isFgRGB() : cell.isBgRGB()) return `rgb:${v.toString(16).padStart(6, '0')}`;
  return `p:${v}`; // 16 and 256 palette both index the same table
}

function flags(c) {
  let f = '';
  if (c.isBold()) f += 'b';
  if (c.isDim()) f += 'd';
  if (c.isItalic()) f += 'i';
  if (c.isUnderline()) f += 'u';
  if (c.isInverse()) f += 'r';
  if (c.isStrikethrough()) f += 's';
  if (c.isInvisible()) f += 'h';
  return f;
}

/** The screen as rows of [char, width, fg, bg, flags], plus scrollback text and state. */
export function grid({ t, title }) {
  const buf = t.buffer.active;
  const rows = [];
  const cell = buf.getNullCell();
  for (let y = 0; y < t.rows; y++) {
    const line = buf.getLine(buf.baseY + y);
    const row = [];
    for (let x = 0; x < t.cols; x++) {
      line.getCell(x, cell);
      row.push([cell.getChars(), cell.getWidth(), color(cell, true), color(cell, false), flags(cell)]);
    }
    rows.push(row);
  }
  const scrollback = [];
  for (let y = 0; y < buf.baseY; y++) scrollback.push(buf.getLine(y).translateToString(true));
  return {
    cols: t.cols,
    rows: t.rows,
    alt: buf.type === 'alternate',
    cursor: [buf.cursorX, buf.cursorY],
    title: title(),
    screen: rows,
    scrollback: t.buffer.normal.length - t.rows > 0 ? normalScrollback(t) : scrollback,
  };
}

function normalScrollback(t) {
  const b = t.buffer.normal;
  const out = [];
  for (let y = 0; y < b.baseY; y++) out.push(b.getLine(y).translateToString(true));
  return out;
}

export async function feed(trace) {
  const x = term(trace.cols, trace.rows);
  for (const c of trace.chunks) await write(x.t, c);
  return x;
}

if (import.meta.url === `file://${process.argv[1]}`) {
  const [cmd, ...a] = process.argv.slice(2);
  if (cmd === 'grid') console.log(JSON.stringify(grid(await feed(readTrace(a[0])))));
  else if (cmd === 'snap') process.stdout.write((await feed(readTrace(a[0]))).ser.serialize({ scrollback: SCROLLBACK }));
  else if (cmd === 'text') {
    const g = grid(await feed(readTrace(a[0])));
    console.log(g.screen.map((r) => r.map((c) => c[0] || (c[1] ? ' ' : '')).join('').trimEnd()).join('\n'));
  } else if (cmd === 'replay') {
    const x = term(Number(a[0]), Number(a[1]));
    await write(x.t, readFileSync(a[2], 'utf8'));
    console.log(JSON.stringify(grid(x)));
  } else {
    console.error('usage: xterm.mjs grid|snap|text <trace> | replay <cols> <rows> <snap>');
    process.exit(2);
  }
}
