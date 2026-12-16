// What every worker in the building has been through, for the overview (see protocol/overview.ts):
// how often it called each tool, the stretches of its work, and every subagent it spawned, the ones
// long gone from behind its desk included. It only watches each worker's updates go by (its status,
// its latest tool call, its feed and its subagents: see workers/inside.ts), so it's the same for
// every provider that reports those, and it asks nothing of the workers' own modules. None of it is
// saved: a restart starts it over.
import type { AgentRecord, InsideEvent, OverviewWorker, StepPhase, WorkStep, WorkerInfo, WorkerInsight } from '../shared/protocol.js';

/** How many stretches of work, subagents and tools a worker's insight keeps. */
export const MAX_STEPS = 16;
/** A step of waiting about that's over this soon is left out of the trail. */
const PASSING_MS = 1500;
export const MAX_AGENTS = 32;
export const MAX_TOOLS = 12;

interface Tracked {
  tools: Map<string, number>;
  toolCalls: number;
  failed: number;
  hooks: number;
  turns: number;
  steps: WorkStep[];
  agents: AgentRecord[];
  spawned: number;
  /** Where it was at its last update, whatever was put on `steps` since (a pull request opening). */
  phase?: StepPhase;
  /** Handed a prompt, and no tool call since. */
  prompted: boolean;
  status?: WorkerInfo['status'];
  pr?: number;
  /** The feed lines already counted. */
  seen: WeakSet<InsideEvent>;
}

/**
 * The tool a feed line is about: "Bash" for "Bash: pnpm test", "Read" for "Read: src/a.ts ✗". A
 * line that names no tool (a provider that only says what it's doing) goes by its first word.
 */
export function toolName(text: string): string {
  const t = text.replace(/\s*✗$/, '').trim();
  const colon = t.indexOf(':');
  const name = (colon > 0 ? t.slice(0, colon) : t).trim();
  const word = /\s/.test(name) ? name.split(/\s+/)[0] : name;
  return (word || 'tool').slice(0, 40);
}

/** Where a worker is in its work (see StepPhase). */
function phaseOf(info: WorkerInfo, prompted: boolean): StepPhase {
  if (info.prOpening) return 'pr';
  switch (info.status) {
    case 'starting':
      return 'start';
    case 'idle':
      return 'idle';
    case 'needs_input':
      return 'ask';
    case 'done':
      return 'done';
    case 'working':
      return info.action ?? (prompted ? 'prompt' : 'work');
    default:
      return 'asleep';
  }
}

/** What a stretch that starts now is about. */
function textOf(info: WorkerInfo, phase: StepPhase): string | undefined {
  if (phase === 'done') return info.task?.summary;
  if (phase === 'prompt') return info.activity ?? info.prompt;
  if (phase === 'start' || phase === 'idle' || phase === 'asleep') return undefined;
  return info.activity;
}

export class Insight {
  private readonly workers = new Map<string, Tracked>();

