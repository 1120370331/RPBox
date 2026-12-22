<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { previewItemUpdate, submitItemUpdate } from '@/api/item'
import RDialog from './RDialog.vue'

const props = defineProps<{ id: number; copyText?: (text: string) => Promise<void> }>()
const { t } = useI18n()
const busy = ref(false)
const submitted = ref(false)
const confirming = ref(false)
const release = ref('')
const feedback = ref('')

async function select(action: 'copy' | 'confirm') {
  if (busy.value || submitted.value) return
  busy.value = true
  feedback.value = ''
  try {
    const preview = await previewItemUpdate(props.id)
    if (preview.submitted) {
      submitted.value = true
    } else if (action === 'copy') {
      if (props.copyText) await props.copyText(preview.import_code)
      else await navigator.clipboard.writeText(preview.import_code)
      feedback.value = t('market.autoUpdate.copied')
    } else {
      release.value = preview.release
      confirming.value = true
    }
  } catch (error) {
    feedback.value = (error as Error).message
  } finally {
    busy.value = false
  }
}

async function publish() {
  if (!confirming.value || busy.value) return
  busy.value = true
  try {
    await submitItemUpdate(props.id)
    submitted.value = true
  } catch (error) {
    feedback.value = (error as Error).message
  } finally {
    confirming.value = false
    busy.value = false
  }
}
</script>

<template>
  <div class="update-actions" @click.stop>
    <template v-if="!submitted">
      <button type="button" :disabled="busy" @click="select('copy')">{{ t('market.autoUpdate.copy') }}</button>
      <button type="button" :disabled="busy" @click="select('confirm')">{{ t('market.autoUpdate.confirm') }}</button>
    </template>
    <span role="status">{{ submitted ? t('market.autoUpdate.submitted') : feedback }}</span>
    <RDialog v-model="confirming" :title="t('market.autoUpdate.confirmTitle')"
      :confirm-text="t('market.autoUpdate.publish')" :cancel-text="t('market.autoUpdate.cancel')"
      :confirm-disabled="busy" @confirm="publish">
      {{ t('market.autoUpdate.question', { version: release }) }}
    </RDialog>
  </div>
</template>

<style scoped>
.update-actions { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; margin-top: 10px; }
.update-actions button { padding: 7px 12px; border: 1px solid var(--input-border, #ae9d86); border-radius: 4px; background: var(--color-panel-bg); color: inherit; cursor: pointer; }
.update-actions button:disabled { opacity: .6; cursor: wait; }
.update-actions span { font-size: 13px; }
</style>
