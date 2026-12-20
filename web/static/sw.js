// Nimbus — service worker aplikacji na telefon: tylko powiadomienia push.
// Celowo bez pamięci podręcznej: panel zawsze pokazuje aktualny stan serwera.

self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', e => e.waitUntil(self.clients.claim()));

self.addEventListener('push', e => {
  let m = {};
  try { m = e.data ? e.data.json() : {}; } catch (_) { m = { title: 'Nimbus', body: e.data ? e.data.text() : '' }; }
  const sev = m.sev || 'info';
  const prefix = sev === 'crit' ? '🔴 ' : sev === 'warn' ? '⚠️ ' : '';
  e.waitUntil(self.registration.showNotification(prefix + (m.title || 'Nimbus'), {
    body: m.body || '',
    icon: '/pwa/icon-192.png',
    badge: '/pwa/badge-96.png',
    tag: m.tag || undefined,
    renotify: !!m.tag,
    requireInteraction: sev === 'crit',
    data: { url: m.url || '/' },
    lang: 'pl',
  }));
});

self.addEventListener('notificationclick', e => {
  e.notification.close();
  const url = new URL((e.notification.data && e.notification.data.url) || '/', self.location.origin).href;
  e.waitUntil((async () => {
    const all = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
    for (const c of all) {
      if (new URL(c.url).origin === self.location.origin) {
        await c.focus();
        try { await c.navigate(url); } catch (_) { c.postMessage({ type: 'nimbus-open', url }); }
        return;
      }
    }
    await self.clients.openWindow(url);
  })());
});

// przeglądarka odnowiła subskrypcję — zapisz nową w panelu (sesja z ciasteczka)
self.addEventListener('pushsubscriptionchange', e => {
  e.waitUntil((async () => {
    const r = await fetch('/api/push', { credentials: 'include' });
    if (!r.ok) return;
    const { public_key } = await r.json();
    const key = Uint8Array.from(atob(public_key.replace(/-/g, '+').replace(/_/g, '/') + '==='.slice((public_key.length + 3) % 4)), c => c.charCodeAt(0));
    const sub = await self.registration.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key });
    await fetch('/api/push/subscribe', { method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(sub.toJSON()) });
  })());
});
