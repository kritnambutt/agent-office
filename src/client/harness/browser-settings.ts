// Settings › Browser & web: the web tools every session gets (search, fetch, download), whose cookies
// downloads use, and the office's own browser (which program, shown or out of sight). The office's
// owner changes them; the server keeps them in the office's custom folder (/api/browser).

import { store } from '../state';
import { h, toast } from '../ui/dom';
import { openBrowser } from './browser';

interface BrowserState {
  browser: { on: boolean; app?: string; window?: boolean };
  web: boolean;
  cookies: string;
  apps: { name: string; installed: boolean }[];
  running: boolean;
  profile: string;
  tools: Record<string, boolean>;
  tabs: { id: string; title: string; url: string; owner?: string }[];
}

const APP_LABELS: Record<string, string> = { chrome: 'Google Chrome', edge: 'Microsoft Edge', brave: 'Brave', chromium: 'Chromium' };
const COOKIES = ['', 'chrome', 'brave', 'edge', 'firefox', 'safari', 'chromium', 'opera', 'vivaldi'];
const COOKIE_LABELS: Record<string, string> = { '': 'None', ...APP_LABELS, firefox: 'Firefox', safari: 'Safari', opera: 'Opera', vivaldi: 'Vivaldi' };

let state: BrowserState | null = null;
let problem = '';
let sites = '';
let importing = false;

async function load(body?: Record<string, unknown>): Promise<boolean> {
  try {
    const res = await fetch('/api/browser', body ? { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) } : { cache: 'no-store' });
    const json = await res.json();
    if (!res.ok) {
      if (body) toast(json.error ?? 'Couldn’t save that', 'warn');
      else problem = json.error ?? 'Couldn’t read the browser’s settings';
      return false;
    }
    state = json as BrowserState;
    problem = '';
    const n = (json as { imported?: number }).imported ?? 0;
    if (n) toast(`Brought ${n} cookie${n === 1 ? '' : 's'} into the office’s browser`);
    return true;
  } catch {
    problem = 'Couldn’t reach the office';
    return false;
  }
}

/** Settings' pane; repaint is called once what it shows has changed. */
export function browserPane(repaint: () => void): HTMLElement[] {
  if (store.me.account) return [h('h3', {}, 'Browser & web'), h('p.hx-set-note', {}, 'Only the office’s owner can use its browser and change these: it keeps the owner’s sign-ins.')];
  if (!state && !problem) {
    void load().then(repaint);
    return [h('p.hx-set-note', {}, 'Loading…')];
  }
  if (!state) return [h('p.hx-set-note', {}, problem)];
  const s = state;
  const change = (body: Record<string, unknown>) => void load(body).then(repaint);
  const seg = (label: string, options: { id: string; label: string; disabled?: boolean }[], now: string, pick: (id: string) => void) =>
    h(
      'div.hx-seg',
      { role: 'group', 'aria-label': label },
      ...options.map((o) => h('button', { type: 'button', class: now === o.id ? 'on' : '', 'aria-pressed': now === o.id ? 'true' : 'false', disabled: o.disabled, onclick: () => pick(o.id) }, o.label)),
    );
  const onOff = (label: string, on: boolean, pick: (on: boolean) => void) =>
    seg(label, [{ id: 'on', label: 'On' }, { id: 'off', label: 'Off' }], on ? 'on' : 'off', (id) => pick(id === 'on'));
  const missing = ['yt-dlp', 'gallery-dl', 'ffmpeg'].filter((t) => !s.tools[t]);
  const installed = s.apps.filter((a) => a.installed);
  const from = COOKIE_LABELS[s.cookies] ?? s.cookies;
  const bringIn = () => {
    importing = true;
    repaint();
    void load({ import: s.cookies, sites }).then(() => {
      importing = false;
      repaint();
    });
  };
  return [
    h('h3', {}, 'Web tools'),
    h('p.hx-set-note', {}, 'search (DuckDuckGo, no key), fetch (a page as text, a YouTube video as its captions) and download (videos with yt-dlp, picture posts with gallery-dl, files by their own address) for every new session.'),
    onOff('Web tools', s.web, (on) => change({ web: on })),
    missing.length
      ? h('p.hx-set-note', {}, `Not installed: ${missing.join(', ')}. In a terminal: brew install ${missing.join(' ')}`)
      : h('p.hx-set-note', {}, 'yt-dlp, gallery-dl and ffmpeg are installed.'),
    h('h3', {}, 'Your sign-ins'),
    h('p.hx-set-note', {}, 'For sites you have to be signed in to (a private Instagram, an age-gated video), downloads use the cookies of a browser you’re signed in with, and the office’s browser can bring them in below. Only your own workers get them. macOS may ask for your password the first time.'),
    seg('Cookies from', COOKIES.map((c) => ({ id: c, label: COOKIE_LABELS[c] ?? c })), s.cookies, (c) => change({ cookies: c })),
    h('h3', {}, 'The office’s browser'),
    h('p.hx-set-note', {}, 'A real browser on a profile of its own that your workers drive, one tab each. Sign in to sites in it once and they use those sign-ins. Only your own workers get it.'),
    onOff('Browser tools', s.browser.on, (on) => change({ on })),
    h('p.hx-set-note', {}, installed.length ? 'Which browser:' : 'No Chrome, Edge, Brave or Chromium is installed. Install Google Chrome.'),
    seg('Which browser', [{ id: '', label: 'First installed' }, ...s.apps.map((a) => ({ id: a.name, label: APP_LABELS[a.name] ?? a.name, disabled: !a.installed }))], s.browser.app ?? '', (app) => change({ app })),
    h('p.hx-set-note', {}, 'Out of sight, you watch and take over in the Browser pane. In a window, it’s also on your screen.'),
    seg('Shown', [{ id: 'off', label: 'Out of sight' }, { id: 'on', label: 'In a window' }], s.browser.window ? 'on' : 'off', (id) => change({ window: id === 'on' })),
    h(
      'p.hx-set-note',
      {},
      s.cookies
        ? `Bring your sign-ins in from ${from}: only the sites you list (instagram.com, x.com), or every site when you list none. It copies them once; sign-ins made later need bringing in again.`
        : 'To bring your sign-ins in from a browser you use, pick it under Your sign-ins.',
    ),
    h(
      'div.hx-bw-import',
      {},
      h('input', { type: 'text', placeholder: 'Sites, e.g. instagram.com x.com (blank: every site)', value: sites, 'aria-label': 'Sites to bring sign-ins in for', oninput: (e: Event) => (sites = (e.target as HTMLInputElement).value) }),
      h('button.btn', { type: 'button', disabled: !s.cookies || !installed.length || importing, onclick: bringIn }, importing ? 'Bringing them in…' : `Bring in from ${s.cookies ? from : '…'}`),
    ),
    h(
      'div.hx-set-actions',
      {},
      h('small.hx-set-where', {}, `${s.profile} · ${s.running ? `running, ${s.tabs.length} tab${s.tabs.length === 1 ? '' : 's'}` : 'not running'}`),
      s.running ? h('button.btn', { type: 'button', onclick: () => change({ quit: true }) }, 'Close it') : null,
      h('button.btn.primary', { type: 'button', disabled: !installed.length, onclick: () => openBrowser() }, 'Open the browser'),
    ),
  ];
}

/** Forgets what was read, so the pane reads it again next time Settings opens. */
export function closeBrowserSettings() {
  state = null;
  problem = '';
}
