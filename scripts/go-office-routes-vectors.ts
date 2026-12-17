// Writes internal/office/testdata/officeworkers.json: how the Node office reads the requests of the
// /office/workers routes (src/server/office-workers.ts), finds the worker one names, and shows a
// worker to the agents, for the Go office's own (internal/office/officeworkers.go). Run again only if
// the Node side changes:
//   node --import tsx scripts/go-office-routes-vectors.ts
import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { findWorker, readHireRequest, readHomeRequest, readPrRequest, workerRow } from '../src/server/office-workers.js';
import type { AgentProvider, GhPull, QueueTask, WorkerInfo } from '../src/shared/protocol.js';

const providers: AgentProvider[] = ['claude', 'codex', 'opencode'];
const hires: unknown[] = [
  null,
  {},
  { prompt: '   ' },
  { prompt: ' Fix it\r\nnow ' },
  { prompt: 'x'.repeat(20001) },
  { prompt: '😀'.repeat(10001) },
  { prompt: 'p', provider: 'grok' },
  { prompt: 'p', provider: 3 },
  { prompt: 'p', provider: 'codex', model: '  gpt-5.5 ', effort: 'high', worktree: false, desk: 'beanbag-2', issue: 12 },
  { prompt: 'p', model: '  ' },
  { prompt: 'p', model: 'm'.repeat(201) },
  { prompt: 'p', model: 3 },
  { prompt: 'p', effort: 'huge' },
  { prompt: 'p', worktree: 'yes' },
  { prompt: 'p', desk: 'station-pulls' },
  { prompt: 'p', desk: 'meeting-1' },
  { prompt: 'p', desk: 'desk-99' },
  { prompt: 'p', desk: 3 },
  { prompt: 'p', issue: 0 },
  { prompt: 'p', issue: 1.5 },
  { prompt: 'p', issue: '12' },
  { prompt: 'p', issue: 9007199254740992 },
  { prompt: 'p', worktree: true, desk: 'desk-20' },
];
const homes: unknown[] = [
  null,
  {},
  { workers: ['a', ' a ', '', 'b'] },
  { worker: 'Mochi' },
  { workers: null, worker: 'Mochi' },
  { workers: 'Mochi' },
  { workers: ['a', 3] },
  { merged: true },
  { merged: 'yes' },
  { merged: true, workers: ['a'] },
  { workers: Array.from({ length: 65 }, (_, i) => `w${i}`) },
  { workers: ['a'], cleanup: 'nope' },
  { workers: ['a'], cleanup: 'keep' },
  { merged: true, cleanup: 'auto' },
];

const info = (o: Partial<WorkerInfo>): WorkerInfo =>
  ({ id: 'w-1', kind: 'agent', provider: 'claude', deskId: 'desk-1', name: 'Mochi', color: '#fff', status: 'working', acked: false, createdBy: 'ada', createdAt: 1700000000123, cols: 100, rows: 30, viewers: [], viewerIds: [], ...o }) as WorkerInfo;
