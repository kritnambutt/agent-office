// The replay page's timeline (src/client/replay/timeline.ts): what a worker was doing at any event
// of its log, folded from the events before it.
import test from 'node:test';
import assert from 'node:assert/strict';
import { argsLine, describe, initialMoment, short, step, Timeline, type ReplayEvent } from '../src/client/replay/timeline.ts';

let seq = 0;
const ev = (kind: ReplayEvent['kind'], more: Partial<ReplayEvent> = {}): ReplayEvent => ({ seq: ++seq, at: seq * 1000, worker: 'w-1', kind, ...more });

function log(): ReplayEvent[] {
  seq = 0;
  return [
    ev('hire', { name: 'Ada', provider: 'claude', by: 'krit', text: 'fix the tests' }),
    ev('session.start', { text: 'startup' }),
    ev('prompt', { text: 'fix the tests' }),
    ev('tool.start', { tool: 'Bash', call: 'c1', args: { command: 'pnpm test' } }),
    ev('tool.start', { tool: 'Read', call: 'c2', args: { file_path: 'a.ts' } }),
    ev('tool.end', { tool: 'Read', call: 'c2', ok: true }),
    ev('subagent.start', { agent: 'a1', agentType: 'Explore' }),
    ev('tool.start', { tool: 'Grep', call: 'c3', agent: 'a1', agentType: 'Explore' }),
    ev('subagent.stop', { agent: 'a1', agentType: 'Explore' }),
    ev('permission', { tool: 'Bash', text: 'Allow rm?' }),
    ev('tool.end', { tool: 'Bash', call: 'c1', ok: false, text: 'exit 1' }),
    ev('guard', { tool: 'Bash', status: 'deny', text: 'no force pushes' }),
    ev('usage', { usage: { input: 100, output: 50, cacheRead: 1000, cacheWrite: 10, cost: 0.02, model: 'claude-x' } }),
    ev('turn.end'),
    ev('ask', { by: 'grace', text: 'and the docs' }),
    ev('usage', { usage: { input: 10, output: 5, cacheRead: 0, cacheWrite: 0, cost: 0, costKnown: false } }),
    ev('exit', { text: '0' }),
    ev('home'),
  ];
}

test('the moment at each event follows what the worker did', () => {
  const t = new Timeline();
  assert.equal(t.add(log()), 18);
  assert.equal(t.at(-1).doing, 'new');

  const hired = t.at(0);
  assert.equal(hired.doing, 'working');
  assert.equal(hired.name, 'Ada');
  assert.equal(hired.prompt, 'fix the tests');
  assert.equal(hired.promptBy, 'krit');

  // The CLI's own prompt hook for the same prompt keeps who asked.
  assert.equal(t.at(2).promptBy, 'krit');

  const busy = t.at(4);
  assert.deepEqual(busy.tools.map((x) => x.tool), ['Bash', 'Read']);
  assert.equal(busy.toolCalls, 2);
  assert.deepEqual(t.at(5).tools.map((x) => x.tool), ['Bash']);

  const inSub = t.at(7);
  assert.deepEqual(inSub.subagents.map((s) => s.type), ['Explore']);
  assert.deepEqual(inSub.tools.map((x) => x.tool), ['Bash', 'Grep']);
  // A subagent's tools go with it.
  assert.deepEqual(t.at(8).tools.map((x) => x.tool), ['Bash']);
  assert.equal(t.at(8).subagents.length, 0);

  const asking = t.at(9);
  assert.equal(asking.doing, 'waiting');
  assert.equal(asking.asking, 'Allow rm?');
  assert.equal(asking.since, 10_000);

  const failed = t.at(11);
  assert.equal(failed.failedTools, 1);
  assert.match(failed.problem, /guard refused Bash: no force pushes/);
  assert.deepEqual(failed.guard, { allow: 0, ask: 0, deny: 1 });

  const done = t.at(13);
  assert.equal(done.doing, 'idle');
  assert.equal(done.turns, 1);
  assert.equal(done.tools.length, 0);
  assert.deepEqual(done.spent, { input: 100, output: 50, cacheRead: 1000, cacheWrite: 10, cost: 0.02, costKnown: true });
  assert.deepEqual(done.models, ['claude-x']);

  const asked = t.at(14);
  assert.equal(asked.doing, 'working');
  assert.equal(asked.prompt, 'and the docs');
  assert.equal(asked.promptBy, 'grace');
  assert.equal(t.at(15).spent.costKnown, false);
  assert.equal(t.at(15).spent.input, 110);

  assert.equal(t.at(16).doing, 'stopped');
  assert.equal(t.at(17).doing, 'home');
  // Past the end is the end.
  assert.equal(t.at(99).index, 17);
});

