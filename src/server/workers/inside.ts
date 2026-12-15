// What goes on inside a worker's session, for the office to show: the subagents it spawns (a swarm
// is many of them), and a short feed of its tool calls and the hooks that ran. Each provider's
// adapter reports what its own hooks tell it; none of it is saved (a restart starts the feed over).
import type { InsideEvent, SubAgent, WorkerInfo } from '../../shared/protocol.js';
import { truncate } from './util.js';

/** How many subagents a worker shows at once (the oldest finished go first), and how long its feed is. */
export const MAX_SUBAGENTS = 24;
export const MAX_FEED = 14;
/** A finished subagent stays this long, so it's seen leaving. */
export const LINGER_MS = 20_000;

/** Subagents its parent has asked for but that haven't started yet: what each was sent to do, by type. */
const asked = new WeakMap<WorkerInfo, { type: string; task: string }[]>();

/** One more line on its feed. */
export function noteInside(info: WorkerInfo, kind: InsideEvent['kind'], text: string, o: { agent?: string; ok?: boolean; at?: number } = {}) {
  const feed = (info.feed ??= []);
  feed.push({ at: o.at ?? Date.now(), kind, text: truncate(text, 80), ...(o.agent ? { agent: o.agent } : {}), ...(o.ok === undefined ? {} : { ok: o.ok }) });
  if (feed.length > MAX_FEED) feed.splice(0, feed.length - MAX_FEED);
}

/** Finished subagents that have lingered long enough go, and the oldest finished ones when there are too many. */
function prune(info: WorkerInfo, now: number) {
  let subs = (info.subagents ?? []).filter((s) => s.status === 'working' || now - (s.endedAt ?? now) < LINGER_MS);
  while (subs.length > MAX_SUBAGENTS) {
    const i = subs.findIndex((s) => s.status === 'done');
    subs = subs.filter((_, j) => j !== (i < 0 ? 0 : i));
  }
  info.subagents = subs.length ? subs : undefined;
}

/** Its session asked for a subagent of `type` to do `task` (the tool call that spawns one), before that one has an id. */
export function subagentAsked(info: WorkerInfo, type: string, task: string) {
  const list = asked.get(info) ?? [];
  list.push({ type, task: truncate(task, 80) });
  asked.set(info, list.slice(-MAX_SUBAGENTS));
}

/** A subagent started. Its task is `task`, or what its parent asked one of its type for (the oldest asked for, when the type says nothing). */
export function subagentStarted(info: WorkerInfo, id: string, type: string, task?: string, now = Date.now()): SubAgent {
  const known = info.subagents?.find((s) => s.id === id);
  if (known) return known;
  const list = asked.get(info) ?? [];
  const i = list.findIndex((a) => a.type === type);
  const [mine] = i >= 0 ? list.splice(i, 1) : list.splice(0, 1);
  const sub: SubAgent = { id, type: truncate(type || mine?.type || 'agent', 40), task: task ? truncate(task, 80) : mine?.task, status: 'working', tools: 0, startedAt: now };
  (info.subagents ??= []).push(sub);
  noteInside(info, 'agent', `▶ ${sub.type}${sub.task ? `: ${sub.task}` : ''}`, { agent: id, at: now });
  prune(info, now);
  return sub;
}

/** A tool call a subagent made (one the office hasn't seen start is taken on here). */
export function subagentTool(info: WorkerInfo, id: string, type: string, tool: string, now = Date.now()) {
  const sub = subagentStarted(info, id, type, undefined, now);
  sub.status = 'working';
  sub.endedAt = undefined;
  sub.activity = truncate(tool, 80);
  sub.tools++;
  noteInside(info, 'tool', sub.activity, { agent: id, at: now });
}

/** A subagent finished. */
export function subagentStopped(info: WorkerInfo, id: string, now = Date.now()) {
  const sub = info.subagents?.find((s) => s.id === id);
  if (!sub || sub.status === 'done') return;
  sub.status = 'done';
  sub.endedAt = now;
  noteInside(info, 'agent', `■ ${sub.type} done${sub.tools ? ` (${sub.tools} tool calls)` : ''}`, { agent: id, at: now });
  prune(info, now);
}

/** Its process ended, or a new conversation started: nobody is working inside it any more. */
export function clearInside(info: WorkerInfo) {
  asked.delete(info);
  info.subagents = undefined;
}

/**
 * A hook that ran inside a Claude Code session, as its transcript logs it (an `attachment` line):
 * which hook, and whether it passed. Undefined for a line that isn't one, and for the office's own
 * hooks (every event has one: they'd drown the rest out).
 */
export function hookFromTranscript(line: any): { text: string; ok: boolean; at?: number } | undefined {
  const a = line?.type === 'attachment' ? line.attachment : undefined;
  if (!a || typeof a.type !== 'string' || typeof a.hookName !== 'string') return undefined;
  if (!/^hook_(?:success|.*error.*|cancelled|stopped.*)$|^async_hook_response$/.test(a.type)) return undefined;
  const command = typeof a.command === 'string' ? a.command : '';
  if (command.includes('AGENT_OFFICE_HOOK')) return undefined;
  const ok = a.type === 'hook_success' || (a.type === 'async_hook_response' && (a.exitCode ?? 0) === 0);
  const what = command && command !== 'command hook' ? ` · ${command.replace(/^.*[/\\]/, '')}` : typeof a.pluginId === 'string' ? ` · ${a.pluginId.replace(/@.*$/, '')}` : '';
  const at = typeof line.timestamp === 'string' ? Date.parse(line.timestamp) : NaN;
  return { text: `${a.hookName}${what}${ok ? '' : ' ✗'}`, ok, at: Number.isFinite(at) ? at : undefined };
}
