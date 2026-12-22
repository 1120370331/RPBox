const IMAGE_CACHE_KEY = 'rpbox_image_cache_v1'
// Share the initial URL across installations until a user clears their cache.
const INITIAL_VERSION = '1'
let cacheVersion = ''

function persistVersion(version: string) {
  cacheVersion = version
  try {
    localStorage.setItem(IMAGE_CACHE_KEY, version)
  } catch {
    // Private browsing may only allow an in-memory version.
  }
  return version
}

export function getImageCacheVersion(): string {
  if (cacheVersion) return cacheVersion
  try {
    cacheVersion = localStorage.getItem(IMAGE_CACHE_KEY) || ''
  } catch {
    // Storage access may be disabled.
  }
  return cacheVersion || persistVersion(INITIAL_VERSION)
}

export function bumpImageCacheVersion(): string {
  const current = parseInt(getImageCacheVersion(), 36) || 0
  return persistVersion(Math.max(Date.now(), current + 1).toString(36))
}

export interface ImageOptions {
  w?: number
  q?: number
  v?: string | number
}

export function buildImageUrl(origin: string, type: string, id: number, options?: ImageOptions) {
  const params = new URLSearchParams()
  if (options?.w) params.set('w', String(options.w))
  if (options?.q) params.set('q', String(options.q))
  if (options?.v != null && options.v !== '') params.set('v', String(options.v))
  params.set('cv', getImageCacheVersion())
  return origin + '/api/v1/images/' + type + '/' + id + '?' + params.toString()
}

// Leave external images, inline previews, signed URLs and non-image API calls alone.
export function withImageCacheVersion(url: string, apiOrigin: string) {
  if (!url || /^(?:blob:|data:|file:)/i.test(url)) return url
  const version = getImageCacheVersion()
  if (version === INITIAL_VERSION) return url
  try {
    const base = apiOrigin || window.location.origin
    const target = new URL(url, base)
    if (target.origin !== new URL(base).origin) return url
    if (!/^\/api\/v1\/(?:images\/[^/]+\/[^/]+|icons\/[^/]+|items\/\d+\/images\/\d+)$/.test(target.pathname)
      && !/^\/(?:uploads|emotes)\/.+\.(?:png|jpe?g|gif|webp|avif|svg)$/i.test(target.pathname)) return url
    for (const key of target.searchParams.keys()) {
      if (!['w', 'q', 'v', 'cv', 'portrait_id', 'picker'].includes(key)) return url
    }
    target.searchParams.set('cv', version)
    return url.startsWith('/') ? target.pathname + target.search + target.hash : target.href
  } catch {
    return url
  }
}

export function resolveMediaUrl(url: string | null | undefined, origin: string) {
  if (!url) return ''
  const source = /^(?:[a-z][a-z\d+.-]*:|\/\/)/i.test(url)
    ? url
    : origin + (url.startsWith('/') ? url : '/' + url)
  return withImageCacheVersion(source, origin)
}