test('a step leaves the moment before it as it was', () => {
  const [hire, , , start] = log();
  const a = step(initialMoment(), hire);
  const b = step(a, start);
  assert.equal(a.tools.length, 0);
  assert.equal(b.tools.length, 1);
  const c = step(b, { ...start, seq: 99, kind: 'usage', usage: { input: 1, output: 1, cacheRead: 0, cacheWrite: 0, cost: 1 } });
  assert.equal(b.spent.cost, 0);
  assert.equal(c.spent.cost, 1);
});

test('a long log gives the same moment however it is reached', () => {
  seq = 0;
  const events: ReplayEvent[] = [ev('hire', { name: 'Bo' })];
  for (let i = 0; i < 1000; i++) {
    events.push(ev('tool.start', { tool: 'Bash', call: `c${i}` }));
    events.push(ev('tool.end', { tool: 'Bash', call: `c${i}`, ok: i % 7 !== 0 }));
    if (i % 10 === 9) events.push(ev('turn.end'));
  }
  const cold = new Timeline();
  cold.add(events);
  const warm = new Timeline();
  warm.add(events);
  // Warm it up far along, then go back and forth.
  warm.at(events.length - 1);
  for (const i of [5, 300, 1500, 255, 256, 257, events.length - 1, 900]) {
    assert.deepEqual(warm.at(i), cold.at(i), `at ${i}`);
  }
  const end = warm.at(events.length - 1);
  assert.equal(end.toolCalls, 1000);
  assert.equal(end.failedTools, 143);
  assert.equal(end.turns, 100);
});

test('events come in by seq: pages that overlap, or the stream catching up, add nothing twice', () => {
  const all = log();
  const t = new Timeline();
  assert.equal(t.add(all.slice(0, 5)), 5);
  assert.equal(t.add(all.slice(3, 10)), 5);
  assert.equal(t.add(all.slice(0, 2)), 0);
  assert.equal(t.length, 10);
  assert.equal(t.lastSeq, 10);
  assert.equal(t.indexAt(0), -1);
  assert.equal(t.indexAt(3500), 2);
  assert.equal(t.indexAt(1e9), 9);
});

test('the strip shows a span per stretch of doing one thing', () => {
  const t = new Timeline();
  t.add(log());
  const spans = t.spans();
  assert.deepEqual(spans.map((s) => s.doing), ['working', 'waiting', 'working', 'idle', 'working', 'stopped', 'home']);
  assert.equal(spans[0].from, 0);
  assert.equal(spans.at(-1)!.to, 17);
});

test('each event reads as a line', () => {
  const lines = log().map(describe);
  assert.equal(lines[0], 'Hired by krit: fix the tests');
  assert.equal(lines[3], 'Bash pnpm test');
  assert.equal(lines[7], '[Explore] Grep');
  assert.equal(lines[10], 'Bash failed: exit 1');
  assert.equal(lines[12], 'Spent 1.2k tokens on claude-x');
  assert.equal(describe(ev('guard', { status: 'squeeze', tool: 'Bash', args: { command: 'squeeze go test ./...' } })), 'Output cut down: squeeze go test ./...');
  assert.equal(argsLine({ CommandLine: 'ls   -la\n' }), 'ls -la');
  assert.equal(argsLine({ a: 1 }), '{"a":1}');
  assert.equal(argsLine('x'.repeat(200), 10), `${'x'.repeat(9)}…`);
  assert.deepEqual([short(950), short(12_345), short(4_100_000)], ['950', '12k', '4.1M']);
});
