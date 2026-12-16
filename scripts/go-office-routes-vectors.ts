// Writes internal/office/testdata/officeworkers.json: how the Node office reads the requests of the
// /office/workers routes (src/server/office-workers.ts), finds the worker one names, and shows a
// worker to the agents, for the Go office's own (internal/office/officeworkers.go). Run again only if
// the Node side changes:
//   node --import tsx scripts/go-office-routes-vectors.ts
import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { findWorker, readHireRequest, readHomeRequest, workerRow } from '../src/server/office-workers.js';
import type { AgentProvider, WorkerInfo } from '../src/shared/protocol.js';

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
  rows: workers.map((w) => workerRow(w, { pulls: [], tasks: [] }, 'w-3')),
};
const dir = path.join('internal', 'office', 'testdata');
mkdirSync(dir, { recursive: true });
writeFileSync(path.join(dir, 'officeworkers.json'), JSON.stringify(out, null, 1) + '\n');
console.log(`wrote ${dir}/officeworkers.json`);
