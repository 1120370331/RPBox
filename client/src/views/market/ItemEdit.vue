<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { getItem, updateItem, getItemTags, addItemTag, removeItemTag, getItemImages, uploadImage, uploadItemImages, deleteItemImage, type Item, type UpdateItemRequest, type ItemImage } from '@/api/item'
import { getPresetTags, type Tag } from '@/api/tag'
import { useToast } from '@/composables/useToast'
import { useUserStore } from '@/stores/user'
import ImageCropperDialog from '@/components/ImageCropperDialog.vue'
import TiptapEditor from '@/components/TiptapEditor.vue'
import CollectionSelector from '@/components/CollectionSelector.vue'
import ItemAutoUpdateSettings from '@shared/components/ItemAutoUpdateSettings.vue'
import { itemUpdateOptions } from '@shared/api/itemUpdate'
import ItemUpdateActions from '@/components/ItemUpdateActions.vue'
import { getItemCollection, addItemToCollection, removeItemFromCollection } from '@/api/collection'

const router = useRouter()
const route = useRoute()
const { t } = useI18n()
const toast = useToast()
const userStore = useUserStore()
const mounted = ref(false)
const loading = ref(false)
const item = ref<Item | null>(null)
const previewImageInput = ref<HTMLInputElement | null>(null)
const previewImageUploading = ref(false)
const previewImagePreview = ref('')
const previewCropperOpen = ref(false)
const previewCropperFile = ref<File | null>(null)
const PREVIEW_IMAGE_MAX_BYTES = 20 * 1024 * 1024

interface ItemEditForm extends UpdateItemRequest {
  detail_content: string
}

const form = ref<ItemEditForm>({
  name: '',
  description: '',
  detail_content: '',
  icon: '',
  preview_image: '',
  import_code: '',
  requires_permission: false,
  enable_watermark: true,
  status: 'published',
  is_public: true
})

// 画作图片管理
const existingImages = ref<ItemImage[]>([])  // 已有的图片
const newImages = ref<{ file: File; preview: string }[]>([])  // 新添加的图片
const imagesToDelete = ref<number[]>([])  // 待删除的图片ID
const artworkImagesInput = ref<HTMLInputElement | null>(null)

// 是否为画作类型
const isArtwork = computed(() => item.value?.type === 'artwork')

const itemTags = ref<Tag[]>([])
const selectedTags = ref<number[]>([])
const originalTags = ref<number[]>([])

// 是否有待审核的编辑
const hasPendingEdit = ref(false)
const autoUpdate = ref(false)
const savedAutoUpdate = ref<boolean>()
const proposalID = ref<number>()
const fullSource = ref('')
const sourceBlocked = ref(false)

// 合集
const selectedCollectionId = ref<number | null>(null)
const originalCollectionId = ref<number | null>(null)

onMounted(async () => {
  // 检查登录状态
  if (!userStore.user || !userStore.token) {
    toast.info(t('market.edit.loginRequired'))
    router.push('/login')
    return
  }

  setTimeout(() => mounted.value = true, 50)
  await loadItem()
  await loadTags()
  await loadItemTags()
  await loadItemCollection()
})

async function loadItem() {
  loading.value = true
  try {
    const id = Number(route.params.id)
    const res: any = await getItem(id)
    if (res.code === 0 && res.data?.item) {
      item.value = res.data.item
      savedAutoUpdate.value = res.data.auto_update_enabled
      autoUpdate.value = savedAutoUpdate.value ?? false
      proposalID.value = res.data.auto_update_proposal_id
      const editable = res.data.pending_edit ?? res.data.item
      form.value.name = editable.name
      form.value.description = editable.description
      form.value.detail_content = editable.detail_content || ''
      form.value.icon = editable.icon
      form.value.preview_image = editable.preview_image || ''
      form.value.import_code = editable.import_code || ''
      form.value.requires_permission = editable.requires_permission || false
      form.value.enable_watermark = editable.enable_watermark ?? true
      form.value.status = res.data.item.status
      form.value.is_public = editable.is_public ?? true
      previewImagePreview.value = editable.preview_image || ''
      hasPendingEdit.value = !!res.data.pending_edit

      // 如果是画作类型，加载图片
      if (res.data.item.type === 'artwork') {
        await loadArtworkImages(id)
      }
    } else {
      throw new Error(t('market.edit.itemNotFound'))
    }
  } catch (error) {
    console.error('加载作品失败:', error)
    toast.error(t('market.edit.itemNotFound'))
    router.back()
  } finally {
    loading.value = false
  }
}

