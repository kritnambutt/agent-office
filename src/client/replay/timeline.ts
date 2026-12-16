// A worker's timeline, off its event log (internal/events in the Go office): what it was doing at
// any one event, worked out by folding the events before it. Pure, with no DOM, so the replay page
// and its tests share it. The log's events are in its own words whichever CLI the worker runs.

/** The events' kinds, as internal/events/events.go names them. */
export type EventKind =
  | 'hire' | 'ask' | 'resume' | 'exit' | 'home' | 'usage' | 'guard'
  | 'session.start' | 'session.end' | 'prompt' | 'tool.start' | 'tool.end' | 'permission' | 'notify'
  | 'subagent.start' | 'subagent.stop' | 'turn.end' | 'turn.fail' | 'interrupt' | 'compact'
  | 'step.start' | 'step.end' | 'status' | 'error' | 'other';

/** What a usage event spent (a difference, summed over the log). */
export interface EventUsage {
  input: number;
  output: number;
  cacheRead: number;
  cacheWrite: number;
  cost: number;
  calls?: number;
  costKnown?: boolean;
  model?: string;
}

/** One line of a worker's log. */
export interface ReplayEvent {
  seq: number;
  at: number;
  worker: string;
  kind: EventKind;
  provider?: string;
  raw?: string;
  session?: string;
  model?: string;
  agent?: string;
  agentType?: string;
  tool?: string;
  call?: string;
  args?: unknown;
  argsCut?: number;
  ok?: boolean;
  text?: string;
  textCut?: number;
  status?: string;
  rule?: string;
  by?: string;
  name?: string;
  usage?: EventUsage;
}

/** How the worker was doing. */
export type Doing = 'new' | 'working' | 'waiting' | 'idle' | 'stopped' | 'home';

export interface ToolInFlight {
  call: string;
  tool: string;
  args?: unknown;
  since: number;
  /** Inside one of its subagents: which one. */
  agent?: string;
}

export interface SubagentInFlight {
  agent: string;
  type?: string;
  since: number;
}

/** The worker at one point of its log. */
export interface Moment {
  /** The event it's at (the last one folded in), -1 before the first. */
  index: number;
  at: number;
  doing: Doing;
  name: string;
  provider: string;
  /** The prompt it's working on, and who gave it. */
  prompt: string;
  promptBy: string;
  /** Since when it has been doing what it's doing (ms). */
  since: number;
  tools: ToolInFlight[];
  subagents: SubagentInFlight[];
  turns: number;
  toolCalls: number;
  failedTools: number;
  steps: number;
  guard: { allow: number; ask: number; deny: number };
  /** The last thing that went wrong: a failed turn, an error, a failed tool, a refused call. */
  problem: string;
  /** The last thing it asked for (permission, an answer). */
  asking: string;
  spent: { input: number; output: number; cacheRead: number; cacheWrite: number; cost: number; costKnown: boolean };
  models: string[];
}

export function initialMoment(): Moment {
  return {
    index: -1, at: 0, doing: 'new', name: '', provider: '', prompt: '', promptBy: '', since: 0,
    tools: [], subagents: [], turns: 0, toolCalls: 0, failedTools: 0, steps: 0,
    guard: { allow: 0, ask: 0, deny: 0 }, problem: '', asking: '',
    spent: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, cost: 0, costKnown: true }, models: [],
  };
}

/** The statuses OpenCode, Pi and dsh report that mean it's at work, and those that mean it's done. */
const BUSY = new Set(['busy', 'working', 'running', 'thinking', 'generating', 'retry']);
const DONE = new Set(['idle', 'done', 'ready', 'completed', 'finished']);

/** Claude's notification kinds that mean it's only waiting for a next prompt. */
const IDLE_NOTICES = new Set(['idle_prompt']);

function to(m: Moment, doing: Doing, at: number): void {
  if (m.doing !== doing) m.since = at;
  m.doing = doing;
}

function addModel(m: Moment, model: string | undefined): void {
  if (model && !m.models.includes(model)) m.models = [...m.models, model];
}

