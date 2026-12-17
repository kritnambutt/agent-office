// The replay page's 🧠 Agents tab: a floor's workers side by side (where the tokens went, which tools
// fail), and one worker's profile: what it's on now and the prompts that put it there, about how much
// context its last model call read, its tokens over time, its tools and its latest calls. Everything
// is off the event log, so it's there for workers long gone home; a live one refreshes every 5s.

import { h, timeAgo } from '../ui/dom';
import { duration, line, percent, shares, tokensAt, type FloorStats, type Profile } from './agents';
import { short } from './timeline';

const REFRESH = 5000;
const CHART_W = 600;
const CHART_H = 120;
let timer: ReturnType<typeof setTimeout> | null = null;

interface Floor { id: string; name: string }

async function get<T>(url: string): Promise<T | null> {
  const res = await fetch(url, { credentials: 'same-origin' });
  if (res.status === 401) location.href = `/login?next=${encodeURIComponent(location.pathname + location.search)}`;
  return res.ok ? ((await res.json()) as T) : null;
}

const tile = (label: string, value: string, sub = '') =>
  h('div.sp-tile', {}, h('span.sp-label', {}, label), h('strong.sp-value', {}, value), sub ? h('span.sp-sub', {}, sub) : '');
const card = (title: string, ...body: (HTMLElement | string)[]) => h('section.sp-card', {}, h('h3', {}, title), ...body);
const table = (head: string[], rows: HTMLElement[]) =>
  h('table.sp-table', {}, h('thead', {}, h('tr', {}, ...head.map((x, i) => h(i ? 'th.num' : 'th', {}, x)))), h('tbody', {}, ...rows));

function chart(p: Profile): HTMLElement | string {
  const points = line(p.history, CHART_W, CHART_H);
  if (!points) return h('p.sp-empty', {}, p.history.length ? 'One usage report so far.' : 'Its CLI reported no usage in the log.');
  const last = p.history[p.history.length - 1];
  const label = `Tokens over time: ${short(tokensAt(last))} in all by ${new Date(last.at).toLocaleString()}`;
  return h('div.ag-chart', {},
    h('span.sp-axis', {}, short(Math.max(...p.history.map(tokensAt)))),
    (() => {
      const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
      svg.setAttribute('viewBox', `0 0 ${CHART_W} ${CHART_H}`);
      svg.setAttribute('preserveAspectRatio', 'none');
      svg.setAttribute('role', 'img');
      svg.setAttribute('aria-label', label);
      svg.classList.add('ag-svg');
      const pl = document.createElementNS('http://www.w3.org/2000/svg', 'polyline');
      pl.setAttribute('points', points);
      svg.append(pl);
      for (const at of p.compacts) {
        const t0 = p.history[0].at, span = last.at - t0;
        if (span <= 0 || at < t0 || at > last.at) continue;
        const x = (((at - t0) / span) * CHART_W).toFixed(1);
        const mark = document.createElementNS('http://www.w3.org/2000/svg', 'line');
        mark.setAttribute('x1', x); mark.setAttribute('x2', x); mark.setAttribute('y1', '0'); mark.setAttribute('y2', String(CHART_H));
        mark.classList.add('ag-compact');
        svg.append(mark);
      }
      return svg;
    })(),
  );
}