// 加载画作图片
async function loadArtworkImages(itemId: number) {
  try {
    const res: any = await getItemImages(itemId)
    if (res.code === 0 && res.data) {
      existingImages.value = res.data
    }
  } catch (error) {
    console.error('加载画作图片失败:', error)
  }
}

async function loadTags() {
  try {
    const res: any = await getPresetTags('item')
    if (res.tags) {
      itemTags.value = res.tags
    }
  } catch (error) {
    console.error('加载标签失败:', error)
  }
}

async function loadItemTags() {
  try {
    const id = Number(route.params.id)
    const res: any = await getItemTags(id)
    if (res.code === 0) {
      originalTags.value = (res.data || []).map((t: any) => t.id)
      selectedTags.value = [...originalTags.value]
    }
  } catch (error) {
    console.error('加载作品标签失败:', error)
  }
}

async function loadItemCollection() {
  try {
    const id = Number(route.params.id)
    const res: any = await getItemCollection(id)
    if (res.code === 0 && res.data) {
      originalCollectionId.value = res.data.id
      selectedCollectionId.value = res.data.id
    }
  } catch (error) {
    console.error('加载作品合集失败:', error)
  }
}

function toggleTag(tagId: number) {
  const index = selectedTags.value.indexOf(tagId)
  if (index > -1) {
    selectedTags.value.splice(index, 1)
  } else {
    selectedTags.value.push(tagId)
  }
}

function handlePreviewImageUpload(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return

  if (!file.type.startsWith('image/')) {
    toast.info(t('market.editor.invalidImage'))
    input.value = ''
    return
  }
  if (file.size > PREVIEW_IMAGE_MAX_BYTES) {
    toast.info(t('market.upload.form.imageSizeLimit'))
    input.value = ''
    return
  }

  previewCropperFile.value = file
  previewCropperOpen.value = true
  input.value = ''
}

async function handlePreviewImageCropped(file: File) {
  previewImageUploading.value = true
  try {
    const res: any = await uploadImage(file)
    const url = res?.data?.url || res?.url
    if (!url) {
      throw new Error(t('market.editor.uploadFailed'))
    }
    form.value.preview_image = url
    previewImagePreview.value = url
    toast.success(t('market.upload.form.previewImageSuccess'))
  } catch (error: any) {
    toast.error(error.message || t('market.editor.uploadFailed'))
  } finally {
    previewImageUploading.value = false
    previewCropperFile.value = null
  }
}

function handlePreviewCropperError(error: Error) {
  toast.error(error.message || t('market.editor.uploadFailed'))
}

function removePreviewImage() {
  form.value.preview_image = ''
  previewImagePreview.value = ''
}

// 选择新的画作图片
function handleArtworkImagesSelect(event: Event) {
  const input = event.target as HTMLInputElement
  if (!input.files || input.files.length === 0) return

  const maxImages = 20
  const currentCount = existingImages.value.filter(img => !imagesToDelete.value.includes(img.id)).length + newImages.value.length
  const remainingSlots = maxImages - currentCount

  if (remainingSlots <= 0) {
    toast.info(t('market.upload.form.maxImagesReached'))
    return
  }

  const filesToAdd = Array.from(input.files).slice(0, remainingSlots)

  for (const file of filesToAdd) {
    if (file.size > 10 * 1024 * 1024) {
      toast.info(t('market.upload.form.imageTooLarge', { name: file.name }))
      continue
    }

    if (!file.type.startsWith('image/')) {
      toast.info(t('market.upload.form.notAnImage', { name: file.name }))
      continue
    }

    // 创建预览
    const reader = new FileReader()
    reader.onload = (e) => {
      newImages.value.push({
        file,
        preview: e.target?.result as string
      })
    }
    reader.readAsDataURL(file)
  }

  // 清空 input 以允许重复选择相同文件
  input.value = ''
}

