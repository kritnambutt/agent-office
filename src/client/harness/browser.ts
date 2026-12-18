// The Browser pane: the office's own browser (internal/chrome), one tab at a time, drawn live from
// its screencast. Click, scroll and type on it to take over from a worker, or to sign in to a site
// once so the workers can use it. The tabs along the top say whose each one is.

import './browser.css';
import { store } from '../state';
import { h, openModal, toast } from '../ui/dom';

interface LiveTab {
  id: string;
  title: string;
  url: string;
  owner?: string;
}

type LiveMsg =
  | { t: 'frame'; data: string; w: number; h: number }
  | { t: 'tabs'; tabs: LiveTab[]; active: string }
  | { t: 'toast'; text: string }
  | { t: 'error'; text: string };

/** Who a tab is for, by the id the browser tools saved it under. */
function ownerName(owner?: string): string {
  if (!owner) return '';
  if (owner === 'person') return 'You';
  if (owner === 'terminal') return 'Terminal';
  return store.workers.get(owner)?.name ?? 'A worker';
}

/** Modifier bits as DevTools counts them: Alt 1, Ctrl 2, Meta 4, Shift 8. */
const mods = (e: KeyboardEvent | MouseEvent | WheelEvent) => (e.altKey ? 1 : 0) | (e.ctrlKey ? 2 : 0) | (e.metaKey ? 4 : 0) | (e.shiftKey ? 8 : 0);

export interface BrowserView {
  /** The tabs, the address bar and the live page, without a window around them. */
  el: HTMLElement;
  focus(): void;
  /** Stops the live picture (closes its connection). */
  close(): void;
}

