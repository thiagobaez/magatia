/* Service worker del panel: permite instalarlo como app.
   Los datos nunca se guardan en el dispositivo: todo va siempre a la red.
   Solo la "cáscara" (página, estilos, script e íconos) queda guardada para
   abrir rápido y mostrar un aviso si no hay conexión. */
'use strict';

const CACHE = 'magatia-panel-v23';
// Relativo a donde está el panel ("/" en panel.magatia.com.ar, "/api/admin/" en la compu)
const CASCARA = ['', 'panel.css', 'panel.js', 'icono-192.png', 'logo.png', 'figtree.woff2'].map((f) => new URL(f, self.registration.scope).pathname);

self.addEventListener('install', (e) => {
  e.waitUntil(caches.open(CACHE).then((c) => c.addAll(CASCARA)).then(() => self.skipWaiting()));
});

self.addEventListener('activate', (e) => {
  e.waitUntil(
    caches.keys()
      .then((keys) => Promise.all(keys.filter((k) => k !== CACHE).map((k) => caches.delete(k))))
      .then(() => self.clients.claim()),
  );
});

self.addEventListener('fetch', (e) => {
  const url = new URL(e.request.url);
  if (e.request.method !== 'GET' || !CASCARA.includes(url.pathname)) return;
  // Primero la red (para tener siempre la última versión); sin red, lo guardado
  e.respondWith(
    fetch(e.request)
      .then((res) => {
        if (res.ok) {
          const copia = res.clone();
          caches.open(CACHE).then((c) => c.put(e.request, copia));
        }
        return res;
      })
      .catch(() => caches.match(e.request)),
  );
});
