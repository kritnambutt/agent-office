// Plays a scenario against an office and records, step by step, what each person's browser sent
// and was sent back, over the WebSocket and HTTP, normalized (normalize.ts) so recordings of two
// runs can be compared.
import WebSocket from 'ws';
import { IGNORED, Normalizer } from './normalize.js';
import { OFFLINE_GH, PASSWORD, type Office } from './office.js';

type Msg = Record<string, unknown>;

export interface HttpExchange {
  who: string;
  method: string;
  path: string;
  body?: unknown;
  status: number;
  /** The response's content type, and its cookie when it sets one. */
  type: string | null;
  cookie?: string;
  /** The response body: JSON as JSON, anything else as its length and first line. */
  reply: unknown;
}

export interface Step {
  step: string;
  sent: { who: string; msg: Msg }[];
  http: HttpExchange[];
  /** What each person was sent during the step, sorted so the order things go out in doesn't count. */
  got: Record<string, Msg[]>;
}

export interface Recording {
  scenario: string;
  steps: Step[];
}

/** How long nothing has to arrive before a step counts as done, and the longest a step may take
 * (the whole suite starts some 30 offices at once, which slows a busy machine down a lot). */
const QUIET_MS = 500;
const MAX_STEP_MS = 30_000;

interface Person {
  cookie?: string;
  ws?: WebSocket;
  got: Msg[];
}

/**
 * Streams sent as often as things change, whose count depends on timing rather than on the office:
 * within a step, only where they end up counts. A terminal's output is joined into one term.data, its
 * screen updates folded into the screen they leave, and only the newest worker.update of a worker
 * and the newest floors are kept.
 */
export function collapse(msgs: Msg[]): Msg[] {
  const out: Msg[] = [];
  const last = new Map<string, number>();
  const keep = (key: string, m: Msg) => {
    const i = last.get(key);
    if (i === undefined) last.set(key, out.push(m) - 1);
    else out[i] = m;
  };
  for (const m of msgs) {
    if (m.t === 'floors' || m.t === 'overview' || m.t === 'meeting') keep(m.t, m);
    else if (m.t === 'worker.update') keep(`worker.update ${(m.worker as { id: string }).id}`, m);
    else if (m.t === 'term.data') {
      const key = `term.data ${m.workerId}`;
      const i = last.get(key);
      if (i === undefined) keep(key, { ...m });
      else out[i] = { ...out[i], data: `${out[i].data}${m.data}` };
    } else if (m.t === 'screen') {
      const key = `screen ${m.workerId}`;
      const i = last.get(key);
      if (i === undefined || m.full) keep(key, { ...m, lines: { ...(m.lines as object) } });
      else out[i] = { ...m, full: out[i].full, lines: { ...(out[i].lines as object), ...(m.lines as object) } };
    } else out.push(m);
  }
  return out;
}

/** What a scenario does: its steps, and inside them what each person does. */
export class Session {
  private people = new Map<string, Person>();
  private steps: Step[] = [];
  private current?: Step;
  private lastAt = Date.now();
  private norm: Normalizer;

  constructor(private readonly office: Office) {
    this.norm = new Normalizer(office.home, office.port);
  }

  private person(who: string): Person {
    let p = this.people.get(who);
    if (!p) this.people.set(who, (p = { got: [] }));
    return p;
  }

  /**
   * Runs one step: what `fn` does, then everything that comes of it until things go quiet. `mask`
   * names keys whose values the office draws at random in this step (where someone stepping out of
   * the elevator stands), which are masked wherever they are in it. With `until`, the step also
   * waits for that to hold, for what takes a while to come (a worker's task being named). `drop`
   * leaves out of the record what comes when it comes (an unwatched terminal's screens, whose
   * keyframes land when they land), though `until` still sees it.
   */
  async step(name: string, fn: () => Promise<void> | void, opts: { mask?: string[]; settle?: number; until?: () => boolean; drop?: (m: Msg) => boolean } = {}): Promise<void> {
    const settle = opts.settle ?? QUIET_MS;
    this.norm.extra = new Set(opts.mask);
    for (const p of this.people.values()) p.got = [];
    this.current = { step: name, sent: [], http: [], got: {} };
    this.lastAt = Date.now();
    await fn();
    const start = Date.now();
    const done = () => Date.now() - this.lastAt >= settle && (!opts.until || opts.until());
    while (!done() && Date.now() - start < MAX_STEP_MS) await new Promise((r) => setTimeout(r, 50));
    if (!done()) throw new Error(`step "${name}" didn't settle in ${MAX_STEP_MS / 1000}s`);
    const step = this.current;
    for (const [who, p] of this.people) {
      if (!p.got.some((m) => !opts.drop?.(m))) continue;
      const msgs = collapse(p.got.filter((m) => !opts.drop?.(m))).map((m) => this.norm.message(m));
      step.got[who] = msgs.sort((a, b) => (JSON.stringify(a) < JSON.stringify(b) ? -1 : 1));
    }
    this.steps.push(step);
    this.current = undefined;
    this.norm.extra = new Set();
  }

