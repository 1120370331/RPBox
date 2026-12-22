<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { fetchImageObjectUrlWithAuth, getCachedImageObjectUrl } from '@/utils/imageCache'

const props = withDefaults(
  defineProps<{
    src?: string
    alt?: string
    fit?: 'cover' | 'contain'
    useCache?: boolean
    authFetch?: boolean
    loading?: 'lazy' | 'eager'
  }>(),
  {
    src: '',
    alt: '',
    fit: 'cover',
    useCache: true,
    authFetch: false,
    loading: 'lazy',
  },
)

const host = ref<HTMLElement>()
const visible = ref(typeof IntersectionObserver === 'undefined')
let observer: IntersectionObserver | undefined
onMounted(() => {
  if (visible.value || !host.value) return
  observer = new IntersectionObserver(entries => {
    if (!entries.some(entry => entry.isIntersecting)) return
    visible.value = true
    observer?.disconnect()
  }, { rootMargin: '240px' })
  observer.observe(host.value)
})

const resolvedSrc = ref('')
const loaded = ref(false)
const failed = ref(false)
let objectUrl = ''
let resolveToken = 0

function revokeObjectUrl() {
  if (objectUrl) {
    URL.revokeObjectURL(objectUrl)
    objectUrl = ''
  }
}

async function resolveSource() {
  const token = ++resolveToken
  loaded.value = false
  failed.value = false
  revokeObjectUrl()
  resolvedSrc.value = ''
  const source = String(props.src || '')
  if (!source || (!visible.value && props.loading === 'lazy')) return
  if (!props.useCache && !props.authFetch) {
    resolvedSrc.value = source
    return
  }

  try {
    const fetched = props.authFetch
      ? await fetchImageObjectUrlWithAuth(source)
      : await getCachedImageObjectUrl(source)
    if (token !== resolveToken) {
      if (fetched) URL.revokeObjectURL(fetched)
      return
    }
    objectUrl = fetched
    resolvedSrc.value = fetched || source
  } catch (error) {
    if (token !== resolveToken) return
    // A cross-origin server may permit <img> but not a CORS fetch.
    if (!props.authFetch && error instanceof TypeError) resolvedSrc.value = source
    else failed.value = true
  }
}

function handleLoad() {
  loaded.value = true
}

function handleError() {
  failed.value = true
}

watch(
  () => [props.src, props.useCache, props.authFetch, props.loading, visible.value],
  () => {
    resolveSource()
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  resolveToken++
  observer?.disconnect()
  revokeObjectUrl()
})
</script>

<template>
  <div ref="host" class="cached-image" :class="{ loaded, failed }">
    <div v-if="!loaded && !failed" class="image-skeleton" />
    <img
      v-if="resolvedSrc"
      :src="resolvedSrc"
      :alt="alt"
      :loading="loading"
      :style="{ objectFit: fit }"
      @load="handleLoad"
      @error="handleError"
    />
    <div v-if="failed" class="image-fallback"><i class="ri-image-line" /></div>
  </div>
</template>

<style scoped>
.cached-image {
  position: relative;
  width: 100%;
  height: 100%;
  overflow: hidden;
  background: linear-gradient(135deg, var(--color-border), var(--color-border-light));
}

.image-skeleton {
  position: absolute;
  inset: 0;
  background: linear-gradient(90deg, rgba(255, 255, 255, 0.22) 0%, rgba(255, 255, 255, 0.5) 50%, rgba(255, 255, 255, 0.22) 100%);
  background-size: 220% 100%;
  animation: imageShimmer 1.1s linear infinite;
}

img {
  width: 100%;
  height: 100%;
  opacity: 0;
  transition: opacity 0.2s ease;
}

.loaded img {
  opacity: 1;
}

.image-fallback {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  color: var(--color-text-muted);
  font-size: 18px;
}

@keyframes imageShimmer {
  from {
    background-position: 200% 0;
  }
  to {
    background-position: -20% 0;
  }
}
</style>
