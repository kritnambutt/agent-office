// The spend panel's numbers (the replay page's 💰 tab): the stretches it offers, and the ledger's
// days as bars. Pure, so the tests can check them; spend-view.ts draws them.

/** A tally of what was spent, as /api/spend gives one (internal/events Tally). */
export interface Tally {
  model?: string;
  input: number;
  output: number;
  cacheRead: number;
  cacheWrite: number;
  cost: number;
  calls: number;
  costUnknown?: boolean;
}

export interface SpendWorker {
  floor: string;
  floorName: string;
  id: string;
  name: string;
  provider?: string;
  live: boolean;
  total: Tally;
  models: Tally[];
}

export interface SpendDay {
  day: string;
  cost: number;
  input: number;
  output: number;
  cacheRead: number;
  cacheWrite: number;
  calls: number;
}

/** The answer to /api/spend. */
export interface Spend {
  since?: number;
  until?: number;
  total: Tally;
  models: Tally[];
  workers: SpendWorker[];
  ledger?: { total: SpendDay; today: SpendDay; day: string; budget?: number; pauseHiring: boolean; days: SpendDay[] };
}

export type Range = 'today' | '7d' | '30d' | 'all';
export const RANGES: { id: Range; label: string }[] = [
  { id: 'today', label: 'Today' },
  { id: '7d', label: '7 days' },
  { id: '30d', label: '30 days' },
  { id: 'all', label: 'All' },
];

/** Where a stretch starts (ms), by the clock of the browser: midnight today, or that many days back from it. 0 for all. */
export function rangeSince(range: Range, now: Date): number {
  if (range === 'all') return 0;
  const midnight = new Date(now.getFullYear(), now.getMonth(), now.getDate());
  const back = range === 'today' ? 0 : range === '7d' ? 6 : 29;
  midnight.setDate(midnight.getDate() - back);
  return midnight.getTime();
}

/** YYYY-MM-DD of d, by its own day (as the ledger names days). */
export function dayKey(d: Date): string {
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

/** The last n days up to today, oldest first, each with what the ledger has for it (nothing spent when it has none). */
export function lastDays(days: readonly SpendDay[], today: string, n: number): SpendDay[] {
  const by = new Map(days.map((d) => [d.day, d]));
  const [y, m, d] = today.split('-').map(Number);
  const out: SpendDay[] = [];
  for (let i = n - 1; i >= 0; i--) {
    const key = dayKey(new Date(y, m - 1, d - i));
    out.push(by.get(key) ?? { day: key, cost: 0, input: 0, output: 0, cacheRead: 0, cacheWrite: 0, calls: 0 });
  }
  return out;
}

/** Every token in t. */
export function tokensOf(t: Pick<Tally, 'input' | 'output' | 'cacheRead' | 'cacheWrite'>): number {
  return (t.input || 0) + (t.output || 0) + (t.cacheRead || 0) + (t.cacheWrite || 0);
}

/** A cost as the panel writes it: $1.50, ≥ $1.50 when some of it had no price, — for none known. */
export function money(t: Pick<Tally, 'cost' | 'costUnknown'>): string {
  if (t.costUnknown && !t.cost) return '—';
  return `${t.costUnknown ? '≥ ' : ''}$${t.cost.toFixed(2)}`;
}

/** How much of the prompt was read from the cache, 0 to 1 (what caching saved), null with no input. */
export function cacheShare(t: Pick<Tally, 'input' | 'cacheRead' | 'cacheWrite'>): number | null {
  const all = (t.input || 0) + (t.cacheRead || 0) + (t.cacheWrite || 0);
  return all ? (t.cacheRead || 0) / all : null;
}