// 标记删除已有图片
function markImageForDeletion(imageId: number) {
  imagesToDelete.value.push(imageId)
}

// 撤销删除标记
function unmarkImageForDeletion(imageId: number) {
  const index = imagesToDelete.value.indexOf(imageId)
  if (index > -1) {
    imagesToDelete.value.splice(index, 1)
  }
}

// 移除新添加的图片
function removeNewImage(index: number) {
  newImages.value.splice(index, 1)
}

// 获取图片总数（排除待删除的）
function getTotalImageCount() {
  const existingCount = existingImages.value.filter(img => !imagesToDelete.value.includes(img.id)).length
  return existingCount + newImages.value.length
}

async function handleSubmit(status: 'draft' | 'published') {
  if (autoUpdate.value && sourceBlocked.value) return
  if (!form.value.name?.trim()) {
    toast.info(t('market.edit.form.nameRequired'))
    return
  }

  // 画作类型需要至少保留一张图片
  if (isArtwork.value && getTotalImageCount() === 0) {
    toast.info(t('market.edit.form.artworkRequired'))
    return
  }

  loading.value = true
  try {
    const id = Number(route.params.id)
    form.value.status = status
    const result = await updateItem(id, {
      ...form.value,
      auto_update: savedAutoUpdate.value === undefined ? undefined : itemUpdateOptions(autoUpdate.value, savedAutoUpdate.value, fullSource.value),
    }) as { settings_only?: boolean }

    // 更新标签
    const addedTags = selectedTags.value.filter(t => !originalTags.value.includes(t))
    const removedTags = originalTags.value.filter(t => !selectedTags.value.includes(t))

    for (const tagId of addedTags) {
      await addItemTag(id, tagId)
    }
    for (const tagId of removedTags) {
      await removeItemTag(id, tagId)
    }

    // 处理画作图片
    if (isArtwork.value) {
      // 删除标记的图片
      for (const imageId of imagesToDelete.value) {
        try {
          await deleteItemImage(id, imageId)
        } catch (err) {
          console.error('删除图片失败:', err)
        }
      }

      // 上传新图片
      if (newImages.value.length > 0) {
        try {
          const files = newImages.value.map(img => img.file)
          await uploadItemImages(id, files)
        } catch (err) {
          console.error('上传图片失败:', err)
          toast.info(t('market.edit.messages.imageUploadPartialFailed'))
        }
      }
    }

    // 更新合集
    if (selectedCollectionId.value !== originalCollectionId.value) {
      if (originalCollectionId.value) {
        await removeItemFromCollection(originalCollectionId.value, id)
      }
      if (selectedCollectionId.value) {
        await addItemToCollection(selectedCollectionId.value, id)
      }
    }

    if (result.settings_only) {
      toast.success(t('market.autoUpdate.saved'))
    } else if (item.value?.status === 'published' && status === 'published') {
      toast.success(t('market.edit.messages.editPending'))
    } else {
      toast.success(t('market.edit.messages.updateSuccess'))
    }
    router.push({ name: 'item-detail', params: { id } })
  } catch (error: any) {
    console.error('更新失败:', error)
    toast.error(error.message || t('market.edit.messages.updateFailed'))
  } finally {
    loading.value = false
  }
}

function handleCancel() {
  router.push({ name: 'my-items' })
}

// 预览
function handlePreview() {
  if (!item.value) return

  // 构建预览数据
  const previewData = {
    ...item.value,
    name: form.value.name,
    description: form.value.description,
    detail_content: form.value.detail_content,
    icon: form.value.icon,
    preview_image: form.value.preview_image,
    import_code: form.value.import_code,
  }

  sessionStorage.setItem('item_preview_data', JSON.stringify(previewData))
  sessionStorage.setItem('item_preview_from', route.fullPath)

  router.push('/market/preview')
}

function getTypeText(type: string) {
  return t(`market.types.${type}`)
}
</script>

