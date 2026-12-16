// What the building overview knows of each worker (server/insight.ts): its tool calls by tool, the
// stretches of its work, and the subagents it spawned, the ones gone from behind its desk included.
import test from 'node:test';
import assert from 'node:assert/strict';
import { Insight, MAX_STEPS, MAX_TOOLS, toolName } from '../src/server/insight.js';
import { noteInside, subagentStarted, subagentStopped, subagentTool } from '../src/server/workers/inside.js';
import { agentShown, AGENT_LINGER_MS, type WorkerInfo } from '../src/shared/protocol.js';

function worker(over: Partial<WorkerInfo> = {}): WorkerInfo {
  return { id: 'w1', kind: 'agent', deskId: 'desk-1', name: 'Ada', color: '#f00', status: 'idle', acked: true, createdBy: 'me', createdAt: 0, cols: 80, rows: 24, viewers: [], viewerIds: [], ...over };
}

test('a feed line names its tool, whatever the provider puts after it', () => {
  assert.equal(toolName('Bash: pnpm test'), 'Bash');
  assert.equal(toolName('Read: src/a.ts ✗'), 'Read');
  assert.equal(toolName('view_file'), 'view_file');
  assert.equal(toolName('mcp__github__create_issue: fix it'), 'mcp__github__create_issue');
  assert.equal(toolName('Running the tests now'), 'Running');
  assert.equal(toolName(''), 'tool');
});

test('tool calls are counted once each, by tool, and a failed one counts as a failure', () => {
  const insight = new Insight();
  const w = worker({ status: 'working' });
  noteInside(w, 'tool', 'Read: a.ts');
  noteInside(w, 'tool', 'Bash: pnpm test');
  insight.onWorker(w);
  noteInside(w, 'tool', 'Bash: pnpm test ✗', { ok: false });
  noteInside(w, 'tool', 'Read: b.ts');
  noteInside(w, 'hook', 'PostToolUse · format.sh');
  insight.onWorker(w);
  // Told again with nothing new: nothing is counted twice.
  insight.onWorker(w);
  const got = insight.of(w);
  assert.deepEqual(got.tools, [['Read', 2], ['Bash', 1]]);
  assert.equal(got.toolCalls, 3);
  assert.equal(got.failed, 1);
  assert.equal(got.hooks, 1);
});

test('the tools past the most called ones are added up as "other"', () => {
  const insight = new Insight();
  const w = worker({ status: 'working' });
  for (let i = 0; i < MAX_TOOLS + 3; i++) {
    noteInside(w, 'tool', `tool${String(i).padStart(2, '0')}: x`);
    insight.onWorker(w);
  }
  const { tools } = insight.of(w);
  assert.equal(tools.length, MAX_TOOLS + 1);
  assert.deepEqual(tools[tools.length - 1], ['other', 3]);
});

test('its work is a trail of steps: the prompt, then what each stretch of tool calls was', () => {
  const insight = new Insight();
  const w = worker({ status: 'starting' });
  insight.onWorker(w, 2000);
  Object.assign(w, { status: 'working', activity: 'Fix the login redirect' });
  insight.onWorker(w, 4000);
  for (const [text, action] of [['Read: a.ts', 'read'], ['Grep: redirect', 'read'], ['Edit: a.ts', 'edit'], ['Bash: pnpm test', 'test']] as const) {
    noteInside(w, 'tool', text);
    Object.assign(w, { activity: text, action });
    insight.onWorker(w, 6000);
  }
  Object.assign(w, { status: 'needs_input', activity: 'Bash: git push' });
  insight.onWorker(w, 8000);
  // Answered: back to work is no new turn.
  Object.assign(w, { status: 'working' });
  insight.onWorker(w, 10000);
  Object.assign(w, { status: 'done', action: undefined, acked: false, task: { name: 'Fix Login', summary: 'Redirect fixed' } });
  insight.onWorker(w, 12000);
  const got = insight.of(w);
  assert.deepEqual(got.steps.map((s) => s.phase), ['start', 'prompt', 'read', 'edit', 'test', 'ask', 'test', 'done']);
  assert.deepEqual(got.steps.map((s) => s.tools), [0, 0, 2, 1, 1, 0, 0, 0]);
  assert.equal(got.steps[1].text, 'Fix the login redirect');
  assert.equal(got.steps[7].text, 'Redirect fixed');
  assert.equal(got.turns, 1);
  // The next prompt is a new turn.
  Object.assign(w, { status: 'working', activity: 'Now add a test' });
  insight.onWorker(w, 14000);
  assert.equal(insight.of(w).turns, 2);
  assert.equal(insight.of(w).steps.at(-1)?.phase, 'prompt');
});

