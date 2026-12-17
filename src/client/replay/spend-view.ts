// The replay page's 💰 tab: what the workers spent, off the event log, per worker, per model and per
// route over a stretch, beside the office's ledger (its days, today against the budget, all time), and
// what squeeze and the code tools saved them (saved-view.ts).

import { h } from '../ui/dom';
import { cacheShare, lastDays, money, rangeSince, RANGES, tokensOf, type Range, type Spend, type Tally } from './spend';
import { routesCard, savedCards } from './saved-view';
import { short } from './timeline';

/** How many of the ledger's days the chart shows. */
const CHART_DAYS = 30;

let range: Range = 'today';

const pct = (x: number | null) => (x === null ? '—' : `${Math.round(x * 100)}%`);

function tallyCells(t: Tally): HTMLElement[] {
  return [
    h('td.num', {}, short(t.input)),
    h('td.num', {}, short(t.output)),
    h('td.num', {}, short(t.cacheRead)),
    h('td.num', {}, pct(cacheShare(t))),
    h('td.num', {}, short(tokensOf(t))),
    h('td.num.strong', {}, money(t)),
  ];
}

const tallyHead = () => ['Input', 'Output', 'Cache read', 'From cache', 'Tokens', 'Cost'].map((x) => h('th.num', {}, x));

function tile(label: string, value: string, sub = ''): HTMLElement {
  return h('div.sp-tile', {}, h('span.sp-label', {}, label), h('strong.sp-value', {}, value), sub ? h('span.sp-sub', {}, sub) : '');
}

/** The ledger's last days as bars: one series, so no legend; each bar says its day and cost on hover. */
function chart(data: Spend): HTMLElement | string {
  const l = data.ledger;
  if (!l) return '';
  const days = lastDays(l.days, l.day, CHART_DAYS);
  const top = Math.max(...days.map((d) => d.cost), l.budget ?? 0, 0.01);
  const bars = days.map((d) => {
    const tip = `${d.day}: $${d.cost.toFixed(2)} · ${short(tokensOf(d))} tokens · ${d.calls} calls`;
    return h('div.sp-col', { title: tip, 'aria-label': tip }, h('div.sp-bar', { style: `height: ${(100 * d.cost) / top}%` }));
  });
  const budget = l.budget ? h('div.sp-budget', { style: `bottom: ${(100 * l.budget) / top}%`, title: `Daily budget $${l.budget.toFixed(2)}` }, h('span', {}, `budget $${l.budget.toFixed(2)}`)) : '';
  return h('section.sp-card', {},
    h('h3', {}, `Spend per day, last ${CHART_DAYS} days (the ledger)`),
    h('div.sp-chart', { role: 'img', 'aria-label': `Spend per day for the last ${CHART_DAYS} days` },
      h('span.sp-axis', {}, `$${top.toFixed(2)}`),
      h('div.sp-plot', {}, ...bars, budget),
    ),
    h('div.sp-days', {}, h('span', {}, days[0].day), h('span', {}, 'today')),
  );
}

/** Draws the panel into root, loading the stretch picked; open goes to a worker's replay. */
export async function showSpend(root: HTMLElement, open: (floor: string, worker: string) => void): Promise<void> {
  const since = rangeSince(range, new Date());
  const res = await fetch(`/api/spend${since ? `?since=${since}` : ''}`, { credentials: 'same-origin' });
  if (!res.ok) {
    root.replaceChildren(h('p.rp-note', {}, res.status === 404 ? 'The spend panel reads the event log the office keeps of every worker, and this office keeps none.' : `Couldn't load the spend (${res.status}).`));
    return;
  }
  const data = (await res.json()) as Spend;
  const l = data.ledger;
  const picker = h('div.sp-ranges', {}, ...RANGES.map((r) =>
    h('button.btn', { type: 'button', class: r.id === range ? 'on' : '', onclick: () => { range = r.id; void showSpend(root, open); } }, r.label)));
  const tiles = h('div.sp-tiles', {},
    tile(`Workers' log, ${RANGES.find((r) => r.id === range)!.label.toLowerCase()}`, money(data.total), `${short(tokensOf(data.total))} tokens · ${pct(cacheShare(data.total))} from cache`),
    l ? tile('Ledger, today', `$${l.today.cost.toFixed(2)}`, l.budget ? `of the $${l.budget.toFixed(2)} budget${l.pauseHiring ? ', hiring pauses at it' : ''}` : 'no daily budget') : '',
    l ? tile('Ledger, all time', `$${l.total.cost.toFixed(2)}`, `${short(tokensOf(l.total))} tokens`) : '',
  );
  const workers = data.workers.length
    ? h('table.sp-table', {},
        h('thead', {}, h('tr', {}, h('th', {}, 'Worker'), h('th', {}, 'Floor'), h('th', {}, 'Models'), ...tallyHead())),
        h('tbody', {}, ...data.workers.map((w) =>
          h('tr.sp-row', { title: 'Replay what it did', onclick: () => open(w.floor, w.id) },
            h('td', {}, `${w.live ? '🟢' : '⚪'} ${w.name}`, w.provider ? h('span.sp-sub', {}, ` ${w.provider}`) : ''),
            h('td', {}, w.floorName),
            h('td', {}, w.models.map((m) => m.model || 'unknown').join(', ')),
            ...tallyCells(w.total),
          ))))
    : h('p.sp-empty', {}, 'No worker spent anything in this stretch.');
  const models = data.models.length
    ? h('table.sp-table', {},
        h('thead', {}, h('tr', {}, h('th', {}, 'Model'), h('th.num', {}, 'Calls'), ...tallyHead())),
        h('tbody', {}, ...data.models.map((m) => h('tr', {}, h('td', {}, m.model || 'unknown'), h('td.num', {}, short(m.calls)), ...tallyCells(m)))))
    : '';
  root.replaceChildren(
    picker,
    tiles,
    chart(data),
    h('section.sp-card', {}, h('h3', {}, 'Per worker (click one to replay it)'), workers),
    models ? h('section.sp-card', {}, h('h3', {}, 'Per model'), models) : '',
    routesCard(data),
    ...savedCards(data),
    h('p.sp-foot', {}, "The workers' log counts what each worker spent since the office began keeping one; the ledger counts every day the office has run. A cost with ≥ had a model with no price (Antigravity's, for one). Tokens saved are an estimate: 4 bytes of output to a token."),
  );
}