<template>
  <div class="item-edit-page" :class="{ 'animate-in': mounted }">
    <div class="header anim-item" style="--delay: 0">
      <h1 class="page-title">{{ t('market.edit.title') }}</h1>
      <div class="actions">
        <button class="cancel-btn" @click="handleCancel">{{ t('market.edit.actions.cancel') }}</button>
        <button class="preview-btn" @click="handlePreview" :disabled="loading">
          <i class="ri-eye-line"></i>
          {{ t('market.edit.actions.preview') }}
        </button>
        <button class="draft-btn" @click="handleSubmit('draft')" :disabled="loading || (autoUpdate && sourceBlocked)">
          {{ t('market.edit.actions.saveDraft') }}
        </button>
        <button class="publish-btn" @click="handleSubmit('published')" :disabled="loading || (autoUpdate && sourceBlocked)">
          <i class="ri-save-line"></i>
          {{ t('market.edit.actions.save') }}
        </button>
      </div>
    </div>

    <!-- 待审核提示 -->
    <div v-if="hasPendingEdit" class="pending-notice anim-item" style="--delay: 1">
      <i class="ri-time-line"></i>
      <span>{{ t('market.edit.pendingNotice') }}</span>
    </div>

    <div v-if="loading && !item" class="loading">{{ t('market.edit.loading') }}</div>

    <div v-else-if="item" class="form-container anim-item" style="--delay: 2">
      <!-- 作品类型（只读） -->
      <div class="form-group">
        <label>{{ t('market.edit.form.type') }}</label>
        <div class="type-badge">{{ getTypeText(item.type) }}</div>
      </div>

      <!-- 作品名称 -->
      <div class="form-group">
        <label>{{ t('market.upload.form.name') }} <span class="required">*</span></label>
        <input
          v-model="form.name"
          type="text"
          :placeholder="t('market.upload.form.namePlaceholder')"
          class="title-input"
        />
      </div>

      <!-- 预览图 -->
      <div class="form-group">
        <label>{{ t('market.upload.form.previewImage') }}</label>
        <div class="preview-upload">
          <div v-if="previewImagePreview" class="preview-image">
            <img :src="previewImagePreview" :alt="t('market.upload.form.previewImageAlt')" />
            <div class="preview-image-actions">
              <button type="button" class="edit-image-btn" @click="previewImageInput?.click()">
                <i class="ri-crop-line"></i>
              </button>
              <button type="button" class="remove-image-btn" @click="removePreviewImage">
                <i class="ri-close-line"></i>
              </button>
            </div>
          </div>
          <div v-else class="preview-upload-area" @click="previewImageInput?.click()">
            <i class="ri-image-add-line"></i>
            <span>{{ previewImageUploading ? t('market.upload.form.uploading') : t('market.upload.form.clickToUpload') }}</span>
          </div>
          <input
            ref="previewImageInput"
            type="file"
            accept="image/*"
            style="display: none"
            @change="handlePreviewImageUpload"
          />
        </div>
        <ImageCropperDialog
          v-model="previewCropperOpen"
          :file="previewCropperFile"
          :aspect-ratio="16 / 9"
          :output-width="1600"
          :output-height="900"
          :max-size-k-b="1024"
          title="调整预览图"
          @cropped="handlePreviewImageCropped"
          @error="handlePreviewCropperError"
        />
        <p class="hint">{{ t('market.upload.form.previewImageHint') }}</p>
      </div>

      <!-- 描述 -->
      <div class="form-group">
        <label>{{ t('market.upload.form.description') }}</label>
        <textarea
          v-model="form.description"
          :placeholder="t('market.upload.form.descriptionPlaceholder')"
          rows="4"
          class="content-textarea"
        ></textarea>
      </div>

      <!-- 详细介绍（富文本） -->
      <div class="form-group">
        <label>{{ t('market.upload.form.detailContent') }}</label>
        <TiptapEditor
          v-model="form.detail_content"
          :placeholder="t('market.upload.form.detailContentPlaceholder')"
        />
        <p class="hint">{{ t('market.upload.form.detailContentHint') }}</p>
      </div>

      <!-- 标签选择 -->
      <div class="form-group" v-if="itemTags.length > 0">
        <label>{{ t('market.upload.form.tags') }}</label>
        <div class="tag-list">
          <div
            v-for="tag in itemTags"
            :key="tag.id"
            class="tag-item"
            :class="{ selected: selectedTags.includes(tag.id) }"
            @click="toggleTag(tag.id)"
          >
            {{ tag.name }}
          </div>
        </div>
      </div>

      <!-- 合集选择 -->
      <CollectionSelector
        v-model="selectedCollectionId"
        content-type="item"
      />

      <!-- 画作图片管理（仅画作类型） -->
      <div class="form-group" v-if="isArtwork">
        <label>{{ t('market.upload.form.artworkImages') }} <span class="required">*</span></label>
        <div class="artwork-images">
          <div class="image-grid">
            <!-- 已有的图片 -->
            <div
              v-for="img in existingImages"
              :key="'existing-' + img.id"
              class="image-item"
              :class="{ 'marked-delete': imagesToDelete.includes(img.id) }"
            >
              <img :src="img.image_url" :alt="t('market.upload.form.artworkImageAlt')" />
              <button
                v-if="!imagesToDelete.includes(img.id)"
                type="button"
                class="remove-btn"
                @click="markImageForDeletion(img.id)"
                :title="t('market.edit.form.deleteImage')"
              >
                <i class="ri-close-line"></i>
              </button>
              <button
                v-else
                type="button"
                class="undo-btn"
                @click="unmarkImageForDeletion(img.id)"
                :title="t('market.edit.form.undoDelete')"
              >
                <i class="ri-arrow-go-back-line"></i>
              </button>
              <span v-if="imagesToDelete.includes(img.id)" class="delete-overlay">
                {{ t('market.edit.form.willBeDeleted') }}
              </span>
            </div>

            <!-- 新添加的图片 -->
            <div
              v-for="(img, index) in newImages"
              :key="'new-' + index"
              class="image-item new-image"
            >
              <img :src="img.preview" :alt="t('market.edit.form.newImage')" />
              <button
                type="button"
                class="remove-btn"
                @click="removeNewImage(index)"
                :title="t('market.edit.form.removeImage')"
              >
                <i class="ri-close-line"></i>
              </button>
              <span class="new-badge">{{ t('market.edit.form.newBadge') }}</span>
            </div>

            <!-- 添加更多按钮 -->
            <div
              v-if="getTotalImageCount() < 20"
              class="add-more-btn"
              @click="artworkImagesInput?.click()"
            >
              <i class="ri-add-line"></i>
              <span>{{ t('market.edit.form.addImage') }}</span>
            </div>
          </div>
          <input
            ref="artworkImagesInput"
            type="file"
            accept="image/*"
            multiple
            style="display: none"
            @change="handleArtworkImagesSelect"
          />
        </div>
        <p class="hint">{{ t('market.upload.form.artworkImagesHint') }}</p>
      </div>

      <!-- 水印设置（仅画作类型） -->
      <div class="form-group" v-if="isArtwork">
        <label>{{ t('market.upload.form.watermarkSettings') }}</label>
        <div class="watermark-toggle">
          <label class="toggle-switch">
            <input type="checkbox" v-model="form.enable_watermark" />
            <span class="slider"></span>
          </label>
          <span class="toggle-label">{{ t('market.upload.form.watermarkLabel') }}</span>
        </div>
        <p class="hint">{{ t('market.upload.form.watermarkHint') }}</p>
      </div>

      <!-- 公开可见设置 -->
      <div class="form-group">
        <label>{{ t('market.upload.form.visibility') }}</label>
        <div class="watermark-toggle">
          <label class="toggle-switch">
            <input type="checkbox" v-model="form.is_public" />
            <span class="slider"></span>
          </label>
          <span class="toggle-label">{{ form.is_public ? t('market.upload.form.visibilityPublic') : t('market.upload.form.visibilityPrivate') }}</span>
        </div>
      </div>

      <!-- 导入代码（非画作类型可编辑） -->
      <div class="form-group" v-if="item.type !== 'artwork'">
        <label>{{ t('market.upload.form.importCode') }}</label>
        <textarea
          v-model="form.import_code"
          :placeholder="t('market.edit.form.importCodePlaceholder')"
          rows="6"
          class="code-textarea"
        ></textarea>
        <p class="hint">{{ t('market.edit.form.importCodeHint') }}</p>
      </div>
      <ItemAutoUpdateSettings v-if="savedAutoUpdate !== undefined" v-model="autoUpdate" v-model:source="fullSource" :saved="savedAutoUpdate" @file-blocked="sourceBlocked = $event" />
      <ItemUpdateActions v-if="autoUpdate && proposalID" :id="proposalID" :key="proposalID" />
    </div>
  </div>
