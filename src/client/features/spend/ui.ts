// The office's 💰 panel: what the workers spent today or this week, per route, and what squeeze and
// the code tools saved them, with the shell commands that slipped through uncut. The replay page's 💰
// tab has the rest (per worker and model, the ledger's days).

import './ui.css';
import { rangeSince, money, tokensOf, cutShare, type Range, type Spend } from '../../replay/spend';
import { routesCard, savedCards } from '../../replay/saved-view';
import { short } from '../../replay/timeline';
import { h, openModal } from '../../ui/dom';

const RANGES: { id: Range; label: string }[] = [
  { id: 'today', label: 'Today' },
  { id: '7d', label: '7 days' },
  { id: '30d', label: '30 days' },
];

function tile(label: string, value: string, sub: string): HTMLElement {
  return h('div.sp-tile', {}, h('span.sp-label', {}, label), h('strong.sp-value', {}, value), h('span.sp-sub', {}, sub));
}

/** Opens the panel on today. */
export function openSpendPanel() {
  let range: Range = 'today';
  const body = h('div.body', {}, h('p.sp-empty', {}, 'Loading…'));
  const picker = h('div.sp-ranges', {});
  const full = h('a.btn', { href: '/replay?view=spend', target: '_blank', rel: 'noopener' }, 'Open the full spend page');
  const done = h('button.btn.primary', { type: 'button' }, 'Done');
  const el = h('div.modal.office-spend', { role: 'dialog', 'aria-label': 'Tokens and savings' },
    h('header', {}, h('h2', {}, '💰 Tokens and savings'), picker),
    body,
    h('footer', {}, full, h('span.grow'), done));
  const load = async () => {
    picker.replaceChildren(...RANGES.map((r) => h('button.btn', { type: 'button', class: r.id === range ? 'on' : '', onclick: () => { range = r.id; void load(); } }, r.label)));
    const res = await fetch(`/api/spend?since=${rangeSince(range, new Date())}`, { credentials: 'same-origin' }).catch(() => null);
    if (!res?.ok) {
      body.replaceChildren(h('p.sp-empty', {}, res?.status === 404 ? 'This office keeps no event log to add up.' : `Couldn't load the spend${res ? ` (${res.status})` : ''}.`));
      return;
    }
    const data = (await res.json()) as Spend;
    const s = data.saved;
    const share = s ? cutShare(s) : null;
    body.replaceChildren(
      h('div.sp-tiles', {},
        tile('Spent', money(data.total), `${short(tokensOf(data.total))} tokens by ${data.workers.length} worker${data.workers.length === 1 ? '' : 's'}`),
        tile('Tokens saved, about', s ? short(s.saved) : '0', s?.runs ? `${s.runs} runs, ${share === null ? '—' : `${Math.round(share * 100)}%`} cut` : 'nothing squeezed yet'),
        tile('Slipped through', String(s?.slipped.reduce((n, x) => n + x.runs, 0) ?? 0), s?.slipped.length ? `about ${short(s.slipped.reduce((n, x) => n + x.tokens, 0))} tokens uncut` : 'no big output went in uncut'),
      ),
      routesCard(data),
      ...savedCards(data),
    );
  };
  const modal = openModal(el);
  done.addEventListener('click', () => modal.close());
  void load();
}