/** The moment after e: m with e folded in. m is left as it was. */
export function step(prev: Moment, e: ReplayEvent, index = prev.index + 1): Moment {
  const m: Moment = { ...prev, tools: prev.tools, subagents: prev.subagents, guard: { ...prev.guard }, spent: { ...prev.spent }, index, at: e.at };
  if (e.provider && !m.provider) m.provider = e.provider;
  addModel(m, e.model);
  switch (e.kind) {
    case 'hire':
      m.name = e.name || m.name;
      m.provider = e.provider || m.provider;
      if (e.text) {
        m.prompt = e.text;
        m.promptBy = e.by ?? '';
        to(m, 'working', e.at);
      } else to(m, 'idle', e.at);
      break;
    case 'ask':
    case 'prompt':
      // The office's ask and the CLI's own prompt hook are often the same prompt twice: keep who asked.
      if (e.text) {
        if (e.kind === 'ask' || e.text !== m.prompt) m.promptBy = e.kind === 'ask' ? (e.by ?? '') : '';
        m.prompt = e.text;
      }
      m.asking = '';
      to(m, 'working', e.at);
      break;
    case 'resume':
      to(m, 'idle', e.at);
      break;
    case 'session.start':
      if (m.doing === 'new' || m.doing === 'stopped') to(m, 'idle', e.at);
      break;
    case 'tool.start':
      m.toolCalls++;
      m.tools = [...m.tools, { call: e.call ?? '', tool: e.tool ?? '?', args: e.args, since: e.at, agent: e.agent }];
      m.asking = '';
      to(m, 'working', e.at);
      break;
    case 'tool.end': {
      // By its call's id, or else the oldest call to the same tool.
      const i = e.call ? m.tools.findIndex((t) => t.call === e.call) : m.tools.findIndex((t) => t.tool === e.tool);
      if (i >= 0) m.tools = m.tools.filter((_, j) => j !== i);
      // A tool that ran was let through: whatever it was waiting on was answered.
      if (m.doing === 'waiting') {
        m.asking = '';
        to(m, 'working', e.at);
      }
      if (e.ok === false) {
        m.failedTools++;
        m.problem = `${e.tool ?? 'A tool'} failed${e.text ? `: ${e.text}` : ''}`;
      }
      break;
    }
    case 'permission':
      m.asking = e.text || (e.tool ? `Wants to use ${e.tool}` : 'Wants permission');
      to(m, 'waiting', e.at);
      break;
    case 'notify':
      if (e.text && IDLE_NOTICES.has(e.text)) to(m, 'idle', e.at);
      else {
        m.asking = e.text || 'Needs you';
        to(m, 'waiting', e.at);
      }
      break;
    case 'subagent.start':
      m.subagents = [...m.subagents, { agent: e.agent ?? '', type: e.agentType, since: e.at }];
      break;
    case 'subagent.stop': {
      const i = e.agent ? m.subagents.findIndex((s) => s.agent === e.agent) : m.subagents.length - 1;
      if (i >= 0) m.subagents = m.subagents.filter((_, j) => j !== i);
      if (e.agent) m.tools = m.tools.filter((t) => t.agent !== e.agent);
      break;
    }
    case 'turn.end':
    case 'turn.fail':
    case 'interrupt':
      // A subagent's turn ending isn't its worker's.
      if (e.agent) break;
      m.turns++;
      m.tools = [];
      m.subagents = [];
      m.asking = '';
      if (e.kind === 'turn.fail') m.problem = e.text || 'The turn failed';
      if (e.kind === 'interrupt') m.problem = e.text || 'Interrupted';
      to(m, 'idle', e.at);
      break;
    case 'step.start':
      m.steps++;
      break;
    case 'status':
      if (e.status && BUSY.has(e.status)) to(m, 'working', e.at);
      else if (e.status && DONE.has(e.status)) {
        m.tools = [];
        to(m, 'idle', e.at);
      }
      break;
    case 'error':
      m.problem = e.text || e.status || 'An error';
      break;
    case 'guard':
      if (e.status === 'allow' || e.status === 'ask' || e.status === 'deny') m.guard[e.status]++;
      if (e.status === 'deny') m.problem = `The guard refused ${e.tool ?? 'a tool call'}${e.text ? `: ${e.text}` : ''}`;
      break;
    case 'usage':
      if (e.usage) {
        const u = e.usage;
        m.spent.input += u.input || 0;
        m.spent.output += u.output || 0;
        m.spent.cacheRead += u.cacheRead || 0;
        m.spent.cacheWrite += u.cacheWrite || 0;
        m.spent.cost += u.cost || 0;
        if (u.costKnown === false) m.spent.costKnown = false;
        addModel(m, u.model);
      }
      break;
    case 'exit':
      m.tools = [];
      m.subagents = [];
      to(m, 'stopped', e.at);
      break;
    case 'home':
      m.tools = [];
      m.subagents = [];
      to(m, 'home', e.at);
      break;
    default:
      break;
  }
  return m;
}

/** How often a timeline keeps a moment, so one far along doesn't fold the whole log again. */
const EVERY = 256;

/** A worker's log as it's read, page by page or live, and the moment at any event of it. */
export class Timeline {
  readonly events: ReplayEvent[] = [];
  private kept: Moment[] = [initialMoment()];

  /** Adds events after the ones it has (by seq); any it already has, or older, are passed over. */
  add(events: readonly ReplayEvent[]): number {
    let added = 0;
    for (const e of events) {
      const last = this.events.at(-1);
      if (last && e.seq <= last.seq) continue;
      this.events.push(e);
      added++;
    }
    return added;
  }

  get length(): number {
    return this.events.length;
  }

  /** The last seq it has, 0 for none. */
  get lastSeq(): number {
    return this.events.at(-1)?.seq ?? 0;
  }

  /** The worker as it was once event i had happened (-1: before the first). */
  at(i: number): Moment {
    i = Math.max(-1, Math.min(i, this.events.length - 1));
    const k = Math.min(Math.floor((i + 1) / EVERY), this.kept.length - 1);
    let m = this.kept[k];
    for (let j = k * EVERY; j <= i; j++) {
      m = step(m, this.events[j], j);
      if ((j + 1) % EVERY === 0 && (j + 1) / EVERY === this.kept.length) this.kept.push(m);
    }
    return m;
  }

