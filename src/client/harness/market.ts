// Settings › Marketplace: topic presets (video editing, 3D modelling…) that install the tools,
// skills and MCP servers a kind of work needs in one go, with each item ticked or not, plus every
// skill and MCP server on its own. The office keeps the catalog and installs (internal/deps,
// /api/setup/market); skills and servers land in a plugin per topic, which Settings › Plugins turns off.
// It is built to stay short with a hundred entries: one line each, descriptions in tooltips, presets
// folded until opened, and a search box with tabs above.

import './market.css';
import '../ui/setup.css';
import { store } from '../state';
import { h, toast } from '../ui/dom';
import type { SetupItem } from '../ui/setup';

interface PresetItem extends SetupItem {
  picked: boolean;
  canRemove?: boolean;
}
interface Preset {
  id: string;
  title: string;
  why: string;
  items: PresetItem[];
}
interface Market {
  presets: Preset[];
  skills: PresetItem[];
  servers: PresetItem[];
}
type Tab = 'all' | 'presets' | 'skills' | 'servers';

const FAST_MS = 800;
const SLOW_MS = 5000;
const KIND: Record<string, string> = { tool: 'Tool', model: 'Model', skill: 'Skills', mcp: 'MCP', app: 'App', permission: 'Permission' };
const TABS: { id: Tab; label: string }[] = [
  { id: 'all', label: 'All' },
  { id: 'presets', label: 'Presets' },
  { id: 'skills', label: 'Skills' },
  { id: 'servers', label: 'MCP servers' },
];
const INTRO = 'Everything a kind of work needs, in one go: the tools, the agent skills and the MCP servers. Open a preset to untick what you don’t want. Skills and servers go into a plugin per topic, so new sessions get them and Settings › Plugins turns them off.';

const active = (it: SetupItem) => it.job?.state === 'queued' || it.job?.state === 'running';

/** The tooltip for an entry: what it's for, then where it is or what it waits on. */
const tip = (it: SetupItem) => [it.why, it.found.ok && it.found.where ? `Installed: ${it.found.where}` : '', it.found.blocked ? `Needs ${it.found.blocked}` : ''].filter(Boolean).join('\n\n');

const matches = (q: string, ...text: (string | undefined)[]) => !q || text.some((t) => t?.toLowerCase().includes(q));

async function call(path: string, body?: Record<string, unknown>): Promise<{ market: Market; busy: boolean } | string> {
  try {
    const res = await fetch(path, body ? { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body), credentials: 'same-origin' } : { cache: 'no-store', credentials: 'same-origin' });
    const json = (await res.json()) as { market: Market; busy: boolean; error?: string };
    if (!res.ok) return json.error ?? `The office answered ${res.status}`;
    return json;
  } catch {
    return 'Couldn’t reach the office';
  }
}

let current: { close(): void } | null = null;