</template>

<style scoped>
.item-edit-page {
  display: flex;
  flex-direction: column;
  gap: 24px;
  max-width: 900px;
  margin: 0 auto;
}

.header {
  display: flex;
  justify-content: space-between;
  align-items: center;
}

.page-title {
  font-size: 42px;
  color: var(--color-text-main);
  margin: 0;
}

.actions {
  display: flex;
  gap: 12px;
}

.cancel-btn,
.preview-btn,
.draft-btn,
.publish-btn {
  padding: 12px 24px;
  border: none;
  border-radius: 12px;
  font-size: 16px;
  font-weight: 600;
  cursor: pointer;
  transition: all 0.3s;
  color: var(--link-color);
}

.cancel-btn {
  background: #E5D4C1;
  color: #4B3621;
}

.preview-btn {
  display: flex;
  align-items: center;
  gap: 8px;
  background: #fff;
  color: #5D4037;
  border: 2px solid #E5D4C1;
}

.preview-btn:hover {
  border-color: #B87333;
  color: var(--link-color);
}

.draft-btn {
  background: #fff;
  color: var(--link-color);
  border: 2px solid #B87333;
}

.publish-btn {
  display: flex;
  align-items: center;
  gap: 8px;
  background: #B87333;
  color: #fff;
}

.publish-btn:hover {
  background: #A66629;
  transform: translateY(-2px);
}

