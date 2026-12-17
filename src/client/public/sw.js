// The office's service worker (src/client/push.ts registers it from /lite): it shows the web push
// notifications the office sends when a worker needs you or is done, even with the page closed,
// and a tap on one opens /lite at that worker. It caches nothing; the office has to be reachable.
self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', (e) => e.waitUntil(self.clients.claim()));

self.addEventListener('push', (e) => {
  let m = {};
  try {
    m = e.data ? e.data.json() : {};
  } catch {
    m = { title: e.data ? e.data.text() : '' };
  }
  e.waitUntil(
    self.registration.showNotification(m.title || 'Agent Office', {
      body: m.body || '',
      tag: m.tag || undefined,
      icon: '/icon-192.png',
      badge: '/icon-192.png',
      requireInteraction: !!m.sticky,
      data: { url: m.url || '/lite' },
    }),
  );
});

self.addEventListener('notificationclick', (e) => {
  e.notification.close();
  const url = new URL((e.notification.data && e.notification.data.url) || '/lite', self.location.origin).href;
  e.waitUntil(
    (async () => {
      const open = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
      const lite = open.find((c) => new URL(c.url).pathname === '/lite');
      if (lite) {
        await lite.focus();
        return lite.navigate(url).catch(() => self.clients.openWindow(url));
      }
      return self.clients.openWindow(url);
    })(),
  );
});
