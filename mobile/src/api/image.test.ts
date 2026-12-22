import { describe, expect, it } from 'vitest'
import { itemPreviewUrl, normalizeApiOrigin, portraitThumbnailUrl, postCoverUrl, resolveApiUrl } from './image'
import type { Item } from './item'
import type { PostWithAuthor } from './post'

describe('resolveApiUrl', () => {
  it('returns absolute URLs as-is', () => {
    expect(resolveApiUrl('https://example.com/a.png')).toBe('https://example.com/a.png')
    expect(resolveApiUrl('http://example.com/a.png')).toBe('http://example.com/a.png')
    expect(resolveApiUrl('data:image/png;base64,xxx')).toBe('data:image/png;base64,xxx')
  })

  it('keeps relative API paths unchanged when API_BASE is relative', () => {
    expect(resolveApiUrl('/api/v1/images/item-preview/1')).toBe('/api/v1/images/item-preview/1')
  })

  it('returns empty string for empty input', () => {
    expect(resolveApiUrl('')).toBe('')
    expect(resolveApiUrl(undefined)).toBe('')
    expect(resolveApiUrl(null)).toBe('')
  })

  it('normalizes API origin from absolute VITE_API_BASE', () => {
    expect(normalizeApiOrigin('https://example.com/api/v1')).toBe('https://example.com')
    expect(normalizeApiOrigin('https://example.com/api/v1/')).toBe('https://example.com')
    expect(normalizeApiOrigin('/api/v1')).toBe('')
  })
})

describe('mobile thumbnails', () => {
  it('keeps the selected gallery photo and version when sizing a portrait', () => {
    const url = '/api/v1/images/character-card-portrait-gallery/3?portrait_id=8&v=1734567890123456789'
    expect(portraitThumbnailUrl(url)).toBe(url + '&w=200&q=80')
    expect(portraitThumbnailUrl('https://other.example' + url)).toBe('https://other.example' + url)
  })

  it('uses the image update time for list thumbnails, with a fallback for older records', () => {
    const post = { id: 9, cover_image_url: '/uploads/posts/cover.png', cover_image_updated_at: 'photo', updated_at: 'edited' } as PostWithAuthor
    expect(postCoverUrl(post)).toBe('/api/v1/images/post-cover/9?w=520&q=80&v=photo&cv=1')
    const item = { id: 3, preview_image: '/uploads/preview.png', updated_at: 'edited' } as Item
    expect(itemPreviewUrl(item)).toBe('/api/v1/images/item-preview/3?w=400&q=80&v=edited&cv=1')
    expect(itemPreviewUrl(item, 900)).toContain('?w=900&q=80&v=edited')
    item.preview_image = 'https://external.example/preview.png'
    expect(itemPreviewUrl(item)).toBe(item.preview_image)
    item.preview_image = ''
    expect(itemPreviewUrl(item)).toBe('')
  })
})
