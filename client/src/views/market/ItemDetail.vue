<script setup lang="ts">
import { ref, onMounted, computed, watch, nextTick } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { getItem, downloadItem, getItemComments, addItemComment, likeItem, unlikeItem, favoriteItem, unfavoriteItem, followItem, unfollowItem, getItemImageDownloadUrl, getItemImageUrl, resolveApiUrl, type Item, type ItemComment, type ItemImage } from '@/api/item'
import { useToast } from '@/composables/useToast'
import { useDialog } from '@/composables/useDialog'
import ImageViewer from '@/components/ImageViewer.vue'
import EmojiPicker from '@/components/EmojiPicker.vue'
import EmoteEditor from '@/components/EmoteEditor.vue'
import CommentReplyBox from '@/components/CommentReplyBox.vue'
import CommentImagePicker from '@/components/CommentImagePicker.vue'
import UserLevelBadge from '@/components/UserLevelBadge.vue'
import UserAvatarPopover from '@/components/UserAvatarPopover.vue'
import SafetyReportDialog from '@/components/SafetyReportDialog.vue'
import { attachImagePreview } from '@/utils/imagePreview'
import { buildNameStyle } from '@/utils/userNameStyle'
import { renderEmoteContent } from '@/utils/emote'
import { handleJumpLinkClick, sanitizeJumpLinks, hydrateJumpCardImages } from '@/utils/jumpLink'
import { handleAttachmentClick } from '@/utils/download'
import { sanitizeRichHtml } from '@/utils/sanitizeHtml'
import { useEmoteStore } from '@/stores/emote'
import { createContentReport, createUserBlock, type ReportTargetType } from '@/api/safety'
import CollectionBanner from '@/components/CollectionBanner.vue'
import { sharePublicSitePath } from '@/utils/desktopDeepLink'
import { itemPairCommand, itemPairing } from '@shared/utils/itemPairing'

const route = useRoute()
const router = useRouter()
const { t } = useI18n()
const toast = useToast()
const dialog = useDialog()
const emoteStore = useEmoteStore()
const loading = ref(false)
const item = ref<Item | null>(null)
const sanitizedDetailContent = computed(() => sanitizeRichHtml(item.value?.detail_content || ''))
const author = ref<any>(null)
const tags = ref<any[]>([])
const images = ref<ItemImage[]>([])  // 画作图片列表
const comments = ref<ItemComment[]>([])
const newRating = ref(0)
const hoverRating = ref(0)
const newComment = ref('')
const commentImageURL = ref('')
const commentImageUploading = ref(false)
const showEmojiPicker = ref(false)
const showReplyEmojiPicker = ref(false)
const emojiButtonRef = ref<HTMLElement | null>(null)
const replyEmojiTrigger = ref<HTMLElement | null>(null)
const commentEditorRef = ref<any>(null)
const replyEditorRef = ref<{ insertToken?: (token: string) => void } | null>(null)
const replyingTo = ref<ItemComment | null>(null)
const replyContent = ref('')
const replyImageURL = ref('')
const showImportCode = ref(false)
const distribution = ref<{id:number; code:string} | null>(null)
const isLiked = ref(false)
const isFavorited = ref(false)
const isFollowed = ref(false)
const submitting = ref(false)
const submittingReply = ref(false)
const detailContentRef = ref<HTMLElement | null>(null)
const showImportTutorial = ref(false)
const dontShowTutorialAgain = ref(false)
const showReportDialog = ref(false)
const safetySubmitting = ref(false)
const reportContext = ref<{
  targetType: Extract<ReportTargetType, 'item' | 'item_comment'>
  targetId: number
  title: string
  dialogTitle: string
} | null>(null)
const currentUserId = ref<number>(0)
const currentUserRole = ref('user')

const userStr = localStorage.getItem('user')
if (userStr) {
  try {
    const user = JSON.parse(userStr)
    currentUserId.value = user.id
    currentUserRole.value = user.role || 'user'
  } catch (error) {
    console.error('解析用户信息失败:', error)
  }
}

// 画作图片查看
const selectedImageIndex = ref(0)
const showImageViewer = ref(false)
const viewerImages = ref<string[]>([])
const viewerStartIndex = ref(0)
const viewerMode = ref<'artwork' | 'content'>('content')

// 预览模式
const isPreview = ref(false)
const previewFrom = ref('')

// 是否为画作类型
const isArtwork = computed(() => item.value?.type === 'artwork')
const canUseSafetyActions = computed(() => {
  if (!item.value || !author.value?.id || !currentUserId.value) return false
  return author.value.id !== currentUserId.value
})
const canManageItem = computed(() => Boolean(
  item.value &&
  currentUserId.value &&
  (item.value.author_id === currentUserId.value || currentUserRole.value === 'moderator' || currentUserRole.value === 'admin')
))

function canUseCommentSafetyActions(comment: ItemComment): boolean {
  if (!currentUserId.value) return false
  return comment.user_id !== currentUserId.value
}

// 获取类型显示文本
function getTypeText(type: string) {
  return t(`market.types.${type}`)
}

function openArtworkViewer(index: number) {
  viewerImages.value = images.value.map((img) => img.image_url)
  viewerStartIndex.value = index
  viewerMode.value = 'artwork'
  showImageViewer.value = true
}

function openContentViewer(imageList: string[], index: number) {
  viewerImages.value = imageList
  viewerStartIndex.value = index
  viewerMode.value = 'content'
  showImageViewer.value = true
}

// 计算评论字数
const commentLength = computed(() => [...newComment.value].length)
// 提交条件：有评分时需要10字，无评分时只需要有内容
const canSubmit = computed(() => {
  if (newRating.value > 0) {
    return commentLength.value >= 10
  }
  return commentLength.value > 0 || !!commentImageURL.value
})

interface ItemCommentReply extends ItemComment {
  replyToName?: string
}

function openItemPreview() {
  const preview = item.value?.preview_image?.trim()
  if (!preview) return
  openContentViewer([resolveApiUrl(preview)], 0)
}

interface ItemCommentWithReplies extends ItemComment {
  replies: ItemCommentReply[]
  replyToName?: string
}

const organizedComments = computed(() => {
  const commentMap = new Map<number, ItemComment>()
  comments.value.forEach(comment => commentMap.set(comment.id, comment))

  const topLevel: ItemCommentWithReplies[] = []
  const replies: ItemCommentReply[] = []

  comments.value.forEach(comment => {
    if (!comment.parent_id) {
      topLevel.push({ ...comment, replies: [] })
    } else {
      replies.push(comment)
    }
  })

  replies.forEach(reply => {
    const parentComment = commentMap.get(reply.parent_id!)
    const replyToName = parentComment?.username || t('market.detail.comments.anonymous')

    let topLevelParent = topLevel.find(comment => comment.id === reply.parent_id)
    if (!topLevelParent) {
      for (const comment of topLevel) {
        if (comment.replies.some(child => child.id === reply.parent_id)) {
          topLevelParent = comment
          break
        }
      }
    }

    if (topLevelParent) {
      topLevelParent.replies.push({ ...reply, replyToName })
    } else {
      topLevel.push({ ...reply, replies: [], replyToName })
    }
  })

  return topLevel
})

onMounted(() => {
  emoteStore.loadPacks()
  // 检测预览模式
  if (route.query.preview === '1') {
    isPreview.value = true
    previewFrom.value = sessionStorage.getItem('item_preview_from') || ''
    loadPreviewData()
    // 预览模式不加载评论
  } else {
    loadItemDetail()
    loadComments()
  }
})

// 加载预览数据
function loadPreviewData() {
  const previewDataStr = sessionStorage.getItem('item_preview_data')
  if (previewDataStr) {
    try {
      item.value = JSON.parse(previewDataStr)
    } catch (e) {
      console.error('解析预览数据失败:', e)
      loadItemDetail()
    }
  } else {
    loadItemDetail()
  }
}

// 返回编辑
function backToEdit() {
  if (previewFrom.value) {
    router.push(previewFrom.value)
  } else {
    router.back()
  }
  // 清理预览数据
  sessionStorage.removeItem('item_preview_data')
  sessionStorage.removeItem('item_preview_from')
}

// 加载道具详情
async function loadItemDetail() {
  loading.value = true
  try {
    const id = Number(route.params.id)
    const res: any = await getItem(id)
    if (res.code === 0) {
      item.value = res.data.item
      author.value = res.data.author
      tags.value = res.data.tags || []
      isLiked.value = !!res.data.liked
      isFavorited.value = !!res.data.favorited
      isFollowed.value = !!res.data.followed
      // 画作类型加载图片列表，并转换为完整 URL
      if (res.data.images) {
        images.value = res.data.images.map((img: any) => ({
          ...img,
          image_url: getItemImageUrl(id, img.id)
        }))
      }
    }
  } catch (error) {
    console.error('加载作品详情失败:', error)
  } finally {
    loading.value = false
  }
}

async function setupDetailContentPreview() {
  await nextTick()
  attachImagePreview(detailContentRef.value, (imageList, index) => {
    openContentViewer(imageList, index)
  }, t('market.detail.viewImage'))
  sanitizeJumpLinks(detailContentRef.value)
  hydrateJumpCardImages(detailContentRef.value)
}

