import type { Item } from './item'
import type { PostWithAuthor } from './post'
import type { Guild } from './guild'
import { buildImageUrl, resolveMediaUrl, type ImageOptions } from '@shared/utils/imageCache'

const API_BASE = import.meta.env.VITE_API_BASE || '/api/v1'

export function normalizeApiOrigin(apiBase: string): string {
  if (apiBase.startsWith('http://') || apiBase.startsWith('https://')) {
    return apiBase.replace(/\/api\/v1\/?$/, '')
  }
  return ''
}

const API_ORIGIN = normalizeApiOrigin(API_BASE)

export function getImageUrl(type: string, id: number, options?: ImageOptions) {
  return buildImageUrl(API_ORIGIN, type, id, options)
}

export function resolveApiUrl(url: string | undefined | null): string {
  return resolveMediaUrl(url, API_ORIGIN)
}

function thumbnail(source: string | undefined, type: string, id: number, w: number, version: string) {
  if (!source) return ''
  const url = resolveApiUrl(source)
  try {
    const base = API_ORIGIN || window.location.origin
    const target = new URL(url, base)
    if (target.origin !== new URL(base).origin || !/^\/(?:uploads|api\/v1\/images)\//.test(target.pathname)) return url
  } catch {
    return url
  }
  return getImageUrl(type, id, { w, q: 80, v: version })
}

export function postCoverUrl(post: PostWithAuthor) {
  return thumbnail(post.cover_image_url || post.cover_image, 'post-cover', post.id, 520, post.cover_image_updated_at || post.updated_at)
}

export function itemPreviewUrl(item: Item, width = 400) {
  return thumbnail(item.preview_image_url || item.preview_image, 'item-preview', item.id, width, item.preview_image_updated_at || item.updated_at)
}

export function guildAvatarUrl(guild: Guild) {
  return thumbnail(guild.avatar_url || guild.avatar, 'guild-avatar', guild.id, 200, guild.avatar_updated_at || guild.updated_at)
}

export function guildBannerUrl(guild: Guild) {
  return thumbnail(guild.banner_url || guild.banner, 'guild-banner', guild.id, 600, guild.banner_updated_at || guild.updated_at)
}

// Keep portrait_id and the exact server version on gallery thumbnails.
export function portraitThumbnailUrl(source: string, width = 200) {
  const url = resolveApiUrl(source)
  if (!url) return ''
  try {
    const origin = API_ORIGIN || window.location.origin
    const target = new URL(url, origin)
    if (target.origin !== new URL(origin).origin || !/^\/api\/v1\/images\/character-card-portrait(?:-gallery)?\/\d+$/.test(target.pathname)) return url
    target.searchParams.set('w', String(width))
    target.searchParams.set('q', '80')
    return url.startsWith('/') ? target.pathname + target.search : target.href
  } catch {
    return url
  }
}
