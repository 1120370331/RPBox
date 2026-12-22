import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { getCachedImageObjectUrl, fetchImageObjectUrlWithAuth, clearImageCache } from './imageCache'
import { getImageUrl, resolveApiUrl } from '@/api/image'

const image = '/api/v1/images/post-cover/42?v=1'
const replies = new Map<string, Response>()
const cache = {
  match: vi.fn(async (url: string) => replies.get(url)?.clone()),
  put: vi.fn(async (url: string, response: Response) => { replies.set(url, response) }),
}
const fetchMock = vi.fn()
const response = (policy = 'public, max-age=31536000, immutable') => new Response('image data', {
  headers: { 'Content-Type': 'image/png', 'Cache-Control': policy },
})

beforeEach(() => {
  let index = 0
  vi.stubGlobal('URL', class extends URL { static createObjectURL = () => 'blob:' + ++index })
  vi.stubGlobal('caches', { open: async () => cache, delete: vi.fn() })
  vi.stubGlobal('fetch', fetchMock.mockImplementation(async () => response()))
})

afterEach(() => {
  localStorage.clear()
  vi.unstubAllGlobals()
  vi.clearAllMocks()
  replies.clear()
})

describe('mobile image cache', () => {
  it('uses a single download for two readers, reuses it on revisit and refetches a new version', async () => {
    const results = await Promise.all([getCachedImageObjectUrl(image), getCachedImageObjectUrl(image)])
    expect(new Set(results).size).toBe(2)
    expect(await getCachedImageObjectUrl(image)).toBe('blob:3')
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(cache.put).toHaveBeenCalledTimes(1)
    await getCachedImageObjectUrl(image + '2')
    expect(fetchMock).toHaveBeenCalledTimes(2)
  })

  it('does not persist private responses, mutable URLs or send tokens off origin', async () => {
    localStorage.setItem('token', 'owner')
    fetchMock.mockResolvedValueOnce(response('private, immutable'))
    await getCachedImageObjectUrl(image)
    const portrait = '/api/v1/images/character-card-portrait/42?v=1'
    expect(await getCachedImageObjectUrl(portrait)).toBe('')
    expect(await getCachedImageObjectUrl('/uploads/legacy.png')).toBe('')
    expect(await fetchImageObjectUrlWithAuth('https://outside.example' + portrait)).toBe('')
    await fetchImageObjectUrlWithAuth(portrait)
    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(fetchMock).toHaveBeenLastCalledWith(window.location.origin + portrait, { headers: { Authorization: 'Bearer owner' } })
    expect(cache.put).not.toHaveBeenCalled()
  })

  it('renders the original response on quota failure and allows retry after a failed request', async () => {
    fetchMock.mockResolvedValueOnce(new Response('', { status: 404 }))
    await expect(getCachedImageObjectUrl(image)).rejects.toThrow('404')
    cache.put.mockRejectedValueOnce(new Error('quota exceeded'))
    expect(await getCachedImageObjectUrl(image)).toBe('blob:1')
    expect(fetchMock).toHaveBeenCalledTimes(2)
  })

  it('invalidates image URLs even without Cache Storage and preserves other resources', async () => {
    vi.stubGlobal('caches', undefined)
    const first = getImageUrl('post-cover', 42, { w: 520, q: 80, v: 'source' })
    await clearImageCache()
    const next = getImageUrl('post-cover', 42, { w: 520, q: 80, v: 'source' })
    expect(next).not.toBe(first)
    expect(next).toContain('?w=520&q=80&v=source&cv=')
    expect(resolveApiUrl(next)).toBe(next)
    expect(resolveApiUrl('/uploads/replies/one.png')).toContain('?cv=')
    expect(resolveApiUrl('/api/v1/items/3/images/1?v=1')).toContain('&cv=')
    for (const url of ['/uploads/file.mid', '/uploads/photo.jpg?signature=123', 'https://example.com/emotes/wave.png', '/api/v1/user/info', 'blob:test']) {
      expect(resolveApiUrl(url)).toBe(url)
    }
  })
})
