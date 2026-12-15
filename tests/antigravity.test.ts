import test from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync, mkdirSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { addAntigravityHooks, antigravityHookSpec, normalizeAntigravityHook, removeAntigravityHooks, writeAntigravityHook } from '../src/server/antigravity.js';

const root = { conversationId: 'root-1', rootConversationId: 'root-1' };

test('reads agy hook payloads: a prompt, a tool call, a spawned subagent and a subagent\'s own events', () => {
  assert.deepEqual(normalizeAntigravityHook('PreInvocation', { ...root, invocationNum: 0, lastUserInput: ' fix it ' }), { sessionId: 'root-1', event: 'UserPromptSubmit', prompt: 'fix it' });
  assert.equal(normalizeAntigravityHook('PreInvocation', { ...root, invocationNum: 3 }), undefined);
  const call = normalizeAntigravityHook('PreToolUse', { ...root, toolCall: { id: 'c1', name: 'run_command', args: { CommandLine: 'npm test', toolSummary: 'Run the tests' } } });
  assert.deepEqual([call?.event, call?.detail, call?.command, call?.toolUseId, call?.subagent], ['PreToolUse', 'run_command: Run the tests', 'npm test', 'c1', undefined]);
  assert.equal(normalizeAntigravityHook('PostToolUse', { ...root, error: 'exit status 1', toolCall: { name: 'run_command' } })?.event, 'PostToolUseFailure');
  assert.deepEqual(normalizeAntigravityHook('PreToolUse', { ...root, toolCall: { name: 'invoke_subagent', args: { Role: 'File Reader', TypeName: 'research', Prompt: 'Read note.txt' } } })?.spawn, { type: 'File Reader', task: 'Read note.txt' });
  assert.deepEqual(normalizeAntigravityHook('Stop', { conversationId: 'child-1', rootConversationId: 'root-1' }), { sessionId: 'root-1', event: 'Stop', subagent: 'child-1' });
  assert.equal(normalizeAntigravityHook('Stop', {}), undefined);
  assert.equal(normalizeAntigravityHook('Unknown', root), undefined);
});

test('the hook goes in the folder\'s hooks.json next to the project\'s own, and comes out with the last worker', (t) => {
  const dir = mkdtempSync(path.join(tmpdir(), 'ao-agy-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const file = path.join(dir, '.agents', 'hooks.json');
  assert.equal(addAntigravityHooks(dir, 'w1'), true);
  assert.equal(addAntigravityHooks(dir, 'w2'), true);
  assert.deepEqual(JSON.parse(readFileSync(file, 'utf8')), { 'agent-office': antigravityHookSpec() });
  removeAntigravityHooks(dir, 'w1');
  assert.equal(existsSync(file), true);
  removeAntigravityHooks(dir, 'w2');
  assert.equal(existsSync(path.join(dir, '.agents')), false);
  // A project with hooks of its own keeps them.
  mkdirSync(path.join(dir, '.agents'));
  writeFileSync(file, JSON.stringify({ lint: { Stop: [{ command: './lint.sh' }] } }));
  addAntigravityHooks(dir, 'w1');
  assert.deepEqual(Object.keys(JSON.parse(readFileSync(file, 'utf8'))), ['lint', 'agent-office']);
  removeAntigravityHooks(dir, 'w1');
  assert.deepEqual(JSON.parse(readFileSync(file, 'utf8')), { lint: { Stop: [{ command: './lint.sh' }] } });
  // One it can't read is left alone.
  writeFileSync(file, '{ not json');
  assert.equal(addAntigravityHooks(dir, 'w1'), false);
  assert.equal(readFileSync(file, 'utf8'), '{ not json');
});

test('the hook commands decide nothing: silent before a tool call, {} otherwise, in the office or out of it', (t) => {
  const dir = mkdtempSync(path.join(tmpdir(), 'ao-agy-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const hook = writeAntigravityHook(dir);
  const spec = antigravityHookSpec() as Record<string, any[]>;
  const run = (command: string, env: Record<string, string>) => execFileSync('sh', ['-c', command], { input: '{}', env: { PATH: process.env.PATH ?? '', ...env }, encoding: 'utf8' });
  const inOffice = { AGENT_OFFICE_AGY_HOOK: hook, AGENT_OFFICE_NODE: process.execPath };
  for (const env of [{}, inOffice]) {
    assert.equal(run(spec.PreToolUse[0].hooks[0].command, env), '');
    assert.equal(run(spec.Stop[0].command, env).trim(), '{}');
  }
});
