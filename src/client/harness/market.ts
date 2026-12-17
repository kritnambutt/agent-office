// Settings › Marketplace: topic presets (video editing, 3D modelling…) that install the tools,
// skills and MCP servers a kind of work needs in one go, with each item ticked or not, plus every
// skill and MCP server on its own. The office keeps the catalog and installs (internal/deps,
// /api/setup/market); skills and servers land in a plugin per topic, which Settings › Plugins turns off.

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

const FAST_MS = 800;
const SLOW_MS = 5000;
const KIND: Record<string, string> = { tool: 'Tool', model: 'Model', skill: 'Skills', mcp: 'MCP server', app: 'App', permission: 'Permission' };

const active = (it: SetupItem) => it.job?.state === 'queued' || it.job?.state === 'running';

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
  const el = h('div.mk');
  let market: Market | null = null;
  let problem = '';
  let closed = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  /** What the person has ticked or unticked, by preset and need; the rest follow the catalog. */
  const ticks = new Map<string, boolean>();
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

  const status = (it: SetupItem): HTMLElement | null => {
    const j = it.job;
    if (j && active(it)) {
      const pct = j.progress >= 0 ? Math.round(j.progress * 100) : -1;
      return h(
        'div.setup-progress',
        {},
        j.state === 'running' ? h('div.setup-bar', { class: pct < 0 ? 'unknown' : '' }, h('i', { style: pct >= 0 ? `width:${pct}%` : '' })) : null,
        h('div.setup-step', {}, h('span', {}, j.state === 'queued' ? 'Waiting its turn' : `${j.step ?? 'Starting'}${pct >= 0 ? ` · ${pct}%` : ''}`)),
      );
    }
    if (j?.state === 'failed') {
      const key = `log:${it.id}`;
      return h(
        'div.setup-progress.failed',
        {},
        h('div.setup-step', {}, h('span', {}, j.error ?? 'It didn’t install'), j.log?.length ? h('button.setup-more', { type: 'button', onclick: () => (open.has(key) ? open.delete(key) : open.add(key), paint()) }, open.has(key) ? 'Hide details' : 'Details') : null),
        open.has(key) && j.log?.length ? h('pre.setup-log', {}, j.log.join('\n')) : null,
      );
    }
    if (it.found.ok) return h('p.setup-where', { title: it.found.where ?? '' }, it.found.where ?? 'Installed');
    if (it.found.blocked) return h('p.setup-where.miss', {}, `Needs ${it.found.blocked}`);
    return null;
  };

  const mark = (it: SetupItem) => h('span.setup-mark', { class: it.found.ok ? 'ok' : active(it) ? 'busy' : 'opt', 'aria-hidden': 'true' }, it.found.ok ? '✓' : '');

  const presetCard = (p: Preset): HTMLElement => {
    const admin = store.me.admin;
    const ticked = (it: PresetItem) => ticks.get(`${p.id}:${it.id}`) ?? it.picked;
    const todo = p.items.filter((it) => !it.found.ok && it.canInstall && !active(it) && ticked(it));
    const busy = p.items.some(active);
    const done = p.items.filter((it) => it.picked).every((it) => it.found.ok);
    const removable = p.items.filter((it) => it.canRemove);
    const rows = p.items.map((it) => {
      const box = h('input', { type: 'checkbox', checked: it.found.ok || ticked(it), disabled: !admin || it.found.ok || active(it) || !it.canInstall, 'aria-label': `Install ${it.title}` }) as HTMLInputElement;
      box.addEventListener('change', () => (ticks.set(`${p.id}:${it.id}`, box.checked), paint()));
      return h(
        'li.mk-item',
        {},
        it.found.ok || active(it) ? mark(it) : box,
        h('div.setup-text', {}, h('div.setup-title', {}, h('b', {}, it.title), h('small.setup-tag', {}, KIND[it.kind] ?? it.kind), it.size && !it.found.ok ? h('small', {}, it.size) : null), h('p.setup-why', {}, it.why), status(it)),
      );
    });
    return h(
      'section.mk-preset',
      { 'data-id': p.id, class: done ? 'done' : '' },
      h('header', {}, h('h3', {}, p.title), done ? h('span.mk-done', {}, 'Installed') : null),
      h('p.setup-why', {}, p.why),
      h('ul.mk-items', {}, ...rows),
      admin
        ? h(
            'div.mk-actions',
            {},
            todo.length ? h('button.btn.small.primary', { type: 'button', disabled: busy, onclick: () => void act('/api/setup/install', todo.map((it) => it.id)) }, todo.length === p.items.filter((it) => !it.found.ok).length ? `Install all (${todo.length})` : `Install ${todo.length} ticked`) : null,
            removable.length && !busy ? h('button.btn.small', { type: 'button', onclick: () => void act('/api/setup/remove', [p.id]) }, 'Remove its skills and servers') : null,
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
          ? h('button.btn.small.primary', { type: 'button', onclick: () => void act('/api/setup/install', [it.id]) }, it.job?.state === 'failed' ? 'Try again' : 'Install')
          : null;
    return h('li.setup-row', { 'data-id': it.id }, mark(it), h('div.setup-text', {}, h('div.setup-title', {}, h('b', {}, it.title), it.size && !it.found.ok ? h('small', {}, it.size) : null), h('p.setup-why', {}, it.why), status(it)), h('div.setup-actions', {}, button));
  };

  const paint = () => {
    if (!market) return el.replaceChildren(h('p.setup-note', {}, problem || 'Opening the marketplace…'));
    el.replaceChildren(
      h('p.setup-note', {}, 'Everything a kind of work needs, in one go: the tools, the agent skills and the MCP servers. Untick what you don’t want. Skills and servers go into a plugin per topic, so new sessions get them and Plugins turns them off.'),
      ...(store.me.admin ? [] : [h('p.setup-note', {}, 'Only whoever runs the office can install things on its computer.')]),
      h('div.mk-presets', {}, ...market.presets.map(presetCard)),
      ...[
        market.skills.length ? h('section.setup-group', {}, h('h3', {}, 'Skills'), h('ul.setup-list', {}, ...market.skills.map(single))) : null,
        market.servers.length ? h('section.setup-group', {}, h('h3', {}, 'MCP servers'), h('ul.setup-list', {}, ...market.servers.map(single))) : null,
      ].filter((e): e is HTMLElement => !!e),
    );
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
  return [h('h3', {}, 'Marketplace'), el];
}

/** Stops the pane asking the office for news once Settings closes or shows another pane. */
export function closeMarket() {
  current?.close();
}
