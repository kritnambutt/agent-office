// The harness's two sides fold away. The left (projects and sessions) folds down to a strip of icons
// with ⌘B or its button; the right panel opens and folds with ⌘⌥B (Ctrl+Shift+B and Ctrl+Shift+Alt+B off
// a Mac) or the strip of icons along the
// right edge, and shows the open session's Log, the office's Browser or the Artifacts. Its width is
// dragged from its left edge. What's folded, the tab and the width are remembered on this computer.

import './panels.css';
import { store } from '../state';
import { $, h } from '../ui/dom';
import { browserView, type BrowserView } from './browser';
import { logsView } from './logs';
import { sideArtifacts } from './side-artifacts';

export type RightTab = 'logs' | 'browser' | 'artifacts';

interface Saved {
  /** The left side folded to icons. */
  leftMin: boolean;
  /** The right panel open. */
  right: boolean;
  tab: RightTab;
  width: number;
}

const KEY = 'hive-deck.harness.panels';
const MIN_W = 300;
const DEFAULT: Saved = { leftMin: false, right: false, tab: 'logs', width: 420 };
const TITLES: Record<RightTab, string> = { logs: 'Log', browser: 'Browser', artifacts: 'Artifacts' };
const MAC = /Mac|iPhone|iPad/.test(navigator.platform);
/** The shortcut for a side, as this computer writes it: ⌘B and ⌘⌥B, else Ctrl+Shift+B (Ctrl+B stays the terminal's). */
const keys = (right: boolean) => (MAC ? (right ? '⌘⌥B' : '⌘B') : right ? 'Ctrl+Shift+Alt+B' : 'Ctrl+Shift+B');

function load(): Saved {
  try {
    return { ...DEFAULT, ...(JSON.parse(localStorage.getItem(KEY) ?? '{}') as Partial<Saved>) };
  } catch {
    return { ...DEFAULT };
  }
}

export interface Panels {
  /** Opens the right panel on this tab. */
  show(tab: RightTab): void;
  /** The session open in the pane changed. */
  session(id: string | null): void;
}

export function installPanels(opts: { selected: () => string | null; openArtifact: (id?: string) => void }): Panels {
  const app = $('hx-app');
  const panel = $('hx-right');
  const body = $('hx-r-body');
  const title = $('hx-r-title');
  const leftBtn = $('hx-left-toggle');
  const rail = $('hx-rail');
  const state = load();
  const save = () => localStorage.setItem(KEY, JSON.stringify(state));

  const logs = logsView();
  const arts = sideArtifacts(opts.openArtifact);
  let browser: BrowserView | null = null;

  // Folded to icons, the side's buttons say what they are when hovered.
  for (const item of document.querySelectorAll<HTMLElement>('.hx-side .hx-item')) {
    if (!item.title) item.title = (item.textContent ?? '').replace(/\s+/g, ' ').trim();
  }

  const maxWidth = () => Math.max(MIN_W, Math.round(window.innerWidth * 0.6));
  const clampWidth = (w: number) => Math.min(Math.max(Math.round(w), MIN_W), maxWidth());

  /** Puts what the tab shows in the panel; whatever it showed before stops (the browser's picture, the log's stream). */
  function fill() {
    logs.stop();
    arts.stop();
    browser?.close();
    browser = null;
    if (!state.right) return void body.replaceChildren();
    title.textContent = TITLES[state.tab];
    if (state.tab === 'logs') {
      body.replaceChildren(logs.el);
      logs.show(opts.selected());
    } else if (state.tab === 'artifacts') {
      body.replaceChildren(arts.el);
      arts.show();
    } else if (store.me.account) {
      body.replaceChildren(h('p.hx-r-empty', {}, 'Only the office’s owner can use its browser.'));
    } else {
      browser = browserView();
      body.replaceChildren(browser.el);
    }
  }

  function paint() {
    app.classList.toggle('left-min', state.leftMin);
    app.classList.toggle('right-open', state.right);
    app.style.setProperty('--right-w', `${clampWidth(state.width)}px`);
    panel.hidden = !state.right;
    leftBtn.title = `${state.leftMin ? 'Show' : 'Fold'} the side (${keys(false)})`;
    leftBtn.setAttribute('aria-label', leftBtn.title);
    leftBtn.setAttribute('aria-expanded', String(!state.leftMin));
    for (const b of rail.querySelectorAll<HTMLButtonElement>('[data-tab]')) {
      const on = state.right && b.dataset.tab === state.tab;
      b.classList.toggle('on', on);
      b.setAttribute('aria-pressed', String(on));
    }
    const fold = $('hx-right-toggle');
    fold.title = `${state.right ? 'Fold' : 'Open'} the right panel (${keys(true)})`;
    fold.setAttribute('aria-label', fold.title);
    fold.setAttribute('aria-expanded', String(state.right));
  }

  function setRight(open: boolean, tab = state.tab) {
    const changed = open !== state.right || tab !== state.tab;
    state.right = open;
    state.tab = tab;
    save();
    paint();
    if (changed) fill();
  }

  function toggleLeft() {
    state.leftMin = !state.leftMin;
    save();
    paint();
  }

  leftBtn.addEventListener('click', toggleLeft);
  $('hx-right-toggle').addEventListener('click', () => setRight(!state.right));
  $('hx-r-close').addEventListener('click', () => setRight(false));
  for (const b of rail.querySelectorAll<HTMLButtonElement>('[data-tab]')) {
    // The tab that's showing folds the panel; another one switches to it.
    b.addEventListener('click', () => {
      const tab = b.dataset.tab as RightTab;
      setRight(!(state.right && state.tab === tab), tab);
    });
  }

  // The shortcuts (keys()), caught before the terminal sees them.
  window.addEventListener(
    'keydown',
    (e) => {
      if (e.code !== 'KeyB' || (MAC ? !e.metaKey || e.ctrlKey || e.shiftKey : !e.ctrlKey || !e.shiftKey || e.metaKey)) return;
      e.preventDefault();
      e.stopPropagation();
      if (e.altKey) setRight(!state.right);
      else toggleLeft();
    },
    true,
  );

  // Dragging the panel's left edge sizes it.
  const grip = $('hx-r-grip');
  grip.addEventListener('pointerdown', (e) => {
    e.preventDefault();
    grip.setPointerCapture(e.pointerId);
    document.body.classList.add('hx-resizing');
    const right = panel.getBoundingClientRect().right;
    const move = (ev: PointerEvent) => {
      state.width = clampWidth(right - ev.clientX);
      app.style.setProperty('--right-w', `${state.width}px`);
    };
    const up = () => {
      grip.removeEventListener('pointermove', move);
      document.body.classList.remove('hx-resizing');
      save();
    };
    grip.addEventListener('pointermove', move);
    grip.addEventListener('pointerup', up, { once: true });
    grip.addEventListener('pointercancel', up, { once: true });
  });
  grip.addEventListener('dblclick', () => {
    state.width = DEFAULT.width;
    save();
    paint();
  });
  window.addEventListener('resize', () => app.style.setProperty('--right-w', `${clampWidth(state.width)}px`));

  paint();
  fill();

  return {
    show(tab) {
      setRight(true, tab);
      if (tab === 'browser') browser?.focus();
    },
    session(id) {
      if (state.right && state.tab === 'logs') logs.show(id);
    },
  };
}
