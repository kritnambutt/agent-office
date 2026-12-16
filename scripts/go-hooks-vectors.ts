// Writes internal/workers/testdata/hooks.json: what each provider's hook route (src/server/providers/,
// through workers/lifecycle.ts and workers/inside.ts) makes of runs of hook events, against a worker
// handle that logs every call. The Go office's tests play the same events on its own reducers and
// check they do the same. Run again only if the Node side changes:
//   node --import tsx scripts/go-hooks-vectors.ts
import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { providerAdapter } from '../src/server/providers/index.js';
import type { WorkerHandle } from '../src/server/workers/types.js';
import type { WorkerInfo, WorkerStatus } from '../src/shared/protocol.js';

/** One hook event: its name, its payload (as parsed from the body), and how long after the last one it comes. */
interface Ev {
  event?: string;
  payload: unknown;
  after?: number;
}

interface Case {
  provider: string;
  /** What the worker starts as, over a fresh one starting up. */
  info?: Partial<WorkerInfo>;
  running?: boolean;
  pendingPrompt?: string;
  events: Ev[];
}

const T0 = 1_700_000_000_000;

const base = (provider: string, over: Partial<WorkerInfo> = {}): WorkerInfo => ({
  id: 'w1',
  kind: 'agent',
  provider: provider as WorkerInfo['provider'],
  deskId: 'desk-1',
  name: 'Ada',
  color: '#fff',
  status: 'starting',
  acked: true,
  createdBy: 'kim',
  createdAt: T0 - 60_000,
  cols: 100,
  rows: 30,
  viewers: [],
  viewerIds: [],
  ...over,
});

const claudeTool = (tool: string, input: unknown, more: Record<string, unknown> = {}) => ({ session_id: 's1', tool_name: tool, tool_input: input, ...more });

