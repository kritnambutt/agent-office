// What the phone's chat and files show, worked out without a page (chat.ts and files.ts draw it),
// so tests can check it in Node.

/** One line of the chat, as /api/conversation gives it. */
export interface ChatMessage {
  role: 'you' | 'agent' | 'step' | 'note';
  text?: string;
  tool?: string;
  at?: number;
  cut?: boolean;
}

export interface ChatPage {
  source: 'claude' | 'codex' | 'log';
  messages: ChatMessage[];
  mark: string;
}

/** A run of steps between two things said, drawn as one line that opens to show them. */
export interface Group {
  kind: 'say' | 'steps' | 'note';
  messages: ChatMessage[];
}

/** The chat in the groups it's drawn as: each thing said on its own, each run of steps together. */
export function groupMessages(ms: ChatMessage[]): Group[] {
  const out: Group[] = [];
  for (const m of ms) {
    const kind = m.role === 'step' ? 'steps' : m.role === 'note' ? 'note' : 'say';
    const last = out[out.length - 1];
    if (kind === 'steps' && last?.kind === 'steps') last.messages.push(m);
    else out.push({ kind, messages: [m] });
  }
  return out;
}

/** What a run of steps says folded: how many, and the tools, most used first. */
export function stepsLabel(steps: ChatMessage[]): string {
  const count = new Map<string, number>();
  for (const s of steps) count.set(s.tool || 'tool', (count.get(s.tool || 'tool') ?? 0) + 1);
  const tools = [...count.entries()].sort((a, b) => b[1] - a[1]).map(([t, n]) => (n > 1 ? `${t} ×${n}` : t));
  const shown = tools.slice(0, 3).join(', ') + (tools.length > 3 ? '…' : '');
  return `${steps.length} step${steps.length === 1 ? '' : 's'} · ${shown}`;
}

/** A clock time for a message: just the time today, the day before that. */
export function when(at: number | undefined, now = Date.now()): string {
  if (!at) return '';
  const d = new Date(at);
  const today = new Date(now).toDateString() === d.toDateString();
  return today ? d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) : d.toLocaleDateString([], { day: 'numeric', month: 'short' });
}

/** A size as people say it: 12 KB, 3.4 MB. */
export function sizeLabel(n: number | undefined): string {
  if (!n) return '0 B';
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${Math.round(n / 1024)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

/** The folders on the way to path, each with where it leads: [["Files", ""], ["src", "src"], …]. */
export function crumbs(path: string): [string, string][] {
  const out: [string, string][] = [['Files', '']];
  const parts = path.split('/').filter(Boolean);
  parts.forEach((p, i) => out.push([p, parts.slice(0, i + 1).join('/')]));
  return out;
}
