// Antigravity CLI (`agy`, Google's agent CLI that took over from Gemini CLI): its lifecycle hooks.
// It reads hooks.json from `.agents/` in the folder it runs in and from ~/.gemini/config, which the
// office never touches, so the office's entry goes in the worker's own folder (see addAntigravityHooks).
// Written against agy's hook contract as of December 2026 (camelCase payloads, `rootConversationId`).
import { existsSync, mkdirSync, readFileSync, rmdirSync, unlinkSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { excludeFromGit } from './config.js';

/** agy's hook events the office listens to. PreInvocation runs before every model call: only a turn's first is a prompt. */
export const ANTIGRAVITY_HOOK_EVENTS = ['SessionStart', 'PreInvocation', 'PreToolUse', 'PostToolUse', 'Stop'] as const;
export type AntigravityHookEventName = (typeof ANTIGRAVITY_HOOK_EVENTS)[number];

/** A hook event as the adapter takes it (see providers/antigravity.ts). */
export interface AntigravityHookEvent {
  /** The conversation the worker itself is in (a subagent's events name it as their root). */
  sessionId: string;
  /** What it is in the terms the other providers use: PreInvocation 0 is UserPromptSubmit. */
  event: 'SessionStart' | 'UserPromptSubmit' | 'PreToolUse' | 'PostToolUse' | 'PostToolUseFailure' | 'Stop';
  /** Set on an event from a subagent's own conversation: that conversation's id. */
  subagent?: string;
  prompt?: string;
  tool?: string;
  /** The tool with what it's on: "run_command: npm test". */
  detail?: string;
  /** A shell command it runs, for telling a test run from a read (see shared/actions.ts). */
  command?: string;
  toolUseId?: string;
  /** The tool call spawns a subagent: its role and what it's sent to do. */
  spawn?: { type: string; task: string };
}

const MAX_ID = 160;
const MAX_TEXT = 20_000;
const EVENT_SET = new Set<string>(ANTIGRAVITY_HOOK_EVENTS);
/** The hook's name in hooks.json, and the file its commands run (see writeAntigravityHook). */
const HOOK_NAME = 'agent-office';

function bounded(value: unknown, max: number): string | undefined {
  if (typeof value !== 'string') return undefined;
  const text = value.trim();
  return text && text.length <= max ? text : undefined;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return !!value && typeof value === 'object' && !Array.isArray(value);
}

const clip = (value: unknown, max: number) => (typeof value === 'string' && value.trim() ? value.trim().slice(0, max) : undefined);

/** Validates and compacts an agy hook payload (the helper has already cut it down to these fields). */
export function normalizeAntigravityHook(event: string, payload: unknown): AntigravityHookEvent | undefined {
  if (!EVENT_SET.has(event) || !isRecord(payload)) return undefined;
  const conversation = bounded(payload.conversationId, MAX_ID);
  if (!conversation) return undefined;
  const sessionId = bounded(payload.rootConversationId, MAX_ID) ?? conversation;
  const subagent = sessionId !== conversation ? conversation : undefined;
  if (event === 'PreInvocation') {
    // Only a turn's first model call is someone's prompt, and a subagent's prompt is its parent's doing.
    if (payload.invocationNum !== 0 || subagent) return undefined;
    return { sessionId, event: 'UserPromptSubmit', prompt: clip(payload.lastUserInput, MAX_TEXT) };
  }
  if (event === 'SessionStart' || event === 'Stop') return { sessionId, event, subagent };
  const call = isRecord(payload.toolCall) ? payload.toolCall : {};
  const args = isRecord(call.args) ? call.args : {};
  const tool = bounded(call.name, MAX_ID);
  const what = clip(args.toolSummary, 200) ?? clip(args.CommandLine, 200) ?? clip(args.Path, 200) ?? clip(args.Query, 200) ?? clip(args.Url, 200);
  const result: AntigravityHookEvent = {
    sessionId,
    event: event === 'PostToolUse' && clip(payload.error, 1) ? 'PostToolUseFailure' : (event as 'PreToolUse' | 'PostToolUse'),
    subagent,
    tool,
    detail: tool && what ? `${tool}: ${what}` : tool,
    command: clip(args.CommandLine, 2000),
    toolUseId: bounded(call.id, MAX_ID),
  };
  if (tool === 'invoke_subagent') result.spawn = { type: clip(args.Role, 40) ?? clip(args.TypeName, 40) ?? 'subagent', task: clip(args.Prompt, 200) ?? '' };
  return result;
}

/**
 * One handler for `event`. Outside the office (no helper in the environment) it does nothing. A
 * PreToolUse hook must print nothing at all: any JSON, even `{}`, is read as a decision on the tool
 * call, and agy's own permission prompts are to stay as they'd be without the office.
 */
function handler(event: AntigravityHookEventName) {
  // Read stdin first even when doing nothing: exiting before agy has written it breaks its pipe.
  const quiet = event === 'PreToolUse' ? 'cat > /dev/null' : "cat > /dev/null; echo '{}'";
  return { type: 'command', command: `if [ -n "$AGENT_OFFICE_AGY_HOOK" ]; then "$AGENT_OFFICE_NODE" "$AGENT_OFFICE_AGY_HOOK" ${event}; else ${quiet}; fi`, timeout: 5 };
}

/** The office's named hook, as hooks.json holds it: tool events are grouped under a matcher, the others are flat. */
export function antigravityHookSpec(): Record<string, unknown> {
  const spec: Record<string, unknown> = {};
  for (const event of ANTIGRAVITY_HOOK_EVENTS) spec[event] = event.endsWith('ToolUse') ? [{ matcher: '*', hooks: [handler(event)] }] : [handler(event)];
  return spec;
}

const hooksPath = (cwd: string) => path.join(cwd, '.agents', 'hooks.json');
/** The workers running in each folder whose hooks.json has the office's entry: it comes out with the last of them. */
const using = new Map<string, Set<string>>();

function readHooks(file: string): Record<string, unknown> | 'none' | undefined {
  if (!existsSync(file)) return 'none';
  try {
    const config = JSON.parse(readFileSync(file, 'utf8')) as unknown;
    return isRecord(config) ? config : undefined;
  } catch {
    return undefined;
  }
}

/**
 * Puts the office's hook in `.agents/hooks.json` of the folder a worker runs in, next to whatever
 * hooks the project has there. Its commands only speak for a worker of the office (they go by its
 * environment), so one entry serves every worker in the folder. Says whether it's in: a hooks.json
 * the office can't read is left as it is, and a worker there reports no status.
 */
export function addAntigravityHooks(cwd: string, workerId: string): boolean {
  const file = hooksPath(cwd);
  const config = readHooks(file);
  if (!config) return false;
  const made = config === 'none';
  try {
    mkdirSync(path.dirname(file), { recursive: true });
    writeFileSync(file, JSON.stringify({ ...(made ? {} : config), [HOOK_NAME]: antigravityHookSpec() }, null, 2) + '\n');
  } catch {
    return false;
  }
  // A file the office made is no change of the worker's: git doesn't list it.
  if (made) excludeFromGit(cwd, '.agents/hooks.json');
  using.set(file, (using.get(file) ?? new Set()).add(workerId));
  return true;
}

/** A worker's run in `cwd` is over: the office's hook comes out once no worker there needs it, and the file with it when it held nothing else. */
export function removeAntigravityHooks(cwd: string, workerId: string) {
  const file = hooksPath(cwd);
  const workers = using.get(file);
  workers?.delete(workerId);
  if (workers?.size) return;
  using.delete(file);
  const config = readHooks(file);
  if (!config || config === 'none' || !(HOOK_NAME in config)) return;
  delete config[HOOK_NAME];
  try {
    if (Object.keys(config).length) return writeFileSync(file, JSON.stringify(config, null, 2) + '\n');
    unlinkSync(file);
    rmdirSync(path.dirname(file)); // only when the office's file was all it held
  } catch {
    // The folder is gone, can't be written, or .agents holds the project's own things.
  }
}

/** Writes the helper the hook commands run, and says where it is. */
export function writeAntigravityHook(dataDir: string): string {
  mkdirSync(dataDir, { recursive: true, mode: 0o700 });
  const file = path.join(dataDir, 'agent-office-antigravity-hook.cjs');
  writeFileSync(file, ANTIGRAVITY_HOOK_SOURCE, { mode: 0o600 });
  return file;
}

/**
 * The helper reads the hook's stdin and the worker bridge environment, and forwards the
 * conversation ids, the prompt, and the tool call's name and arguments (cut short), never a tool's
 * output or the assistant's messages. It answers with no decision of its own (see handler).
 */
export const ANTIGRAVITY_HOOK_SOURCE = String.raw`'use strict';
const MAX = 16 * 1024 * 1024;
const EVENTS = new Set(${JSON.stringify(ANTIGRAVITY_HOOK_EVENTS)});
const event = process.argv[2];
let answered = false;
const finish = () => { if (!answered && event !== 'PreToolUse') process.stdout.write('{}'); answered = true; };
const short = (value, max) => typeof value === 'string' ? value.slice(0, max) : undefined;
let size = 0;
let overflow = false;
const chunks = [];
process.stdin.on('data', (chunk) => {
  if (overflow) return;
  size += chunk.length;
  if (size > MAX) { overflow = true; chunks.length = 0; return; }
  chunks.push(chunk);
});
process.stdin.on('error', finish);
process.stdin.on('end', async () => {
  const base = process.env.AGENT_OFFICE_HOOK_URL;
  const token = process.env.AGENT_OFFICE_HOOK_TOKEN;
  const worker = process.env.AGENT_OFFICE_WORKER_ID;
  if (overflow || !EVENTS.has(event) || !base || !token || !worker) return finish();
  let input;
  try { input = JSON.parse(Buffer.concat(chunks).toString('utf8')); } catch { return finish(); }
  if (!input || typeof input !== 'object' || Array.isArray(input)) return finish();
  // Every model call runs PreInvocation: only a turn's first is news.
  if (event === 'PreInvocation' && input.invocationNum !== 0) return finish();
  const body = { conversationId: short(input.conversationId, 160), rootConversationId: short(input.rootConversationId, 160), hookEventName: event };
  if (event === 'PreInvocation') { body.invocationNum = 0; body.lastUserInput = short(input.lastUserInput, 20000); }
  if (event === 'PostToolUse') body.error = short(input.error, 200);
  const call = input.toolCall;
  if (call && typeof call === 'object') {
    const args = {};
    for (const key of ['toolSummary', 'CommandLine', 'Path', 'Query', 'Url', 'Role', 'TypeName', 'Prompt']) {
      const value = call.args && short(call.args[key], 2000);
      if (value) args[key] = value;
    }
    body.toolCall = { id: short(call.id, 160), name: short(call.name, 160), args };
  }
  try {
    const url = new URL('/hooks/antigravity', base);
    url.searchParams.set('worker', worker);
    url.searchParams.set('event', event);
    await fetch(url, {
      method: 'POST',
      headers: { authorization: 'Bearer ' + token, 'content-type': 'application/json' },
      body: JSON.stringify(body),
      signal: AbortSignal.timeout(2000),
    });
  } catch {}
  finish();
});
`;
