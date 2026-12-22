<script setup lang="ts">
import { onMounted, onUnmounted, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useThemeStore } from '@/stores/theme'
import { useUserStore } from '@/stores/user'
import { useToast } from '@/composables/useToast'
import UpdateNotification from '@/components/UpdateNotification.vue'
import ChangelogDialog from '@/components/ChangelogDialog.vue'
import RDialog from '@/components/RDialog.vue'
import RToast from '@/components/RToast.vue'
import AchievementCelebration from '@/components/AchievementCelebration.vue'
import { useToastStore } from '@/stores/toast'
import { buildAchievementProgressContext } from '@/utils/achievementProgress'
import { detectNewAchievements } from '@/utils/achievementCompletion'
import { handleExternalLinkClick } from '@/utils/externalLink'
import { importChatHistory } from '@/services/chatHistory'

const themeStore = useThemeStore()
const userStore = useUserStore()
const router = useRouter()
const { t } = useI18n()
const toast = useToast()
const toastStore = useToastStore()

watch(() => userStore.user, (profile) => {
  if (!profile?.id) return
  const sponsorLevel = Number(profile.sponsor_level) || (profile.is_sponsor ? 2 : 0)
  const context = buildAchievementProgressContext({
    profile: profile as unknown as Record<string, unknown>,
    sponsorLevel,
  })
  for (const achievement of detectNewAchievements(profile.id, context)) {
    toastStore.achievement(achievement.title, achievement.condition, {
      icon: achievement.icon,
      rarity: achievement.rarity,
    })
  }
}, { deep: true, immediate: true })

let lastImport = 0
let importTimer: number | undefined
function preservePluginHistory() {
  const ownerId = userStore.user?.id
  const wowPath = localStorage.getItem('wow_path')
  if (!ownerId || !userStore.token || !wowPath || !('__TAURI_INTERNALS__' in window)) return
  if (Date.now() - lastImport < 60_000) return
  lastImport = Date.now()
  void importChatHistory(ownerId, wowPath).then(added => {
    if (added && ownerId === userStore.user?.id) {
      window.dispatchEvent(new CustomEvent('rpbox-chat-imported', { detail: ownerId }))
    }
  }).catch(error => console.warn('本机剧情导入失败', error))
}

watch(() => userStore.user?.id, () => {
  lastImport = 0
  preservePluginHistory()
})

function handleOffline() {
  if (!userStore.token) return
  toast.error(t('common.status.offline'))
  userStore.logout()
  router.replace({ name: 'login' })
}

onMounted(() => {
  themeStore.initTheme()
  if (!navigator.onLine && userStore.token) {
    handleOffline()
  }
  window.addEventListener('offline', handleOffline)
  preservePluginHistory()
  window.addEventListener('focus', preservePluginHistory)
  importTimer = window.setInterval(preservePluginHistory, 120_000)
  document.addEventListener('click', handleExternalLinkClick, true)
})

onUnmounted(() => {
  window.removeEventListener('offline', handleOffline)
  window.removeEventListener('focus', preservePluginHistory)
  window.clearInterval(importTimer)
  document.removeEventListener('click', handleExternalLinkClick, true)
})
</script>

<template>
  <router-view />
  <UpdateNotification />
  <ChangelogDialog />
  <RDialog />
  <AchievementCelebration
    :celebration="toastStore.activeAchievement"
    @dismiss="toastStore.dismissAchievement"
  />
  <RToast />
</template>

<style>
/* ========== RPBox 设计系统 ========== */
:root {
  /* 主色板 */
  --color-primary: #4B3621;      /* 深咖啡 */
  --color-secondary: #804030;    /* 中棕色 */
  --color-accent: #B87333;       /* 铜橙色 */
  --color-accent-contrast: #4B3621;
  --color-background: #EED9C4;   /* 浅米色 */
  --color-highlight: #D2691E;    /* 巧克力色-标记用 */

  /* 文字颜色 */
  --text-light: #EED9C4;
  --text-dark: #4B3621;

  /* 圆角 */
  --radius-sm: 8px;
  --radius-md: 16px;
  --radius-lg: 20px;

  /* 字体 */
  font-family: 'Microsoft YaHei', sans-serif;
  font-weight: 500;
}

* {
  margin: 0;
  padding: 0;
  box-sizing: border-box;
}

body {
  background-color: var(--color-main-bg);
  color: var(--color-text-main);
  min-height: 100vh;
}

/* 通用按钮 */
.btn-primary {
  padding: 12px 24px;
  background: var(--btn-primary-bg);
  color: var(--btn-primary-text);
  border: none;
  border-radius: var(--radius-sm);
  font-weight: 600;
  font-size: 14px;
  cursor: pointer;
  transition: all 0.3s;
}

.btn-primary:hover {
  transform: translateY(-2px);
  box-shadow: 0 4px 12px rgba(184, 115, 51, 0.4);
}

.btn-primary:disabled {
  opacity: 0.6;
  cursor: not-allowed;
  transform: none;
}

/* 通用输入框 */
.input {
  padding: 12px 16px;
  background: var(--input-bg);
  border: 2px solid var(--input-border);
  border-radius: var(--radius-sm);
  font-size: 14px;
  color: var(--color-text-main);
  transition: border-color 0.3s;
}

.input:focus {
  outline: none;
  border-color: var(--input-focus);
}

.input::placeholder {
  color: var(--input-placeholder);
}

/* 玻璃效果 */
.glass {
  background: rgba(128, 64, 48, 0.4);
  backdrop-filter: blur(10px);
  -webkit-backdrop-filter: blur(10px);
  border: 1px solid rgba(128, 64, 48, 0.2);
}

/* 链接 */
a {
  color: var(--color-accent);
  text-decoration: none;
  transition: color 0.3s;
}

a:hover {
  color: var(--color-highlight);
}
</style>