const cases: Record<string, Case> = {
  'claude-turn': {
    provider: 'claude',
    events: [
      { event: 'SessionStart', payload: { session_id: 's1', transcript_path: '/t/s1.jsonl', source: 'startup' } },
      { event: 'UserPromptSubmit', payload: { session_id: 's1', prompt: '  Fix   the\nlogin bug please, it fails on every single attempt to sign in with a long password' } },
      { event: 'PreToolUse', payload: claudeTool('Read', { file_path: '/src/login.ts' }) },
      { event: 'PostToolUse', payload: claudeTool('Read', { file_path: '/src/login.ts' }, { tool_response: { content: 'x' } }) },
      { event: 'PreToolUse', payload: claudeTool('Bash', { command: 'npm test' }) },
      { event: 'PostToolUseFailure', payload: claudeTool('Bash', { command: 'npm test' }, { error: 'exit 1' }) },
      { event: 'PreToolUse', payload: claudeTool('Bash', { command: 'npm test' }) },
      { event: 'PostToolUse', payload: claudeTool('Bash', { command: 'npm test | tail' }, { tool_response: { stdout: 'Tests: 2 failed, 3 passed', stderr: '' } }) },
      { event: 'PreToolUse', payload: claudeTool('Bash', { command: 'pnpm test' }) },
      { event: 'PostToolUseFailure', payload: claudeTool('Bash', { command: 'pnpm test' }, { error: 'exit 1' }) },
      { event: 'PreToolUse', payload: claudeTool('Bash', { command: 'go test ./...' }) },
      { event: 'PostToolUse', payload: claudeTool('Bash', { command: 'go test ./...' }, { tool_response: { stdout: 'ok', stderr: '' } }) },
      { event: 'PreToolUse', payload: claudeTool('Bash', { command: 'gh pr create --fill' }) },
      { event: 'PostToolUse', payload: claudeTool('Bash', { command: 'gh pr create --fill' }, { tool_response: 'https://github.com/a/b/pull/7' }) },
      { event: 'PermissionRequest', payload: claudeTool('Bash', { command: 'rm -rf build' }) },
      { event: 'Notification', payload: { session_id: 's1', notification_type: 'permission_prompt' } },
      { event: 'PostToolUse', payload: claudeTool('Bash', { command: 'rm -rf build' }) },
      { event: 'Notification', payload: { session_id: 's1', notification_type: 'permission_prompt' }, after: 2000 },
      { event: 'Notification', payload: { session_id: 's1', notification_type: 'permission_prompt' }, after: 6000 },
      { event: 'PostToolUse', payload: claudeTool('Bash', { command: 'ls' }) },
      { event: 'Notification', payload: { session_id: 's1', notification_type: 'idle_prompt' } },
      { event: 'Stop', payload: { session_id: 's1' } },
      { event: 'Notification', payload: { session_id: 's1', notification_type: 'idle_prompt' } },
    ],
  },
  'claude-subagents': {
    provider: 'claude',
    info: { status: 'idle', sessionId: 's1' },
    events: [
      { event: 'UserPromptSubmit', payload: { session_id: 's1', prompt: 'Research it' } },
      { event: 'PreToolUse', payload: claudeTool('Task', { subagent_type: 'Explore', description: 'Find the login code' }) },
      { event: 'PreToolUse', payload: claudeTool('Agent', { prompt: 'Look at the tests and see which fail' }) },
      { event: 'SubagentStart', payload: { session_id: 's1', agent_id: 'a1', agent_type: 'Explore' } },
      { event: 'PreToolUse', payload: { session_id: 's1', agent_id: 'a1', agent_type: 'Explore', tool_name: 'Grep', tool_input: { pattern: 'login' } } },
      { event: 'PostToolUseFailure', payload: { session_id: 's1', agent_id: 'a1', agent_type: 'Explore', tool_name: 'Grep', tool_input: { pattern: 'login' } } },
      { event: 'PreToolUse', payload: { session_id: 's1', agent_id: 'a2', agent_type: 'general-purpose', tool_name: 'Read', tool_input: { file_path: '/a.test.ts' } } },
      { event: 'PreToolUse', payload: { session_id: 's1', agent_id: 'a1', agent_type: 'Explore', tool_name: 'AskUserQuestion', tool_input: {} } },
      { event: 'PermissionRequest', payload: { session_id: 's1', agent_id: 'a1', agent_type: 'Explore', tool_name: 'WebFetch', tool_input: { url: 'https://x.dev' } } },
      { event: 'PostToolUse', payload: { session_id: 's1', agent_id: 'a1', agent_type: 'Explore', tool_name: 'WebFetch' } },
      { event: 'SubagentStop', payload: { session_id: 's1', agent_id: 'a1', agent_type: 'Explore' } },
      { event: 'SubagentStop', payload: { session_id: 's1', agent_id: 'a1', agent_type: 'Explore' } },
      { event: 'SubagentStop', payload: { session_id: 's1', agent_id: 'a2', agent_type: 'general-purpose' } },
      { event: 'Stop', payload: { session_id: 's1' } },
      { event: 'Notification', payload: { session_id: 's1', notification_type: 'idle_prompt' }, after: 21_000 },
      { event: 'SessionStart', payload: { session_id: 's2', source: 'clear' } },
      { event: 'SessionStart', payload: { session_id: 's2', source: 'compact' } },
    ],
  },
  'claude-odd': {
    provider: 'claude',
    info: { status: 'needs_input' },
    events: [
      { event: 'SessionStart', payload: null },
      { event: 'PreToolUse', payload: { tool_name: 'AskUserQuestion', tool_input: {} } },
      { event: 'PreToolUse', payload: { tool_name: 7, tool_input: { command: 42 } } },
      { event: 'PreToolUse', payload: { tool_input: { description: 'a thing' } } },
      { event: 'PreToolUse', payload: { tool_name: 'Bash', tool_input: { command: ['a', 'b'] } } },
      { event: 'PreToolUse', payload: { tool_name: 'Edit', tool_input: { file_path: { x: 1 } } } },
      { event: 'PostToolUseFailure', payload: { tool_name: 'Bash', is_interrupt: true, tool_input: { command: 'npm test' } } },
      { event: 'UserPromptSubmit', payload: { prompt: 5 } },
      { event: 'UserPromptSubmit', payload: 'just text' },
      { event: 'Mystery', payload: {} },
      { event: 'SessionStart', payload: { session_id: '', source: 'clear' } },
    ],
  },
  'claude-booting': {
    provider: 'claude',
    info: { status: 'needs_input' },
    events: [
      { event: 'Notification', payload: { notification_type: 'permission_prompt' } },
      { event: 'SessionStart', payload: { session_id: 's1' } },
    ],
  },
  'codex-turn': {
    provider: 'codex',
    events: [
      { event: 'SessionStart', payload: { session_id: 'c1', source: 'startup', transcript_path: '/r/c1.jsonl' } },
      { event: 'UserPromptSubmit', payload: { session_id: 'c1', prompt: 'Add a flag', turn_id: 't1' } },
      { event: 'PreToolUse', payload: { session_id: 'c1', tool_name: 'shell', tool_use_id: 'u1' } },
      { event: 'PreToolUse', payload: { session_id: 'c1', tool_name: 'apply_patch', tool_use_id: 'u2' } },
      { event: 'PermissionRequest', payload: { session_id: 'c1', tool_name: 'shell' } },
      { event: 'PostToolUse', payload: { session_id: 'c1', tool_name: 'apply_patch', tool_use_id: 'u2' } },
      { event: 'PostToolUse', payload: { session_id: 'c1', tool_name: 'shell', tool_use_id: 'u1' } },
      { event: 'PreToolUse', payload: { session_id: 'c1', tool_name: 'request_user_input', tool_use_id: 'u3' } },
      { event: 'PostToolUse', payload: { session_id: 'c1', tool_name: 'request_user_input', tool_use_id: 'u3' } },
      { event: 'PermissionRequest', payload: { session_id: 'c1', tool_name: 'web' } },
      { event: 'PreToolUse', payload: { session_id: 'c1', tool_name: 'web', tool_use_id: 'u4' } },
      { event: 'PostToolUse', payload: { session_id: 'c1', tool_name: 'web', tool_use_id: 'u4' } },
      { event: 'SubagentStart', payload: { session_id: 'c1', agent_id: 'g1', agent_type: 'worker' } },
      { event: 'PreToolUse', payload: { session_id: 'c1', agent_id: 'g1', tool_name: 'shell' } },
      { event: 'SubagentStop', payload: { session_id: 'c1', agent_id: 'g1' } },
      { event: 'SubagentStart', payload: { session_id: 'c1' } },
      { event: 'PreToolUse', payload: { session_id: 'other', agent_id: 'g2', tool_name: 'shell' } },
      { event: 'Stop', payload: { session_id: 'c1' } },
      { event: 'Interrupt', payload: { session_id: 'c1' } },
      { event: 'UserPromptSubmit', payload: { session_id: 'c2', prompt: 'other session' } },
      { event: 'SessionStart', payload: { session_id: 'c2', source: 'resume', transcript_path: '/r/c2.jsonl' } },
      { event: 'Nope', payload: { session_id: 'c2' } },
      { event: 'Stop', payload: [] },
      { event: 'Stop', payload: { session_id: '   ' } },
    ],
  },
  'cursor-chat': {
    provider: 'cursor',
    events: [
      { event: 'sessionStart', payload: { conversation_id: 'chat-1' } },
      { event: 'beforeSubmitPrompt', payload: { conversation_id: 'chat-1', prompt: 'Rename it' } },
      { event: 'preToolUse', payload: { conversation_id: 'chat-1', tool_name: 'Shell', tool_use_id: 'x' } },
      { event: 'postToolUseFailure', payload: { conversation_id: 'chat-1', tool_name: 'Shell' } },
      { event: 'preToolUse', payload: { conversation_id: 'chat-1', subagent_id: 'k' } },
      { event: 'preToolUse', payload: { conversation_id: 'chat-1', is_background_agent: true } },
      { event: 'stop', payload: { session_id: 'chat-1' } },
      { event: 'beforeSubmitPrompt', payload: { conversation_id: 'chat-2', prompt: 'New chat' } },
      { event: 'stop', payload: { conversation_id: 'bad id!' } },
      { event: 'SessionStart', payload: { conversation_id: 'chat-2' } },
    ],
  },
  'antigravity-turn': {
    provider: 'antigravity',
    events: [
      { event: 'SessionStart', payload: { conversationId: 'g1' } },
      { event: 'PreInvocation', payload: { conversationId: 'g1', invocationNum: 0, lastUserInput: '  Build the page  ' } },
      { event: 'PreInvocation', payload: { conversationId: 'g1', invocationNum: 1, lastUserInput: 'again' } },
      { event: 'PreToolUse', payload: { conversationId: 'g1', toolCall: { id: 'c1', name: 'run_command', args: { CommandLine: 'npm test', toolSummary: '' } } } },
      { event: 'PostToolUse', payload: { conversationId: 'g1', toolCall: { id: 'c1', name: 'run_command', args: { CommandLine: 'npm test' } }, error: 'exit 1' } },
      { event: 'PreToolUse', payload: { conversationId: 'g1', toolCall: { id: 'c2', name: 'invoke_subagent', args: { Role: 'Researcher', Prompt: 'Look around' } } } },
      { event: 'SessionStart', payload: { conversationId: 'sub1', rootConversationId: 'g1' } },
      { event: 'PreInvocation', payload: { conversationId: 'sub1', rootConversationId: 'g1', invocationNum: 0, lastUserInput: 'x' } },
      { event: 'PreToolUse', payload: { conversationId: 'sub1', rootConversationId: 'g1', toolCall: { name: 'view_file', args: { Path: '/a.ts' } } } },
      { event: 'PostToolUse', payload: { conversationId: 'sub1', rootConversationId: 'g1', toolCall: { name: 'view_file', args: { Path: '/a.ts' } }, error: 'nope' } },
      { event: 'Stop', payload: { conversationId: 'sub1', rootConversationId: 'g1' } },
      { event: 'Stop', payload: { conversationId: 'sub2', rootConversationId: 'gX' } },
      { event: 'PreToolUse', payload: { conversationId: 'g1', toolCall: { name: 'search_web', args: { Query: 'go vt' } } } },
      { event: 'PostToolUse', payload: { conversationId: 'g1', toolCall: { name: 'search_web' } } },
      { event: 'Stop', payload: { conversationId: 'g1' } },
      { event: 'PreInvocation', payload: { conversationId: 'g2', invocationNum: 0, lastUserInput: 'Fresh one' } },
      { event: 'PreToolUse', payload: { conversationId: 'g2', toolCall: 'bad' } },
      { event: 'Stop', payload: {} },
    ],
  },
  'grok-turn': {
    provider: 'grok',
    events: [
      { event: 'SessionStart', payload: { sessionId: 'k1', source: 'startup' } },
      { event: 'UserPromptSubmit', payload: { session_id: 'k1', prompt: 'Explain' } },
      { event: 'PreToolUse', payload: { sessionId: 'k1', toolName: 'read_file', toolUseId: 'r1' } },
      { event: 'PreToolUse', payload: { sessionId: 'k1', toolName: 'ask_user_question' } },
      { event: 'PostToolUse', payload: { sessionId: 'k1', toolName: 'ask_user_question' } },
      { event: 'Notification', payload: { sessionId: 'k1', notificationType: 'permission_prompt' }, after: 6000 },
      { event: 'PostToolUse', payload: { sessionId: 'k1', toolName: 'read_file' } },
      { event: 'PreToolUse', payload: { sessionId: 'k1', subagentType: 'x', toolName: 'read_file' } },
      { event: 'StopCancelled', payload: { sessionId: 'k1', reason: 'esc' } },
      { event: 'Notification', payload: { sessionId: 'k1', notificationType: 'idle_prompt' } },
      { event: 'StopFailure', payload: { sessionId: 'k1' } },
      { event: 'PermissionRequest', payload: { sessionId: 'k1' } },
    ],
  },
  'muse-resume': {
    provider: 'muse',
    pendingPrompt: 'carry on with it',
    events: [
      { event: '', payload: { hook_event_name: 'SessionStart', session_id: 'm1', source: 'resume' } },
      { event: 'UserPromptSubmit', payload: { session_id: 'm1', prompt: 'carry on with it' } },
      { event: 'PermissionRequest', payload: { session_id: 'm1', tool: 'bash' } },
      { event: 'PostToolUseFailure', payload: { session_id: 'm1', tool: 'bash' } },
      { event: 'PreToolUse', payload: { session_id: 'm1', parent_session_id: 'p', tool: 'bash' } },
      { event: 'StopFailure', payload: { session_id: 'm1', reason: 'quota' } },
      { event: 'whatever', payload: { hookEventName: 'Stop', session_id: 'm1' } },
    ],
  },
  'opencode-statuses': {
    provider: 'opencode',
    events: [
      { payload: { type: 'session', sessionId: 'o1', status: 'starting' } },
      { payload: { type: 'prompt', sessionId: 'o1', status: 'working', prompt: 'Refactor the parser' } },
      { payload: { type: 'tool', sessionId: 'o1', status: 'working', tool: 'bash' } },
      { payload: { type: 'permission', sessionId: 'o1', status: 'needs_input', detail: 'Run make?' } },
      { payload: { type: 'session', sessionId: 'o1', status: 'working' } },
      { payload: { type: 'usage', sessionId: 'o1', usage: { input: 10, output: 5, cacheRead: 1, cacheWrite: 0, cost: 0.01, calls: 2, costKnown: true } } },
      { payload: { type: 'usage', sessionId: 'other', usage: { input: 10, output: 5, cacheRead: 1, cacheWrite: 0, cost: 0.01, calls: 2 } } },
      { payload: { type: 'usage', sessionId: 'o1', usage: { input: -1 } } },
      { payload: { type: 'error', sessionId: 'o1', status: 'needs_input', detail: 'Rate limited' } },
      { payload: { type: 'session', sessionId: 'o1', status: 'done' } },
      { payload: { type: 'session', sessionId: 'o2', status: 'working' } },
      { payload: { type: 'session', sessionId: 'o2', status: 'starting' } },
      { payload: { type: 'session', sessionId: 'o2', status: 'done' } },
      { payload: { type: 'tool', sessionId: 'o2', status: 'bogus' } },
      { payload: { type: 'tool', sessionId: 'o2', status: 'working', tool: 3 } },
      { payload: 'nope' },
    ],
  },
  'opencode-stopped': {
    provider: 'opencode',
    running: false,
    info: { status: 'working', sessionId: 'o1' },
    events: [{ payload: { type: 'session', sessionId: 'o1', status: 'done' } }],
  },
  'pi-statuses': {
    provider: 'pi',
    info: { status: 'done', sessionId: 'p0' },
    events: [
      { payload: { type: 'session', sessionId: 'p1', status: 'starting' } },
      { payload: { type: 'session', sessionId: 'p1', status: 'starting' } },
      { payload: { type: 'prompt', sessionId: 'p1', status: 'working', prompt: 'Hi there' } },
      { payload: { type: 'tool', sessionId: 'p1', status: 'working', tool: 'bash' } },
      { payload: { type: 'question', sessionId: 'p1', status: 'needs_input' } },
      { payload: { type: 'error', sessionId: 'p1', status: 'working' } },
      { payload: { type: 'session', sessionId: 'p1', status: 'done' } },
      { payload: { type: 'tool', sessionId: 'p1', status: 'working', tool: 'a\u0007b' } },
      { payload: { type: 'tool', sessionId: 'p1', status: 'working', tool: 'x​z' } },
      { payload: { type: 'session', sessionId: 'bad id', status: 'done' } },
      { payload: { type: 'permission', sessionId: 'p1', status: 'done' } },
      { payload: { type: 'session', sessionId: 'p1', status: 'starting' } },
    ],
  },
};