function profileView(p: Profile, live: boolean, replay: () => void): HTMLElement {
  const turns = p.turns.done + p.turns.failed + p.turns.interrupted;
  const tools = p.tools.reduce((n, t) => n + t.calls, 0);
  const fails = p.tools.reduce((n, t) => n + t.fails, 0);
  const subs = Object.entries(p.agents).map(([k, n]) => `${k} ×${n}`).join(', ');
  return h('div.ag-profile', {},
    h('div.ag-head', {},
      h('h2', {}, `${live ? '🟢' : '⚪'} ${p.name || p.worker}`),
      h('span.sp-sub', {}, [p.provider, ...(p.models ?? [])].filter(Boolean).join(' · ')),
      h('button.btn', { type: 'button', onclick: replay }, '⏪ Replay it')),
    h('div.sp-tiles', {},
      tile('Now', p.doing || '—', p.running.length ? `running ${p.running.join(', ')}` : p.last ? `last event ${timeAgo(p.last)}` : ''),
      tile('Context at its last call', p.context ? `≈${short(p.context)}` : '—', `${p.compacts.length} compaction${p.compacts.length === 1 ? '' : 's'} · ${p.sessions} session${p.sessions === 1 ? '' : 's'}`),
      tile('Tokens', short(p.total.input + p.total.output + p.total.cacheRead + p.total.cacheWrite), `$${p.total.cost.toFixed(2)} · ${percent(p.total.cacheRead, p.total.input + p.total.cacheRead + p.total.cacheWrite)} from cache`),
      tile('Turns', String(turns), `${p.turns.failed} failed · ${p.turns.interrupted} cut short${p.turns.done ? ` · ${duration(p.turns.totalMs / turns)} each` : ''}`),
      tile('Tool calls', String(tools), `${percent(fails, tools)} failed${p.denied ? ` · ${p.denied} denied by the guard` : ''}${subs ? ` · subagents ${subs}` : ''}`)),
    card('Its latest prompts', p.prompts.length
      ? h('ol.ag-prompts', {}, ...[...p.prompts].reverse().map((q) => h('li', {}, h('span.sp-sub', {}, `${new Date(q.at).toLocaleString()}${q.by ? ` · ${q.by}` : ''}`), h('p', {}, q.text))))
      : h('p.sp-empty', {}, 'No prompt in the log.')),
    card('Tokens over time (dashes: its context was compacted)', chart(p)),
    card('Its tools', p.tools.length
      ? table(['Tool', 'Calls', 'Failed', 'Time', 'Longest'], p.tools.map((t) =>
          h('tr', {}, h('td', {}, t.name), h('td.num', {}, String(t.calls)), h('td.num', { class: t.fails ? 'ag-bad' : '' }, t.fails ? `${t.fails} (${percent(t.fails, t.calls)})` : '0'),
            h('td.num', {}, duration(t.totalMs)), h('td.num', {}, duration(t.maxMs)))))
      : h('p.sp-empty', {}, 'No tool calls in the log.')),
    card('Its latest tool calls', p.calls.length
      ? h('ul.ag-calls', {}, ...[...p.calls].reverse().map((c) =>
          h('li', { class: c.ok === false ? 'ag-bad' : '' },
            h('b', {}, `${c.ok === undefined ? '⏳' : c.ok ? '✔' : '✖'} ${c.tool}`),
            c.agent ? h('span.sp-sub', {}, ` in ${c.agent}`) : '',
            c.args ? h('code', {}, c.args) : '',
            h('span.sp-sub', {}, ` ${c.ms ? duration(c.ms) : ''} · ${timeAgo(c.at)}`))))
      : ''),
  );
}