.publish-btn:disabled,
.draft-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.pending-notice {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 16px 20px;
  background: #FFF3E0;
  border: 2px solid #FFB74D;
  border-radius: 12px;
  color: #E65100;
  font-size: 15px;
}

.pending-notice i {
  font-size: 20px;
}

.loading {
  text-align: center;
  padding: 60px;
  color: #8D7B68;
  font-size: 18px;
}

.form-container {
  background: #fff;
  border-radius: 16px;
  padding: 32px;
  box-shadow: 0 4px 12px rgba(75,54,33,0.05);
}

.form-group {
  margin-bottom: 24px;
}

.form-group:last-child {
  margin-bottom: 0;
}

.form-group label {
  display: block;
  font-size: 16px;
  font-weight: 600;
  color: #2C1810;
  margin-bottom: 12px;
}

.required {
  color: #DC143C;
}

.type-badge {
  display: inline-block;
  padding: 8px 16px;
  background: #F5EFE7;
  color: #8D7B68;
  border-radius: 8px;
  font-size: 14px;
  font-weight: 600;
}

.title-input {
  width: 100%;
  padding: 16px;
  font-size: 18px;
  border: 2px solid #E5D4C1;
  border-radius: 12px;
  color: #2C1810;
  transition: all 0.3s;
}

.title-input:focus {
  outline: none;
  border-color: #B87333;
}

.content-textarea {
  width: 100%;
  padding: 16px;
  font-size: 16px;
  line-height: 1.6;
  border: 2px solid #E5D4C1;
  border-radius: 12px;
  color: #2C1810;
  resize: vertical;
  font-family: inherit;
  transition: all 0.3s;
}

.content-textarea:focus {
  outline: none;
  border-color: #B87333;
}

.code-textarea {
  width: 100%;
  padding: 16px;
  font-size: 13px;
  font-family: 'Consolas', 'Monaco', monospace;
  line-height: 1.5;
  border: 2px solid #E5D4C1;
  border-radius: 12px;
  color: #2C1810;
  background: #FAFAFA;
  resize: vertical;
  transition: all 0.3s;
}

.code-textarea:focus {
  outline: none;
  border-color: #B87333;
  background: #fff;
}

.preview-upload {
  width: 100%;
}

.preview-upload-area {
  width: min(420px, 100%);
  aspect-ratio: 16 / 9;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 10px;
  border: 2px dashed #E5D4C1;
  border-radius: 12px;
  background: #FDFBF9;
  color: #8D7B68;
  cursor: pointer;
  transition: all 0.2s;
}

.preview-upload-area:hover {
  border-color: #B87333;
  background: #FFF8F0;
}

