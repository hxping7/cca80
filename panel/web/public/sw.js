/* firerouter · Armbian 设备管理控制台 Service Worker
 * - 缓存 app shell 与面板同源静态资源；不缓存 /api/*、/site/*、/site-files/*、/healthz。
 * - /iot、/iot/、/iot/api/* 完全由面板 80 端口反代直通，SW 不拦截、不缓存（含 SSE）。
 * - 导航请求 NetworkFirst（网络优先，离线回退缓存）；静态资源 CacheFirst。
 * - 写请求（POST/PUT/DELETE）一律不拦截、不缓存。
 */

const CACHE = 'firerouter-v1'
const LEGACY_PANEL_CACHES = ['firerouter-panel-']
const PRECACHE = ['/']

self.addEventListener('install', (e) => {
  e.waitUntil(
    caches.open(CACHE)
      .then((c) => c.addAll(PRECACHE))
      .then(() => self.skipWaiting())
  )
})

self.addEventListener('activate', (e) => {
  e.waitUntil(
    caches.keys()
      .then((keys) => Promise.all(
        keys
          .filter((k) => k !== CACHE && LEGACY_PANEL_CACHES.some((p) => k.startsWith(p)))
          .map((k) => caches.delete(k))
      ))
      .then(() => self.clients.claim())
  )
})

function isExcluded(url) {
  const p = url.pathname
  return (
    p === '/iot' ||
    p.startsWith('/iot/') ||
    p.startsWith('/api/') ||
    p.startsWith('/site/') ||
    p.startsWith('/site-files/') ||
    p === '/healthz'
  )
}

self.addEventListener('fetch', (e) => {
  const req = e.request
  if (req.method !== 'GET') return
  const url = new URL(req.url)
  if (url.origin !== self.location.origin) return
  if (isExcluded(url)) return

  if (req.mode === 'navigate') {
    e.respondWith(networkFirst(req))
  } else {
    e.respondWith(cacheFirst(req))
  }
})

async function networkFirst(req) {
  const cache = await caches.open(CACHE)
  try {
    const res = await fetch(req, { credentials: 'same-origin' })
    if (res && res.ok) cache.put(req, res.clone())
    return res
  } catch (err) {
    const hit = await cache.match(req)
    if (hit) return hit
    return cache.match('/')
  }
}

async function cacheFirst(req) {
  const cache = await caches.open(CACHE)
  const hit = await cache.match(req)
  if (hit) return hit
  const res = await fetch(req, { credentials: 'same-origin' })
  if (res && res.ok) cache.put(req, res.clone())
  return res
}