watch(() => item.value?.detail_content, () => {
  if (!item.value?.detail_content) return
  setupDetailContentPreview()
})

function handleDetailContentClick(event: MouseEvent) {
  // 先处理附件下载
  if (handleAttachmentClick(event)) return

  handleJumpLinkClick(event, router)
}

// 加载评论
async function loadComments() {
  try {
    const id = Number(route.params.id)
    const res: any = await getItemComments(id)
    if (res.code === 0) {
      comments.value = res.data || []
      await scrollToCommentFromRoute()
    }
  } catch (error) {
    console.error('加载评论失败:', error)
  }
}

function getCommentIdFromRoute() {
  const raw = route.query.comment
  if (!raw) return null
  const value = Array.isArray(raw) ? raw[0] : raw
  const id = Number(value)
  return Number.isFinite(id) && id > 0 ? id : null
}

async function scrollToCommentFromRoute() {
  const commentId = getCommentIdFromRoute()
  if (!commentId) return
  await nextTick()
  const target = document.getElementById(`item-comment-${commentId}`)
  if (!target) return
  target.classList.add('comment-highlight')
  target.scrollIntoView({ behavior: 'smooth', block: 'center' })
  window.setTimeout(() => target.classList.remove('comment-highlight'), 1600)
}

watch(() => route.query.comment, () => {
  scrollToCommentFromRoute()
})

async function copyPairCommand() {
  try {
    await navigator.clipboard.writeText(itemPairCommand(currentUserId.value))
    toast.success('配对命令已复制。请粘贴到装有 RPBox 插件的游戏聊天框执行一次，请勿转发。')
  } catch {
    toast.error('未能复制配对命令，请检查登录状态和剪贴板权限')
  }
}

async function distributionCode() {
  const current = item.value
  if (!current?.import_code) return ''
  if (isPreview.value) return current.import_code
  let code = current.import_code
  try {
    const res = await downloadItem(current.id, await itemPairing(currentUserId.value))
    if (res.code === 0 && res.data.import_code) code = res.data.import_code
  } catch {
    // Preserve the original unsigned export when the service is unavailable.
  }
  if (item.value?.id !== current.id || Number(route.params.id) !== current.id) return ''
  distribution.value = {id:current.id,code}
  return code
}

// 下载道具
async function handleDownload() {
  try {
    if (await distributionCode()) {
      showImportCode.value = true
    }
  } catch (error) {
    console.error('下载失败:', error)
  }
}

// 添加评论（可选评分）
async function handleAddComment() {
  if (submitting.value) return
  if (!canSubmit.value) {
    if (newRating.value > 0 && commentLength.value < 10) {
      toast.error(t('market.detail.messages.ratingMinChars'))
    } else {
      toast.error(t('market.detail.messages.commentRequired'))
    }
    return
  }

  submitting.value = true
  try {
    const id = Number(route.params.id)
    const hasImage = !!commentImageURL.value
    await addItemComment(id, newRating.value, newComment.value.trim(), undefined, commentImageURL.value)
    newComment.value = ''
    commentImageURL.value = ''
    newRating.value = 0
    await loadComments()
    await loadItemDetail()
    toast.success(hasImage ? '配图评论已提交审核，通过后将在评论区展示' : t('market.detail.messages.commentSuccess'))
  } catch (error: any) {
    console.error('添加评论失败:', error)
    toast.error(error.message || t('market.detail.messages.commentFailed'))
  } finally {
    submitting.value = false
  }
}

// 点赞
async function handleLike() {
  try {
    const id = Number(route.params.id)
    if (isLiked.value) {
      await unlikeItem(id)
      isLiked.value = false
      if (item.value) item.value.like_count--
      toast.success(t('market.detail.messages.unliked'))
    } else {
      await likeItem(id)
      isLiked.value = true
      if (item.value) item.value.like_count++
      toast.success(t('market.detail.messages.liked'))
    }
  } catch (error) {
    console.error('点赞操作失败:', error)
    toast.error(t('market.detail.messages.operationFailed'))
  }
}

// 收藏
async function handleFavorite() {
  try {
    const id = Number(route.params.id)
    if (isFavorited.value) {
      await unfavoriteItem(id)
      isFavorited.value = false
      if (item.value) item.value.favorite_count--
      toast.success(t('market.detail.messages.unfavorited'))
    } else {
      await favoriteItem(id)
      isFavorited.value = true
      if (item.value) item.value.favorite_count++
      toast.success(t('market.detail.messages.favorited'))
    }
  } catch (error) {
    console.error('收藏操作失败:', error)
    toast.error(t('market.detail.messages.operationFailed'))
  }
}

// 复制导入代码
async function copyImportCode() {
  if (!item.value?.import_code) return

  try {
    const code = await distributionCode()
    if (!code) return
    await navigator.clipboard.writeText(code)
    toast.success(t('market.detail.messages.codeCopied'))

    // 更新本地下载数（如果是首次下载，后端会+1）
    if (!isPreview.value) void loadItemDetail()
  } catch (error) {
    toast.error('复制失败，请使用查看导入代码手动复制')
    return
  }

  // 显示导入教程弹窗（如果用户没有选择不再提示）
  const hidden = localStorage.getItem('rpbox_hide_import_tutorial')
  if (!hidden) {
    showImportTutorial.value = true
  }
}

// 关闭导入教程弹窗
function closeImportTutorial() {
  if (dontShowTutorialAgain.value) {
    localStorage.setItem('rpbox_hide_import_tutorial', '1')
  }
  showImportTutorial.value = false
}

// 返回列表
function goBack() {
  router.push('/market')
}

function goToEdit() {
  if (!item.value || !canManageItem.value) return
  router.push({ name: 'item-edit', params: { id: item.value.id } })
}

// 上一张图片
function prevImage() {
  if (selectedImageIndex.value > 0) {
    selectedImageIndex.value--
  } else {
    selectedImageIndex.value = images.value.length - 1
  }
}

// 下一张图片
function nextImage() {
  if (selectedImageIndex.value < images.value.length - 1) {
    selectedImageIndex.value++
  } else {
    selectedImageIndex.value = 0
  }
}

function handleEmojiSelect(token: string) {
  if (commentEditorRef.value?.insertToken) {
    commentEditorRef.value.insertToken(token)
  } else {
    appendEmoteToken(newComment, token)
  }
  showEmojiPicker.value = false
}

async function handleFollow() {
  if (!item.value || submitting.value) return
  submitting.value = true
  try {
    if (isFollowed.value) {
      await unfollowItem(item.value.id)
      isFollowed.value = false
      toast.success(t('market.detail.messages.unfollowed'))
    } else {
      await followItem(item.value.id)
      isFollowed.value = true
      toast.success(t('market.detail.messages.followed'))
    }
  } catch (error: any) {
    console.error('关注作品失败:', error)
    toast.error(error?.message || t('market.detail.messages.followFailed'))
  } finally {
    submitting.value = false
  }
}

async function handleShare() {
  if (!item.value?.id || isPreview.value) return

  try {
    const result = await sharePublicSitePath({
      path: `/items/${item.value.id}`,
      title: item.value.name,
      text: item.value.description || item.value.name,
    })
    toast.success(t(result === 'shared'
      ? 'market.detail.messages.shareSuccess'
      : 'market.detail.messages.shareLinkCopied'))
  } catch (error: any) {
    if (error?.name === 'AbortError') return
    console.error('分享作品失败:', error)
    toast.error(t('market.detail.messages.shareFailed'))
  }
}

function handleReplyEmojiSelect(token: string) {
  if (replyEditorRef.value?.insertToken) {
    replyEditorRef.value.insertToken(token)
  } else {
    appendEmoteToken(replyContent, token)
  }
  showReplyEmojiPicker.value = false
}

function openReplyEmojiPicker(event: MouseEvent) {
  replyEmojiTrigger.value = event.currentTarget as HTMLElement
  showReplyEmojiPicker.value = true
}

function appendEmoteToken(target: { value: string }, token: string) {
  const trimmed = target.value.trimEnd()
  const spacer = trimmed.length > 0 ? ' ' : ''
  target.value = `${trimmed}${spacer}${token} `
}

function renderCommentContent(content: string) {
  return sanitizeRichHtml(renderEmoteContent(content, emoteStore.emoteMap))
}

function openCommentImage(src: string) {
  if (!src) return
  openContentViewer([resolveApiUrl(src)], 0)
}

function buildReportExcerpt(content: string) {
  const text = content.replace(/\s+/g, ' ').trim()
  if (!text) return '评论'
  return text.length > 36 ? `${text.slice(0, 36)}...` : text
}

function buildCommentReportLabel(comment: ItemComment) {
  return `${comment.username || '匿名用户'}：${buildReportExcerpt(comment.content)}`
}

function handleViewerDownload(index: number) {
  if (viewerMode.value !== 'artwork' || !item.value) return
  const img = images.value[index]
  if (!img) return
  const url = getItemImageDownloadUrl(item.value.id, img.id, true)
  window.open(url, '_blank')
  toast.success(t('market.detail.messages.downloadStarted'))
}

