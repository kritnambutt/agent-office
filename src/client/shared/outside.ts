// The desktop app is a window on the harness, and nothing more: the Agent Office (the 3D office and
// its 2D view) is a web page of its own, so from the app it opens in the computer's browser, signed
// in, and the app's window stays on the harness. Links to other sites (a PR on GitHub) go to the
// browser too, since the app's window has no tabs to put them in.
//
// The app (desktop/outside.go) listens for one message, `hive-deck:open:<url>`, sent through the
// window's script bridge: WebKit's `external` handler on macOS and Linux, WebView2's on Windows.
// In a browser there's no bridge, so nothing here changes how the pages work there.

const OPEN = 'hive-deck:open:';

export type Send = (message: string) => void;

/** How to reach the desktop app, when this page is in its window. */
function bridge(): Send | null {
  const w = window as unknown as {
    webkit?: { messageHandlers?: { external?: { postMessage(m: string): void } } };
    chrome?: { webview?: { postMessage(m: string): void } };
  };
  const mac = w.webkit?.messageHandlers?.external;
  if (mac) return (m) => mac.postMessage(m);
  const win = w.chrome?.webview;
  if (win) return (m) => win.postMessage(m);
  return null;
}

const send = bridge();

/** Sends the desktop app a message through the window's script bridge; null in a browser. */
export const sendToApp: Send | null = send;

/**
 * Brings the desktop app's window to the front (`hive-deck:focus`): after a sign-in in the browser
 * came back, so the person lands back in the app. Nothing in a browser.
 */
export function focusApp(): void {
  send?.('hive-deck:focus');
}

/** Whether this page is in the desktop app's window. */
export function inDesktop(): boolean {
  return send !== null;
}

/** Opens a URL in the computer's browser from the app, or in a new tab from a browser. */
export function openOutside(url: string): void {
  const abs = new URL(url, location.href).href;
  if (send) send(OPEN + abs);
  else window.open(abs, '_blank', 'noopener');
}

/** The office's pages that belong in a browser rather than in the app: the 3D office and the 2D view. */
export function isOfficePage(url: URL): boolean {
  return url.origin === location.origin && (url.pathname === '/' || url.pathname === '/index.html' || url.pathname === '/lite' || url.pathname === '/lite.html');
}

/**
 * Opens the Agent Office in the browser. From the app it's signed in as whoever the app is: a
 * one-time pairing code (the one Pair a phone makes) rides along to /login, which uses it up and
 * goes on to the office. A browser that's already signed in is just signed in again.
 */
export async function openOffice(path = '/'): Promise<void> {
  if (!send) return void (location.href = path);
  let url = path;
  try {
    const res = await fetch('/api/pair', { method: 'POST' });
    const { code } = (await res.json()) as { code?: string };
    if (res.ok && code) url = `/login?next=${encodeURIComponent(path)}&pair#code=${code}`;
  } catch {
    // Unreachable just now: the office's own sign-in page will ask.
  }
  openOutside(url);
}

/**
 * In the app: links to the office's pages and to other sites open in the browser, and so does
 * window.open, rather than replacing the harness in the app's only window.
 */
export function installOutside(): void {
  if (!send) return;
  (window as unknown as { hiveDeckOpenOffice: () => void }).hiveDeckOpenOffice = () => void openOffice();
  window.open = ((url?: string | URL) => {
    if (url) openOutside(String(url));
    return null;
  }) as typeof window.open;
  document.addEventListener(
    'click',
    (e) => {
      if (e.defaultPrevented || e.button !== 0) return;
      const a = (e.target as Element | null)?.closest?.('a[href]') as HTMLAnchorElement | null;
      if (!a || a.hasAttribute('download')) return;
      const url = new URL(a.href, location.href);
      if (url.protocol !== 'http:' && url.protocol !== 'https:') return;
      if (isOfficePage(url)) {
        e.preventDefault();
        void openOffice(url.pathname + url.search);
      } else if (url.origin !== location.origin) {
        e.preventDefault();
        openOutside(url.href);
      }
    },
    true,
  );
}

/**
 * For the office's own pages: when one ends up in the app's window anyway (an old link, a sign-in
 * that went on to /), it opens in the browser instead and the window goes back to the harness.
 * True when it did, so the page doesn't go on to start.
 */
export function leaveDesktop(): boolean {
  if (!send) return false;
  void openOffice(location.pathname + location.search).finally(() => location.replace('/harness'));
  return true;
}
