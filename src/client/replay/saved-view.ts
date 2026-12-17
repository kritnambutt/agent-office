// Spend per route, and what squeeze and the code tools spared the workers, as cards: the replay
// page's 💰 tab shows them under the rest, and the office's 💰 panel (features/spend) on its own.

import { h } from '../ui/dom';
import { cutShare, money, SAVER_NAMES, tokensOf, type SavedLine, type Spend } from './spend';
import { short } from './timeline';

const pct = (x: number | null) => (x === null ? '—' : `${Math.round(x * 100)}%`);

function table(head: string[], rows: (string | HTMLElement)[][]): HTMLElement {
  return h('table.sp-table', {},
    h('thead', {}, h('tr', {}, ...head.map((x, i) => h(i ? 'th.num' : 'th', {}, x)))),
    h('tbody', {}, ...rows.map((r) => h('tr', {}, ...r.map((c, i) => h(i ? 'td.num' : 'td', {}, c))))));
}

/** Per route: what the workers on each CLI spent. */
export function routesCard(data: Spend): HTMLElement | string {
  const routes = data.routes ?? [];
  if (!routes.length) return '';
  return h('section.sp-card', {},
    h('h3', {}, 'Per route (the CLI the workers run on)'),
    table(['Route', 'Workers', 'Tokens', 'Cache read', 'Cost'], routes.map((r) => [r.route, String(r.workers), short(tokensOf(r.total)), short(r.total.cacheRead), money(r.total)])));
}

const savedRow = (l: SavedLine, label: string): string[] => [label, String(l.runs), short(l.raw), short(l.kept), `~${short(l.saved)}`];

/** What the savers spared: per saver, per worker and per command, and the commands that slipped through uncut. */
export function savedCards(data: Spend): HTMLElement[] {
  const s = data.saved;
  if (!s) return [];
  const head = ['', 'Runs', 'Handed (bytes)', 'Kept (bytes)', 'Tokens saved'];
  const cards: HTMLElement[] = [
    h('section.sp-card', {},
      h('h3', {}, `Tokens saved, about ${short(s.saved)} (${pct(cutShare(s))} of what the savers were handed was cut)`),
      s.runs
        ? table(['Saver', ...head.slice(1)], s.by.map((l) => savedRow(l, SAVER_NAMES[l.key] ?? l.key)))
        : h('p.sp-empty', {}, 'Nothing was squeezed or looked up with the code tools in this stretch.')),
  ];
  if (s.workers.length) cards.push(h('section.sp-card', {}, h('h3', {}, 'Saved per worker'), table(['Worker', ...head.slice(1)], s.workers.map((l) => savedRow(l, l.name || l.key)))));
  if (s.commands.length) cards.push(h('section.sp-card', {}, h('h3', {}, 'Saved per command'), table(['Command', ...head.slice(1)], s.commands.map((l) => savedRow(l, `${l.by === 'office-code' ? '🧭' : '🗜️'} ${l.key}`)))));
  cards.push(h('section.sp-card', {},
    h('h3', {}, 'Slipped through uncut (no filter for them yet)'),
    s.slipped.length
      ? table(['Command', 'Runs', 'Output (bytes)', 'About tokens'], s.slipped.map((x) => [x.command, String(x.runs), short(x.out), short(x.tokens)]))
      : h('p.sp-empty', {}, 'No big shell output went into a context uncut.'),
    h('p.sp-foot', {}, 'Claude Code’s shell commands of 2 kB of output or more that squeeze had no filter for. A filter in squeeze’s filters folder would cut them next time.')));
  return cards;
}
