// What Claude Code's model aliases stand for. `opus`, `fable`, `sonnet` and `haiku` always mean
// that family's latest, which Claude Code decides, so the names in shared/providers.ts go stale
// with each new model. A worker's session says which model it really runs (Usage.model), so the
// windows learn from that: once a worker asked for `fable` reports `claude-fable-5-2`, every
// picker calls `fable` "Fable 5.2", in this browser, from then on.

import type { Usage } from '../../shared/protocol';
import { CLAUDE_MODEL_NAMES, claudeModelName, isClaudeModel, type ClaudeModel } from '../../shared/providers';

const KEY = 'hive-deck.claude-aliases';

/** Each alias's model as sessions reported it, and what leaving the model alone ran on ('default'). */
type Learned = Partial<Record<ClaudeModel | 'default', string>>;

let learned: Learned = load();

function load(): Learned {
  try {
    const v: unknown = JSON.parse(localStorage.getItem(KEY) ?? '{}');
    if (!v || typeof v !== 'object') return {};
    return Object.fromEntries(Object.entries(v).filter(([k, n]) => (k === 'default' || isClaudeModel(k)) && typeof n === 'string' && /^[A-Z][a-z]+ \d+(\.\d+)?$/.test(n)));
  } catch {
    return {};
  }
}

/** "Fable 5.2" → [5, 2]. */
const version = (name: string) => (/(\d+)(?:\.(\d+))?$/.exec(name) ?? []).slice(1).map((n) => Number(n ?? 0));
const newer = (a: string, b: string) => {
  const [x, y] = [version(a), version(b)];
  return x[0] !== y[0] ? x[0] > y[0] : x[1] > y[1];
};

/** What an alias stands for now: the newer of what a session showed and what the office was built knowing. */
export function aliasName(alias: ClaudeModel): string {
  const seen = learned[alias];
  return seen && newer(seen, CLAUDE_MODEL_NAMES[alias]) ? seen : CLAUDE_MODEL_NAMES[alias];
}

/** What a Claude Code worker with no model picked ran on last, if one has said. */
export function claudeDefaultName(): string | undefined {
  return learned.default;
}

/** Learns from the workers on hand what their aliases (and no model at all) ran on. */
export function learnClaudeAliases(workers: Iterable<{ provider?: string; model?: string; usage?: Usage }>) {
  let changed = false;
  for (const w of workers) {
    const name = w.provider === 'claude' && w.usage?.model ? claudeModelName(w.usage.model) : undefined;
    if (!name) continue;
    const key = !w.model ? 'default' : isClaudeModel(w.model) ? w.model : null;
    if (!key || learned[key] === name) continue;
    // An alias only ever means its own family, and never goes back to an older one.
    if (key !== 'default' && (!name.toLowerCase().startsWith(`${key} `) || (learned[key] && !newer(name, learned[key]!)))) continue;
    learned = { ...learned, [key]: name };
    changed = true;
  }
  if (!changed) return;
  try {
    localStorage.setItem(KEY, JSON.stringify(learned));
  } catch {
    // storage blocked: it's learned again next time
  }
}
