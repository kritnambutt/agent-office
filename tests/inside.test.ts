import test from 'node:test';
import assert from 'node:assert/strict';
import type { WorkerInfo } from '../src/shared/protocol.js';
import { LINGER_MS, MAX_FEED, clearInside, hookFromTranscript, noteInside, subagentAsked, subagentStarted, subagentStopped, subagentTool } from '../src/server/workers/inside.js';

const worker = () => ({ id: 'w1' }) as WorkerInfo;

test('a subagent takes the task its parent asked one of its type for, counts its tools, and lingers once done', () => {
  const info = worker();
  subagentAsked(info, 'Explore', 'Find the login code');
  subagentAsked(info, 'general-purpose', 'Write the tests');
  subagentStarted(info, 'a2', 'general-purpose', undefined, 1000);
  subagentStarted(info, 'a1', 'Explore', undefined, 1000);
  assert.deepEqual(info.subagents?.map((s) => [s.id, s.task]), [['a2', 'Write the tests'], ['a1', 'Find the login code']]);
  subagentTool(info, 'a1', 'Explore', 'Grep: login', 1100);
  subagentTool(info, 'a1', 'Explore', 'Read: src/login.ts', 1200);
  assert.deepEqual([info.subagents![1].tools, info.subagents![1].activity], [2, 'Read: src/login.ts']);
  subagentStopped(info, 'a1', 2000);
  assert.equal(info.subagents![1].status, 'done');
  // Still there while it lingers; gone at the next thing to happen after that.
  subagentTool(info, 'a2', 'general-purpose', 'Bash: npm test', 2000 + LINGER_MS - 1);
  assert.equal(info.subagents?.length, 2);
  subagentStopped(info, 'a2', 2000 + LINGER_MS);
  assert.deepEqual(info.subagents?.map((s) => s.id), ['a2']);
  clearInside(info);
  assert.equal(info.subagents, undefined);
});

test('a tool call from a subagent the office never saw start takes it on', () => {
  const info = worker();
  subagentTool(info, 'x', 'explorer', 'Bash');
  assert.deepEqual(info.subagents?.map((s) => [s.id, s.type, s.status, s.tools]), [['x', 'explorer', 'working', 1]]);
});

test('the feed keeps only its latest lines', () => {
  const info = worker();
  for (let i = 0; i < MAX_FEED + 5; i++) noteInside(info, 'tool', `tool ${i}`);
  assert.equal(info.feed?.length, MAX_FEED);
  assert.equal(info.feed?.at(-1)?.text, `tool ${MAX_FEED + 4}`);
});

test('reads the hooks a Claude Code transcript logs, but not the office\'s own', () => {
  const line = (attachment: object) => ({ type: 'attachment', timestamp: '2026-12-15T18:29:29.048Z', attachment });
  assert.deepEqual(hookFromTranscript(line({ type: 'hook_success', hookName: 'Stop', hookEvent: 'Stop', exitCode: 0, command: '/repo/scripts/verify.sh' })), { text: 'Stop · verify.sh', ok: true, at: Date.parse('2026-12-15T18:29:29.048Z') });
  assert.deepEqual(hookFromTranscript(line({ type: 'hook_blocking_error', hookName: 'PreToolUse:Bash', command: 'command hook' }))?.text, 'PreToolUse:Bash ✗');
  assert.equal(hookFromTranscript(line({ type: 'hook_success', hookName: 'PreToolUse:Bash', command: 'curl "$AGENT_OFFICE_HOOK_URL/hooks/claude"' })), undefined);
  assert.equal(hookFromTranscript(line({ type: 'hook_additional_context', hookName: 'SessionStart' })), undefined);
  assert.equal(hookFromTranscript({ type: 'assistant' }), undefined);
});