// 下载所有图片
function downloadAllImages() {
  if (!item.value || images.value.length === 0) return
  for (const img of images.value) {
    const url = getItemImageDownloadUrl(item.value.id, img.id, true)
    window.open(url, '_blank')
  }
  toast.success(t('market.detail.messages.downloadAllStarted', { count: images.value.length }))
}

async function submitSafetyReport(payload: { reason: string; detail: string; hideTarget: boolean; blockAuthor: boolean; submitReport: boolean }) {
  if (safetySubmitting.value || !reportContext.value) return
  safetySubmitting.value = true
  try {
    const context = reportContext.value
    const res = await createContentReport({
      target_type: context.targetType,
      target_id: context.targetId,
      reason: payload.reason,
      detail: payload.detail,
      hide_target: payload.hideTarget,
      block_author: payload.blockAuthor,
      submit_report: payload.submitReport,
    })
    closeReportDialog()
    toast.success(res.message || (payload.submitReport ? '举报已提交，版主会尽快处理' : '已按你的设置完成处理'))
    if (context.targetType === 'item' && (payload.hideTarget || payload.blockAuthor)) {
      router.push('/market')
      return
    }
    if (context.targetType === 'item_comment' && (payload.hideTarget || payload.blockAuthor)) {
      await loadComments()
    }
  } catch (error: any) {
    toast.error(error?.message || '举报提交失败')
  } finally {
    safetySubmitting.value = false
  }
}

async function startReply(comment: ItemComment) {
  replyingTo.value = comment
  replyContent.value = ''
  replyImageURL.value = ''
  replyEditorRef.value = null
  showReplyEmojiPicker.value = false
  await nextTick()
}

function cancelReply() {
  replyingTo.value = null
  replyContent.value = ''
  replyImageURL.value = ''
  showReplyEmojiPicker.value = false
  replyEmojiTrigger.value = null
  replyEditorRef.value = null
}

function setReplyEditorRef(instance: any, commentId: number) {
  if (replyingTo.value?.id === commentId) {
    replyEditorRef.value = instance
  }
}

async function submitReply() {
  const content = replyContent.value.trim()
  if ((!content && !replyImageURL.value) || !replyingTo.value || submittingReply.value) return
  submittingReply.value = true
  try {
    const id = Number(route.params.id)
    const hasImage = !!replyImageURL.value
    await addItemComment(id, 0, content, replyingTo.value.id, replyImageURL.value)
    cancelReply()
    await loadComments()
    toast.success(hasImage ? '配图回复已提交审核，通过后将在评论区展示' : '回复已发布')
  } catch (error: any) {
    console.error('回复失败:', error)
    toast.error(error.message || t('market.detail.messages.commentFailed'))
  } finally {
    submittingReply.value = false
  }
}

function openItemReport() {
  if (!item.value) return
  reportContext.value = {
    targetType: 'item',
    targetId: item.value.id,
    title: item.value.name,
    dialogTitle: '举报作品',
  }
  showReportDialog.value = true
}

function openCommentReport(comment: ItemComment) {
  reportContext.value = {
    targetType: 'item_comment',
    targetId: comment.id,
    title: buildCommentReportLabel(comment),
    dialogTitle: '举报评论',
  }
  showReportDialog.value = true
}

function closeReportDialog() {
  showReportDialog.value = false
  reportContext.value = null
}

async function handleBlockAuthor() {
  if (!author.value?.id || !item.value) return
  const confirmed = await dialog.confirm({
    title: '屏蔽作者',
    message: '屏蔽后将立即隐藏该作者的作品和评论，你稍后仍可取消屏蔽。',
    type: 'warning',
    confirmText: '确认屏蔽',
    cancelText: '取消',
  })
  if (!confirmed) return

  try {
    await createUserBlock(author.value.id, `作品举报：${item.value.name}`)
    toast.success('已屏蔽该作者，相关内容将不再显示')
    router.push('/market')
  } catch (error: any) {
    toast.error(error?.message || '屏蔽作者失败')
  }
}

async function handleBlockCommentAuthor(comment: ItemComment) {
  const confirmed = await dialog.confirm({
    title: '屏蔽该评论作者',
    message: '屏蔽后该作者的作品评论会立即从当前页面隐藏，你稍后仍可取消屏蔽。',
    type: 'warning',
    confirmText: '确认屏蔽',
    cancelText: '取消',
  })
  if (!confirmed) return

  try {
    await createUserBlock(comment.user_id, `作品评论举报：${buildReportExcerpt(comment.content)}`)
    toast.success('已屏蔽该作者，相关评论已隐藏')
    await loadComments()
  } catch (error: any) {
    toast.error(error?.message || '屏蔽作者失败')
  }
}
</script>

