// The harness's appearance: the computer's own light or dark, or one of them always. The pick is
// kept in this browser. The page's colors follow from html[data-theme] (harness.css); the
// terminal's are set here, as xterm paints its own.

import { TERM_THEME } from '../ui/termtheme';
import { themeTerminal } from '../ui/terminal';

export type Appearance = 'system' | 'light' | 'dark';
const KEY = 'agent-office.harness-appearance';
const dark = matchMedia('(prefers-color-scheme: dark)');
const listeners = new Set<() => void>();

export function appearance(): Appearance {
  try {
    const v = localStorage.getItem(KEY);
    if (v === 'light' || v === 'dark') return v;
  } catch {
    // storage blocked: the computer's own
  }
  return 'system';
}

/** Light or dark, as the page is now. */
export function shade(): 'light' | 'dark' {
  const a = appearance();
  return a === 'system' ? (dark.matches ? 'dark' : 'light') : a;
}

const LIGHT_TERM: typeof TERM_THEME = {
  background: '#ffffff',
  foreground: '#1f2328',
  cursor: '#3b5bdb',
  selectionBackground: '#cfdcff',
  black: '#1f2328',
  red: '#cf222e',
  green: '#1a7f37',
  yellow: '#9a6700',
  blue: '#0969da',
  magenta: '#8250df',
  cyan: '#1b7c83',
  white: '#6e7781',
  brightBlack: '#57606a',
  brightRed: '#a40e26',
  brightGreen: '#116329',
  brightYellow: '#7d4e00',
  brightBlue: '#0550ae',
  brightMagenta: '#6639ba',
  brightCyan: '#136061',
  brightWhite: '#8c959f',
};

const DARK_TERM: typeof TERM_THEME = {
  ...TERM_THEME,
  background: '#171717',
  foreground: '#e6e6e6',
  cursor: '#8ea2ff',
  selectionBackground: '#3a3f55',
};

export function terminalTheme(): typeof TERM_THEME {
  return shade() === 'dark' ? DARK_TERM : LIGHT_TERM;
}

function apply() {
  document.documentElement.dataset.theme = shade();
  document.querySelector('meta[name="theme-color"]')?.setAttribute('content', shade() === 'dark' ? '#171717' : '#f7f7f8');
  themeTerminal(terminalTheme());
  listeners.forEach((fn) => fn());
}

export function setAppearance(a: Appearance) {
  try {
    if (a === 'system') localStorage.removeItem(KEY);
    else localStorage.setItem(KEY, a);
  } catch {
    // just for this page, then
  }
  apply();
}

export function onAppearance(fn: () => void): () => void {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

dark.addEventListener('change', () => appearance() === 'system' && apply());
apply();