/** The Marketplace pane's elements; it keeps itself up to date while it's open. */
export function marketPane(): HTMLElement[] {
  current?.close();
  const list = h('div.mk-list');
  let market: Market | null = null;
  let problem = '';
  let closed = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let tab: Tab = 'all';
  let query = '';
  /** What the person has ticked or unticked, by preset and need; the rest follow the catalog. */
  const ticks = new Map<string, boolean>();
  /** Presets opened and failure logs shown. */
  const open = new Set<string>();

  const refresh = async () => {
    clearTimeout(timer);
    const r = await call('/api/setup/market');
    if (closed) return;
    if (typeof r === 'string') problem = r;
    else ((market = r.market), (problem = ''));
    paint();
    const all = market ? [...market.presets.flatMap((p) => p.items), ...market.skills, ...market.servers] : [];
    timer = setTimeout(() => void refresh(), all.some(active) ? FAST_MS : SLOW_MS);
  };
  const act = async (path: string, ids: string[]) => {
    const r = await call(path, { ids });
    if (typeof r === 'string') toast(r, 'warn');
    else market = r.market;
    paint();
    void refresh();
  };
  const toggle = (key: string) => (open.has(key) ? open.delete(key) : open.add(key), paint());

  /** A line under an entry while it installs or after it failed; nothing otherwise. */
  const status = (it: SetupItem): HTMLElement | null => {
    const j = it.job;
    if (j && active(it)) {
      const pct = j.progress >= 0 ? Math.round(j.progress * 100) : -1;
      return h(
        'div.mk-status',
        {},
        j.state === 'running' ? h('div.setup-bar', { class: pct < 0 ? 'unknown' : '' }, h('i', { style: pct >= 0 ? `width:${pct}%` : '' })) : null,
        h('small', {}, j.state === 'queued' ? 'Waiting its turn' : `${j.step ?? 'Starting'}${pct >= 0 ? ` · ${pct}%` : ''}`),
      );
    }
    if (j?.state !== 'failed') return null;
    const key = `log:${it.id}`;
    return h(
      'div.mk-status.failed',
      {},
      h('small', { title: j.error ?? '' }, j.error ?? 'It didn’t install'),
      j.log?.length ? h('button.setup-more', { type: 'button', onclick: () => toggle(key) }, open.has(key) ? 'Hide' : 'Details') : null,
      open.has(key) && j.log?.length ? h('pre.setup-log', {}, j.log.join('\n')) : null,
    );
  };

  const mark = (it: SetupItem) =>
    h('span.setup-mark', { class: it.found.ok ? 'ok' : active(it) ? 'busy' : it.job?.state === 'failed' || it.found.blocked ? 'miss' : 'opt', 'aria-hidden': 'true' }, it.found.ok ? '✓' : it.job?.state === 'failed' ? '!' : '');

  /** Title, kind and size on one line; the description waits in the tooltip. */
  const label = (it: SetupItem, kind = true) =>
    h('div.mk-label', {}, h('b', {}, it.title), kind ? h('small.setup-tag', {}, KIND[it.kind] ?? it.kind) : null, it.size && !it.found.ok ? h('small', {}, it.size) : null);

  const presetRow = (p: Preset): HTMLElement => {
    const admin = store.me.admin;
    const ticked = (it: PresetItem) => ticks.get(`${p.id}:${it.id}`) ?? it.picked;
    const todo = p.items.filter((it) => !it.found.ok && it.canInstall && !active(it) && ticked(it));
    const busy = p.items.some(active);
    const failed = p.items.some((it) => it.job?.state === 'failed');
    const have = p.items.filter((it) => it.found.ok).length;
    const done = p.items.filter((it) => it.picked).every((it) => it.found.ok);
    const removable = p.items.filter((it) => it.canRemove);
    const shown = open.has(p.id) || (!!query && p.items.some((it) => matches(query, it.title, it.why)));
    const missing = p.items.filter((it) => !it.found.ok).length;
    const action = !admin
      ? null
      : todo.length && !busy
        ? h('button.btn.small.primary', { type: 'button', onclick: () => void act('/api/setup/install', todo.map((it) => it.id)) }, todo.length === missing ? 'Install' : `Install ${todo.length}`)
        : null;
    const items = p.items.map((it) => {
      const box = h('input', { type: 'checkbox', checked: it.found.ok || ticked(it), disabled: !admin || it.found.ok || active(it) || !it.canInstall, 'aria-label': `Install ${it.title}` }) as HTMLInputElement;
      box.addEventListener('change', () => (ticks.set(`${p.id}:${it.id}`, box.checked), paint()));
      return h('li.mk-item', { title: tip(it) }, it.found.ok || active(it) || it.job?.state === 'failed' ? mark(it) : box, h('div', {}, label(it), status(it)));
    });
    return h(
      'li.mk-row.mk-preset',
      { 'data-id': p.id, class: shown ? 'open' : '' },
      h(
        'div.mk-line',
        {},
        h('button.mk-fold', { type: 'button', title: p.why, 'aria-expanded': String(shown), onclick: () => toggle(p.id) }, h('span.mk-chev', { 'aria-hidden': 'true' }, '›'), h('b', {}, p.title)),
        h('small.mk-count', { class: done ? 'ok' : failed ? 'bad' : '' }, done ? 'Installed' : busy ? 'Installing…' : failed ? 'Something failed' : `${have}/${p.items.length}`),
        h('div.mk-act', {}, action),
      ),
      shown
        ? h(
            'div.mk-body',
            {},
            h('ul.mk-items', {}, ...items),
            admin && removable.length && !busy ? h('button.setup-more', { type: 'button', title: `Takes away ${removable.map((it) => it.title).join(', ')}`, onclick: () => void act('/api/setup/remove', [p.id]) }, 'Remove what it installed') : null,
          )
        : null,
    );
  };

  const single = (it: PresetItem): HTMLElement => {
    const admin = store.me.admin;
    const button = !admin || active(it)
      ? null
      : it.found.ok
        ? it.canRemove
          ? h('button.btn.small', { type: 'button', onclick: () => void act('/api/setup/remove', [it.id]) }, 'Remove')
          : null
        : it.canInstall && !it.found.blocked
          ? h('button.btn.small.primary', { type: 'button', onclick: () => void act('/api/setup/install', [it.id]) }, it.job?.state === 'failed' ? 'Retry' : 'Install')
          : null;
    return h('li.mk-row', { 'data-id': it.id, title: tip(it) }, h('div.mk-line', {}, mark(it), label(it, false), h('div.mk-act', {}, button)), status(it));
  };

  const group = (title: string, rows: HTMLElement[]) => (rows.length ? h('section.mk-group', {}, h('h4', {}, title, h('small', {}, String(rows.length))), h('ul.mk-rows', {}, ...rows)) : null);

  const tabs = h('div.mk-tabs', { role: 'tablist' });
  const search = h('input.mk-search', { type: 'search', placeholder: 'Search the marketplace', 'aria-label': 'Search the marketplace' }) as HTMLInputElement;
  search.addEventListener('input', () => ((query = search.value.trim().toLowerCase()), paint()));
  search.addEventListener('keydown', (e) => e.key === 'Escape' && search.value && (e.stopPropagation(), (search.value = ''), (query = ''), paint()));

  const paint = () => {
    if (!market) return list.replaceChildren(h('p.setup-note', {}, problem || 'Opening the marketplace…'));
    const presets = market.presets.filter((p) => matches(query, p.title, p.why, p.id, ...p.items.flatMap((it) => [it.title, it.why])));
    const skills = market.skills.filter((it) => matches(query, it.title, it.why, it.id));
    const servers = market.servers.filter((it) => matches(query, it.title, it.why, it.id));
    const count: Record<Tab, number> = { all: presets.length + skills.length + servers.length, presets: presets.length, skills: skills.length, servers: servers.length };
    tabs.replaceChildren(
      ...TABS.map((t) => h('button.mk-tab', { type: 'button', role: 'tab', 'aria-selected': String(tab === t.id), class: tab === t.id ? 'on' : '', onclick: () => ((tab = t.id), paint()) }, t.label, h('small', {}, String(count[t.id])))),
    );
    const groups = [
      tab === 'all' || tab === 'presets' ? group('Presets', presets.map(presetRow)) : null,
      tab === 'all' || tab === 'skills' ? group('Skills', skills.map(single)) : null,
      tab === 'all' || tab === 'servers' ? group('MCP servers', servers.map(single)) : null,
    ].filter((e): e is HTMLElement => !!e);
    list.replaceChildren(...(groups.length ? groups : [h('p.setup-note', {}, query ? `Nothing matches “${query}”.` : 'Nothing here yet.')]));
  };

  current = {
    close() {
      closed = true;
      clearTimeout(timer);
      current = null;
    },
  };
  paint();
  void refresh();
  return [
    h('h3.mk-head', {}, 'Marketplace', h('span.mk-info', { title: INTRO, tabindex: '0', 'aria-label': INTRO }, 'ⓘ')),
    h('div.mk', {}, ...(store.me.admin ? [] : [h('p.setup-note', {}, 'Only whoever runs the office can install things.')]), h('div.mk-bar', {}, search, tabs), list),
  ];
}

/** Stops the pane asking the office for news once Settings closes or shows another pane. */
export function closeMarket() {
  current?.close();
}