/** The live browser, to put in a window (openBrowser) or in the harness's right panel (panels.ts). */
export function browserView(tab = ''): BrowserView {
  const scheme = location.protocol === 'https:' ? 'wss:' : 'ws:';
  const ws = new WebSocket(`${scheme}//${location.host}/api/browser/live${tab ? `?tab=${encodeURIComponent(tab)}` : ''}`);
  const send = (m: Record<string, unknown>) => ws.readyState === WebSocket.OPEN && ws.send(JSON.stringify(m));

  const tabs = h('div.hx-bw-tabs', { role: 'tablist', 'aria-label': 'Tabs' });
  const address = h('input.hx-bw-url', { type: 'text', spellcheck: 'false', placeholder: 'Search or type an address', 'aria-label': 'Address' }) as HTMLInputElement;
  const button = (label: string, title: string, onclick: () => void) => h('button.hx-bw-btn', { type: 'button', title, 'aria-label': title, onclick }, label);
  const bar = h(
    'div.hx-bw-bar',
    {},
    button('‹', 'Back', () => send({ t: 'back' })),
    button('›', 'Forward', () => send({ t: 'forward' })),
    button('↻', 'Reload', () => send({ t: 'reload' })),
    address,
    button('Esc', 'Press Escape in the page', () => send({ t: 'key', key: 'Escape', code: 'Escape', keyCode: 27, mods: 0 })),
  );
  const img = h('img.hx-bw-frame', { alt: '', draggable: 'false' }) as HTMLImageElement;
  const note = h('p.hx-bw-note', {}, 'Starting the browser…');
  const screen = h('div.hx-bw-screen', { tabindex: '0', 'aria-label': 'The page: click to use it, type while it has focus' }, img, note);
  const el = h('div.hx-bw-view', {}, tabs, bar, screen);

  address.addEventListener('keydown', (e) => {
    if (e.key !== 'Enter') return;
    send({ t: 'go', url: address.value });
    screen.focus();
  });

  // ---- What the server sends ------------------------------------------------------------------
  let active = '';
  ws.onmessage = (ev) => {
    const m = JSON.parse(ev.data as string) as LiveMsg;
    switch (m.t) {
      case 'frame': {
        img.src = `data:image/jpeg;base64,${m.data}`;
        note.hidden = true;
        break;
      }
      case 'tabs': {
        active = m.active;
        const cur = m.tabs.find((t) => t.id === m.active);
        if (cur && document.activeElement !== address) address.value = cur.url === 'about:blank' ? '' : cur.url;
        tabs.replaceChildren(
          ...m.tabs.map((t) => {
            const who = ownerName(t.owner);
            return h(
              'div.hx-bw-tab',
              { role: 'tab', class: t.id === active ? 'on' : '', 'aria-selected': t.id === active ? 'true' : 'false', title: t.url, onclick: () => send({ t: 'tab', id: t.id }) },
              who ? h('b', {}, who) : null,
              h('span', {}, t.title || t.url || 'New tab'),
              h('button.hx-bw-x', { type: 'button', title: 'Close the tab', 'aria-label': 'Close the tab', onclick: (e: Event) => (e.stopPropagation(), send({ t: 'close', id: t.id })) }, '×'),
            );
          }),
          h('button.hx-bw-new', { type: 'button', title: 'New tab', 'aria-label': 'New tab', onclick: () => send({ t: 'new' }) }, '+'),
        );
        break;
      }
      case 'toast':
        toast(m.text, 'warn');
        break;
      case 'error':
        note.hidden = false;
        note.textContent = m.text;
        break;
    }
  };
  ws.onclose = () => {
    note.hidden = false;
    if (!note.textContent || note.textContent === 'Starting the browser…') note.textContent = 'The browser connection closed. Close this and open it again.';
  };

  // ---- The person's mouse and keys -------------------------------------------------------------
  /** Where the event is, as a fraction of the picture (the server knows the page's size). */
  const at = (e: MouseEvent) => {
    const r = img.getBoundingClientRect();
    return { x: Math.min(Math.max((e.clientX - r.left) / r.width, 0), 1), y: Math.min(Math.max((e.clientY - r.top) / r.height, 0), 1) };
  };
  const BUTTONS = ['left', 'middle', 'right'];
  img.addEventListener('mousedown', (e) => {
    e.preventDefault();
    screen.focus();
    send({ t: 'down', ...at(e), button: BUTTONS[e.button] ?? 'left', count: e.detail || 1, mods: mods(e) });
  });
  img.addEventListener('mouseup', (e) => send({ t: 'up', ...at(e), button: BUTTONS[e.button] ?? 'left', count: e.detail || 1, mods: mods(e) }));
  let lastMove = 0;
  img.addEventListener('mousemove', (e) => {
    const now = performance.now();
    if (now - lastMove < 50) return; // hover menus need moves, not every one
    lastMove = now;
    send({ t: 'move', ...at(e), mods: mods(e) });
  });
  img.addEventListener('contextmenu', (e) => e.preventDefault());
  screen.addEventListener(
    'wheel',
    (e) => {
      e.preventDefault();
      send({ t: 'wheel', ...at(e), dx: e.deltaX, dy: e.deltaY, mods: mods(e) });
    },
    { passive: false },
  );
  screen.addEventListener('keydown', (e) => {
    // In a window, Esc closes it before it gets here (openModal listens first); in the side panel it goes to the page.
    // Paste goes in as text: the page can't read this computer's clipboard.
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'v') return;
    e.preventDefault();
    send({ t: 'key', key: e.key, code: e.code, keyCode: e.keyCode, mods: mods(e) });
  });
  screen.addEventListener('paste', (e) => {
    const text = e.clipboardData?.getData('text/plain');
    if (text) send({ t: 'paste', text });
    e.preventDefault();
  });

  return { el, focus: () => screen.focus(), close: () => ws.close() };
}

/** The browser in a window of its own. */
export function openBrowser(tab = '') {
  const view = browserView(tab);
  const el = h(
    'div.modal.hx-browser',
    { role: 'dialog', 'aria-label': 'Browser' },
    h('header', {}, h('h2', {}, 'Browser'), h('small.hx-bw-hint', {}, 'The office’s own browser. Workers keep the sign-ins you make here.')),
    view.el,
  );
  openModal(el, { onClose: () => view.close() });
  view.focus();
}