function floorView(f: FloorStats, pick: (worker: string) => void): HTMLElement[] {
  const total = f.workers.reduce((n, w) => n + w.tokens, 0);
  const split = shares(f.workers);
  return [
    card('Workers on this floor (click one for its profile)', f.workers.length
      ? table(['Worker', 'Doing', 'Tokens', 'Cost', 'Context', 'Tool calls', 'Failed', 'Turns', 'Compactions'], f.workers.map((w) =>
          h('tr.sp-row', { onclick: () => pick(w.worker) },
            h('td', {}, `${w.live ? '🟢' : '⚪'} ${w.name || w.worker}`, w.provider ? h('span.sp-sub', {}, ` ${w.provider}`) : ''),
            h('td.num', {}, w.doing ?? ''), h('td.num', {}, short(w.tokens)), h('td.num', {}, `$${w.cost.toFixed(2)}`),
            h('td.num', {}, w.context ? `≈${short(w.context)}` : '—'), h('td.num', {}, String(w.toolCalls)),
            h('td.num', { class: w.toolFails ? 'ag-bad' : '' }, percent(w.toolFails, w.toolCalls)),
            h('td.num', {}, `${w.turns.done}${w.turns.failed ? ` (${w.turns.failed} failed)` : ''}`), h('td.num', {}, String(w.compacts)))))
      : h('p.sp-empty', {}, 'No worker on this floor has a log yet.')),
    split.length ? card('Where the tokens went', h('div.ag-split', {}, ...split.map((s) =>
      h('div.ag-share', { style: `flex: ${s.tokens}`, title: `${s.name}: ${short(s.tokens)} (${percent(s.tokens, total)})` }, h('span', {}, `${s.name} ${percent(s.tokens, total)}`))))) : '',
    f.failing.length ? card('Tools that fail most', table(['Tool', 'Calls', 'Failed'], f.failing.map((t) =>
      h('tr', {}, h('td', {}, t.name), h('td.num', {}, String(t.calls)), h('td.num.ag-bad', {}, `${t.fails} (${percent(t.fails, t.calls)})`))))) : '',
    f.tools.length ? card('Tools across the floor', table(['Tool', 'Calls', 'Time', 'Longest'], f.tools.map((t) =>
      h('tr', {}, h('td', {}, t.name), h('td.num', {}, String(t.calls)), h('td.num', {}, duration(t.totalMs)), h('td.num', {}, duration(t.maxMs)))))) : '',
  ].filter((x): x is HTMLElement => !!x);
}

/** Draws the tab into root for floor (the first one when it's not given) and, given one, a worker's profile. */
export async function showAgents(root: HTMLElement, floor: string, worker: string, go: (floor: string, worker: string) => void): Promise<void> {
  if (timer) clearTimeout(timer);
  const list = await get<{ floors: Floor[] }>('/api/replay');
  if (!list) {
    root.replaceChildren(h('p.rp-note', {}, 'The Agents tab reads the event log the office keeps of every worker, and this office keeps none.'));
    return;
  }
  const floors = list.floors;
  floor = floors.some((f) => f.id === floor) ? floor : (floors[0]?.id ?? '');
  if (!floor) {
    root.replaceChildren(h('p.rp-note', {}, 'Add a project first.'));
    return;
  }
  const sel = h('select', { 'aria-label': 'Floor', onchange: () => go(sel.value, '') }, ...floors.map((f) => h('option', { value: f.id }, f.name))) as HTMLSelectElement;
  sel.value = floor;
  const back = worker ? h('button.btn', { type: 'button', onclick: () => go(floor, '') }, '← All workers') : '';
  const bar = h('div.sp-ranges', {}, sel, back);
  if (worker) {
    const got = await get<{ profile: Profile; live: boolean }>(`/api/profiles/${encodeURIComponent(floor)}/${encodeURIComponent(worker)}`);
    if (!got) {
      root.replaceChildren(bar, h('p.rp-note', {}, 'That worker has no log on this floor.'));
      return;
    }
    root.replaceChildren(bar, profileView(got.profile, got.live, () => (location.href = `/replay?floor=${encodeURIComponent(floor)}&worker=${encodeURIComponent(worker)}`)));
    if (got.live) timer = setTimeout(() => { if (!document.hidden) void showAgents(root, floor, worker, go); else timer = setTimeout(() => void showAgents(root, floor, worker, go), REFRESH); }, REFRESH);
    return;
  }
  const stats = await get<FloorStats>(`/api/profiles/${encodeURIComponent(floor)}`);
  root.replaceChildren(bar, ...(stats ? floorView(stats, (w) => go(floor, w)) : [h('p.rp-note', {}, "Couldn't read this floor's logs.")]),
    h('p.sp-foot', {}, "Context is about how many tokens a worker's last model call read (its input and cache over its calls), when its CLI reports usage per call. Everything here is from the event log, so it's kept across restarts."));
}
