// The 🧠 Agents tab's numbers (the replay page): one worker's profile and a floor's workers side by
// side, as /api/profiles gives them (internal/agentstats), and the token chart's line. Pure, so the
// tests can check them; agents-view.ts draws them.

export interface Prompt { at: number; by?: string; text: string }
export interface Call { at: number; tool: string; args?: string; ok?: boolean; ms?: number; agent?: string }
export interface ToolStat { name: string; calls: number; fails: number; totalMs: number; maxMs: number }
export interface Point { at: number; input: number; output: number; cache: number; cost: number }
export interface Turns { done: number; failed: number; interrupted: number; totalMs: number }

export interface Profile {
  worker: string;
  name?: string;
  provider?: string;
  models?: string[];
  first?: number;
  last?: number;
  events: number;
  doing?: string;
  running: string[];
  prompts: Prompt[];
  context: number;
  compacts: number[];
  sessions: number;
  total: { input: number; output: number; cacheRead: number; cacheWrite: number; cost: number; calls: number };
  history: Point[];
  tools: ToolStat[];
  calls: Call[];
  turns: Turns;
  agents: Record<string, number>;
  denied: number;
  asked: number;
}

export interface Row {
  worker: string;
  name?: string;
  provider?: string;
  live: boolean;
  last: number;
  doing?: string;
  tokens: number;
  cost: number;
  context: number;
  toolCalls: number;
  toolFails: number;
  turns: Turns;
  compacts: number;
}

export interface FloorStats { workers: Row[]; tools: ToolStat[]; failing: ToolStat[] }

/** A share as a whole percent, "—" with nothing to share. */
export function percent(part: number, whole: number): string {
  return whole > 0 ? `${Math.round((100 * part) / whole)}%` : '—';
}

/** A length of time in the largest unit that reads well. */
export function duration(ms: number): string {
  if (ms < 1000) return `${Math.round(ms)}ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(ms < 10_000 ? 1 : 0)}s`;
  if (ms < 3_600_000) return `${Math.round(ms / 60_000)}m`;
  return `${(ms / 3_600_000).toFixed(1)}h`;
}

/** Tokens a point has used in all. */
export const tokensAt = (p: Point) => p.input + p.output + p.cache;

/**
 * The token history as an SVG polyline's points in a w×h box: time across (or, with every point at
 * the same time, by order), tokens up. Empty with fewer than two points.
 */
export function line(history: Point[], w: number, h: number): string {
  if (history.length < 2) return '';
  const t0 = history[0].at;
  const span = history[history.length - 1].at - t0;
  const top = Math.max(...history.map(tokensAt), 1);
  return history
    .map((p, i) => {
      const x = span > 0 ? ((p.at - t0) / span) * w : (i / (history.length - 1)) * w;
      const y = h - (tokensAt(p) / top) * h;
      return `${x.toFixed(1)},${y.toFixed(1)}`;
    })
    .join(' ');
}

/** Where a floor's tokens went: each worker's share of them, the largest first, small ones folded. */
export function shares(rows: Row[], keep = 6): { name: string; tokens: number }[] {
  const sorted = [...rows].filter((r) => r.tokens > 0).sort((a, b) => b.tokens - a.tokens);
  const out = sorted.slice(0, keep).map((r) => ({ name: r.name || r.worker, tokens: r.tokens }));
  const rest = sorted.slice(keep).reduce((sum, r) => sum + r.tokens, 0);
  if (rest > 0) out.push({ name: `${sorted.length - keep} other${sorted.length - keep === 1 ? '' : 's'}`, tokens: rest });
  return out;
}