.preview-upload-area i {
  font-size: 34px;
  color: #B87333;
}

.preview-image {
  position: relative;
  display: inline-block;
  max-width: 100%;
}

.preview-image img {
  max-width: 100%;
  max-height: 300px;
  border-radius: 12px;
  object-fit: cover;
  display: block;
}

.preview-image-actions {
  position: absolute;
  top: 8px;
  right: 8px;
  display: flex;
  gap: 8px;
}

.edit-image-btn,
.remove-image-btn {
  width: 32px;
  height: 32px;
  border-radius: 50%;
  background: rgba(0,0,0,0.6);
  color: #fff;
  border: none;
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 18px;
}

.edit-image-btn:hover,
.remove-image-btn:hover {
  background: rgba(0,0,0,0.8);
}

.tag-list {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.tag-item {
  padding: 8px 16px;
  background: #F5EFE7;
  border: 2px solid #E5D4C1;
  border-radius: 8px;
  color: #4B3621;
  font-size: 14px;
  font-weight: 600;
  cursor: pointer;
  transition: all 0.3s;
}

.tag-item:hover {
  background: #E5D4C1;
}

.tag-item.selected {
  background: #B87333;
  border-color: #B87333;
  color: #fff;
}

.import-code-preview {
  padding: 16px;
  background: #F5F5F5;
  border-radius: 12px;
  overflow: hidden;
}

.import-code-preview code {
  font-family: 'Consolas', 'Monaco', monospace;
  font-size: 13px;
  color: #666;
  word-break: break-all;
}

.hint {
  font-size: 12px;
  color: #999;
  margin-top: 8px;
}

/* 画作图片管理样式 */
.artwork-images {
  width: 100%;
}

.image-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(140px, 1fr));
  gap: 12px;
}

.image-item {
  position: relative;
  aspect-ratio: 1;
  border-radius: 12px;
  overflow: hidden;
  background: #F5F0EB;
}

.image-item img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}

.image-item .remove-btn,
.image-item .undo-btn {
  position: absolute;
  top: 6px;
  right: 6px;
  width: 28px;
  height: 28px;
  border-radius: 50%;
  background: rgba(0,0,0,0.6);
  color: #fff;
  border: none;
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 16px;
  opacity: 0;
  transition: opacity 0.2s;
}

.image-item:hover .remove-btn,
.image-item:hover .undo-btn {
  opacity: 1;
}

.image-item .remove-btn:hover {
  background: rgba(220,20,60,0.8);
}

.image-item .undo-btn {
  background: rgba(46,125,50,0.8);
}

.image-item .undo-btn:hover {
  background: rgba(46,125,50,1);
}

.image-item.marked-delete {
  opacity: 0.5;
}

.image-item.marked-delete img {
  filter: grayscale(1);
}

.delete-overlay {
  position: absolute;
  top: 50%;
  left: 50%;
  transform: translate(-50%, -50%);
  background: rgba(220,20,60,0.8);
  color: #fff;
  padding: 6px 12px;
  border-radius: 6px;
  font-size: 12px;
  font-weight: 600;
}

.image-item.new-image {
  border: 2px solid #4CAF50;
}

.new-badge {
  position: absolute;
  bottom: 6px;
  left: 6px;
  background: #4CAF50;
  color: #fff;
  padding: 2px 8px;
  border-radius: 4px;
  font-size: 11px;
  font-weight: 600;
}

.add-more-btn {
  aspect-ratio: 1;
  border: 2px dashed #E0E0E0;
  border-radius: 12px;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 8px;
  cursor: pointer;
  transition: all 0.3s;
  color: #999;
}

.add-more-btn:hover {
  border-color: #B87333;
  color: #B87333;
  background: #FFF8F0;
}

.add-more-btn i {
  font-size: 32px;
}

.add-more-btn span {
  font-size: 12px;
}

/* 水印开关样式 */
.watermark-toggle {
  display: flex;
  align-items: center;
  gap: 12px;
}

.toggle-switch {
  position: relative;
  width: 48px;
  height: 26px;
  cursor: pointer;
}

.toggle-switch input {
  opacity: 0;
  width: 0;
  height: 0;
}

