// Setup: what the office's features need on its computer (whisper-server and its model for
// dictation, yt-dlp, gallery-dl and ffmpeg for downloads, Tailscale for the phone, macOS's
// permissions for computer use), and installing it with its progress, so nobody has to open a
// terminal (internal/deps, /api/setup). The list comes from the office; this only shows it.
//
// It opens by itself the first time something new is missing (checkSetup, from the harness), from a
// feature that needs something (openSetup('Dictation')), and as a pane of the harness's Settings.

import './setup.css';
import { store } from '../state';
import { h, openModal, toast, type Modal } from './dom';
import { inDesktop } from '../shared/outside';
import { micWorked, micWorkedBefore } from '../shared/mic-allowed';

interface JobView {
  state: 'queued' | 'running' | 'done' | 'failed' | 'canceled';
  progress: number;
  step?: string;
  log?: string[];
  error?: string;
}

export interface SetupItem {
  id: string;
  title: string;
  feature: string;
  why: string;
  size?: string;
  kind: 'tool' | 'model' | 'permission' | 'app';
  optional?: boolean;
  found: { ok: boolean; where?: string; note?: string; blocked?: string };
  canInstall: boolean;
  openLabel?: string;
  job?: JobView;
}

interface SetupState {
  items: SetupItem[];
  busy: boolean;
}

/** The ids the person has seen missing, so the window opens by itself only for something new. */
const SEEN_KEY = 'hive-deck.setup.seen';
/** How often an open window asks again: often while installing, now and then otherwise (a switch flipped in System Settings). */
const FAST_MS = 800;
const SLOW_MS = 4000;

async function call(path: string, body?: Record<string, unknown>): Promise<SetupState | string> {
  try {
    const res = await fetch(path, body ? { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body), credentials: 'same-origin' } : { cache: 'no-store', credentials: 'same-origin' });
    const json = (await res.json()) as SetupState & { error?: string };
    if (!res.ok) return json.error ?? `The office answered ${res.status}`;
    return json;
  } catch {
    return 'Couldn’t reach the office';
  }
}

const active = (j?: JobView) => j?.state === 'queued' || j?.state === 'running';

// ---- The microphone: the page asks for it itself, so it's checked here, not by the office -------

type MicState = 'granted' | 'prompt' | 'denied' | 'unknown';

async function micState(): Promise<MicState> {
  try {
    const p = await navigator.permissions.query({ name: 'microphone' as PermissionName });
    // In the app WebKit says 'prompt' at every start, though it won't ask: trust that it worked.
    if (p.state === 'prompt' && inDesktop() && micWorkedBefore()) return 'granted';
    return p.state;
  } catch {
    return 'unknown';
  }
}

async function askMic(): Promise<boolean> {
  try {
    const stream = await navigator.mediaDevices.getUserMedia({ audio: true });
    stream.getTracks().forEach((t) => t.stop());
    micWorked(true);
    return true;
  } catch {
    micWorked(false);
    return false;
  }
}

// ---- The panel -----------------------------------------------------------------------------------

export interface SetupPanel {
  el: HTMLElement;
  close(): void;
}

