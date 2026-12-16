// Writes internal/providers/testdata/node.json: what the Node office's provider adapters put on each
// agent's command line, the hook files they write, and what their .cjs hook helpers send the office
// for a given hook input. The Go office's tests check its own adapters and `agent-office hook` do the
// same. Paths are written as <data>, <cwd> and <exe>, and a .cjs helper as the Go office's
// `'hook' '<provider>'`. Run again only if the Node side's providers change:
//   node --import tsx scripts/go-provider-vectors.ts
import { spawn } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync, existsSync } from 'node:fs';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { PROVIDERS } from '../src/server/providers/index.js';
import { writeAntigravityHook } from '../src/server/antigravity.js';
import { writeCodexHook } from '../src/server/codex.js';
import { writeCursorHook } from '../src/server/cursor.js';
import { writeGrokHook } from '../src/server/grok.js';
import { writeMuseHook } from '../src/server/muse.js';

const root = mkdtempSync(path.join(tmpdir(), 'ao-provider-vectors-'));
const dataDir = path.join(root, 'data');
const cwd = path.join(root, 'cwd');
mkdirSync(dataDir, { recursive: true });
mkdirSync(cwd, { recursive: true });
// Neither the person's Grok sign-in nor their Muse settings are looked at.
process.env.GROK_HOME = path.join(root, 'no-grok');
process.env.XDG_CONFIG_HOME = path.join(root, 'no-xdg');

/** A path or command as the Go office would have it. */
function norm(text: string): string {
  return text
    .replaceAll(dataDir, '<data>')
    .replaceAll(cwd, '<cwd>')
    .replaceAll(process.execPath, '<exe>')
    .replace(/'<data>\/agent-office-(\w+)-hook\.cjs'/g, "'hook' '$1'")
    .replace(/'<data>\/hook\.cjs' (\w+)/g, "'hook' 'claude' '$1'");
}
const normAll = (list: string[]) => list.map(norm);
function normEnv(env: Record<string, string> | undefined) {
  if (!env) return undefined;
  return Object.fromEntries(Object.entries(env).map(([k, v]) => [k, norm(v)]));
}

