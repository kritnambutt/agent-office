// What the overview says about the building, a floor and a worker, worked out from what the office
// sends (see protocol/overview.ts). No DOM and no three.js in here: the window (ui.ts, panel.ts) and
// the model of the building (scene.ts) both read it.
import { agentShown, tokensOf, type AgentRecord, type FloorInfo, type OverviewFloor, type OverviewWorker, type StepPhase, type Usage, type WorkerInfo, type WorkerStatus } from '../../../shared/protocol';

/** Each phase of a worker's work, for its trail of steps. */
export const PHASES: Record<StepPhase, { icon: string; label: string }> = {
  start: { icon: '🚪', label: 'Starting up' },
  prompt: { icon: '💬', label: 'Got a prompt' },
  read: { icon: '📖', label: 'Reading' },
  edit: { icon: '✏️', label: 'Editing' },
  test: { icon: '🧪', label: 'Running tests or a build' },
  web: { icon: '🌐', label: 'On the web' },
  work: { icon: '🔧', label: 'Using tools' },
  failing: { icon: '😖', label: 'Tests keep failing' },
  ask: { icon: '🙋', label: 'Asking you' },
  done: { icon: '✅', label: 'Turn done' },
  pr: { icon: '🔀', label: 'Pull request' },
  idle: { icon: '💤', label: 'Idle' },
  asleep: { icon: '🌙', label: 'Asleep' },
};

/** How a worker stands on the overview: what its ring and its pill say. */
export type Mood = 'working' | 'asking' | 'review' | 'idle' | 'asleep';

export const MOODS: Record<Mood, { label: string; color: string }> = {
  working: { label: 'Working', color: '#2fbf71' },
  asking: { label: 'Needs you', color: '#ef476f' },
  review: { label: 'Done · waiting for review', color: '#f4a31c' },
  idle: { label: 'Idle', color: '#8d99ae' },
  asleep: { label: 'Asleep', color: '#5c6370' },
};

export function moodOf(w: Pick<WorkerInfo, 'status' | 'acked'>): Mood {
  const s: WorkerStatus = w.status;
  if (s === 'working' || s === 'starting') return 'working';
  if (s === 'needs_input') return 'asking';
  if (s === 'done' && !w.acked) return 'review';
  if (s === 'exited' || s === 'offline') return 'asleep';
  return 'idle';
}

/** What a worker has spent, as far as its provider says: undefined where it doesn't. */
export function costOf(u: Usage | undefined): number | undefined {
  return u && u.costKnown !== false ? u.cost : undefined;
}

/** The step a worker is in now, the latest of its trail. */
export function currentStep(w: OverviewWorker) {
  return w.insight.steps[w.insight.steps.length - 1];
}

/** Its subagents still standing by it (see agentShown), and the ones that have gone. */
export function splitAgents(w: OverviewWorker, now: number): { shown: AgentRecord[]; gone: AgentRecord[] } {
  const shown: AgentRecord[] = [];
  const gone: AgentRecord[] = [];
  for (const a of w.insight.agents) (agentShown(a, w, now) ? shown : gone).push(a);
  return { shown, gone };
}

/** A floor of the building as the overview sums it up. */
export interface FloorSummary {
  floor: FloorInfo;
  /** 1 for the first floor. */
  number: number;
  workers: OverviewWorker[];
  counts: Record<Mood, number>;
  /** Subagents at work right now, and every one spawned so far. */
  agentsWorking: number;
  agentsSpawned: number;
  /** What the floor is on: its workers' task names, the busy ones' first. */
  tags: string[];
  tokens: number;
  /** Undefined when none of its workers' providers say what they spent. */
  cost?: number;
  toolCalls: number;
  /** Every tool its workers called, most called first. */
  tools: [name: string, calls: number][];
  /** The worker that has spent the most (by cost, or by tokens where nobody reports a cost). */
  top?: OverviewWorker;
}

const ZERO = (): Record<Mood, number> => ({ working: 0, asking: 0, review: 0, idle: 0, asleep: 0 });

/** Adds up tool counts, most called first. */
export function mergeTools(lists: readonly (readonly [string, number])[][]): [string, number][] {
  const all = new Map<string, number>();
  for (const list of lists) for (const [name, n] of list) all.set(name, (all.get(name) ?? 0) + n);
  return [...all].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
}

/** The worker that has spent the most of `workers`: by cost where any has one, else by tokens. */
export function topSpender(workers: readonly OverviewWorker[]): OverviewWorker | undefined {
  const priced = workers.filter((w) => (costOf(w.info.usage) ?? 0) > 0);
  if (priced.length) return priced.reduce((a, b) => (costOf(b.info.usage)! > costOf(a.info.usage)! ? b : a));
  const used = workers.filter((w) => w.info.usage && tokensOf(w.info.usage) > 0);
  return used.length ? used.reduce((a, b) => (tokensOf(b.info.usage!) > tokensOf(a.info.usage!) ? b : a)) : undefined;
}

/** Every floor that's built, bottom up, with what its workers are up to. */
export function summarize(floors: readonly FloorInfo[], overview: readonly OverviewFloor[]): FloorSummary[] {
  const byFloor = new Map(overview.map((f) => [f.floor, f.workers]));
  return floors
    .filter((f) => !f.cloning)
    .map((floor, i) => {
      const workers = byFloor.get(floor.id) ?? [];
      const counts = ZERO();
      const busy: string[] = [];
      const rest: string[] = [];
      let tokens = 0;
      let cost: number | undefined;
      let agentsWorking = 0;
      let agentsSpawned = 0;
      let toolCalls = 0;
      for (const w of workers) {
        const mood = moodOf(w.info);
        counts[mood]++;
        const tag = w.info.task?.name;
        if (tag) (mood === 'working' || mood === 'asking' ? busy : rest).push(tag);
        if (w.info.usage) tokens += tokensOf(w.info.usage);
        const c = costOf(w.info.usage);
        if (c !== undefined) cost = (cost ?? 0) + c;
        agentsWorking += w.insight.agents.filter((a) => a.status === 'working').length;
        agentsSpawned += w.insight.spawned;
        toolCalls += w.insight.toolCalls;
      }
      return { floor, number: i + 1, workers, counts, agentsWorking, agentsSpawned, tags: [...new Set([...busy, ...rest])], tokens, cost, toolCalls, tools: mergeTools(workers.map((w) => w.insight.tools)), top: topSpender(workers) };
    });
}

/** A floor in a line: "2 working · 1 needs you", or that it's quiet. */
export function headline(s: FloorSummary): string {
  const { working, asking, review, idle, asleep } = s.counts;
  const parts = [working && `${working} working`, asking && `${asking} need${asking === 1 ? 's' : ''} you`, review && `${review} to review`, idle && `${idle} idle`, asleep && `${asleep} asleep`].filter(Boolean);
  if (!parts.length) return 'Nobody here yet';
  return parts.join(' · ');
}

/** How long something took or has been going, in a few characters: 42s, 5m, 1h 12m. */
export function fmtSpan(ms: number): string {
  const s = Math.max(0, Math.round(ms / 1000));
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m`;
  return `${Math.floor(m / 60)}h ${m % 60}m`;
}