const workers = [
  info({}),
  info({ id: 'w-2', name: 'Bo 🐚', kind: 'shell', provider: undefined, deskId: 'beanbag-3', status: 'idle' }),
  info({ id: 'w-3', name: 'mochi', deskId: 'station-pulls', model: 'opus', meeting: 'm1', prompt: '  Fix\n\tthe   login  ', activity: 'Read: /a.ts', viewers: ['ada', 'bo'] }),
  info({ id: 'w-4', name: 'Cy', task: { name: 'Login', summary: 'Fixing ' + 'it '.repeat(80) }, worktree: { path: '.agent-office/worktrees/cy', branch: 'office/cy', base: 'abc' }, lost: { branch: 'here' }, pr: { number: 12, url: 'u' }, repos: [{ floor: 'beta', name: 'beta', dir: '/b', branch: 'office/cy', pr: { number: 3, url: 'v' } }] as WorkerInfo['repos'] }),
  info({ id: 'w-5', name: 'Di', deskId: 'desk-17', prompt: 'a' + '😀'.repeat(200) }),
  // Pull requests: one merged off its worktree's branch, one open, an old one open beside a merged
  // one, its queue task's that dropped off GitHub's list, and one opened from its desk not listed yet.
  info({ id: 'w-6', name: 'Ed', deskId: 'desk-2', status: 'idle', worktree: { path: '.agent-office/worktrees/ed', branch: 'office/ed', base: 'abc' } }),
  info({ id: 'w-7', name: 'Fi', deskId: 'desk-3', status: 'done', pr: { number: 20, url: 'u20' } }),
  info({ id: 'w-8', name: 'Gu', deskId: 'desk-4', status: 'idle', pr: { number: 31, url: 'u31' }, pastPrs: [30] }),
  info({ id: 'w-9', name: 'Ha', deskId: 'desk-5', status: 'idle', viewers: ['ada'] }),
  info({ id: 'w-10', name: 'Io', deskId: 'desk-6', status: 'working', pr: { number: 50, url: 'u50' } }),
  info({ id: 'w-11', name: 'Jo', deskId: 'desk-7', status: 'idle', prOpening: true, pr: { number: 31, url: 'u31' } }),
];
const pull = (number: number, state: string, o: Partial<GhPull> = {}) => ({ number, title: `PR ${number}`, state, url: `https://github.com/o/r/pull/${number}`, author: 'ada', labels: [], headRefName: `b${number}`, baseRefName: 'main', createdAt: 'c', updatedAt: 'u', checks: 'none', ...o }) as GhPull;
const pulls = [pull(10, 'MERGED', { headRefName: 'office/ed', headRefOid: 'h10' }), pull(20, 'OPEN'), pull(30, 'DRAFT'), pull(31, 'MERGED', { headRefOid: 'h31' })];
const tasks = [{ id: 't1', title: 'T', prompt: 'p', status: 'done', workerId: 'w-9', pr: { number: 40, url: 'u40', state: 'MERGED', title: 'T' }, createdBy: 'ada', createdAt: 1 }] as unknown as QueueTask[];
const prAsks: unknown[] = [
  {}, { pr: 12 }, { pr: '#12' }, { pr: ' 12 ' }, { pr: 'https://github.com/o/r/pull/12/files' }, { pr: 'http://GitHub.com/o/r/pull/7?x=1' }, { pr: 'https://example.com/o/r/pull/7' },
  { pr: 0 }, { pr: 1.5 }, { pr: 'abc' }, { pr: 9007199254740992 }, { unlink: true }, { unlink: true, pr: 3 }, { worker: '  ' }, { worker: 3, pr: 1 }, { worker: ' Mochi ', pr: 2 }, { unlink: 'yes' },
];
const finds = ['', '  ', 'w-2', 'Mochi', 'MOCHI', 'Bo', 'bo 🐚', 'Cy', ' Di ', 'Zed'];

const out = {
  hires: hires.map((body) => ({ body, result: readHireRequest(body, providers) })),
  homes: homes.map((body) => ({ body, result: readHomeRequest(body) })),
  workers,
  finds: [
    ...finds.map((key) => ({ key, all: true, result: ((r) => (typeof r === 'string' ? r : r.id))(findWorker(workers, key)) })),
    { key: 'Zed', all: false, result: findWorker([], 'Zed') },
  ],
  pulls,
  tasks,
  rows: workers.map((w) => workerRow(w, { pulls, tasks }, 'w-3')),
  prAsks: prAsks.map((body) => ({ body, result: readPrRequest(body) })),
};
const dir = path.join('internal', 'office', 'testdata');
mkdirSync(dir, { recursive: true });
writeFileSync(path.join(dir, 'officeworkers.json'), JSON.stringify(out, null, 1) + '\n');
console.log(`wrote ${dir}/officeworkers.json`);