try {
  const setups: Record<string, unknown> = {};
  for (const [id, p] of Object.entries(PROVIDERS)) setups[id] = p.prepare?.({ dataDir, dshProfile: 'acp' });

  // ---- the files prepare writes
  const files: Record<string, string> = {};
  for (const f of ['claude-hooks.json', 'grok-home/hooks/agent-office.json', 'muse-home/config/muse/settings.json']) {
    files[f] = norm(readFileSync(path.join(dataDir, f), 'utf8'));
  }

  // ---- command lines
  interface Case { name: string; provider: string; args: string[]; info: Record<string, unknown>; prompt?: string; resume?: string; station?: string; env?: Record<string, string> }
  const noise = ['--keep', '--model', 'office-wide', '-m', 'x', '--model=y', '--effort', 'low', '--', 'after'];
  const cases: Case[] = [];
  for (const provider of ['claude', 'codex', 'antigravity', 'cursor', 'grok', 'muse', 'opencode', 'pi', 'gemini', 'custom']) {
    cases.push({ name: 'fresh', provider, args: [...noise], info: { model: 'm-1', effort: 'high', sessionId: 'sess-1' }, prompt: '- fix login' });
    cases.push({ name: 'bare', provider, args: [], info: {} });
    cases.push({ name: 'resume', provider, args: ['--resume', 'old', '--continue', '-c', 'resume', 'z', '--session-id=q'], info: { model: 'm-1', effort: 'low', sessionId: 'sess-2' }, prompt: '@file please', resume: 'sess-2' });
  }
  cases.push({ name: 'queue', provider: 'claude', args: [], info: {}, prompt: 'go', station: 'queue' });
  cases.push({ name: 'qualified', provider: 'pi', args: ['--provider', 'x', '--thinking=low'], info: { model: 'openai/gpt-x', effort: 'max' } });
  cases.push({ name: 'config', provider: 'opencode', args: [], info: { model: 'a/b' }, env: { OPENCODE_CONFIG_CONTENT: '{"theme":"x","plugin":["p"],"z":1}' } });
  cases.push({ name: 'badconfig', provider: 'opencode', args: [], info: {}, env: { OPENCODE_CONFIG_CONTENT: '{"plugin":"p"}' } });

  const launches = cases.map((c) => {
    const adapter = PROVIDERS[c.provider as keyof typeof PROVIDERS];
    const info = { id: `w-${c.provider}`, ...c.info };
    const h: any = { info, state: adapter.createState?.() };
    const given = !!info.sessionId;
    const plan = adapter.launch({ h, args: [...c.args], prompt: c.prompt, resumeSessionId: c.resume, station: c.station as any, cwd, setup: setups[c.provider] });
    let finished: Record<string, string> | undefined;
    let finishError: string | undefined;
    if (plan.finishEnv) {
      finished = { ...c.env };
      try {
        plan.finishEnv(finished);
      } catch (err) {
        finishError = (err as Error).message;
        finished = undefined;
      }
    }
    // A session id it picks itself (Grok's) is random.
    if (!given && info.sessionId) {
      const picked = info.sessionId as string;
      plan.args = plan.args.map((a) => (a === picked ? '<uuid>' : a));
      info.sessionId = '<uuid>';
    }
    const out: Record<string, unknown> = { ...c, id: info.id, plan: { args: normAll(plan.args), env: normEnv(plan.env), rotateToken: !!plan.rotateToken, pendingPrompt: h.pendingPrompt, finishEnv: normEnv(finished), finishError, sessionId: info.sessionId } };
    adapter.exited?.(h, cwd);
    return out;
  });

  // ---- hooks.json in a worker's folder, alone and next to the project's own
  const folders: Record<string, unknown>[] = [];
  const snap = (rel: string) => (existsSync(path.join(cwd, rel)) ? norm(readFileSync(path.join(cwd, rel), 'utf8')) : null);
  for (const [provider, rel] of [['antigravity', '.agents/hooks.json'], ['cursor', '.cursor/hooks.json']] as const) {
    for (const own of [undefined, provider === 'cursor' ? '{\n\t"version": 1,\n\t"hooks": {\n\t\t"stop": [{ "command": "say done" }]\n\t}\n}' : '{"mine":{"Stop":[]},"x":2}']) {
      rmSync(path.join(cwd, path.dirname(rel)), { recursive: true, force: true });
      if (own !== undefined) {
        mkdirSync(path.join(cwd, path.dirname(rel)), { recursive: true });
        writeFileSync(path.join(cwd, rel), own);
      }
      const adapter = PROVIDERS[provider];
      const one: any = { info: { id: 'one' } };
      const two: any = { info: { id: 'two' } };
      adapter.launch({ h: one, args: [], cwd, setup: setups[provider] });
      const first = snap(rel);
      adapter.launch({ h: two, args: [], cwd, setup: setups[provider] });
      const both = snap(rel);
      adapter.exited!(one, cwd);
      const left = snap(rel);
      adapter.exited!(two, cwd);
      folders.push({ provider, own: own ?? null, first, both, left, after: snap(rel) });
    }
  }

  // ---- the hook helpers
  const helpers: Record<string, string> = {
    codex: writeCodexHook(dataDir),
    antigravity: writeAntigravityHook(dataDir),
    cursor: writeCursorHook(dataDir),
    grok: writeGrokHook(dataDir),
    muse: writeMuseHook(dataDir),
  };
  let status = 200;
  let posted: { url: string; auth?: string; body: unknown } | undefined;
  const server = createServer((req, res) => {
    let body = '';
    req.on('data', (c) => (body += c));
    req.on('end', () => {
      posted = { url: req.url ?? '', auth: req.headers.authorization, body: JSON.parse(body) };
      res.statusCode = status;
      res.end('{}');
    });
  });
  await new Promise<void>((r) => server.listen(0, '127.0.0.1', r));
  const port = (server.address() as { port: number }).port;
  const run = (file: string, argv: string[], stdin: string, env: Record<string, string>) =>
    new Promise<string>((resolve) => {
      const child = spawn(process.execPath, [file, ...argv], { env: { PATH: process.env.PATH ?? '', ...env }, stdio: ['pipe', 'pipe', 'ignore'] });
      let out = '';
      child.stdout.on('data', (c) => (out += c));
      child.on('close', () => resolve(out));
      child.stdin.end(stdin);
    });
  const big = 'x'.repeat(25_000);
  const inputs: [string, string[], unknown][] = [
    ['codex', ['SessionStart'], { session_id: ' s1 ', source: 'startup', transcript_path: '/t.jsonl', turn_id: 't', extra: 'dropped' }],
    ['codex', ['UserPromptSubmit'], { session_id: 's1', prompt: '  hello  ' }],
    ['codex', ['UserPromptSubmit'], { session_id: 's1', prompt: big }],
    ['codex', ['PreToolUse'], { session_id: 's1', tool_name: 'shell', tool_use_id: 'u1', tool_input: { command: 'ls' } }],
    ['codex', ['SubagentStart'], { session_id: 's1', agent_type: 'explorer' }],
    ['codex', ['SubagentStart'], { session_id: 's1', agent_id: 'a1', agent_type: 'explorer' }],
    ['codex', ['Nope'], { session_id: 's1' }],
    ['codex', ['Stop'], ['not', 'an', 'object']],
    ['antigravity', ['PreInvocation'], { conversationId: 'c1', rootConversationId: 'c1', invocationNum: 0, lastUserInput: 'fix it' }],
    ['antigravity', ['PreInvocation'], { conversationId: 'c1', invocationNum: 1 }],
    ['antigravity', ['PreToolUse'], { conversationId: 'c2', rootConversationId: 'c1', toolCall: { id: 'k', name: 'run_command', args: { CommandLine: 'npm test', Other: 'x', Path: 7 } } }],
    ['antigravity', ['PostToolUse'], { conversationId: 'c1', error: 'boom', toolCall: { name: 'view_file' } }],
    ['antigravity', ['Stop'], { conversationId: 'c1' }],
    ['cursor', ['beforeSubmitPrompt', 'w-1'], { conversation_id: 'chat-1', prompt: '  do it  ' }],
    ['cursor', ['preToolUse', 'w-1'], { session_id: 'chat-1', tool_name: 'Shell', tool_use_id: 't1' }],
    ['cursor', ['stop', 'w-other'], { conversation_id: 'chat-1' }],
    ['cursor', ['stop', 'w-1'], { conversation_id: 'chat-1', subagent_id: 'sub' }],
    ['grok', ['UserPromptSubmit'], { sessionId: 'g1', prompt: 'hi' }],
    ['grok', ['PreToolUse'], { session_id: 'g1', toolName: 'bash', toolUseId: 'b1' }],
    ['grok', ['Stop'], { sessionId: 'g1', reason: 'end' }],
    ['grok', ['Stop'], { sessionId: 'g1', subagent_type: 'x' }],
    ['muse', ['Whatever'], { hook_event_name: 'Notification', session_id: 'm1', notification_type: 'idle' }],
    ['muse', ['PermissionRequest'], { session_id: 'm1', tool: 'write' }],
    ['muse', ['StopFailure'], { sessionId: 'm1', reason: 'error', parent_session: '' }],
  ];
  const hooks: Record<string, unknown>[] = [];
  const env = { AGENT_OFFICE_HOOK_URL: `http://127.0.0.1:${port}`, AGENT_OFFICE_HOOK_TOKEN: 'tok', AGENT_OFFICE_WORKER_ID: 'w-1' };
  for (const [provider, argv, input] of inputs) {
    for (const code of [200, 500]) {
      status = code;
      posted = undefined;
      const stdin = JSON.stringify(input);
      const stdout = await run(helpers[provider], argv, stdin, env);
      hooks.push({ provider, argv, stdin, status: code, stdout, posted: posted ?? null });
    }
  }
  // No office to report to: nothing is posted, and each says what it says without one.
  for (const provider of Object.keys(helpers)) {
    const argv = provider === 'cursor' ? ['stop', 'w-1'] : [provider === 'antigravity' ? 'Stop' : 'Stop'];
    hooks.push({ provider, argv, stdin: '{"session_id":"s","conversationId":"c","conversation_id":"c"}', status: 200, noOffice: true, stdout: await run(helpers[provider], argv, '{"session_id":"s","conversationId":"c","conversation_id":"c"}', {}), posted: null });
  }
  server.close();

  const out = { files, launches, folders, hooks };
  writeFileSync(path.join(import.meta.dirname, '..', 'internal', 'providers', 'testdata', 'node.json'), `${JSON.stringify(out, null, 2)}\n`);
} finally {
  rmSync(root, { recursive: true, force: true });
}
