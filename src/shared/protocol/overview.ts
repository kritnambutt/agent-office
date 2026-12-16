// The building overview: every floor's workers at once, and what each has been through (see
// server/insight.ts), for the window that shows the whole building without walking into it.

import type { WorkerInfo } from './workers.js';

/**
 * Where a worker is in its work, read off its status and its latest tool call: starting up, handed
 * a prompt, reading, editing, running tests or a build, on the web, at some other tool, tests failing
 * again and again, asking someone, done with its turn, opening a pull request, idle or asleep.
 */
export type StepPhase = 'start' | 'prompt' | 'read' | 'edit' | 'test' | 'web' | 'work' | 'failing' | 'ask' | 'done' | 'pr' | 'idle' | 'asleep';

/** One stretch of a worker's work in the same phase. */
export interface WorkStep {
  at: number;
  phase: StepPhase;
  /** What it was on as the stretch began: the prompt, the tool call, the question. */
  text?: string;
  /** Tool calls made during it, its subagents' included. */
  tools: number;
}

/** An agent a worker spawned inside its session, for as long as the office remembers it: working, or done and gone from its desk. */
export interface AgentRecord {
  id: string;
  type: string;
  task?: string;
  status: 'working' | 'done';
  /** Its latest tool call. */
  activity?: string;
  tools: number;
  startedAt: number;
  endedAt?: number;
  /** Which of its parent's turns it was spawned in (see WorkerInsight.turns). */
  turn: number;
}

/** What a worker has been through since it sat down (or since the office last started): none of it is saved. */
export interface WorkerInsight {
  /** How many times it called each tool, most called first, with the rarest ones under "other". */
  tools: [name: string, calls: number][];
  /** Every tool call, its subagents' included. */
  toolCalls: number;
  /** Tool calls that failed. */
  failed: number;
  /** Hooks that ran in its session, other than the office's own. */
  hooks: number;
  /** Prompts it was handed. */
  turns: number;
  /** The stretches of its work, oldest first (the latest ones). */
  steps: WorkStep[];
  /** Every subagent it has spawned, oldest first (the latest ones). */
  agents: AgentRecord[];
  /** How many it has spawned in all. */
  spawned: number;
}

/** A worker as the overview shows it. */
export interface OverviewWorker {
  info: WorkerInfo;
  insight: WorkerInsight;
}

/** One floor's workers, the board agents at their kiosks included. */
export interface OverviewFloor {
  floor: string;
  workers: OverviewWorker[];
}

/** A subagent of a done turn stays on the overview this long once it has finished, unless its parent's work is still waiting to be looked at. */
export const AGENT_LINGER_MS = 20_000;

/**
 * Whether a subagent still stands by its parent on the overview: while it works; for a moment after
 * it finishes; and, when it finished in its parent's latest turn, until someone has looked at that
 * turn's work (the parent is done and nobody has opened it yet). Then it fades out.
 */
export function agentShown(a: AgentRecord, parent: OverviewWorker, now: number): boolean {
  if (a.status === 'working') return true;
  if (now - (a.endedAt ?? now) < AGENT_LINGER_MS) return true;
  const { info, insight } = parent;
  return a.turn === insight.turns && info.status === 'done' && !info.acked;
}

export type OverviewClientMsg =
  /** Start (or stop) hearing about every floor's workers: answered with `overview` now, and again as they change. */
  | { t: 'overview.watch'; on: boolean };

export type OverviewServerMsg =
  /** Every floor's workers, for whoever is watching (see overview.watch). */
  | { t: 'overview'; floors: OverviewFloor[] };