  /** A worker changed: its update, as everyone on its floor is told. */
  onWorker(info: WorkerInfo, now = Date.now()) {
    let t = this.workers.get(info.id);
    if (!t) {
      t = { tools: new Map(), toolCalls: 0, failed: 0, hooks: 0, turns: 0, steps: [], agents: [], spawned: 0, prompted: false, seen: new WeakSet() };
      this.workers.set(info.id, t);
    }
    // A turn starts as it gets to work from rest (not as a question of its own is answered).
    const resting = t.status === undefined || t.status === 'idle' || t.status === 'done' || t.status === 'starting' || t.status === 'exited' || t.status === 'offline';
    if (info.status === 'working' && resting) {
      t.turns++;
      t.prompted = true;
    }
    t.status = info.status;

    let calls = 0;
    for (const e of info.feed ?? []) {
      if (t.seen.has(e)) continue;
      t.seen.add(e);
      if (e.kind === 'hook') t.hooks++;
      if (e.kind !== 'tool') continue;
      if (e.ok === false) {
        t.failed++;
        continue;
      }
      const name = toolName(e.text);
      t.tools.set(name, (t.tools.get(name) ?? 0) + 1);
      t.toolCalls++;
      calls++;
    }
    if (calls) t.prompted = false;

    const phase = phaseOf(info, t.prompted);
    if (phase !== t.phase) {
      t.phase = phase;
      this.step(t, { at: now, phase, text: textOf(info, phase), tools: 0 });
    }
    if (calls && t.steps.length) t.steps[t.steps.length - 1].tools += calls;
    // Its pull request is up: a step of its own, whatever it's doing as that lands.
    if (info.pr && info.pr.number !== t.pr) {
      if (t.steps[t.steps.length - 1]?.phase === 'pr') t.steps[t.steps.length - 1].text = `PR #${info.pr.number}`;
      else this.step(t, { at: now, phase: 'pr', text: `PR #${info.pr.number}`, tools: 0 });
    }
    t.pr = info.pr?.number;

    this.agents(t, info, now);
  }

  private step(t: Tracked, step: WorkStep) {
    // Starting up, or idle, for no more than a blink on the way to something: not a step worth a line.
    const last = t.steps[t.steps.length - 1];
    if (last && (last.phase === 'start' || last.phase === 'idle') && !last.tools && step.at - last.at < PASSING_MS) t.steps.pop();
    t.steps.push(step);
    if (t.steps.length > MAX_STEPS) t.steps.splice(0, t.steps.length - MAX_STEPS);
  }

  /** Its subagents as they are now: new ones join the list, and the ones gone from the worker are done. */
  private agents(t: Tracked, info: WorkerInfo, now: number) {
    const live = new Map((info.subagents ?? []).map((s) => [s.id, s]));
    for (const a of t.agents) {
      const s = live.get(a.id);
      live.delete(a.id);
      if (!s) {
        // No longer behind its desk: finished and lingered out, or its session started over.
        if (a.status === 'working') {
          a.status = 'done';
          a.endedAt = now;
        }
        continue;
      }
      a.type = s.type;
      a.task = s.task;
      a.status = s.status;
      a.activity = s.activity;
      a.tools = s.tools;
      a.endedAt = s.endedAt;
    }
    for (const s of live.values()) {
      t.spawned++;
      t.agents.push({ id: s.id, type: s.type, task: s.task, status: s.status, activity: s.activity, tools: s.tools, startedAt: s.startedAt, endedAt: s.endedAt, turn: t.turns });
    }
    // The oldest finished ones go first.
    while (t.agents.length > MAX_AGENTS) {
      const i = t.agents.findIndex((a) => a.status === 'done');
      t.agents.splice(i < 0 ? 0 : i, 1);
    }
  }

  /** A worker was sent home. */
  onWorkerGone(id: string) {
    this.workers.delete(id);
  }

  /** What `info` has been through; empty for a worker nothing has been heard of yet. */
  of(info: WorkerInfo): WorkerInsight {
    const t = this.workers.get(info.id);
    if (!t) return { tools: [], toolCalls: 0, failed: 0, hooks: 0, turns: 0, steps: [], agents: [], spawned: 0 };
    const sorted = [...t.tools].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
    const tools = sorted.slice(0, MAX_TOOLS);
    const rest = sorted.slice(MAX_TOOLS).reduce((n, [, c]) => n + c, 0);
    if (rest) tools.push(['other', rest]);
    return { tools, toolCalls: t.toolCalls, failed: t.failed, hooks: t.hooks, turns: t.turns, steps: t.steps.map((s) => ({ ...s })), agents: t.agents.map((a) => ({ ...a })), spawned: t.spawned };
  }

  /** A floor's workers with what each has been through. */
  view(workers: readonly WorkerInfo[]): OverviewWorker[] {
    return workers.map((info) => ({ info, insight: this.of(info) }));
  }
}