  /** The last event at or before time t (ms), -1 when none is. */
  indexAt(t: number): number {
    let lo = 0;
    let hi = this.events.length - 1;
    let found = -1;
    while (lo <= hi) {
      const mid = (lo + hi) >> 1;
      if (this.events[mid].at <= t) {
        found = mid;
        lo = mid + 1;
      } else hi = mid - 1;
    }
    return found;
  }

  /** Each turn (from a prompt to its end) as a span of the log, for the strip above the scrubber. */
  spans(): { from: number; to: number; doing: Doing }[] {
    const out: { from: number; to: number; doing: Doing }[] = [];
    let m = initialMoment();
    let start = 0;
    let doing: Doing = m.doing;
    this.events.forEach((e, i) => {
      m = step(m, e, i);
      if (m.doing !== doing) {
        if (i > start || doing !== 'new') out.push({ from: start, to: i, doing });
        start = i;
        doing = m.doing;
      }
    });
    if (this.events.length) out.push({ from: start, to: this.events.length - 1, doing });
    return out;
  }
}

/** A line for one event, for the list beside the scrubber. */
export function describe(e: ReplayEvent): string {
  const who = e.agent ? `[${e.agentType || 'subagent'}] ` : '';
  const text = e.text ?? '';
  switch (e.kind) {
    case 'hire': return `Hired${e.by ? ` by ${e.by}` : ''}${text ? `: ${text}` : ''}`;
    case 'ask': return `${e.by || 'Someone'} asked: ${text}`;
    case 'prompt': return `${who}Prompt: ${text}`;
    case 'resume': return 'Started again';
    case 'exit': return `Its program ended${text ? ` (code ${text})` : ''}`;
    case 'home': return 'Sent home';
    case 'usage': return `Spent ${tokens(e.usage)}${e.usage?.model ? ` on ${e.usage.model}` : ''}`;
    case 'guard': return e.status === 'squeeze' ? `Output cut down: ${argsLine(e.args)}` : `Guard: ${e.status} ${e.tool ?? ''}${text ? ` (${text})` : ''}`;
    case 'session.start': return `Session started${text ? ` (${text})` : ''}`;
    case 'session.end': return 'Session ended';
    case 'tool.start': return `${who}${e.tool ?? 'Tool'} ${argsLine(e.args)}`.trim();
    case 'tool.end': return `${who}${e.tool ?? 'Tool'} ${e.ok === false ? `failed${text ? `: ${text}` : ''}` : 'done'}`;
    case 'permission': return `${who}Asks: ${text || e.tool || 'permission'}`;
    case 'notify': return `Notice: ${text}`;
    case 'subagent.start': return `Subagent started${e.agentType ? `: ${e.agentType}` : ''}`;
    case 'subagent.stop': return `Subagent done${e.agentType ? `: ${e.agentType}` : ''}`;
    case 'turn.end': return `${who}Turn done`;
    case 'turn.fail': return `${who}Turn failed${text ? `: ${text}` : ''}`;
    case 'interrupt': return `Interrupted${text ? `: ${text}` : ''}`;
    case 'compact': return 'Compacted its context';
    case 'step.start': return `Model call${e.model ? ` (${e.model})` : ''}`;
    case 'step.end': return 'Model call done';
    case 'status': return `Status: ${e.status ?? ''}${text ? ` (${text})` : ''}`;
    case 'error': return `Error: ${text || e.status || ''}`;
    default: return e.raw ?? e.kind;
  }
}

/** A tool call's arguments in one short line: the field that says most, else the JSON. */
export function argsLine(args: unknown, max = 120): string {
  if (args == null) return '';
  let s: string;
  if (typeof args === 'string') s = args;
  else if (typeof args === 'object') {
    const a = args as Record<string, unknown>;
    const key = ['command', 'CommandLine', 'cmd', 'file_path', 'path', 'TargetFile', 'url', 'query', 'pattern', 'prompt', 'description'].find((k) => typeof a[k] === 'string');
    s = key ? String(a[key]) : JSON.stringify(args);
  } else s = String(args);
  s = s.replace(/\s+/g, ' ').trim();
  return s.length > max ? `${s.slice(0, max - 1)}…` : s;
}

/** Tokens in a few characters: 950, 12.3k, 4.1M. */
export function tokens(u: Pick<EventUsage, 'input' | 'output' | 'cacheRead' | 'cacheWrite'> | undefined): string {
  if (!u) return '0 tokens';
  const n = (u.input || 0) + (u.output || 0) + (u.cacheRead || 0) + (u.cacheWrite || 0);
  return `${short(n)} tokens`;
}

export function short(n: number): string {
  if (n < 1000) return String(Math.round(n));
  if (n < 1e6) return `${(n / 1000).toFixed(n < 1e4 ? 1 : 0)}k`;
  return `${(n / 1e6).toFixed(1)}M`;
}
