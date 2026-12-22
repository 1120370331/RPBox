<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'

defineProps<{ saved?: boolean }>()
const enabled = defineModel<boolean>({ required: true })
const source = defineModel<string>('source', { required: true })
const emit = defineEmits<{ fileBlocked: [value: boolean] }>()
const { t } = useI18n()
const failed = ref(false)
let readNumber = 0

function resetFile() {
  ++readNumber
  source.value = ''
  failed.value = false
  emit('fileBlocked', false)
}

async function selectFile(event: Event) {
  resetFile()
  const current = readNumber
  const file = (event.target as HTMLInputElement).files?.[0]
  if (!file) return
  emit('fileBlocked', true)
  try {
    if (!file.size || file.size > 10 * 1024 * 1024) throw new Error()
    const text = await file.text()
    if (current !== readNumber) return
    if (!text.trim()) throw new Error()
    source.value = text
    emit('fileBlocked', false)
  } catch {
    if (current === readNumber) failed.value = true
  }
}
</script>

<template>
  <section class="item-update-settings">
    <label class="opt-in">
      <input v-model="enabled" type="checkbox" @change="resetFile">
      <strong>{{ t('market.autoUpdate.title') }}</strong>
    </label>
    <p>{{ t('market.autoUpdate.hint') }}</p>
    <label v-if="enabled" class="source">
      <span>{{ t('market.autoUpdate.source') }}</span>
      <small>{{ t(saved ? 'market.autoUpdate.replaceHint' : 'market.autoUpdate.fileHint') }}</small>
      <input type="file" accept=".lua,.txt" @change="selectFile">
      <span v-if="failed" role="alert">{{ t('market.autoUpdate.invalidFile') }}</span>
    </label>
  </section>
</template>

<style scoped>
.item-update-settings { padding: 16px; border: 1px solid var(--input-border, #b9aa96); border-inline-start: 4px solid var(--color-primary, #805f37); border-radius: 6px; }
.opt-in { display: flex; align-items: center; gap: 10px; cursor: pointer; }
.opt-in input { width: 18px; height: 18px; flex-shrink: 0; }
.item-update-settings p, .source small { color: var(--color-text-secondary); line-height: 1.5; }
.item-update-settings p { font-size: 13px; margin: 8px 0 0; }
.source { display: grid; gap: 6px; margin-top: 14px; }
.source input { max-width: 100%; }
</style>
