<script setup>
import { ref } from 'vue'
import { api } from '../api'

const emit = defineEmits(['close', 'published', 'toast'])

const title = ref('')
const description = ref('')
const file = ref(null)
const uploading = ref(false)
const progress = ref(0)

function pickFile(event) {
  file.value = event.target.files?.[0] || null
}

async function submit() {
  if (!file.value) return emit('toast', '先选一个 mp4 文件')
  if (!title.value.trim()) return emit('toast', '标题不能为空')
  uploading.value = true
  progress.value = 10
  const form = new FormData()
  form.append('title', title.value.trim())
  form.append('description', description.value.trim())
  form.append('file', file.value)

  try {
    const data = await api.publish(form)
    progress.value = 100
    emit('published', data.clip)
    emit('close')
  } catch (error) {
    emit('toast', error.message)
  } finally {
    uploading.value = false
  }
}
</script>

<template>
  <div class="modal-backdrop" @click.self="emit('close')">
    <div class="modal">
      <header>
        <div>
          <span class="eyebrow">NEW CLIP</span>
          <h2>发布一段</h2>
        </div>
        <button class="icon-btn" @click="emit('close')">✕</button>
      </header>

      <label class="drop-zone">
        <input type="file" accept="video/mp4,.mp4" @change="pickFile" />
        <span class="drop-icon">＋</span>
        <strong>{{ file ? file.name : '点击选择 mp4 文件' }}</strong>
        <small>{{ file ? `${(file.size / 1024 / 1024).toFixed(1)} MB` : '单个文件最大 50MB · 后端限制 .mp4' }}</small>
      </label>

      <label class="field">
        <span>标题</span>
        <input v-model="title" maxlength="100" placeholder="给这段起个名字" />
      </label>

      <label class="field">
        <span>描述</span>
        <textarea v-model="description" maxlength="500" rows="3" placeholder="写点什么，#话题 也行（本期未做标签检索）" />
      </label>

      <div v-if="uploading" class="progress"><i :style="{ width: progress + '%' }" /></div>

      <footer>
        <button class="btn ghost" @click="emit('close')">取消</button>
        <button class="btn primary" :disabled="uploading" @click="submit">
          {{ uploading ? '上传中…' : '发布' }}
        </button>
      </footer>
    </div>
  </div>
</template>