/** The list, kept up to date while it's open. focus is a feature to scroll to and mark. */
export function setupPanel(focus?: string): SetupPanel {
  const el = h('div.setup');
  let state: SetupState | null = null;
  let problem = '';
  let mic: MicState = 'unknown';
  let closed = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  /** The installs whose output is showing. */
  const opened = new Set<string>();
  let scrolled = false;

  const refresh = async () => {
    clearTimeout(timer);
    const [r, m] = await Promise.all([call('/api/setup'), micState()]);
    if (closed) return;
    if (typeof r === 'string') problem = r;
    else ((state = r), (problem = ''));
    mic = m;
    paint();
    const fast = state?.busy || state?.items.some((i) => active(i.job));
    timer = setTimeout(() => void refresh(), fast ? FAST_MS : SLOW_MS);
  };
  const act = async (path: string, body: Record<string, unknown>) => {
    const r = await call(path, body);
    if (typeof r === 'string') toast(r, 'warn');
    else state = r;
    paint();
    void refresh();
  };
  const install = (ids: string[]) => void act('/api/setup/install', { ids });

  const row = (it: SetupItem): HTMLElement => {
    const j = it.job;
    const running = active(j);
    const ok = it.found.ok;
    const admin = store.me.admin;
    const mark = h('span.setup-mark', { class: ok ? 'ok' : running ? 'busy' : it.optional ? 'opt' : 'miss', 'aria-hidden': 'true' }, ok ? '✓' : running ? '' : '•');
    const title = h('div.setup-title', {}, h('b', {}, it.title), it.size && !ok ? h('small', {}, it.size) : null, it.optional && !ok ? h('small.setup-tag', {}, 'optional') : null);
    const sub = h('p.setup-why', {}, it.why);
    const where = ok ? h('p.setup-where', { title: it.found.where ?? '' }, it.found.where ?? 'Ready') : it.found.note && !j ? h('p.setup-where.miss', {}, it.found.note) : null;

    const buttons: HTMLElement[] = [];
    if (admin && !ok) {
      if (running) buttons.push(h('button.btn.small', { type: 'button', onclick: () => void act('/api/setup/cancel', { id: it.id }) }, 'Cancel'));
      else if (it.canInstall && !it.found.blocked) buttons.push(h('button.btn.small.primary', { type: 'button', onclick: () => install([it.id]) }, j?.state === 'failed' ? 'Try again' : 'Install'));
      if (!running && it.openLabel) buttons.push(h('button.btn.small', { type: 'button', onclick: () => void act('/api/setup/open', { id: it.id }) }, it.openLabel));
      if (!running && it.found.blocked) buttons.push(h('span.setup-blocked', {}, `Needs ${it.found.blocked}`));
    }

    let progress: HTMLElement | null = null;
    if (j && (running || j.state === 'failed')) {
      const pct = j.progress >= 0 ? Math.round(j.progress * 100) : -1;
      const bar = h('div.setup-bar', { class: pct < 0 && running ? 'unknown' : '', role: 'progressbar', 'aria-valuemin': '0', 'aria-valuemax': '100', 'aria-valuenow': pct >= 0 ? String(pct) : undefined }, h('i', { style: pct >= 0 ? `width:${pct}%` : '' }));
      const step = j.state === 'queued' ? 'Waiting its turn' : j.state === 'failed' ? (j.error ?? 'It didn’t install') : `${j.step ?? 'Starting'}${pct >= 0 ? ` · ${pct}%` : ''}`;
      const toggle = j.log?.length
        ? h('button.setup-more', { type: 'button', 'aria-expanded': opened.has(it.id) ? 'true' : 'false', onclick: () => (opened.has(it.id) ? opened.delete(it.id) : opened.add(it.id), paint()) }, opened.has(it.id) ? 'Hide details' : 'Details')
        : null;
      progress = h(
        'div.setup-progress',
        { class: j.state === 'failed' ? 'failed' : '' },
        j.state === 'running' ? bar : null,
        h('div.setup-step', {}, h('span', {}, step), toggle),
        opened.has(it.id) && j.log?.length ? h('pre.setup-log', {}, j.log.join('\n')) : null,
      );
    }
    return h('li.setup-row', { 'data-id': it.id }, mark, h('div.setup-text', {}, title, sub, where, progress), h('div.setup-actions', {}, ...buttons));
  };

  const micRow = (): HTMLElement | null => {
    if (mic === 'unknown' || !navigator.mediaDevices) return null;
    const ok = mic === 'granted';
    const note = mic === 'denied' ? 'Blocked: turn it on for Hive Deck in System Settings › Privacy & Security › Microphone.' : 'Not allowed yet';
    return h(
      'li.setup-row',
      { 'data-id': 'microphone' },
      h('span.setup-mark', { class: ok ? 'ok' : 'miss', 'aria-hidden': 'true' }, ok ? '✓' : '•'),
      h('div.setup-text', {}, h('div.setup-title', {}, h('b', {}, 'Microphone')), h('p.setup-why', {}, 'For dictating into the composer. Asked for by this window, once.'), h('p.setup-where', { class: ok ? '' : 'miss' }, ok ? 'Allowed' : note)),
      h('div.setup-actions', {}, !ok && mic === 'prompt' ? h('button.btn.small.primary', { type: 'button', onclick: () => void askMic().then(() => refresh()) }, 'Allow') : null),
    );
  };

  const paint = () => {
    if (problem && !state) return el.replaceChildren(h('p.setup-note', {}, problem));
    if (!state) return el.replaceChildren(h('p.setup-note', {}, 'Looking at this computer…'));
    const items = state.items;
    const needed = items.filter((i) => !i.optional);
    const ready = needed.filter((i) => i.found.ok).length;
    const todo = needed.filter((i) => !i.found.ok && i.canInstall && !i.found.blocked && !active(i.job));
    const admin = store.me.admin;
    const head = h(
      'div.setup-head',
      {},
      h('p.setup-note', {}, ready === needed.length ? 'Everything the features need is here.' : `${ready} of ${needed.length} ready. Hive Deck installs what’s missing for you, with no terminal.`),
      admin && todo.length ? h('button.btn.primary', { type: 'button', onclick: () => install(['all']) }, `Install everything missing (${todo.length})`) : null,
    );
    const groups: HTMLElement[] = [];
    const features = [...new Set(items.map((i) => i.feature))];
    if (!features.includes('Dictation') && micRow()) features.push('Dictation');
    for (const f of features) {
      const rows = items.filter((i) => i.feature === f).map(row);
      if (f === 'Dictation') {
        const m = micRow();
        if (m) rows.push(m);
      }
      groups.push(h('section.setup-group', { class: f === focus ? 'focus' : '', 'data-feature': f }, h('h3', {}, f), h('ul.setup-list', {}, ...rows)));
    }
    el.replaceChildren(head, ...(admin ? [] : [h('p.setup-note', {}, 'Only whoever runs the office can install things on its computer.')]), ...groups);
    if (focus && !scrolled) {
      scrolled = true;
      el.querySelector('.setup-group.focus')?.scrollIntoView({ block: 'nearest' });
    }
  };

  // Back from System Settings: look straight away, not at the next turn of the timer.
  const back = () => {
    if (document.visibilityState === 'visible') void refresh();
  };
  window.addEventListener('focus', back);
  document.addEventListener('visibilitychange', back);

  paint();
  void refresh();
  return {
    el,
    close() {
      closed = true;
      clearTimeout(timer);
      window.removeEventListener('focus', back);
      document.removeEventListener('visibilitychange', back);
    },
  };
}

