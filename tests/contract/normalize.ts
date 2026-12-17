// Takes out of a recording what changes from run to run (random ids, the clock, the throwaway home,
// the machine's load), so two runs of a scenario, on the Node office or the Go one, can be compared.
// What's left keeps its JSON types, so the Go types can still decode every recorded message.

/**
 * Messages that come on a clock of their own rather than from anything a scenario does (the dog
 * wandering about, the machine's load), so they're left out of recordings altogether.
 */
export const IGNORED = new Set(['dog', 'machine']);

/** A time (ms since 1970) once normalized. */
export const TIME = 1111111111111;

/**
 * Parts of messages that are the machine's or the calendar's rather than the office's, as paths:
 * the message's t, then keys, split by /, with * for any key or index. Masked leaves keep their type (strings
 * become "*", numbers 0), and masked lists come out empty, since how long they are changes too.
 */
const MASK = [
  // The checkout the office runs from, and what upgrading it would bring.
  '*/version',
  '*/upgrade',
  // CPU and memory.
  '*/machine',
  'machine/*',
  // Today's date.
  '*/usage/day',
  'usage/state/day',
  // The jukebox plays on a clock of its own.
  '*/jukebox/startedAt',
  '*/jukebox/elapsed',
  'jukebox/state/startedAt',
  'jukebox/state/elapsed',
  // How long ago the ball was thrown.
  '*/ball/shot/elapsed',
  // The weather's strength is drawn at random.
  '*/sky/intensity',
  'sky/*/intensity',
  // How long ago the boards were last fetched.
  '*/issues/fetchedAt',
  '*/pulls/fetchedAt',
  // A new worker's colour is picked at random.
  'worker.update/worker/color',
  '*/workers/*/color',
  'overview/floors/*/workers/*/info/color',
  // A changed file's size and modification time.
  'changes/state/files/*/sig',
  // An invite's secret.
  'accounts.invited/invite/token',
  'accounts/state/invites/*/token',
  'http/body/token',
];

/**
 * Parts that are emptied altogether ({} for an object), since even which keys they have changes:
 * the dog wanders on a clock of its own, and says where it's facing only when it stops. The issues
 * and pull request boards are whatever the machine's gh says (signed in or not, and as whom).
 */
const BLANK = ['*/dog', 'dog/*', '*/issues', '*/pulls', 'issues/*', 'pulls/*'];

/**
 * Parts left out altogether: how long a worker has worked, in milliseconds of the run's own clock,
 * which isn't there at all when a turn took under a millisecond.
 */
const DROP = ['worker.update/worker/workedMs', '*/workers/*/workedMs', 'overview/floors/*/workers/*/info/workedMs'];

/** Parts that come out as "*" whatever they are: the holiday the calendar says it is, or none (null). */
const ANY = ['*/theme/active', 'theme/state/active'];

/**
 * What a terminal snapshot shows, line by line: the Node office serializes xterm.js's screen and the
 * Go one its own copy of it (internal/pty), which put the same screen in different escape sequences.
 * Their exact bytes are checked against xterm.js in tests/go-pty.test.ts; here only the text counts.
 */
export function screenText(data: string): string {
  const text = data
    .replace(/\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)/g, '') // OSC (titles, links)
    .replace(/\x1b\[[0-?]*[ -/]*[@-~]/g, '') // CSI (colours, modes, the cursor)
    .replace(/\x1b[()][0-9A-Za-z]|\x1b[=>78DEHMc]/g, ''); // charsets and the rest
  const lines = text.split(/\r?\n/).map((l) => l.replace(/\r/g, '').trimEnd());
  while (lines.length && !lines[lines.length - 1]) lines.pop();
  return lines.join('\n');
}

/** An object with its keys in order: which order a server writes them in doesn't count. */
const sorted = (entries: [string, unknown][]) => Object.fromEntries(entries.sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)));

const blank = (v: unknown) => (Array.isArray(v) ? [] : v && typeof v === 'object' ? {} : mask(v));

const match = (pattern: string, at: string[]) => {
  const p = pattern.split('/');
  return p.length === at.length && p.every((seg, i) => seg === '*' || seg === at[i]);
};

function mask(v: unknown): unknown {
  if (typeof v === 'string') return '*';
  if (typeof v === 'number') return 0;
  if (Array.isArray(v)) return [];
  if (v && typeof v === 'object') return Object.fromEntries(Object.entries(v).map(([k, x]) => [k, mask(x)]));
  return v;
}

// Ids the office makes up: a connection's (10 hex digits), a worker's, an invite's, a git sha.
const ID = /^(?:[0-9a-f]{7,40}|w-[0-9a-z-]+|[0-9a-z]{8,12}-[0-9a-z]{4,})$/;

export class Normalizer {
  private ids = new Map<string, string>();
  constructor(private readonly home: string, private readonly port: number) {}

  /** The same id gets the same stand-in all through a run: <id1>, <id2>... in the order first seen. */
  id(s: string): string {
    let n = this.ids.get(s);
    if (!n) this.ids.set(s, (n = `<id${this.ids.size + 1}>`));
    return n;
  }

  string(s: string): string {
    if (this.ids.has(s)) return this.ids.get(s)!;
    let out = s.split(this.home).join('<home>').split(`:${this.port}`).join(':<port>');
    out = out.replace(/ao_session_\d+=[^;]*/g, 'ao_session_<port>=<cookie>');
    // A worker's worktree and branch are named after it and the start of its id: office/pixel-1a2b.
    out = out.replace(/((?:office|worktrees)\/[a-z]+)-[0-9a-f]{4}(?![0-9a-z])/g, '$1-<wt>');
    if (ID.test(out)) return this.id(out);
    return out;
  }

  /** Keys masked wherever they are, for the step being recorded (see Session.step). */
  extra = new Set<string>();

  value(v: unknown, at: string[]): unknown {
    if (DROP.some((p) => match(p, at))) return undefined;
    if (ANY.some((p) => match(p, at))) return '*';
    if (BLANK.some((p) => match(p, at))) return blank(v);
    if (MASK.some((p) => match(p, at)) || this.extra.has(at[at.length - 1])) return mask(v);
    if (typeof v === 'string') return this.string(v);
    if (typeof v === 'number') return v > 1.5e12 && v < 2.5e12 ? TIME : v === this.port ? 4600 : v;
    if (Array.isArray(v)) return v.map((x) => this.value(x, [...at, '*']));
    if (v && typeof v === 'object') {
      const entries = Object.entries(v).map(([k, x]): [string, unknown] => [this.string(k), this.value(x, [...at, k])]);
      // An HTTP reply's keys stay in the order they came: both offices write them in the same one.
      return at[0] === 'http' ? Object.fromEntries(entries) : sorted(entries);
    }
    return v;
  }

  /** A message, either way: paths in MASK start with its t. */
  message(m: Record<string, unknown>): Record<string, unknown> {
    const t = typeof m.t === 'string' ? m.t : '?';
    if (t === 'term.snapshot' && typeof m.data === 'string') m = { ...m, data: screenText(m.data) };
    return sorted(Object.entries(m).map(([k, v]) => [k, this.value(v, [t, k])]));
  }
}
