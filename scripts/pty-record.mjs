#!/usr/bin/env node
// Records what a program writes to a terminal, so the Go copy of a screen (internal/pty) can be
// checked against xterm.js on the exact same bytes. The office's PTY host sees these same bytes.
//
//   node scripts/pty-record.mjs [--cols 120] [--rows 40] [--keys keys.json] [--wait 6000] internal/pty/testdata/traces/x.jsonl -- cmd args...
//
// Then `node --import tsx scripts/gen-go-pty.ts` adds it to internal/pty/testdata/screens.json and
// `go test ./internal/pty -run ScreensMatchXterm -update` to snapshots.json.
//
// out.jsonl: a header line {cols, rows, cmd}, then one line per chunk {t: ms since start, d: base64}.
// --keys: a JSON list of [delayMs, text] sent to the program in order (text may hold \u001b etc).
import { writeFileSync } from 'node:fs';
import { readFileSync } from 'node:fs';
import * as pty from '@lydell/node-pty';

const argv = process.argv.slice(2);
const opt = { cols: 120, rows: 40, keys: null, wait: 6000 };
while (argv[0]?.startsWith('--') && argv[0] !== '--') {
  const k = argv.shift().slice(2);
  opt[k] = k === 'keys' ? argv.shift() : Number(argv.shift());
}
const out = argv.shift();
if (argv.shift() !== '--' || !out || !argv.length) {
  console.error('usage: record.mjs [--cols N] [--rows N] [--keys keys.json] [--wait ms] out.jsonl -- cmd args...');
  process.exit(2);
}
const [file, ...args] = argv;
const keys = opt.keys ? JSON.parse(readFileSync(opt.keys, 'utf8')) : [];
const start = Date.now();
const lines = [JSON.stringify({ cols: opt.cols, rows: opt.rows, cmd: [file, ...args].join(' ') })];
const proc = pty.spawn(file, args, { name: 'xterm-256color', cols: opt.cols, rows: opt.rows, cwd: process.cwd(), env: process.env });
proc.onData((d) => lines.push(JSON.stringify({ t: Date.now() - start, d: Buffer.from(d, 'utf8').toString('base64') })));
let done = false;
const finish = () => {
  if (done) return;
  done = true;
  writeFileSync(out, `${lines.join('\n')}\n`);
  console.error(`${out}: ${lines.length - 1} chunks`);
  process.exit(0);
};
proc.onExit(() => setTimeout(finish, 200));
(async () => {
  for (const [delay, text] of keys) {
    await new Promise((r) => setTimeout(r, delay));
    if (done) return;
    proc.write(text);
  }
  setTimeout(() => {
    try {
      proc.kill();
    } catch {}
    setTimeout(finish, 500);
  }, opt.wait);
})();
