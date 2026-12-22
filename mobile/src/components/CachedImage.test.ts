import { createApp, defineComponent, h, nextTick, ref, type App } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'

const imageCacheMocks = vi.hoisted(() => ({
  fetchImageObjectUrlWithAuth: vi.fn(),
  getCachedImageObjectUrl: vi.fn(),
}))

vi.mock('@/utils/imageCache', () => imageCacheMocks)

import CachedImage from './CachedImage.vue'

let app: App<Element> | null = null

async function flushUi() {
  await Promise.resolve()
  await nextTick()
  await Promise.resolve()
  await nextTick()
}

afterEach(() => {
  app?.unmount()
  app = null
  document.body.innerHTML = ''
  vi.restoreAllMocks()
  vi.clearAllMocks()
})

describe('CachedImage authentication changes', () => {
  it('refetches the same source when it becomes owner-authenticated', async () => {
    imageCacheMocks.getCachedImageObjectUrl.mockResolvedValue('')
    imageCacheMocks.fetchImageObjectUrlWithAuth.mockResolvedValue('')

    const authFetch = ref(false)
    const Root = defineComponent({
      setup: () => () => h(CachedImage, {
        src: '/api/v1/images/character-card-portrait/42',
        authFetch: authFetch.value,
      }),
    })
    const host = document.createElement('div')
    document.body.appendChild(host)
    app = createApp(Root)
    app.mount(host)
    await flushUi()

    expect(imageCacheMocks.fetchImageObjectUrlWithAuth).not.toHaveBeenCalled()
    authFetch.value = true
    await flushUi()

    expect(imageCacheMocks.fetchImageObjectUrlWithAuth).toHaveBeenCalledWith(
      '/api/v1/images/character-card-portrait/42',
    )
  })
})

describe('CachedImage cache-first rendering', () => {
  it('never paints the network URL while a cache lookup is pending and releases late results', async () => {
    let resolve!: (url: string) => void
    imageCacheMocks.getCachedImageObjectUrl.mockImplementationOnce(() => new Promise(done => { resolve = done }))
    const host = document.createElement('div')
    const revoke = vi.fn()
    vi.stubGlobal('URL', class extends URL { static revokeObjectURL = revoke })
    try {
      app = createApp(CachedImage, { src: '/api/v1/images/post-cover/1?v=3' })
      app.mount(host)
      await flushUi()
      expect(host.querySelector('img')).toBeNull()
      app.unmount()
      app = null
      resolve('blob:late')
      await flushUi()
      expect(revoke).toHaveBeenCalledWith('blob:late')
    } finally {
      vi.unstubAllGlobals()
    }
  })

  it('waits for visibility and only displays the cached object URL', async () => {
    let show!: () => void
    vi.stubGlobal('IntersectionObserver', class {
      constructor(callback: (entries: { isIntersecting: boolean }[]) => void) {
        show = () => callback([{ isIntersecting: true }])
      }
      observe() {}
      disconnect() {}
    })
    vi.stubGlobal('URL', class extends URL { static revokeObjectURL = vi.fn() })
    try {
      imageCacheMocks.getCachedImageObjectUrl.mockResolvedValueOnce('blob:hit')
      const host = document.createElement('div')
      app = createApp(CachedImage, { src: '/api/v1/images/post-cover/2?v=1' })
      app.mount(host)
      await flushUi()
      expect(imageCacheMocks.getCachedImageObjectUrl).not.toHaveBeenCalled()
      show()
      await flushUi()
      expect(imageCacheMocks.getCachedImageObjectUrl).toHaveBeenCalledTimes(1)
      expect(host.querySelector('img')?.getAttribute('src')).toBe('blob:hit')
      app.unmount()
      app = null
    } finally {
      vi.unstubAllGlobals()
    }
  })
})
