// Writes internal/officequeue/testdata/node.json: what bin/office-queue.js makes of command lines,
// the requests it sends, and how it words the office's answers. The Go office's own
// `agent-office office-queue` is tested against it. Run again only if the Node side changes:
//   node --import tsx scripts/go-office-queue-vectors.ts
import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
// @ts-expect-error plain JavaScript, no types
import * as oq from '../bin/office-queue.js';

const office = { url: 'http://127.0.0.1:4100', worker: 'w-me', token: 'tok' };
const argvs: string[][] = [
  [], ['help'], ['list', '-h'], ['list'], ['ls'], ['list', 'x'], ['remove'], ['rm', 'abc123'], ['remove', '-x'], ['remove', 'a', 'b'],
  ['add'], ['add', '--title', 'Fix it'], ['add', '--title=  Fix it  ', '--issue', '#12'], ['add', '--title', 'T', '--issue', '0'], ['add', '--title', 'T', '--issue', 'x'],
  ['add', '--title', 'T', '--prompt', 'do it\r\nnow'], ['add', '--title', 'T', '--prompt=  '], ['add', '--nope'], ['add', 'words'], ['add', '--title'], ['nope'],
];
const attempt = (f: () => unknown) => {
  try {
    return { ok: f() };
  } catch (e) {
    return { error: (e as Error).message, usage: e instanceof oq.UsageError };
  }
};
const parsed = argvs.map((argv) => ({ argv, ...attempt(() => oq.parseArgs(argv)) }));
const requests = parsed.filter((p) => 'ok' in p && (p.ok as { cmd: string }).cmd !== 'help').map((p) => ({ argv: p.argv, stdin: 'from stdin\n', ...attempt(() => oq.buildRequest(p.ok, office, 'from stdin\n')) }));
const views = [
  {},
  { maxWorkers: 3, tasks: [] },
  { tasks: [{ id: 'a1', title: 'One', status: 'queued' }] },
  {
    maxWorkers: 2,
    tasks: [
      { id: 'a1', title: 'Fix the login', status: 'running', issue: 12, worker: 'Mochi', branch: 'office/mochi-1a2b' },
      { id: 'b2', title: 'Docs', status: 'done', outcome: 'failed', error: 'it broke' },
      { id: 'c3', title: 'Done right', status: 'done', outcome: 'done', pr: { number: 7, state: 'MERGED', url: 'https://github.com/a/b/pull/7' } },
      { id: 'd4', status: 'done', outcome: 'done', pr: { number: 8, url: 'https://github.com/a/b/pull/8' } },
    ],
  },
];
const formatted = views.map((v) => ({ view: v, text: oq.formatQueue(v) }));
const refusals = [
  [401, {}], [401, { error: 'bad token' }], [403, {}], [403, { error: 'nope' }], [400, { error: 'Empty prompt' }], [500, {}], [404, null],
].map(([status, body]) => ({ status, body, text: oq.refusal(status, body) }));
const out = path.join('internal', 'officequeue', 'testdata');
mkdirSync(out, { recursive: true });
writeFileSync(path.join(out, 'node.json'), `${JSON.stringify({ usage: (await captureUsage()), parsed, requests, formatted, refusals }, null, 1)}\n`);

async function captureUsage() {
  let said = '';
  await oq.main(['help'], { out: (s: string) => (said = s) });
  return said;
}