  /** An HTTP request, as `who`'s browser (with their cookie, and keeping the one it's given). */
  async http(who: string, method: string, path: string, body?: unknown): Promise<HttpExchange> {
    const p = this.person(who);
    const headers: Record<string, string> = { origin: this.office.base };
    if (p.cookie) headers.cookie = p.cookie;
    if (body !== undefined) headers['content-type'] = 'application/json';
    const res = await fetch(this.office.base + path, { method, headers, body: body === undefined ? undefined : JSON.stringify(body), redirect: 'manual' });
    const setCookie = res.headers.get('set-cookie');
    if (setCookie) p.cookie = /Max-Age=0/i.test(setCookie) ? undefined : setCookie.split(';')[0];
    const type = res.headers.get('content-type');
    const text = await res.text();
    let reply: unknown;
    if (type?.includes('json')) reply = JSON.parse(text);
    else if (res.status >= 300 && res.status < 400) reply = { location: res.headers.get('location') };
    else reply = { length: text.length > 0 ? 'some' : 0, first: text.split('\n')[0].slice(0, 60) };
    const ex: HttpExchange = { who, method, path, ...(body === undefined ? {} : { body }), status: res.status, type, ...(setCookie ? { cookie: this.cookieShape(setCookie) } : {}), reply };
    const out = this.norm.value(ex, ['http']) as HttpExchange;
    this.current?.http.push(out);
    this.lastAt = Date.now();
    return ex;
  }

  /** A cookie's attributes, in a fixed order: its name and value are normalized. */
  private cookieShape(c: string): string {
    const [first, ...attrs] = c.split(';').map((s) => s.trim());
    return [first, ...attrs.sort()].join('; ');
  }

  /** Signs `who` in with the office password and opens their WebSocket, `query` saying where they stand. */
  async enter(who: string, query: Record<string, string | number>): Promise<void> {
    const p = this.person(who);
    if (!p.cookie) await this.http(who, 'POST', '/api/login', { password: PASSWORD });
    const q = new URLSearchParams(Object.entries({ name: who, ...query }).map(([k, v]) => [k, String(v)]));
    const ws = new WebSocket(`${this.office.base.replace('http', 'ws')}/ws?${q}`, { headers: { cookie: p.cookie!, origin: this.office.base } });
    p.ws = ws;
    ws.on('message', (raw) => {
      const msg = JSON.parse(raw.toString()) as Msg;
      if (IGNORED.has(msg.t as string)) return;
      // A background refresh can finish after the first join under load. Only
      // discard the test double's own offline notification, never real errors.
      if ((msg.t === 'gh.issues' || msg.t === 'gh.pulls') && (msg.state as { error?: string })?.error === OFFLINE_GH) return;
      p.got.push(msg);
      this.lastAt = Date.now();
    });
    await new Promise<void>((resolve, reject) => {
      ws.once('open', () => resolve());
      ws.once('error', reject);
    });
  }

  /** `who`'s browser sends a message. */
  send(who: string, msg: Msg): void {
    const p = this.person(who);
    if (!p.ws) throw new Error(`${who} isn't in`);
    p.ws.send(JSON.stringify(msg));
    this.current?.sent.push({ who, msg: this.norm.message(msg) });
    this.lastAt = Date.now();
  }

  /** The newest message of type t `who` got in the step just run (not normalized), for ids to use next. */
  last(who: string, t: string, where: (m: Msg) => boolean = () => true): Msg | undefined {
    return this.person(who).got.filter((m) => m.t === t && where(m)).at(-1);
  }

  /** Every message of type t `who` got in the step just run, oldest first (not normalized). */
  all(who: string, t: string): Msg[] {
    return this.person(who).got.filter((m) => m.t === t);
  }

  /** `who` closes their tab. */
  async leave(who: string): Promise<void> {
    const p = this.person(who);
    const ws = p.ws;
    if (!ws) return;
    p.ws = undefined;
    // Signed out by the office: already gone.
    if (ws.readyState === ws.CLOSED) return;
    const closed = new Promise<void>((resolve) => ws.once('close', () => resolve()));
    ws.close();
    await closed;
  }

  recording(scenario: string): Recording {
    return { scenario, steps: this.steps };
  }

  async close(): Promise<void> {
    for (const who of this.people.keys()) await this.leave(who);
  }
}
