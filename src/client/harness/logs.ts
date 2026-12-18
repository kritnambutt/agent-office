// The right panel's Log: everything the open session did, off its event log (internal/events, the
// same log the Replay page plays back): prompts, tool calls (✓ or ✗ once they end), hooks, subagents
// coming and going, what it spent. It follows the log live while the panel shows it, sticks to the
// bottom unless you've scrolled up, and a box filters the lines.

import { store } from '../state';
import { h } from '../ui/dom';
import { describe, short, type ReplayEvent } from '../replay/timeline';

/** The most lines kept on screen; older ones drop off the top. */
const MAX_ROWS = 1500;
/** Kinds that say nothing a person reads for: the model-call steps, and a tool ending (it marks its start instead). */
const QUIET = new Set(['step.start', 'step.end', 'tool.end']);
/** How soon to try again when a session has no log yet. */
const RETRY_MS = 5000;

const KIND_CLASS: Partial<Record<ReplayEvent['kind'], string>> = {
  hire: 'mark', ask: 'mark', prompt: 'prompt', resume: 'mark', exit: 'mark', home: 'mark',
  'tool.start': 'tool', permission: 'ask', notify: 'note', 'subagent.start': 'agent', 'subagent.stop': 'agent',
  'turn.end': 'turn', 'turn.fail': 'bad', interrupt: 'bad', error: 'bad', guard: 'guard', usage: 'usage',
};

export interface LogsView {
  el: HTMLElement;
  /** Shows this session's log (null: none open). */
  show(workerId: string | null): void;
  /** Stops following (the panel folded or went to another tab). */
  stop(): void;
}

const clock = (at: number) => new Date(at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false });

export function logsView(): LogsView {
  const title = h('div.hx-lg-who');
  const meta = h('div.hx-lg-meta');
  const filter = h('input.hx-lg-filter', { type: 'search', placeholder: 'Filter the log', 'aria-label': 'Filter the log', spellcheck: 'false' }) as HTMLInputElement;
  const list = h('div.hx-lg-list', { role: 'log', 'aria-live': 'off' });
  const empty = h('p.hx-r-empty');
  const el = h('div.hx-lg', {}, h('div.hx-lg-head', {}, title, meta, filter), list, empty);

  let worker: string | null = null;
  let source: EventSource | null = null;
  let retry: ReturnType<typeof setTimeout> | undefined;
  let lastSeq = 0;
  /** A tool call's line, by its call id, so its end can mark it. */
  const calls = new Map<string, HTMLElement>();
  let pending: ReplayEvent[] = [];
  let frame = 0;

  const say = (text: string) => {
    empty.textContent = text;
    empty.hidden = !text;
  };

  function matches(row: HTMLElement): boolean {
    const q = filter.value.trim().toLowerCase();
    return !q || (row.textContent ?? '').toLowerCase().includes(q);
  }

  function row(e: ReplayEvent): HTMLElement | null {
    if (e.kind === 'tool.end') {
      const start = e.call ? calls.get(e.call) : undefined;
      if (start) {
        start.classList.add(e.ok === false ? 'failed' : 'ok');
        if (e.ok === false && e.text) start.title = e.text;
        if (e.call) calls.delete(e.call);
        return null;
      }
      if (e.ok !== false) return null;
    }
    if (QUIET.has(e.kind) && !(e.kind === 'tool.end' && e.ok === false)) return null;
    const r = h('div.hx-lg-row', { class: KIND_CLASS[e.kind] ?? 'other' }, h('time', { datetime: new Date(e.at).toISOString() }, clock(e.at)), h('span', {}, describe(e)));
    if (e.kind === 'tool.end') r.classList.add('failed');
    if (e.kind === 'tool.start' && e.call) calls.set(e.call, r);
    if (e.agent) r.classList.add('sub');
    r.hidden = !matches(r);
    return r;
  }

  function flush() {
    frame = 0;
    const atBottom = list.scrollHeight - list.scrollTop - list.clientHeight < 40;
    const rows = pending.map(row).filter((r): r is HTMLElement => !!r);
    pending = [];
    list.append(...rows);
    while (list.childElementCount > MAX_ROWS) list.firstElementChild!.remove();
    if (list.childElementCount) say('');
    if (atBottom) list.scrollTop = list.scrollHeight;
  }

  function stop() {
    source?.close();
    source = null;
    clearTimeout(retry);
  }

  function follow() {
    stop();
    const w = worker ? store.workers.get(worker) : undefined;
    if (!w || !store.floor) return;
    const mine = worker;
    source = new EventSource(`/api/replay/${encodeURIComponent(store.floor)}/${encodeURIComponent(w.id)}/stream?after=${lastSeq}`);
    source.onmessage = (msg) => {
      if (worker !== mine) return;
      const e = JSON.parse(msg.data) as ReplayEvent;
      lastSeq = Math.max(lastSeq, e.seq);
      pending.push(e);
      if (!frame) frame = requestAnimationFrame(flush);
    };
    source.onerror = () => {
      // A 404 (no log yet: it hasn't done anything) closes it; a dropped connection retries by itself.
      if (source?.readyState !== EventSource.CLOSED) return;
      if (!list.childElementCount) say('Nothing in its log yet.');
      retry = setTimeout(() => worker === mine && follow(), RETRY_MS);
    };
  }

  function renderHead() {
    const w = worker ? store.workers.get(worker) : undefined;
    title.textContent = w ? (w.task?.name ?? w.title ?? w.name) : '';
    const u = w?.usage;
    const bits = [w?.name, w?.provider, u?.model, u ? `${short(u.input + u.output + u.cacheRead + u.cacheWrite)} tokens` : '', u?.cost ? `$${u.cost.toFixed(2)}` : ''];
    const working = (w?.subagents ?? []).filter((s) => s.status === 'working').length;
    if (working) bits.push(`${working} subagent${working > 1 ? 's' : ''} working`);
    meta.textContent = bits.filter(Boolean).join(' · ');
  }

  filter.addEventListener('input', () => {
    for (const r of list.children) (r as HTMLElement).hidden = !matches(r as HTMLElement);
  });
  // Esc clears the filter here, rather than reaching anything behind it.
  filter.addEventListener('keydown', (e) => e.key === 'Escape' && filter.value && (e.stopPropagation(), (filter.value = ''), filter.dispatchEvent(new Event('input'))));
  store.on('workers', () => worker && renderHead());

  return {
    el,
    show(id) {
      renderHead();
      if (id === worker && source) return;
      if (id !== worker) {
        worker = id;
        lastSeq = 0;
        calls.clear();
        pending = [];
        list.replaceChildren();
        renderHead();
      }
      if (!id) say('Open a session to see what it does here: its prompts, tool calls, hooks and subagents, as they happen.');
      else if (!list.childElementCount) say('Reading its log…');
      if (id) follow();
      else stop();
    },
    stop,
  };
}
