<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import RDialog from '../../client/src/components/RDialog.vue'
import type { CaptchaProof, ChallengeFormat, EmailChallenge, EmailPurpose, EmailVerificationAPI, MailConfirmation } from '../api/emailVerification'

const props = defineProps<{ api: EmailVerificationAPI; purpose: EmailPurpose }>()
const { t, locale } = useI18n({
  useScope: 'local',
  messages: {
    'zh-CN': {
      title: '人机验证', image: '请输入图中的 5 位数字', audio: '请听语音并输入 5 位数字',
      refresh: '换一组', listen: '语音验证', view: '图片验证', alt: '五位数字验证码',
      loading: '正在加载…', send: '验证并发送', sending: '正在发送…', cancel: '取消',
      invalid: '数字不正确或已过期，请用新的一组重试。', failed: '加载失败，请重试。', retry: '重新加载',
    },
    'en-US': {
      title: 'Human verification', image: 'Enter the 5 digits in the image', audio: 'Listen and enter the 5 digits',
      refresh: 'Refresh', listen: 'Use audio', view: 'Use image', alt: 'Five-digit verification challenge',
      loading: 'Loading…', send: 'Verify and send', sending: 'Sending…', cancel: 'Cancel',
      invalid: 'Incorrect or expired. Try the new challenge.', failed: 'Could not load the challenge.', retry: 'Retry',
    },
  },
})

const visible = ref(false)
const loading = ref(false)
const submitting = ref(false)
const challenge = ref<EmailChallenge>()
const format = ref<ChallengeFormat>('image')
const answer = ref('')
const error = ref('')
const input = ref<HTMLInputElement>()
const ready = computed(() => !!challenge.value && /^\d{5}$/.test(answer.value) && !submitting.value && !loading.value)
let pending: {
  email: string
  resolve: (value: MailConfirmation | null) => void
  reject: (reason: unknown) => void
} | undefined

function close(value: MailConfirmation | null, cause?: unknown) {
  const current = pending
  pending = undefined
  visible.value = false
  challenge.value = undefined
  answer.value = ''
  loading.value = false
  submitting.value = false
  if (cause) current?.reject(cause)
  else current?.resolve(value)
}

async function submit(proof?: CaptchaProof) {
  const current = pending
  if (!current || submitting.value) return
  submitting.value = true
  try {
    const send = props.purpose === 'reset' ? props.api.forgotPassword : props.api.sendVerificationCode
    const result = await send(current.email, proof)
    if (current === pending) close(result)
  } catch (cause) {
    if (current !== pending) return
    if (proof && (cause as { status?: number })?.status === 422) {
      submitting.value = false
      await load(format.value, t('invalid'))
    } else {
      close(null, cause)
    }
  }
}

async function load(mode: ChallengeFormat, hint = '') {
  const current = pending
  if (!current || loading.value || submitting.value) return
  loading.value = true
  challenge.value = undefined
  answer.value = ''
  error.value = hint
  format.value = mode
  try {
    const data = await props.api.challenge(current.email, props.purpose, mode, locale.value.startsWith('zh') ? 'zh' : 'en')
    if (current !== pending) return
    if (data.required === false && !visible.value) {
      loading.value = false
      await submit()
      return
    }
    const prefix = mode === 'audio' ? 'data:audio/wav;base64,' : 'data:image/png;base64,'
    if (!data.captcha_id || !data.media?.startsWith(prefix)) throw new Error(t('failed'))
    challenge.value = data
    visible.value = true
    loading.value = false
    await nextTick()
    if (current === pending && mode === 'image') input.value?.focus()
  } catch (cause) {
    if (current !== pending) return
    if (!visible.value) close(null, cause)
    else {
      loading.value = false
      error.value = (cause as Error)?.message || t('failed')
    }
  }
}

function confirm() {
  if (ready.value && challenge.value?.captcha_id) {
    void submit({ captcha_id: challenge.value.captcha_id, captcha_answer: answer.value })
  }
}

function updateAnswer(event: Event) {
  const field = event.target as HTMLInputElement
  field.value = field.value.replace(/\D/g, '').slice(0, 5)
  answer.value = field.value
}

function send(email: string): Promise<MailConfirmation | null> {
  if (pending) return Promise.resolve(null)
  return new Promise((resolve, reject) => {
    pending = { email, resolve, reject }
    void load('image')
  })
}

onBeforeUnmount(() => close(null))
defineExpose({ send })
</script>

<template>
  <RDialog
    :model-value="visible" :title="t('title')" :confirm-disabled="!ready"
    :confirm-text="submitting ? t('sending') : t('send')" :cancel-text="t('cancel')"
    @confirm="confirm" @cancel="!submitting && close(null)"
  >
    <div class="mail-challenge">
        <span>{{ t(format) }}</span>
        <span class="preview">
          <span v-if="loading" role="status">{{ t('loading') }}</span>
          <button v-else-if="!challenge" type="button" @click="load(format)">{{ t('retry') }}</button>
          <img v-else-if="format === 'image'" :src="challenge.media" :alt="t('alt')" width="240" height="80" />
          <audio v-else controls :src="challenge.media" :aria-label="t('audio')" />
        </span>
        <input
          ref="input" type="text" inputmode="numeric" autocomplete="off" maxlength="5"
          :disabled="!challenge || submitting" :value="answer" :aria-label="t(format)"
          @input="updateAnswer"
          @keydown.enter.prevent.stop="confirm"
        />
      <div class="actions">
        <button type="button" :disabled="loading || submitting" @click="load(format)">
          <i class="ri-refresh-line" aria-hidden="true"></i>{{ t('refresh') }}
        </button>
        <button type="button" :disabled="loading || submitting" @click="load(format === 'image' ? 'audio' : 'image')">
          {{ format === 'image' ? t('listen') : t('view') }}
        </button>
      </div>
      <span v-if="error" role="alert">{{ error }}</span>
    </div>
  </RDialog>
</template>

<style scoped>
.mail-challenge { display: grid; grid-template-columns: minmax(0, 1fr); gap: 12px; white-space: normal; }
.preview {
  display: flex; align-items: center; justify-content: center; min-height: 86px;
  background: #fffaf2; border-radius: 10px; color: #593e27;
}
img, audio { max-width: 100%; }
img { height: auto; }
input {
  box-sizing: border-box; width: 100%; min-width: 0; padding: 10px; color: var(--color-text-main);
  background: var(--color-panel-bg); border: 1px solid var(--color-border, #bda995);
  border-radius: 10px; font-size: 22px; text-align: center; letter-spacing: .4em;
}
input:focus-visible { outline: 2px solid var(--color-accent, #b87333); }
.actions { display: flex; justify-content: space-between; gap: 8px; }
button { display: inline-flex; align-items: center; gap: 5px; background: transparent; color: inherit; border: 0; padding: 6px 0; cursor: pointer; }
button:disabled { opacity: .5; cursor: default; }
[role="alert"] { font-size: 14px; color: var(--color-danger, #b43525); }
</style>