test('starting up or sitting idle for only a blink is no step of the trail', () => {
  const insight = new Insight();
  const w = worker({ status: 'starting' });
  insight.onWorker(w, 1000);
  Object.assign(w, { status: 'idle' });
  insight.onWorker(w, 1200);
  Object.assign(w, { status: 'working', activity: 'Ship it' });
  insight.onWorker(w, 1900);
  assert.deepEqual(insight.of(w).steps.map((s) => s.phase), ['prompt']);
});

test('a tool the office has no act for is still a step of work, and a pull request is one of its own', () => {
  const insight = new Insight();
  const w = worker({ status: 'working', activity: 'Ship it' });
  insight.onWorker(w, 1);
  noteInside(w, 'tool', 'Bash: git push');
  Object.assign(w, { activity: 'Bash: git push' });
  insight.onWorker(w, 2);
  Object.assign(w, { status: 'done', pr: { number: 12, url: 'https://example.test/pull/12' } });
  insight.onWorker(w, 3);
  insight.onWorker(w, 4);
  assert.deepEqual(insight.of(w).steps.map((s) => [s.phase, s.text]), [['prompt', 'Ship it'], ['work', 'Bash: git push'], ['done', undefined], ['pr', 'PR #12']]);
});

test('only the latest steps are kept', () => {
  const insight = new Insight();
  const w = worker();
  for (let i = 0; i < MAX_STEPS * 3; i++) {
    w.status = i % 2 ? 'done' : 'working';
    insight.onWorker(w, i);
  }
  assert.equal(insight.of(w).steps.length, MAX_STEPS);
});

test('every subagent it spawned is remembered, after it has gone from behind the desk too', () => {
  const insight = new Insight();
  const w = worker({ status: 'working' });
  insight.onWorker(w, 0);
  subagentStarted(w, 'a1', 'Explore', 'Find the routes', 100);
  subagentStarted(w, 'a2', 'general-purpose', 'Write the tests', 100);
  subagentTool(w, 'a1', 'Explore', 'Grep: router', 200);
  insight.onWorker(w, 200);
  subagentStopped(w, 'a1', 300);
  insight.onWorker(w, 300);
  let got = insight.of(w);
  assert.equal(got.spawned, 2);
  assert.deepEqual(got.agents.map((a) => [a.id, a.status, a.tools, a.turn]), [['a1', 'done', 1, 1], ['a2', 'working', 0, 1]]);
  assert.equal(got.agents[0].endedAt, 300);
  // Its subagents' tool calls are its own too.
  assert.deepEqual(got.tools, [['Grep', 1]]);
  // Gone from the worker (lingered out, or its session started over): done, and still on the list.
  w.subagents = undefined;
  insight.onWorker(w, 900);
  got = insight.of(w);
  assert.deepEqual(got.agents.map((a) => [a.id, a.status, a.endedAt]), [['a1', 'done', 300], ['a2', 'done', 900]]);
  assert.equal(got.spawned, 2);
});

test('a finished subagent stays in view for a moment, and until its parent\'s finished turn is looked at', () => {
  const insight = new Insight();
  const w = worker({ status: 'working' });
  insight.onWorker(w, 0);
  subagentStarted(w, 'a1', 'Explore', undefined, 100);
  insight.onWorker(w, 100);
  subagentStopped(w, 'a1', 1000);
  insight.onWorker(w, 1000);
  const shown = (now: number) => {
    const parent = { info: w, insight: insight.of(w) };
    return agentShown(parent.insight.agents[0], parent, now);
  };
  assert.equal(shown(1000 + AGENT_LINGER_MS - 1), true);
  // Its parent is still at it: gone once it has lingered.
  assert.equal(shown(1000 + AGENT_LINGER_MS + 1), false);
  // Its parent's turn is done and nobody has looked: it waits with it.
  Object.assign(w, { status: 'done', acked: false });
  insight.onWorker(w, 2000);
  assert.equal(shown(1_000_000), true);
  w.acked = true;
  insight.onWorker(w, 3000);
  assert.equal(shown(1_000_000), false);
  // The next turn's work waiting says nothing for the last turn's subagents.
  Object.assign(w, { status: 'working' });
  insight.onWorker(w, 4000);
  Object.assign(w, { status: 'done', acked: false });
  insight.onWorker(w, 5000);
  assert.equal(shown(1_000_000), false);
});

test('a worker sent home is forgotten', () => {
  const insight = new Insight();
  const w = worker({ status: 'working' });
  noteInside(w, 'tool', 'Read: a.ts');
  insight.onWorker(w);
  insight.onWorkerGone(w.id);
  assert.equal(insight.of(w).toolCalls, 0);
  assert.deepEqual(insight.view([w])[0].insight.steps, []);
});