<template>
  <div class="item-detail-page">
    <div v-if="loading" class="loading">{{ t('market.detail.loading') }}</div>
    <div v-else-if="item" class="detail-container">
      <!-- 返回按钮 -->
      <button class="back-btn" @click="goBack" v-if="!isPreview">
        <i class="ri-arrow-left-line"></i> {{ t('market.detail.backToList') }}
      </button>

      <!-- 预览模式横幅 -->
      <div v-if="isPreview" class="preview-banner">
        <div class="preview-info">
          <i class="ri-eye-line"></i>
          <span>{{ t('market.detail.preview.banner') }}</span>
        </div>
        <button class="back-edit-btn" @click="backToEdit">
          <i class="ri-arrow-left-line"></i> {{ t('market.detail.preview.backToEdit') }}
        </button>
      </div>

      <!-- 合集横幅 -->
      <CollectionBanner
        v-if="item && !isPreview"
        type="item"
        :content-id="item.id"
      />

      <!-- 道具信息 -->
      <div class="item-info">
        <!-- 画作图片画廊（仅画作类型） -->
        <div v-if="isArtwork && images.length > 0" class="artwork-gallery">
          <div class="gallery-main">
            <div class="image-preview" @click="openArtworkViewer(selectedImageIndex)">
              <img
                :src="images[selectedImageIndex]?.image_url"
                :alt="t('market.detail.artwork')"
              />
              <span class="image-preview-overlay">{{ t('market.detail.viewImage') }}</span>
            </div>
            <div class="gallery-nav" v-if="images.length > 1">
              <button class="nav-btn prev" @click.stop="prevImage">
                <i class="ri-arrow-left-s-line"></i>
              </button>
              <button class="nav-btn next" @click.stop="nextImage">
                <i class="ri-arrow-right-s-line"></i>
              </button>
            </div>
            <div class="gallery-counter">{{ selectedImageIndex + 1 }} / {{ images.length }}</div>
          </div>
          <div class="gallery-thumbs" v-if="images.length > 1">
            <div
              v-for="(img, index) in images"
              :key="img.id"
              class="thumb-item"
              :class="{ active: index === selectedImageIndex }"
              @click="selectedImageIndex = index"
            >
              <img :src="img.image_url" alt="" loading="lazy" />
            </div>
          </div>
        </div>

        <!-- 预览图（非画作类型） -->
        <button
          v-else-if="item.preview_image"
          type="button"
          class="item-preview"
          :aria-label="t('market.detail.viewImage')"
          @click="openItemPreview"
        >
          <img :src="resolveApiUrl(item.preview_image)" :alt="t('market.detail.previewImage')" />
          <span class="item-preview__overlay"><i class="ri-zoom-in-line"></i>{{ t('market.detail.viewImage') }}</span>
        </button>

        <div class="item-header">
          <div class="item-header__identity">
            <h1>{{ item.name }}</h1>
            <div class="item-meta">
              <span class="type-badge">{{ getTypeText(item.type) }}</span>
              <span class="author-label">{{ t('market.detail.author') }}:</span>
              <span class="author" :style="buildNameStyle(author?.name_color, author?.name_bold)">{{ author?.username || t('market.detail.unknown') }}</span>
              <UserLevelBadge
                :level="author?.forum_level"
                :name="author?.forum_level_name"
                :color="author?.forum_level_color"
                :bold="author?.forum_level_bold"
                size="xs"
              />
              <span class="permission-badge" v-if="item.requires_permission && !isArtwork">
                <i class="ri-shield-keyhole-line"></i> {{ t('market.detail.permission.badge') }}
                <div class="permission-tooltip">
                  <p><strong>{{ t('market.detail.permission.itemAuthor') }}</strong><span :style="buildNameStyle(author?.name_color, author?.name_bold)">{{ author?.username || t('market.detail.unknown') }}</span></p>
                  <p>{{ t('market.detail.permission.tooltip') }}</p>
                </div>
              </span>
            </div>
          </div>

          <div
            v-if="!isPreview"
            class="header-quick-actions"
            :class="{ 'can-edit': canManageItem }"
            :aria-label="t('market.detail.actions.quickActions')"
          >
            <button
              v-if="isArtwork"
              type="button"
              class="header-quick-action primary"
              @click="downloadAllImages"
            >
              <i class="ri-download-line"></i>
              <span>{{ t('market.detail.actions.downloadAllImages') }}</span>
            </button>
            <button
              v-else
              type="button"
              class="header-quick-action primary"
              @click="copyImportCode"
            >
              <i class="ri-file-copy-line"></i>
              <span>{{ t('market.detail.actions.copyImportCode') }}</span>
            </button>
            <button type="button" class="header-quick-action" :class="{ active: isLiked }" @click="handleLike">
              <i :class="isLiked ? 'ri-heart-fill' : 'ri-heart-line'"></i>
              <span>{{ isLiked ? t('market.detail.actions.liked') : t('market.detail.actions.like') }}</span>
            </button>
            <button type="button" class="header-quick-action" :class="{ active: isFavorited }" @click="handleFavorite">
              <i :class="isFavorited ? 'ri-bookmark-fill' : 'ri-bookmark-line'"></i>
              <span>{{ isFavorited ? t('market.detail.actions.favorited') : t('market.detail.actions.favorite') }}</span>
            </button>
            <button type="button" class="header-quick-action" :class="{ active: isFollowed }" :disabled="submitting" @click="handleFollow">
              <i :class="isFollowed ? 'ri-notification-3-fill' : 'ri-notification-3-line'"></i>
              <span>{{ isFollowed ? t('market.detail.actions.followed') : t('market.detail.actions.follow') }}</span>
            </button>
            <button type="button" class="header-quick-action" @click="handleShare">
              <i class="ri-share-forward-line"></i>
              <span>{{ t('market.detail.actions.share') }}</span>
            </button>
            <button v-if="canManageItem" type="button" class="header-quick-action manage" @click="goToEdit">
              <i class="ri-edit-line"></i>
              <span>{{ t('market.detail.actions.edit') }}</span>
            </button>
          </div>
        </div>

        <div class="item-stats">
          <div class="stat-item">
            <i class="ri-download-line"></i>
            <span>{{ item.downloads }} {{ t('market.detail.stats.downloads') }}</span>
          </div>
          <div class="stat-item">
            <i class="ri-star-fill"></i>
            <span>{{ item.rating.toFixed(1) }} ({{ item.rating_count }} {{ t('market.detail.stats.rating') }})</span>
          </div>
          <div class="stat-item">
            <i class="ri-heart-fill"></i>
            <span>{{ item.like_count || 0 }} {{ t('market.detail.stats.likes') }}</span>
          </div>
          <div class="stat-item">
            <i class="ri-bookmark-fill"></i>
            <span>{{ item.favorite_count || 0 }} {{ t('market.detail.stats.favorites') }}</span>
          </div>
        </div>

        <div class="item-description">
          <h3>{{ t('market.detail.description') }}</h3>
          <p>{{ item.description || t('market.item.noDescription') }}</p>
        </div>

        <!-- 详细介绍 -->
        <div v-if="item.detail_content" class="item-detail-content">
          <h3>{{ t('market.detail.detailContent') }}</h3>
          <div ref="detailContentRef" class="rich-content" v-html="sanitizedDetailContent" @click="handleDetailContentClick"></div>
        </div>

        <div class="item-tags" v-if="tags.length > 0">
          <span v-for="tag in tags" :key="tag.id" class="tag">{{ tag.name }}</span>
        </div>

        <div class="action-buttons">
          <!-- 画作类型：下载图片按钮 -->
          <template v-if="isArtwork">
            <button class="download-images-btn" @click="downloadAllImages">
              <i class="ri-download-line"></i> {{ t('market.detail.actions.downloadAllImages') }} ({{ images.length }})
            </button>
          </template>
          <!-- 非画作类型：复制导入代码按钮 -->
          <template v-else>
            <button class="copy-code-btn" @click="copyImportCode">
              <i class="ri-file-copy-line"></i> {{ t('market.detail.actions.copyImportCode') }}
            </button>
          </template>
          <button class="like-btn" :class="{ active: isLiked }" @click="handleLike">
            <i :class="isLiked ? 'ri-heart-fill' : 'ri-heart-line'"></i>
            {{ isLiked ? t('market.detail.actions.liked') : t('market.detail.actions.like') }}
          </button>
          <button class="favorite-btn" :class="{ active: isFavorited }" @click="handleFavorite">
            <i :class="isFavorited ? 'ri-bookmark-fill' : 'ri-bookmark-line'"></i>
            {{ isFavorited ? t('market.detail.actions.favorited') : t('market.detail.actions.favorite') }}
          </button>
          <button
            v-if="!isPreview"
            class="follow-btn"
            :class="{ active: isFollowed }"
            :disabled="submitting"
            @click="handleFollow"
          >
            <i :class="isFollowed ? 'ri-notification-3-fill' : 'ri-notification-3-line'"></i>
            {{ isFollowed ? t('market.detail.actions.followed') : t('market.detail.actions.follow') }}
          </button>
          <button v-if="!isPreview" class="share-btn" @click="handleShare">
            <i class="ri-share-forward-line"></i>
            {{ t('market.detail.actions.share') }}
          </button>
        </div>

        <div class="secondary-actions" v-if="!isArtwork">
          <button v-if="!isPreview && (item?.type === 'item' || item?.type === 'game')" class="download-btn" @click="copyPairCommand">
            <i class="ri-shield-keyhole-line"></i> 复制插件配对命令
          </button>
          <button class="download-btn" @click="handleDownload">
            <i class="ri-eye-line"></i> {{ t('market.detail.actions.viewImportCode') }}
          </button>
        </div>

        <div v-if="canUseSafetyActions" class="safety-actions">
          <button class="safety-btn" @click="openItemReport">
            <i class="ri-alarm-warning-line"></i> 举报内容
          </button>
          <button class="safety-btn danger" @click="handleBlockAuthor">
            <i class="ri-forbid-2-line"></i> 屏蔽作者
          </button>
        </div>

        <!-- 导入代码显示区域（非画作类型） -->
        <div v-if="showImportCode && !isArtwork" class="import-code-section">
          <div class="import-code-header">
            <h3>{{ t('market.detail.importCode.title') }}</h3>
            <button class="copy-btn" @click="copyImportCode">
              <i class="ri-file-copy-line"></i> {{ t('market.detail.importCode.copy') }}
            </button>
          </div>
          <textarea
            :value="distribution && distribution.id === item?.id ? distribution.code : item?.import_code"
            readonly
            class="import-code-textarea"
            rows="8"
          ></textarea>
          <p class="import-hint">
            {{ t('market.detail.importCode.hint') }}
          </p>
        </div>
      </div>

      <!-- 评价区域（评分+评论合并） -->
      <div class="comments-section">
        <h3>{{ t('market.detail.comments.title') }} ({{ comments.length }})</h3>

        <!-- 评价输入框 -->
        <div class="review-input-box">
          <div class="rating-input">
            <span class="rating-label">{{ t('market.detail.comments.ratingLabel') }}</span>
            <div class="rating-stars">
              <i
                v-for="star in 5"
                :key="star"
                class="ri-star-fill"
                :class="{ active: star <= (hoverRating || newRating) }"
                @click="newRating = star"
                @mouseenter="hoverRating = star"
                @mouseleave="hoverRating = 0"
              ></i>
            </div>
            <span class="rating-value" v-if="newRating">{{ newRating }} {{ t('market.detail.comments.star') }}</span>
            <button v-if="newRating" class="clear-rating-btn" @click="newRating = 0" type="button">
              <i class="ri-close-line"></i>
            </button>
          </div>
          <EmoteEditor
            ref="commentEditorRef"
            v-model="newComment"
            :placeholder="t('market.detail.comments.placeholder')"
          />
          <CommentImagePicker
            v-model="commentImageURL"
            :disabled="submitting"
            @update:uploading="commentImageUploading = $event"
            @preview="openCommentImage"
          />
          <div class="review-footer">
            <button ref="emojiButtonRef" class="emoji-btn" @click="showEmojiPicker = true" type="button">
              <i class="ri-emotion-line"></i>
            </button>
            <span class="char-count" :class="{ warning: newRating > 0 && commentLength < 10 }">
              {{ commentLength }}{{ newRating > 0 ? '/10' : '' }} {{ t('market.detail.comments.charCount') }}
            </span>
            <button
              class="submit-review-btn"
              @click="handleAddComment"
              :disabled="!canSubmit || submitting || commentImageUploading"
            >
              {{ submitting ? t('market.detail.comments.submitting') : t('market.detail.comments.submit') }}
            </button>
          </div>
        </div>

        <!-- 评论列表 -->
        <div class="comments-list">
          <div v-if="organizedComments.length === 0" class="empty-comments">
            {{ t('market.detail.comments.empty') }}
          </div>
          <div v-else v-for="comment in organizedComments" :key="comment.id" class="comment-item" :id="`item-comment-${comment.id}`">
            <UserAvatarPopover
              class="comment-avatar"
              :user-id="comment.user_id"
              :avatar-url="comment.avatar"
              :username="comment.username || t('market.detail.comments.anonymous')"
              :name-color="comment.name_color"
              :name-bold="comment.name_bold"
              :size="40"
              :show-popover="false"
            />
            <div class="comment-body">
              <div class="comment-header">
                <div class="comment-user-info">
                  <div class="comment-author-row">
                    <span class="comment-author" :style="buildNameStyle(comment.name_color, comment.name_bold)">{{ comment.username || t('market.detail.comments.anonymous') }}</span>
                    <UserLevelBadge
                      :level="comment.forum_level"
                      :name="comment.forum_level_name"
                      :color="comment.forum_level_color"
                      :bold="comment.forum_level_bold"
                      size="xs"
                    />
                  </div>
                  <div v-if="comment.rating > 0" class="comment-rating">
                    <i v-for="star in 5" :key="star" class="ri-star-fill" :class="{ active: star <= comment.rating }"></i>
                  </div>
                </div>
                <span class="comment-time">{{ new Date(comment.created_at).toLocaleDateString() }}</span>
              </div>
              <div v-if="comment.content" class="comment-content" v-html="renderCommentContent(comment.content)"></div>
              <button v-if="comment.image_url" type="button" class="comment-image" @click="openCommentImage(comment.image_url)">
                <img :src="resolveApiUrl(comment.image_url)" alt="评论配图" loading="lazy" />
              </button>
              <div class="comment-actions">
                <button class="comment-reply-btn" type="button" @click="startReply(comment)">
                  <i class="ri-reply-line"></i> {{ t('community.action.reply') }}
                </button>
                <button v-if="canUseCommentSafetyActions(comment)" class="comment-safety-btn" @click="openCommentReport(comment)">
                  <i class="ri-alarm-warning-line"></i> 举报评论
                </button>
                <button v-if="canUseCommentSafetyActions(comment)" class="comment-safety-btn danger" @click="handleBlockCommentAuthor(comment)">
                  <i class="ri-forbid-2-line"></i> 屏蔽作者
                </button>
              </div>
              <CommentReplyBox
                v-if="replyingTo?.id === comment.id"
                :ref="(instance) => setReplyEditorRef(instance, comment.id)"
                v-model="replyContent"
                :image-url="replyImageURL"
                :placeholder="t('community.detail.replyTo', { name: comment.username || t('market.detail.comments.anonymous') })"
                :disabled="submittingReply"
                :auto-focus="true"
                :cancel-label="t('community.create.cancel')"
                :submit-label="t('community.action.reply')"
                @open-emoji="openReplyEmojiPicker"
                @update:image-url="replyImageURL = $event"
                @preview-image="openCommentImage"
                @cancel="cancelReply"
                @submit="submitReply"
              />

              <div v-if="comment.replies.length > 0" class="replies-list">
                <div v-for="reply in comment.replies" :key="reply.id" class="reply-item" :id="`item-comment-${reply.id}`">
                  <UserAvatarPopover
                    class="reply-avatar"
                    :user-id="reply.user_id"
                    :avatar-url="reply.avatar"
                    :username="reply.username || t('market.detail.comments.anonymous')"
                    :name-color="reply.name_color"
                    :name-bold="reply.name_bold"
                    :size="32"
                    :show-popover="false"
                  />
                  <div class="reply-body">
                    <div class="reply-header">
                      <div class="comment-author-row">
                        <span class="reply-author" :style="buildNameStyle(reply.name_color, reply.name_bold)">{{ reply.username || t('market.detail.comments.anonymous') }}</span>
                        <UserLevelBadge
                          :level="reply.forum_level"
                          :name="reply.forum_level_name"
                          :color="reply.forum_level_color"
                          :bold="reply.forum_level_bold"
                          size="xs"
                        />
                        <span v-if="reply.replyToName" class="reply-to">
                          {{ t('community.detail.replyToLabel') }} <span class="reply-to-name">@{{ reply.replyToName }}</span>
                        </span>
                      </div>
                      <span class="comment-time">{{ new Date(reply.created_at).toLocaleDateString() }}</span>
                    </div>
                    <div v-if="reply.content" class="comment-content reply-content" v-html="renderCommentContent(reply.content)"></div>
                    <button v-if="reply.image_url" type="button" class="comment-image reply-image" @click="openCommentImage(reply.image_url)">
                      <img :src="resolveApiUrl(reply.image_url)" alt="回复配图" loading="lazy" />
                    </button>
                    <div class="comment-actions">
                      <button class="comment-reply-btn" type="button" @click="startReply(reply)">
                        <i class="ri-reply-line"></i> {{ t('community.action.reply') }}
                      </button>
                      <button v-if="canUseCommentSafetyActions(reply)" class="comment-safety-btn" @click="openCommentReport(reply)">
                        <i class="ri-alarm-warning-line"></i> 举报评论
                      </button>
                      <button v-if="canUseCommentSafetyActions(reply)" class="comment-safety-btn danger" @click="handleBlockCommentAuthor(reply)">
                        <i class="ri-forbid-2-line"></i> 屏蔽作者
                      </button>
                    </div>
                    <CommentReplyBox
                      v-if="replyingTo?.id === reply.id"
                      :ref="(instance) => setReplyEditorRef(instance, reply.id)"
                      v-model="replyContent"
                      :image-url="replyImageURL"
                      :placeholder="t('community.detail.replyTo', { name: reply.username || t('market.detail.comments.anonymous') })"
                      :disabled="submittingReply"
                      :auto-focus="true"
                      :cancel-label="t('community.create.cancel')"
                      :submit-label="t('community.action.reply')"
                      @open-emoji="openReplyEmojiPicker"
                      @update:image-url="replyImageURL = $event"
                      @preview-image="openCommentImage"
                      @cancel="cancelReply"
                      @submit="submitReply"
                    />
                  </div>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- 导入教程弹窗 -->
    <Teleport to="body">
      <Transition name="r-dialog">
        <div v-if="showImportTutorial" class="import-tutorial-mask" @click.self="closeImportTutorial">
          <div class="import-tutorial-dialog">
            <div class="import-tutorial-header">
              <i class="ri-lightbulb-line"></i>
              <span>{{ t('market.detail.importTutorial.title') }}</span>
            </div>
            <div class="import-tutorial-body">
              <div class="tutorial-success">
                <i class="ri-checkbox-circle-fill"></i>
                {{ t('market.detail.importTutorial.copied') }}
              </div>
              <ol class="tutorial-steps">
                <li>{{ t('market.detail.importTutorial.step1') }}</li>
                <li>{{ t('market.detail.importTutorial.step2') }}</li>
                <li>{{ t('market.detail.importTutorial.step3') }}</li>
                <li>{{ t('market.detail.importTutorial.step4') }}</li>
              </ol>
            </div>
            <div class="import-tutorial-footer">
              <label class="dont-show-again">
                <input type="checkbox" v-model="dontShowTutorialAgain" />
                {{ t('market.detail.importTutorial.dontShowAgain') }}
              </label>
              <button class="tutorial-ok-btn" @click="closeImportTutorial">
                {{ t('market.detail.importTutorial.ok') }}
              </button>
            </div>
          </div>
        </div>
      </Transition>
    </Teleport>

    <EmojiPicker :show="showEmojiPicker" :trigger-element="emojiButtonRef" @select="handleEmojiSelect" @close="showEmojiPicker = false" />
    <EmojiPicker :show="showReplyEmojiPicker" :trigger-element="replyEmojiTrigger" @select="handleReplyEmojiSelect" @close="showReplyEmojiPicker = false" />

    <ImageViewer
      v-model="showImageViewer"
      :images="viewerImages"
      :start-index="viewerStartIndex"
      :show-download="viewerMode === 'artwork'"
      :download-label="t('market.detail.imageViewer.download')"
      @download="handleViewerDownload"
    />
    <SafetyReportDialog
      :visible="showReportDialog"
      :submitting="safetySubmitting"
      :title="reportContext?.dialogTitle"
      :target-label="reportContext?.title"
      :target-type="reportContext?.targetType"
      @close="closeReportDialog"
      @submit="submitSafetyReport"
    />
  </div>
