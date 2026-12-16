// A fake ACP agent: speaks ACP v1 over stdio the way the shipped `dsh --profile acp` does, so the
// DSH tests (tests/dsh.test.ts, internal/dsh) need no DSH install. Sessions survive the process
// (DSH_FAKE_SESSIONS): that is how a restart resumes one.
import { createInterface } from 'node:readline';
import { appendFileSync, readFileSync, existsSync } from 'node:fs';

const out = (m) => process.stdout.write(JSON.stringify(m) + '\n');
const log = process.env.DSH_FAKE_LOG;
const sessionsFile = process.env.DSH_FAKE_SESSIONS;
/** A fake agent never takes the suite down with it: a bad log path is not a protocol error. */
const append = (file, text) => { try { if (file) appendFileSync(file, text); } catch { /* ignore */ } };
append(log, JSON.stringify({
  argv: process.argv.slice(2),
  cwd: process.cwd(),
  profile: process.env.AGENT_OFFICE_DSH_PROFILE,
  workerId: process.env.AGENT_OFFICE_WORKER_ID,
}) + '\n');

const readSessions = () => {
  if (!sessionsFile || !existsSync(sessionsFile)) return [];
  try { return readFileSync(sessionsFile, 'utf8').split('\n').filter(Boolean); } catch { return []; }
};
const remember = (id) => append(sessionsFile, id + '\n');

let modelValue = '["fake-provider","fake-flash"]';
let effort = 'high';
const modelValues = ['["fake-provider","fake-flash"]', '["fake-provider","fake-pro"]'];
const effortValues = ['off', 'low', 'high', 'max'];
// The shape dsh 0.1.7-rc.2 really sends: route tuples, grouped by provider.
const configOptions = () => [
  {
    id: 'model',
    name: 'Model',
    category: 'model',
    type: 'select',
    currentValue: modelValue,
    options: [{ group: 'fake-provider', name: 'Fake', options: [{ value: modelValues[0], name: 'fake-flash' }, { value: modelValues[1], name: 'Fake Pro' }] }],
  },
  {
    id: 'reasoning_effort',
    name: 'Reasoning effort',
    category: 'thought_level',
    type: 'select',
    currentValue: effort,
    options: effortValues.map((value) => ({ value, name: value })),
  },
];

let agentRequestId = 500;
let pendingPrompt = null;
let pendingPermission = null;

