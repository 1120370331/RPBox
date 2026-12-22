import { bumpImageCacheVersion } from '@shared/utils/imageCache'

const IMAGE_CACHE_NAME = 'rpbox-mobile-image-cache-v2'
const API_BASE = import.meta.env.VITE_API_BASE || '/api/v1'
const pending = new Map<string, Promise<Blob>>()

function apiImage(raw: string) {
  try {
    const base = new URL(API_BASE, window.location.href)
    const url = new URL(raw, base.origin)
    if (!/^https?:$/.test(url.protocol) || url.origin !== base.origin) return
    return url
  } catch {
    return
  }
}

// Cache Storage ignores HTTP expiration. Only use it for immutable public
// resources. Mutable images and private portraits use the WebView HTTP cache.
function isPublicImage(url: URL) {
  const path = url.pathname
  if (/^\/api\/v1\/icons\/[\w-]+$/.test(path)) return true
  if (/^\/uploads\/.*\/[a-f0-9]{32}\.(gif|jpe?g|png|webp)$/i.test(path)) return true
  return !!url.searchParams.get('v') && (
    /^\/api\/v1\/images\/(post-cover|item-preview|guild-avatar|guild-banner|user-avatar)\/\d+$/.test(path)
    || /^\/api\/v1\/items\/\d+\/images\/\d+$/.test(path)
    || path.startsWith('/emotes/')
  )
}

function isImmutable(response: Response) {
  const policy = response.headers.get('Cache-Control') || ''
  return response.status === 200 && !response.redirected
    && response.headers.get('Content-Type')?.startsWith('image/')
    && /\bpublic\b/i.test(policy) && /\bimmutable\b/i.test(policy)
    && !/\b(private|no-store|no-cache)\b/i.test(policy)
}

async function loadPublicImage(url: string): Promise<Blob> {
  let cache: Cache | undefined
  try {
    cache = await caches.open(IMAGE_CACHE_NAME)
    const hit = await cache.match(url)
    if (hit && isImmutable(hit)) return await hit.blob()
  } catch {
    // Quota and storage errors must not prevent rendering.
  }
  const response = await fetch(url)
  if (!response.ok) throw new Error('Image request failed: ' + response.status)
  if (cache && isImmutable(response)) {
    try {
      await cache.put(url, response.clone())
    } catch {
      // Still display the response we already downloaded.
    }
  }
  return response.blob()
}

// Each component owns its object URL and can revoke it independently.
async function sharedObjectUrl(key: string, load: () => Promise<Blob>) {
  let request = pending.get(key)
  if (!request) {
    request = load().finally(() => pending.delete(key))
    pending.set(key, request)
  }
  return URL.createObjectURL(await request)
}

export async function getCachedImageObjectUrl(raw: string) {
  const url = apiImage(raw)
  if (!url || !isPublicImage(url) || typeof caches === 'undefined') return ''
  return sharedObjectUrl(url.href, () => loadPublicImage(url.href))
}

export async function fetchImageObjectUrlWithAuth(raw: string) {
  const url = apiImage(raw)
  if (!url || !url.pathname.startsWith('/api/v1/images/')) return ''
  const token = localStorage.getItem('token')
  if (!token) return ''
  return sharedObjectUrl(token + '\n' + url.href, async () => {
    const response = await fetch(url.href, { headers: { Authorization: 'Bearer ' + token } })
    if (!response.ok) throw new Error('Image request failed: ' + response.status)
    return response.blob()
  })
}

export async function clearImageCache() {
  bumpImageCacheVersion()
  if (typeof caches !== 'undefined') {
    try {
      await Promise.all([caches.delete(IMAGE_CACHE_NAME), caches.delete('rpbox-mobile-image-cache-v1')])
    } catch {
      // The new cv already bypasses older entries.
    }
  }
  return true
}
