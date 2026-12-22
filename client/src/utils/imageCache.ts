export { getImageCacheVersion, bumpImageCacheVersion } from '@shared/utils/imageCache'

const API_BASE = import.meta.env.VITE_API_BASE || 'http://localhost:8080/api/v1'

interface ImageRequest {
  controller: AbortController
  blob: Promise<Blob>
  readers: number
}

const active = new Map<string, ImageRequest>()

function imageToken(source: string) {
  const origin = new URL(source, window.location.href).origin
  if (origin !== window.location.origin && origin !== new URL(API_BASE, window.location.href).origin) return ''
  return localStorage.getItem('token') || ''
}

// The gallery, selected portrait and poster can mount the same image together.
// Only share concurrent reads within one session. HTTP handles subsequent visits.
export async function fetchImageBlob(source: string, signal: AbortSignal) {
  const token = imageToken(source)
  const key = token + '\n' + source
  let request = active.get(key)
  if (!request) {
    const controller = new AbortController()
    const blob = fetch(source, {
      headers: token ? { Authorization: 'Bearer ' + token } : undefined,
      signal: controller.signal,
    }).then(response => {
      if (!response.ok) throw new Error('image request failed: ' + response.status)
      return response.blob()
    }).finally(() => {
      if (active.get(key)?.controller === controller) active.delete(key)
    })
    request = { controller, blob, readers: 0 }
    active.set(key, request)
  }

  const entry = request
  entry.readers++
  function detach() {
    if (--entry.readers === 0 && active.get(key) === entry) {
      active.delete(key)
      entry.controller.abort()
    }
  }
  signal.addEventListener('abort', detach, { once: true })
  try {
    return await entry.blob
  } finally {
    signal.removeEventListener('abort', detach)
  }
}