createInterface({ input: process.stdin }).on('line', (line) => {
  const text = line.trim();
  if (!text) return;
  let msg;
  try { msg = JSON.parse(text); } catch { return; }

  // The client answering something we asked (a permission request).
  if (msg.method === undefined && msg.id !== undefined) {
    if (!pendingPermission || msg.id !== pendingPermission.id) return;
    const answer = process.env.DSH_FAKE_ANSWER;
    if (answer) append(answer, JSON.stringify(msg.result) + '\n');
    const cancelled = msg.result?.outcome?.outcome === 'cancelled';
    const promptId = pendingPermission.promptId;
    pendingPermission = null;
    out({ jsonrpc: '2.0', method: 'session/update', params: { sessionId: 'sess-1', update: { sessionUpdate: 'tool_call_update', toolCallId: 't1', title: 'Run tests', status: cancelled ? 'failed' : 'completed' } } });
    out({ jsonrpc: '2.0', method: 'session/update', params: { sessionId: 'sess-1', update: { sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: 'ng' } } } });
    out({ jsonrpc: '2.0', id: promptId, result: { stopReason: cancelled ? 'cancelled' : 'end_turn' } });
    pendingPrompt = null;
    return;
  }

  if (msg.method === 'initialize') {
    return out({ jsonrpc: '2.0', id: msg.id, result: { protocolVersion: 1, agentCapabilities: { sessionCapabilities: { list: {}, resume: {}, close: {} } }, authMethods: [], agentInfo: { name: 'fake-dsh', version: '0' } } });
  }
  if (msg.method === 'session/new') {
    const id = 'sess-' + (readSessions().length + 1);
    remember(id);
    return out({ jsonrpc: '2.0', id: msg.id, result: { sessionId: id, configOptions: configOptions() } });
  }
  if (msg.method === 'session/list') {
    return out({ jsonrpc: '2.0', id: msg.id, result: { sessions: readSessions().slice().reverse().map((id) => ({ sessionId: id, cwd: msg.params.cwd, title: 'fake' })) } });
  }
  if (msg.method === 'session/resume') {
    const known = readSessions().includes(msg.params.sessionId);
    if (process.env.DSH_FAKE_RESUME_FAILS === '1' || !known) {
      return out({ jsonrpc: '2.0', id: msg.id, error: { code: -32602, message: 'unknown session' } });
    }
    if (log) append(log, JSON.stringify({ resumed: msg.params.sessionId }) + '\n');
    return out({ jsonrpc: '2.0', id: msg.id, result: { configOptions: configOptions() } });
  }
  if (msg.method === 'session/set_config_option') {
    const { configId, value } = msg.params;
    if (configId === 'model' && modelValues.includes(value)) modelValue = value;
    else if (configId === 'reasoning_effort' && effortValues.includes(value)) effort = value;
    else return out({ jsonrpc: '2.0', id: msg.id, error: { code: -32602, message: 'unknown ' + configId } });
    return out({ jsonrpc: '2.0', id: msg.id, result: { configOptions: configOptions() } });
  }
  if (msg.method === 'session/close') {
    out({ jsonrpc: '2.0', id: msg.id, result: {} });
    setTimeout(() => process.exit(0), 10);
    return;
  }
  if (msg.method === 'session/cancel') {
    if (pendingPrompt !== null) {
      out({ jsonrpc: '2.0', id: pendingPrompt, result: { stopReason: 'cancelled' } });
      pendingPrompt = null;
    }
    return;
  }
  if (msg.method === 'session/prompt') {
    const sessionId = msg.params.sessionId;
    pendingPrompt = msg.id;
    const update = (u) => out({ jsonrpc: '2.0', method: 'session/update', params: { sessionId, update: u } });
    update({ sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: 'po' } });
    update({ sessionUpdate: 'agent_thought_chunk', content: { type: 'text', text: 'weighing it up' } });
    update({ sessionUpdate: 'tool_call', toolCallId: 't1', title: 'Run tests', kind: 'execute', status: 'pending', rawInput: { command: 'npm test' } });
    update({ sessionUpdate: 'usage_update', used: 1234, size: 200000, ...(process.env.DSH_FAKE_NO_COST === '1' ? {} : { cost: { amount: 0.02, currency: 'USD' } }) });
    if (process.env.DSH_FAKE_NO_SETTLE === '1') return;
    if (process.env.DSH_FAKE_NO_PERMISSION === '1') {
      update({ sessionUpdate: 'agent_message_chunk', content: { type: 'text', text: 'ng' } });
      out({ jsonrpc: '2.0', id: msg.id, result: { stopReason: 'end_turn' } });
      pendingPrompt = null;
      return;
    }
    pendingPermission = { id: agentRequestId++, promptId: msg.id };
    out({
      jsonrpc: '2.0',
      id: pendingPermission.id,
      method: 'session/request_permission',
      params: {
        sessionId,
        toolCall: { toolCallId: 't1', title: 'Run tests', kind: 'execute', status: 'pending' },
        options: process.env.DSH_FAKE_NO_REJECT === '1'
          ? [{ optionId: 'allow-once', name: 'Allow once', kind: 'allow_once' }]
          : process.env.DSH_FAKE_ALWAYS_ONLY === '1'
          ? [{ optionId: 'allow-always', name: 'Always allow', kind: 'allow_always' }, { optionId: 'reject-once', name: 'Reject', kind: 'reject_once' }]
          : [{ optionId: 'allow-once', name: 'Allow once', kind: 'allow_once' }, { optionId: 'reject-once', name: 'Reject', kind: 'reject_once' }],
      },
    });
    return;
  }
});