</template>

<style scoped>
.item-detail-page {
  max-width: 900px;
  margin: 0 auto;
  padding: 20px;
}

.loading {
  text-align: center;
  padding: 60px 20px;
  color: var(--color-text-muted);
  font-size: 16px;
}

.back-btn {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 10px 20px;
  background: var(--color-panel-bg);
  border: none;
  border-radius: 8px;
  cursor: pointer;
  font-size: 14px;
  color: var(--color-primary);
  margin-bottom: 24px;
}

.back-btn:hover {
  background: var(--color-card-bg);
}

.preview-banner {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 16px 20px;
  background: linear-gradient(135deg, #FFF3E0 0%, #FFE0B2 100%);
  border: 2px solid #FFB74D;
  border-radius: 12px;
  margin-bottom: 24px;
}

.preview-info {
  display: flex;
  align-items: center;
  gap: 12px;
  color: var(--color-warning-dark);
  font-size: 15px;
  font-weight: 600;
}

.preview-info i {
  font-size: 20px;
}

.back-edit-btn {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 10px 20px;
  background: var(--btn-primary-bg);
  color: var(--btn-primary-text);
  border: none;
  border-radius: 8px;
  font-size: 14px;
  font-weight: 600;
  cursor: pointer;
  transition: all 0.3s;
}

.back-edit-btn:hover {
  background: var(--btn-primary-hover);
  color: var(--btn-primary-text);
}

.item-info {
  background: var(--color-panel-bg);
  border-radius: 16px;
  padding: 32px;
  box-shadow: var(--shadow-md);
}

.item-preview {
  position: relative;
  display: block;
  max-width: 100%;
  margin: 0 auto 24px;
  padding: 0;
  overflow: hidden;
  border: 0;
  border-radius: 12px;
  background: var(--color-card-bg);
  cursor: zoom-in;
}

.item-preview img {
  display: block;
  max-width: 100%;
  max-height: 400px;
  object-fit: cover;
  transition: transform .24s ease;
}

.item-preview__overlay {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  background: color-mix(in srgb, var(--color-text-main) 56%, transparent);
  color: var(--color-text-light);
  font-size: 14px;
  font-weight: 700;
  opacity: 0;
  transition: opacity .2s ease;
}

.item-preview:hover img,
.item-preview:focus-visible img {
  transform: scale(1.02);
}

.item-preview:hover .item-preview__overlay,
.item-preview:focus-visible .item-preview__overlay {
  opacity: 1;
}

.item-preview:focus-visible {
  outline: 3px solid color-mix(in srgb, var(--input-focus) 34%, transparent);
  outline-offset: 3px;
}

@media (prefers-reduced-motion: reduce) {
  .item-preview img,
  .item-preview__overlay {
    transition: none;
  }
}

.item-detail-content {
  margin-top: 24px;
  padding-top: 24px;
  border-top: 1px solid var(--color-border);
}

.item-detail-content h3 {
  font-size: 18px;
  color: var(--color-text-main);
  margin-bottom: 16px;
}

.rich-content {
  line-height: 1.8;
  color: var(--color-primary);
}

.rich-content :deep(img) {
  max-width: 100%;
  height: auto;
  display: inline-block;
  border-radius: 8px;
  margin: 12px 8px;
  vertical-align: middle;
}

.rich-content :deep(.mention) {
  display: inline-flex;
  align-items: center;
  padding: 2px 8px;
  border-radius: 999px;
  background: var(--color-primary-light);
  color: var(--color-secondary);
  font-weight: 600;
  margin: 0 2px;
}

/* 附件卡片 */
.rich-content :deep(.attachment-card) {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 12px 16px;
  margin: 12px 0;
  background: var(--color-card-bg);
  border: 1px solid var(--color-border);
  border-radius: 10px;
  transition: all 0.2s;
}

.rich-content :deep(.attachment-card:hover) {
  border-color: var(--color-secondary);
  box-shadow: 0 2px 8px rgba(var(--shadow-base), 0.08);
}

.rich-content :deep(.attachment-card__icon) {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 40px;
  height: 40px;
  background: var(--color-primary-light);
  border-radius: 8px;
  flex-shrink: 0;
}

.rich-content :deep(.attachment-card__icon i) {
  font-size: 20px;
  color: var(--color-secondary);
}

.rich-content :deep(.attachment-card__info) {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.rich-content :deep(.attachment-card__name) {
  font-size: 14px;
  font-weight: 500;
  color: var(--color-text-main);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.rich-content :deep(.attachment-card__size) {
  font-size: 12px;
  color: var(--color-text-muted);
}

.rich-content :deep(.attachment-card__download) {
  display: flex;
  align-items: center;
  gap: 4px;
  padding: 8px 14px;
  background: var(--btn-primary-bg);
  color: var(--btn-primary-text);
  border-radius: 6px;
  font-size: 13px;
  font-weight: 500;
  text-decoration: none;
  transition: all 0.2s;
  flex-shrink: 0;
}

.rich-content :deep(.attachment-card__download:hover) {
  background: var(--color-secondary-dark, #6B3528);
  transform: translateY(-1px);
}

.rich-content :deep(.attachment-card__download i) {
  font-size: 16px;
}

.item-detail-page :deep(.image-preview) {
  position: relative;
  display: inline-block;
  max-width: 100%;
  margin: 12px 8px;
  vertical-align: middle;
  cursor: zoom-in;
}

.item-detail-page :deep(.image-preview img) {
  max-width: 100%;
  height: auto;
  display: inline-block;
  border-radius: 8px;
  margin: 0;
}

.item-detail-page :deep(.image-preview-overlay) {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  background: rgba(0,0,0,0.35);
  color: #fff;
  font-size: 14px;
  opacity: 0;
  transition: opacity 0.2s;
  pointer-events: none;
}

.item-detail-page :deep(.image-preview:hover .image-preview-overlay) {
  opacity: 1;
}

.item-header {
  display: grid;
  gap: 18px;
  margin-bottom: 24px;
}

.item-header h1 {
  font-size: 32px;
  color: var(--color-text-main);
  margin-bottom: 12px;
}

.item-meta {
  display: flex;
  gap: 16px;
  align-items: center;
  margin-bottom: 24px;
}

.type-badge {
  padding: 6px 16px;
  background: var(--btn-primary-bg);
  color: var(--btn-primary-text);
  border-radius: 20px;
  font-size: 14px;
}

.author {
  color: var(--color-text-muted);
  font-size: 14px;
}

.author-label {
  color: var(--color-text-muted);
  font-size: 14px;
}

.permission-badge {
  position: relative;
  display: flex;
  align-items: center;
  gap: 4px;
  padding: 6px 12px;
  background: var(--color-warning-light);
  color: var(--color-warning-dark);
  border-radius: 20px;
  font-size: 13px;
  cursor: help;
}

.permission-badge i {
  font-size: 14px;
}

.permission-tooltip {
  position: absolute;
  top: 100%;
  left: 50%;
  transform: translateX(-50%);
  margin-top: 8px;
  padding: 12px 16px;
  background: var(--color-text-main);
  color: var(--btn-primary-text, var(--color-text-light));
  border-radius: 8px;
  font-size: 13px;
  line-height: 1.6;
  width: 280px;
  opacity: 0;
  visibility: hidden;
  transition: all 0.2s;
  z-index: 100;
  box-shadow: var(--shadow-lg);
}

.permission-tooltip::before {
  content: '';
  position: absolute;
  top: -6px;
  left: 50%;
  transform: translateX(-50%);
  border-left: 6px solid transparent;
  border-right: 6px solid transparent;
  border-bottom: 6px solid var(--color-text-main);
}

.permission-tooltip p {
  margin: 0 0 8px 0;
}

.permission-tooltip p:last-child {
  margin-bottom: 0;
}

.permission-badge:hover .permission-tooltip {
  opacity: 1;
  visibility: visible;
}

.item-stats {
  display: flex;
  gap: 24px;
  margin-bottom: 24px;
  padding-bottom: 24px;
  border-bottom: 1px solid var(--color-border-light);
}

.stat-item {
  display: flex;
  align-items: center;
  gap: 8px;
  color: var(--color-text-secondary);
  font-size: 15px;
}

.stat-item i {
  color: var(--color-accent);
  font-size: 18px;
}

.item-description {
  margin-bottom: 24px;
}

.item-description h3 {
  font-size: 18px;
  color: var(--color-text-main);
  margin-bottom: 12px;
}

.item-description p {
  color: var(--color-text-secondary);
  line-height: 1.6;
  font-size: 15px;
}

.item-tags {
  display: flex;
  gap: 8px;
  margin-bottom: 24px;
  flex-wrap: wrap;
}

.tag {
  padding: 6px 14px;
  background: var(--color-card-bg);
  color: var(--color-primary);
  border-radius: 20px;
  font-size: 13px;
}

.action-buttons {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  margin-bottom: 12px;
}

.copy-code-btn {
  flex: 2;
  height: 48px;
  border: none;
  border-radius: 12px;
  background: linear-gradient(135deg, var(--color-accent) 0%, var(--color-secondary) 100%);
  color: var(--btn-primary-text, var(--color-text-light));
  font-size: 16px;
  font-weight: 600;
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  transition: all 0.3s;
}

.copy-code-btn:hover {
  transform: translateY(-2px);
  box-shadow: 0 4px 12px rgba(var(--shadow-base), 0.4);
}

.secondary-actions {
  display: flex;
  gap: 10px;
  flex-wrap: wrap;
  margin-bottom: 0;
}

.header-quick-actions {
  display: grid;
  grid-template-columns: minmax(210px, 2fr) repeat(4, minmax(96px, 1fr));
  gap: 10px;
  padding-top: 18px;
  border-top: 1px solid var(--color-border);
}

.header-quick-actions.can-edit {
  grid-template-columns: minmax(210px, 2fr) repeat(5, minmax(90px, 1fr));
}

.header-quick-action {
  min-width: 0;
  min-height: 42px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 7px;
  padding: 0 12px;
  border: 1px solid var(--color-border);
  border-radius: 10px;
  background: var(--color-card-bg);
  color: var(--color-text-secondary);
  font: inherit;
  font-size: 13px;
  font-weight: 700;
  cursor: pointer;
  transition: border-color .2s, background .2s, color .2s, transform .2s;
}

.header-quick-action span {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.header-quick-action:hover:not(:disabled) {
  border-color: var(--color-border-hover);
  background: var(--color-card-bg-hover);
  color: var(--color-text-main);
  transform: translateY(-1px);
}

.header-quick-action.primary {
  border-color: transparent;
  background: linear-gradient(135deg, var(--color-accent), var(--color-secondary));
  color: var(--btn-primary-text);
}

.header-quick-action.active {
  border-color: var(--color-accent);
  background: color-mix(in srgb, var(--color-accent) 10%, var(--color-card-bg));
  color: var(--link-color);
}

.header-quick-action.manage {
  border-color: color-mix(in srgb, var(--color-accent) 45%, var(--color-border));
  background: var(--color-primary-light);
  color: var(--color-text-main);
}

.header-quick-action:disabled {
  opacity: .55;
  cursor: not-allowed;
}

.header-quick-action:focus-visible {
  outline: 3px solid color-mix(in srgb, var(--input-focus) 30%, transparent);
  outline-offset: 2px;
}

@media (max-width: 760px) {
  .header-quick-actions {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .header-quick-actions.can-edit {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .header-quick-action.primary {
    grid-column: 1 / -1;
  }
}

@media (prefers-reduced-motion: reduce) {
  .header-quick-action {
    transition: none;
  }
}

.safety-actions {
  display: flex;
  gap: 12px;
  margin-bottom: 24px;
}

.safety-btn {
  flex: 1;
  min-height: 44px;
  border-radius: 12px;
  border: 1px solid var(--color-border);
  background: var(--color-card-bg);
  color: var(--color-text-main);
  font-size: 14px;
  font-weight: 600;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
}

.safety-btn.danger {
  color: color-mix(in srgb, var(--btn-danger-bg) 40%, var(--color-text-main));
  border-color: rgba(196, 69, 54, 0.26);
  background: rgba(196, 69, 54, 0.06);
}

.download-btn {
  width: 100%;
  height: 40px;
  border: 1px solid var(--color-border);
  border-radius: 8px;
  background: var(--color-panel-bg);
  color: var(--color-text-secondary);
  font-size: 14px;
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  transition: all 0.3s;
}

.download-btn:hover {
  border-color: var(--color-accent);
  color: var(--link-color);
}

.like-btn, .favorite-btn, .follow-btn, .share-btn {
  flex: 1;
  min-width: 112px;
  height: 48px;
  border: 1px solid var(--color-border);
  border-radius: 12px;
  background: var(--color-panel-bg);
  color: var(--color-text-secondary);
  font-size: 14px;
  font-weight: 600;
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  transition: all 0.3s;
}

.like-btn:hover {
  border-color: #FF6B6B;
  color: #FF6B6B;
}

.like-btn.active {
  background: color-mix(in srgb, #FF6B6B 10%, var(--color-panel-bg));
  border-color: #FF6B6B;
  color: var(--color-text-main);
}

.favorite-btn:hover {
  border-color: #FFB300;
  color: #FFB300;
}

.favorite-btn.active {
  background: color-mix(in srgb, #FFB300 10%, var(--color-panel-bg));
  border-color: #FFB300;
  color: var(--color-text-main);
}

.import-code-section {
  margin-top: 24px;
  padding: 20px;
  background: var(--color-card-bg);
  border-radius: 12px;
}

.import-code-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 12px;
}

.import-code-header h3 {
  font-size: 16px;
  color: var(--color-text-main);
  margin: 0;
}

.copy-btn {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 8px 16px;
  background: var(--btn-primary-bg);
  color: var(--btn-primary-text);
  border: none;
  border-radius: 8px;
  font-size: 13px;
  cursor: pointer;
  transition: background 0.3s;
}

.copy-btn:hover {
  background: var(--btn-primary-hover);
  color: var(--btn-primary-text);
}

.import-code-textarea {
  width: 100%;
  padding: 12px;
  border: 1px solid var(--color-border);
  border-radius: 8px;
  font-family: 'Courier New', monospace;
  font-size: 12px;
  background: var(--color-panel-bg);
  resize: vertical;
}

.import-hint {
  margin-top: 12px;
  font-size: 13px;
  color: var(--color-primary);
  text-align: center;
}

.comments-section {
  margin-top: 32px;
  padding: 24px;
  background: var(--color-panel-bg);
  border-radius: 16px;
  box-shadow: 0 8px 20px rgba(var(--shadow-base), 0.05);
}

.comments-section h3 {
  font-size: 18px;
  color: var(--color-text-main);
  margin-bottom: 20px;
}

.review-input-box {
  margin-bottom: 24px;
  padding: 20px;
  background: var(--color-card-bg);
  border-radius: 12px;
}

.rating-input {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 16px;
}

.rating-label {
  font-size: 14px;
  color: var(--color-text-main);
  font-weight: 600;
}

.rating-stars {
  display: flex;
  gap: 4px;
}

.rating-stars i {
  font-size: 24px;
  color: var(--color-border);
  cursor: pointer;
  transition: all 0.2s;
}

.rating-stars i.active {
  color: #FFB300;
}

.rating-stars i:hover {
  transform: scale(1.1);
}

.rating-value {
  font-size: 14px;
  color: var(--color-text-main);
  font-weight: 600;
}

.clear-rating-btn {
  background: none;
  border: none;
  color: var(--color-text-muted);
  cursor: pointer;
  padding: 2px 6px;
  font-size: 14px;
  border-radius: 4px;
  transition: all 0.2s;
}

.clear-rating-btn:hover {
  color: #E53935;
  background: rgba(229, 57, 53, 0.1);
}

.review-input-box :deep(.emote-editor-input) {
  width: 100%;
  padding: 12px;
  border: 1px solid var(--color-border);
  border-radius: 8px;
  font-size: 14px;
  font-family: inherit;
  resize: vertical;
  background: var(--color-panel-bg);
}

.review-input-box :deep(.emote-editor-input:focus) {
  outline: none;
  border-color: var(--color-accent);
}

.review-footer {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-top: 12px;
}

.emoji-btn {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 36px;
  height: 36px;
  background: var(--color-panel-bg);
  border: 1px solid var(--color-border);
  border-radius: 8px;
  color: var(--color-text-secondary);
  cursor: pointer;
  transition: all 0.2s;
}

.emoji-btn:hover {
  border-color: var(--color-accent);
  color: var(--link-color);
}

.emoji-btn i {
  font-size: 18px;
}

.char-count {
  font-size: 13px;
  color: var(--color-text-muted);
}

.char-count.warning {
  color: #FF6B6B;
}

.submit-review-btn {
  padding: 10px 24px;
  background: var(--btn-primary-bg);
  color: var(--btn-primary-text);
  border: none;
  border-radius: 8px;
  font-size: 14px;
  font-weight: 600;
  cursor: pointer;
  transition: background 0.3s;
}

.submit-review-btn:hover:not(:disabled) {
  background: var(--color-secondary);
}

.submit-review-btn:disabled {
  opacity: 0.6;
  cursor: not-allowed;
}

.comments-list {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.empty-comments {
  text-align: center;
  padding: 40px 20px;
  color: var(--color-text-muted);
  font-size: 14px;
}

.comment-item {
  padding: 16px;
  background: var(--color-card-bg);
  border-radius: 8px;
  display: flex;
  gap: 12px;
}

.follow-btn:hover,
.follow-btn.active {
  border-color: var(--color-accent);
  color: var(--link-color);
  background: color-mix(in srgb, var(--color-accent) 8%, var(--color-panel-bg));
}

.share-btn:hover {
  border-color: var(--color-accent);
  color: var(--link-color);
  background: color-mix(in srgb, var(--color-accent) 8%, var(--color-panel-bg));
}

.review-input-box > .comment-image-picker {
  margin-top: 12px;
}

.comment-item.comment-highlight {
  background: rgba(184, 115, 51, 0.14);
  box-shadow: 0 0 0 2px rgba(184, 115, 51, 0.45);
}

.comment-avatar {
  width: 40px;
  height: 40px;
  border-radius: 50%;
  background: linear-gradient(135deg, var(--color-accent), var(--color-primary));
  color: var(--btn-primary-text, var(--color-text-light));
  display: flex;
  align-items: center;
  justify-content: center;
  font-weight: 600;
  font-size: 14px;
  flex-shrink: 0;
  overflow: hidden;
}

.comment-avatar img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.comment-body {
  flex: 1;
  min-width: 0;
}

.comment-header {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  margin-bottom: 8px;
}

.comment-user-info {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.comment-author-row {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.comment-author {
  font-weight: 600;
  color: var(--color-text-main);
  font-size: 14px;
}

.comment-rating {
  display: flex;
  gap: 2px;
}

.comment-rating i {
  font-size: 12px;
  color: var(--color-border);
}

.comment-rating i.active {
  color: #FFB300;
}

.comment-time {
  font-size: 12px;
  color: var(--color-text-muted);
}

.comment-content {
  color: var(--color-text-secondary);
  font-size: 14px;
  line-height: 1.6;
  margin: 0;
}

.comment-image {
  display: block;
  width: min(100%, 360px);
  max-height: 280px;
  overflow: hidden;
  margin-top: 10px;
  padding: 0;
  border: 1px solid var(--color-border);
  border-radius: 8px;
  background: var(--color-card-bg);
  cursor: zoom-in;
}

.comment-image img {
  display: block;
  width: 100%;
  max-height: 278px;
  object-fit: contain;
}

.comment-image.reply-image {
  width: min(100%, 300px);
  max-height: 230px;
}

.comment-actions {
  display: flex;
  gap: 12px;
  flex-wrap: wrap;
  margin-top: 10px;
}

.comment-reply-btn,
.comment-safety-btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 0;
  border: none;
  background: none;
  color: var(--color-text-muted);
  font-size: 12px;
  cursor: pointer;
}

.comment-reply-btn:hover,
.comment-safety-btn:hover {
  color: var(--color-secondary);
}

.comment-safety-btn.danger {
  color: color-mix(in srgb, var(--btn-danger-bg) 40%, var(--color-text-main));
}

.comment-safety-btn.danger:hover {
  color: #DC2626;
}

.comment-content :deep(.comment-emote) {
  width: 64px;
  height: 64px;
  object-fit: contain;
  display: inline-block;
  margin: 4px 6px 4px 0;
  vertical-align: middle;
}

.comment-content :deep(.comment-mention) {
  display: inline-flex;
  align-items: center;
  padding: 2px 8px;
  border-radius: 999px;
  background: var(--color-primary-light);
  color: var(--color-secondary);
  font-weight: 600;
  margin: 0 2px;
}

.replies-list {
  margin-top: 12px;
  padding-left: 12px;
  border-left: 2px solid var(--color-border);
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.reply-item {
  display: flex;
  gap: 10px;
  padding: 12px;
  background: var(--color-panel-bg);
  border-radius: 8px;
}

.reply-avatar {
  width: 32px;
  height: 32px;
  border-radius: 50%;
  background: linear-gradient(135deg, var(--color-accent), var(--color-primary));
  color: var(--btn-primary-text, var(--color-text-light));
  display: flex;
  align-items: center;
  justify-content: center;
  font-weight: 600;
  font-size: 12px;
  flex-shrink: 0;
  overflow: hidden;
}

.reply-avatar img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.reply-body {
  flex: 1;
  min-width: 0;
}

.reply-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 10px;
  margin-bottom: 6px;
}

.reply-author {
  font-weight: 600;
  color: var(--color-text-main);
  font-size: 13px;
}

.reply-to {
  font-size: 12px;
  color: var(--color-text-muted);
}

.reply-to-name {
  color: var(--color-secondary);
  font-weight: 600;
}

.reply-content {
  font-size: 13px;
}

/* 画作图片画廊样式 */
.artwork-gallery {
  margin-bottom: 24px;
}

.gallery-main {
  position: relative;
  background: #000;
  border-radius: 12px;
  overflow: hidden;
  aspect-ratio: 16/10;
}

.gallery-main .image-preview {
  width: 100%;
  height: 100%;
  margin: 0;
}

.gallery-main .image-preview img {
  width: 100%;
  height: 100%;
  object-fit: contain;
  border-radius: 0;
}

.gallery-nav {
  position: absolute;
  top: 0;
  left: 0;
  right: 0;
  bottom: 0;
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 0 12px;
  pointer-events: none;
}

.gallery-nav .nav-btn {
  width: 40px;
  height: 40px;
  border-radius: 50%;
  background: rgba(0,0,0,0.5);
  color: #fff;
  border: none;
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 24px;
  pointer-events: auto;
  transition: all 0.2s;
}

.gallery-nav .nav-btn:hover {
  background: rgba(0,0,0,0.7);
}

.gallery-counter {
  position: absolute;
  bottom: 12px;
  right: 12px;
  padding: 4px 12px;
  background: rgba(0,0,0,0.6);
  color: #fff;
  border-radius: 20px;
  font-size: 13px;
}

.gallery-thumbs {
  display: flex;
  gap: 8px;
  margin-top: 12px;
  overflow-x: auto;
  padding-bottom: 8px;
}

.thumb-item {
  flex-shrink: 0;
  width: 80px;
  height: 80px;
  border-radius: 8px;
  overflow: hidden;
  cursor: pointer;
  border: 3px solid transparent;
  transition: all 0.2s;
}

.thumb-item img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.thumb-item:hover {
  border-color: rgba(var(--shadow-base), 0.5);
}

.thumb-item.active {
  border-color: var(--color-accent);
}

/* 下载图片按钮 */
.download-images-btn {
  flex: 2;
  height: 48px;
  border: none;
  border-radius: 12px;
  background: linear-gradient(135deg, var(--color-accent) 0%, var(--color-secondary) 100%);
  color: var(--btn-primary-text, var(--color-text-light));
  font-size: 16px;
  font-weight: 600;
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  transition: all 0.3s;
}

.download-images-btn:hover {
  transform: translateY(-2px);
  box-shadow: 0 4px 12px rgba(var(--shadow-base), 0.4);
}

/* 图片查看器模态框 */
.image-viewer-modal {
  position: fixed;
  top: 0;
  left: 0;
  right: 0;
  bottom: 0;
  background: rgba(0,0,0,0.95);
  z-index: 1000;
  display: flex;
  align-items: center;
  justify-content: center;
}

.viewer-close {
  position: absolute;
  top: 20px;
  right: 20px;
  width: 44px;
  height: 44px;
  border-radius: 50%;
  background: rgba(255,255,255,0.1);
  color: #fff;
  border: none;
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 24px;
  z-index: 10;
  transition: background 0.2s;
}

.viewer-close:hover {
  background: rgba(255,255,255,0.2);
}

.viewer-nav {
  position: absolute;
  top: 50%;
  transform: translateY(-50%);
  width: 60px;
  height: 60px;
  border-radius: 50%;
  background: rgba(255,255,255,0.1);
  color: #fff;
  border: none;
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 32px;
  z-index: 10;
  transition: background 0.2s;
}

.viewer-nav:hover {
  background: rgba(255,255,255,0.2);
}

.viewer-nav.prev {
  left: 20px;
}

.viewer-nav.next {
  right: 20px;
}

.viewer-content {
  max-width: 90%;
  max-height: 80%;
  display: flex;
  align-items: center;
  justify-content: center;
}

.viewer-content img {
  max-width: 100%;
  max-height: 100%;
  object-fit: contain;
}

.viewer-footer {
  position: absolute;
  bottom: 20px;
  left: 50%;
  transform: translateX(-50%);
  display: flex;
  align-items: center;
  gap: 20px;
}

.viewer-counter {
  color: #fff;
  font-size: 14px;
  background: rgba(0,0,0,0.5);
  padding: 6px 16px;
  border-radius: 20px;
}

.viewer-download {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 10px 20px;
  background: var(--btn-primary-bg);
  color: var(--btn-primary-text);
  border: none;
  border-radius: 8px;
  font-size: 14px;
  font-weight: 600;
  cursor: pointer;
  transition: background 0.3s;
}

.viewer-download:hover {
  background: var(--btn-primary-hover);
  color: var(--btn-primary-text);
}

/* 导入教程弹窗 */
.import-tutorial-mask {
  position: fixed;
  inset: 0;
  background: rgba(0, 0, 0, 0.4);
  display: flex;
  align-items: center;
  justify-content: center;
  z-index: 2000;
}

.import-tutorial-dialog {
  background: var(--color-panel-bg, #fff);
  border-radius: 16px;
  width: 480px;
  max-width: 90vw;
  box-shadow: 0 16px 48px rgba(0, 0, 0, 0.2);
}

.import-tutorial-header {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 20px 24px 0;
}

.import-tutorial-header i {
  font-size: 24px;
  color: #FFB300;
}

.import-tutorial-header span {
  font-size: 18px;
  font-weight: 600;
  color: var(--color-text-main);
}

.import-tutorial-body {
  padding: 16px 24px 20px;
}

.tutorial-success {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 10px 14px;
  background: var(--color-success-light);
  border-radius: 8px;
  color: color-mix(in srgb, var(--color-success) 40%, var(--color-text-main));
  font-size: 14px;
  font-weight: 500;
  margin-bottom: 16px;
}

.tutorial-success i {
  font-size: 18px;
}

.tutorial-steps {
  margin: 0;
  padding-left: 20px;
  color: var(--color-text-secondary);
  line-height: 1.8;
  font-size: 14px;
}

.tutorial-steps li {
  margin-bottom: 6px;
}

.import-tutorial-footer {
  padding: 0 24px 20px;
  display: flex;
  justify-content: space-between;
  align-items: center;
}

.dont-show-again {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
  color: var(--color-text-muted);
  cursor: pointer;
  user-select: none;
}

.dont-show-again input[type="checkbox"] {
  accent-color: var(--color-accent);
}

.tutorial-ok-btn {
  padding: 10px 24px;
  border-radius: 10px;
  font-size: 14px;
  font-weight: 600;
  cursor: pointer;
  border: none;
  background: var(--btn-primary-bg);
  color: var(--btn-primary-text);
  transition: all 0.2s;
}

.tutorial-ok-btn:hover {
  opacity: 0.9;
}
</style>