const out: Record<string, unknown> = {};
for (const [name, c] of Object.entries(cases)) {
  const adapter = providerAdapter(c.provider)!;
  let now = T0;
  Date.now = () => now;
  const info = base(c.provider, c.info);
  const state = adapter.createState?.();
  const log: unknown[] = [];
  const h: WorkerHandle<any> = {
    info,
    state,
    running: c.running ?? true,
    bootBlocked: false,
    leftNeedsInputAt: 0,
    failStreak: 0,
    tracker: { files: {}, since: { input: 0, output: 0, cacheWrite: 0, cacheRead: 0, cost: 0, calls: 0 } },
    pendingPrompt: c.pendingPrompt,
    setStatus(s: WorkerStatus) {
      log.push(['setStatus', s]);
      if (info.status === s) return;
      if (info.status === 'needs_input') h.leftNeedsInputAt = now;
      info.status = s;
      if (s !== 'working' && s !== 'needs_input') info.action = undefined;
    },
    emit: () => log.push(['emit']),
    persist: () => log.push(['persist']),
    notePrompt: (p) => log.push(['notePrompt', p]),
    noteTool: (t) => log.push(['noteTool', t]),
    notePr: (command, output) => log.push(['notePr', command ?? null, output]),
    clearTask: () => log.push(['clearTask']),
    scheduleScan: () => log.push(['scheduleScan']),
    prompt: (t) => (log.push(['prompt', t]), undefined),
  };
  const steps: unknown[] = [];
  for (const ev of c.events) {
    now += ev.after ?? 1000;
    log.length = 0;
    const ok = adapter.hook!.handle(h, ev.event ?? '', ev.payload);
    steps.push({
      ok,
      log: [...log],
      info: JSON.parse(JSON.stringify(info)),
      handle: { bootBlocked: h.bootBlocked, leftNeedsInputAt: h.leftNeedsInputAt, failStreak: h.failStreak, transcript: h.tracker.transcript ?? '', pendingPrompt: h.pendingPrompt ?? '' },
      state: snapshot(state),
    });
  }
  out[name] = { provider: c.provider, running: c.running ?? true, pendingPrompt: c.pendingPrompt ?? '', info: base(c.provider, c.info), t0: T0, events: c.events.map((e) => ({ event: e.event ?? '', payload: e.payload, after: e.after ?? 1000 })), steps };
}

/** A provider's own state, as plain JSON (Codex's usage reader left out). */
function snapshot(state: any): unknown {
  if (!state) return null;
  if (state.tools instanceof Map) {
    return { transcript: state.transcript ?? '', tools: [...state.tools.entries()], pending: [...state.pending].sort(), permissionUnknown: !!state.permissionUnknown };
  }
  return { error: !!state.error };
}

const dir = path.join('internal', 'workers', 'testdata');
mkdirSync(dir, { recursive: true });
writeFileSync(path.join(dir, 'hooks.json'), JSON.stringify(out, null, 1) + '\n');
console.log(`wrote ${Object.keys(out).length} cases to ${dir}/hooks.json`);
