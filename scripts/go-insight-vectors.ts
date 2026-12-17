// Writes internal/insight/testdata/insight.json: a worker's updates (its feed a sliding window of the
// same lines, as the workers keep it) and what src/server/insight.ts makes of them after each. The Go
// office's tests check internal/insight does the same. Run again only if the Node side changes:
//   node --import tsx scripts/go-insight-vectors.ts
import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { Insight, toolName } from '../src/server/insight.js';
import type { InsideEvent, SubAgent, WorkerInfo } from '../src/shared/protocol.js';

const base = { kind: 'agent', deskId: 'd1', name: 'Ada', color: '#fff', acked: false, createdBy: 'k', createdAt: 0, cols: 80, rows: 24, viewers: [], viewerIds: [] } as unknown as WorkerInfo;
const feed: InsideEvent[] = [];
const FEED_MAX = 6;
let at = 1000;
const say = (kind: string, text: string, ok?: boolean, agent?: string) => {
  const e = { at: at, kind, text, ...(agent ? { agent } : {}), ...(ok === undefined ? {} : { ok }) } as InsideEvent;
  feed.push(e);
  if (feed.length > FEED_MAX) feed.shift();
};
const sub = (id: string, status: string, tools: number, extra: Partial<SubAgent> = {}) => ({ id, type: 'Explore', status, tools, startedAt: 1500, ...extra }) as SubAgent;

type Upd = { now: number; info: WorkerInfo };
const updates: Upd[] = [];
const push = (id: string, patch: Partial<WorkerInfo>, dt = 500) => {
  at += dt;
  updates.push({ now: at, info: { ...base, id, ...patch, feed: [...feed] } as WorkerInfo });
};

push('w1', { status: 'starting' });
push('w1', { status: 'idle' }, 300);
push('w1', { status: 'working', prompt: 'fix the bug' });
say('tool', 'Read: src/a.ts');
push('w1', { status: 'working', action: 'read', activity: 'Read: src/a.ts' });
say('tool', 'Read: src/b.ts');
say('tool', 'Bash: pnpm test ✗', false);
say('hook', 'PreToolUse');
push('w1', { status: 'working', action: 'test', activity: 'Bash: pnpm test' });
for (const t of ['Edit: a', 'Edit: b', 'Grep x', 'mcp__office__hire: x', 'Write: c', 'Glob', 'Read: d']) say('tool', t);
push('w1', { status: 'working', action: 'edit', activity: 'Edit: b', subagents: [sub('s1', 'working', 2, { task: 'look' }), sub('s2', 'working', 0)] });
for (const t of ['A1: x', 'A2: x', 'A3: x', 'A4: x', 'A5: x', 'A6: x', 'A7: x', 'A8: x', 'A9: x', 'B1', 'B2', 'B3']) say('tool', t);
push('w1', { status: 'working', action: 'work', activity: 'A1: x', subagents: [sub('s2', 'done', 4, { endedAt: 4000 })] });
push('w1', { status: 'working', prOpening: true });
push('w1', { status: 'done', task: { name: 'x', summary: 'fixed it' }, pr: { number: 12, url: 'u', state: 'open' } as WorkerInfo['pr'] });
push('w1', { status: 'idle', pr: { number: 13, url: 'u', state: 'open' } as WorkerInfo['pr'] });
push('w1', { status: 'working', prompt: 'again' });
push('w2', { status: 'needs_input', activity: 'May I?' });
push('w2', { status: 'exited' });

const insight = new Insight();
const steps = updates.map((u) => {
  insight.onWorker(u.info, u.now);
  return insight.of(u.info);
});
insight.onWorkerGone('w1');
const gone = insight.of(updates[0].info);

const names = ['Bash: pnpm test', 'Read: src/a.ts ✗', 'Grep  x y', '', '  ', 'just doing things', 'x'.repeat(50) + ': y', '😀'.repeat(30)];
const out = { updates: updates.map((u) => ({ now: u.now, info: JSON.parse(JSON.stringify(u.info)) })), steps, gone, names: names.map((n) => [n, toolName(n)]) };
const dir = path.join(import.meta.dirname, '../internal/insight/testdata');
mkdirSync(dir, { recursive: true });
writeFileSync(path.join(dir, 'insight.json'), JSON.stringify(out, null, 1) + '\n');