.toggle-switch .slider {
  position: absolute;
  top: 0;
  left: 0;
  right: 0;
  bottom: 0;
  background: #E0E0E0;
  border-radius: 26px;
  transition: 0.3s;
}

.toggle-switch .slider:before {
  content: '';
  position: absolute;
  width: 20px;
  height: 20px;
  left: 3px;
  bottom: 3px;
  background: #fff;
  border-radius: 50%;
  transition: 0.3s;
  box-shadow: 0 2px 4px rgba(0,0,0,0.2);
}

.toggle-switch input:checked + .slider {
  background: #B87333;
}

.toggle-switch input:checked + .slider:before {
  transform: translateX(22px);
}

.toggle-label {
  font-size: 14px;
  color: #5D4037;
}

/* Keep the editor surface in sync with the app-selected system palette. */
.item-edit-page { color: var(--color-text-main); }
.cancel-btn { background: var(--btn-secondary-bg); color: var(--btn-secondary-text); }
.preview-btn { background: var(--color-panel-bg); color: var(--btn-outline-text); border-color: var(--btn-outline-border); }
.preview-btn:hover { border-color: var(--color-border-hover); color: var(--link-color); }
.draft-btn { background: var(--color-panel-bg); color: var(--link-color); border-color: var(--color-accent); }
.publish-btn { background: var(--btn-primary-bg); color: var(--btn-primary-text); }
.publish-btn:hover { background: var(--btn-primary-hover); }
.pending-notice { background: var(--color-warning-light); border-color: var(--color-warning-border); color: var(--color-warning-dark); }
.loading { color: var(--color-text-muted); }
.form-container { background: var(--color-panel-bg); border: 1px solid var(--color-border); box-shadow: var(--shadow-md); }
.form-group label { color: var(--color-text-main); }
.required { color: var(--btn-danger-bg); }
.type-badge { background: var(--tag-bg); color: var(--tag-text); }
.title-input,
.content-textarea,
.code-textarea { border-color: var(--input-border); background: var(--input-bg); color: var(--color-text-main); }
.title-input::placeholder,
.content-textarea::placeholder,
.code-textarea::placeholder { color: var(--input-placeholder); }
.title-input:focus,
.content-textarea:focus,
.code-textarea:focus { border-color: var(--input-focus); background: var(--input-bg); box-shadow: 0 0 0 3px color-mix(in srgb, var(--input-focus) 16%, transparent); }
.preview-upload-area,
.add-more-btn { border-color: var(--input-border); background: var(--input-bg); color: var(--color-text-secondary); }
.preview-upload-area:hover,
.add-more-btn:hover { border-color: var(--color-border-hover); background: var(--color-card-bg-hover); color: var(--color-accent); }
.preview-upload-area i { color: var(--icon-color); }
.tag-item { background: var(--tag-bg); border-color: var(--color-border); color: var(--tag-text); }
.tag-item:hover { background: var(--color-card-bg-hover); }
.tag-item.selected { background: var(--color-accent); border-color: var(--color-accent); color: var(--color-accent-contrast); }
.import-code-preview,
.image-item { background: var(--color-card-bg); }
.import-code-preview { border: 1px solid var(--color-border); }
.import-code-preview code { color: var(--color-text-secondary); }
.hint { color: var(--color-text-muted); }
.toggle-switch .slider { background: var(--switch-inactive); }
.toggle-switch .slider:before { background: var(--color-panel-bg); }
.toggle-switch input:checked + .slider { background: var(--switch-active); }
.toggle-label { color: var(--color-text-main); }
.cancel-btn:focus-visible,
.preview-btn:focus-visible,
.draft-btn:focus-visible,
.publish-btn:focus-visible,
.preview-upload-area:focus-visible,
.tag-item:focus-visible,
.add-more-btn:focus-visible { outline: 3px solid color-mix(in srgb, var(--input-focus) 34%, transparent); outline-offset: 2px; }

.anim-item { opacity: 0; transform: translateY(20px); }
.animate-in .anim-item {
  animation: fadeUp 0.5s ease forwards;
  animation-delay: calc(var(--delay) * 0.15s);
}
@keyframes fadeUp { to { opacity: 1; transform: translateY(0); } }
</style>
