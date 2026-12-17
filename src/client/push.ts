// Web push for /lite: notifications from the office itself when a worker needs you or is done,
// which reach a phone with the page closed (on an iPhone, once /lite is on the home screen). The
// service worker (public/sw.js) shows them; the office keeps the subscriptions (internal/push).

/** Whether this browser can get push at all: it needs https (or localhost) and a service worker. */
export function pushSupported(): boolean {
  return window.isSecureContext && 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window;
}

/** Registers the service worker, so a tap on a notification can open /lite; quietly, where it can't. */
export function registerServiceWorker(): Promise<ServiceWorkerRegistration | null> {
  if (!window.isSecureContext || !('serviceWorker' in navigator)) return Promise.resolve(null);
  return navigator.serviceWorker.register('/sw.js').catch(() => null);
}

/** Whether this browser already gets the office's notifications. */
export async function pushOn(): Promise<boolean> {
  if (!pushSupported()) return false;
  const reg = await registerServiceWorker();
  return !!(await reg?.pushManager.getSubscription()) && Notification.permission === 'granted';
}

/** A push service that never answers (none reachable) shouldn't leave the bell hanging. */
function within<T>(p: Promise<T>, ms = 20_000): Promise<T> {
  return Promise.race([p, new Promise<T>((_, no) => setTimeout(() => no(new Error('timed out')), ms))]);
}

function keyBytes(b64url: string): Uint8Array<ArrayBuffer> {
  const raw = atob(b64url.replace(/-/g, '+').replace(/_/g, '/'));
  const out = new Uint8Array(raw.length);
  for (let i = 0; i < raw.length; i++) out[i] = raw.charCodeAt(i);
  return out;
}

/**
 * Asks for notifications and subscribes this browser to the office's; call it from a tap. Says why
 * it couldn't, or '' when they're on (the office sends a first one to show it worked).
 */
export async function turnOnPush(): Promise<string> {
  if (!pushSupported()) return 'This browser can’t get notifications from here. On an iPhone, add the office to your home screen first.';
  const permission = await Notification.requestPermission();
  if (permission !== 'granted') return 'Notifications are blocked for the office in this browser’s settings.';
  const reg = await registerServiceWorker();
  if (!reg) return 'The browser wouldn’t start the office’s service worker.';
  await navigator.serviceWorker.ready;
  const res = await fetch('/api/push');
  if (!res.ok) return 'The office doesn’t send notifications.';
  const { key } = (await res.json()) as { key: string };
  let sub = await reg.pushManager.getSubscription();
  try {
    sub ??= await within(reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: keyBytes(key) }));
  } catch {
    // Subscribed to another key (the office made a new one): start over.
    await sub?.unsubscribe();
    try {
      sub = await within(reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: keyBytes(key) }));
    } catch {
      return 'The browser’s push service wouldn’t take the subscription.';
    }
  }
  const saved = await fetch('/api/push', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(sub.toJSON()) });
  if (!saved.ok) return ((await saved.json().catch(() => ({}))) as { error?: string }).error ?? 'The office wouldn’t keep the subscription.';
  return '';
}

/** The worker a notification's tap opened /lite at (?worker=), once; the address loses it. */
export function workerFromUrl(): string | null {
  const params = new URLSearchParams(location.search);
  const id = params.get('worker');
  if (id) {
    params.delete('worker');
    history.replaceState(null, '', location.pathname + (params.size ? `?${params}` : ''));
  }
  return id;
}