// ---- The window, and when it opens by itself ---------------------------------------------------

let open: Modal | null = null;

/** Opens the Setup window, at a feature's needs when focus names one. */
export function openSetup(focus?: string) {
  open?.close();
  const panel = setupPanel(focus);
  const el = h('div.modal.setup-modal', { role: 'dialog', 'aria-label': 'Setup' }, h('header', {}, h('h2', {}, 'Setup')), panel.el);
  open = openModal(el, {
    onClose: () => {
      panel.close();
      open = null;
    },
  });
}

function seen(): Set<string> {
  try {
    return new Set(JSON.parse(localStorage.getItem(SEEN_KEY) ?? '[]') as string[]);
  } catch {
    return new Set();
  }
}

/**
 * Opens the Setup window by itself when something a feature needs is missing that this browser
 * hasn't been shown before: on the first run, and when a new version adds a need.
 */
export async function checkSetup(): Promise<void> {
  if (!store.me.admin) return;
  const r = await call('/api/setup');
  if (typeof r === 'string') return;
  const before = seen();
  const fresh = r.items.filter((i) => !i.optional && !i.found.ok && !before.has(i.id));
  for (const i of r.items) before.add(i.id);
  localStorage.setItem(SEEN_KEY, JSON.stringify([...before]));
  if (fresh.length) openSetup(fresh[0]!.feature);
}

/** Settings' pane: the same list, inside Settings. */
let pane: SetupPanel | null = null;
export function setupPane(): HTMLElement[] {
  pane ??= setupPanel();
  return [h('h3', {}, 'Setup'), pane.el];
}
export function closeSetupPane() {
  pane?.close();
  pane = null;
}
