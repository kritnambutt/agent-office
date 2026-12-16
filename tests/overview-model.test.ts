// What the building overview makes of what the office sends it (client/features/overview/model.ts):
// how a worker stands, what a floor adds up to, and who has spent the most.
import test from 'node:test';
import assert from 'node:assert/strict';
import { fmtSpan, headline, moodOf, summarize, topSpender } from '../src/client/features/overview/model.js';
import type { FloorInfo, OverviewWorker, Usage, WorkerInfo, WorkerInsight } from '../src/shared/protocol.js';

const usage = (over: Partial<Usage>): Usage => ({ input: 0, output: 0, cacheWrite: 0, cacheRead: 0, cost: 0, calls: 0, ...over });

function worker(id: string, info: Partial<WorkerInfo> = {}, insight: Partial<WorkerInsight> = {}): OverviewWorker {
  return {
    info: { id, kind: 'agent', deskId: 'desk-1', name: id, color: '#f00', status: 'idle', acked: true, createdBy: 'me', createdAt: 0, cols: 80, rows: 24, viewers: [], viewerIds: [], ...info },
    insight: { tools: [], toolCalls: 0, failed: 0, hooks: 0, turns: 0, steps: [], agents: [], spawned: 0, ...insight },
  };
}

const floor = (id: string, over: Partial<FloorInfo> = {}) => ({ id, name: id, ...over }) as FloorInfo;

test('a worker stands as working, asking, waiting for review, idle or asleep', () => {
  assert.equal(moodOf({ status: 'working', acked: true }), 'working');
  assert.equal(moodOf({ status: 'starting', acked: true }), 'working');
  assert.equal(moodOf({ status: 'needs_input', acked: false }), 'asking');
  assert.equal(moodOf({ status: 'done', acked: false }), 'review');
  // Its finished turn has been looked at: nothing is waiting on anybody.
  assert.equal(moodOf({ status: 'done', acked: true }), 'idle');
  assert.equal(moodOf({ status: 'idle', acked: true }), 'idle');
  assert.equal(moodOf({ status: 'exited', acked: true }), 'asleep');
});

test('a floor adds up its workers: who is doing what, tools, tokens, spend and subagents', () => {
  const a = worker('a', { status: 'working', task: { name: 'Fix login' }, usage: usage({ input: 1000, output: 500, cost: 0.5 }) }, { tools: [['Read', 3], ['Bash', 1]], toolCalls: 4, spawned: 2, agents: [{ id: 's1', type: 'Explore', status: 'working', tools: 1, startedAt: 0, turn: 1 }] });
  const b = worker('b', { status: 'done', acked: false, task: { name: 'Write docs' }, usage: usage({ input: 200, cost: 2 }) }, { tools: [['Read', 2], ['Edit', 5]], toolCalls: 7 });
  const [one, two, ...more] = summarize([floor('one'), floor('two'), floor('three', { cloning: true } as Partial<FloorInfo>)], [{ floor: 'one', workers: [a, b] }]);
  assert.equal(more.length, 0, 'a floor still being cloned is not shown');
  assert.equal(one.number, 1);
  assert.deepEqual(one.counts, { working: 1, asking: 0, review: 1, idle: 0, asleep: 0 });
  assert.deepEqual(one.tags, ['Fix login', 'Write docs']);
  assert.equal(one.toolCalls, 11);
  assert.deepEqual(one.tools, [['Edit', 5], ['Read', 5], ['Bash', 1]]);
  assert.equal(one.tokens, 1700);
  assert.equal(one.cost, 2.5);
  assert.equal(one.agentsWorking, 1);
  assert.equal(one.agentsSpawned, 2);
  assert.equal(one.top, b);
  assert.equal(headline(one), '1 working · 1 to review');
  assert.equal(two.number, 2);
  assert.equal(two.cost, undefined);
  assert.equal(headline(two), 'Nobody here yet');
});

test('the top spender is by cost, and by tokens where no provider says what it cost', () => {
  const cheap = worker('cheap', { usage: usage({ input: 9_000_000, cost: 0.1 }) });
  const dear = worker('dear', { usage: usage({ input: 10, cost: 3 }) });
  assert.equal(topSpender([cheap, dear]), dear);
  // An engine that reports tokens but no price (Antigravity): the most tokens it is.
  const few = worker('few', { usage: usage({ input: 10, costKnown: false }) });
  const many = worker('many', { usage: usage({ input: 500, costKnown: false }) });
  assert.equal(topSpender([few, many]), many);
  assert.equal(topSpender([worker('none')]), undefined);
});

test('a span of time is said in a few characters', () => {
  assert.equal(fmtSpan(-5), '0s');
  assert.equal(fmtSpan(42_400), '42s');
  assert.equal(fmtSpan(5 * 60_000 + 20_000), '5m');
  assert.equal(fmtSpan(72 * 60_000), '1h 12m');
});
