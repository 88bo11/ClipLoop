<script setup>
import { ref, onMounted, onBeforeUnmount } from 'vue'
import { api, getToken, mediaUrl } from '../api'

const props = defineProps({
  clip: { type: Object, required: true },
  rank: { type: Number, default: 0 } // 热榜名次，>0 时左上角显示排名角标
})
const emit = defineEmits(['author', 'need-login', 'toast'])

const cardEl = ref(null)
const videoEl = ref(null)
const liked = ref(false)
const likeCount = ref(props.clip.like_count || 0)
// 评论数在卡片内自己维护：发布/删除评论立刻 +1/-1，不用等 Feed 刷新
// （props.clip.comment_count 是列表页拿到的快照，发完评论它不会自己变）
const commentCount = ref(props.clip.comment_count || 0)
const muted = ref(true)
const showComments = ref(false)
const comments = ref([])
const draft = ref('')
const busy = ref(false)
let observer

onMounted(async () => {
  observer = new IntersectionObserver((entries) => {
    entries.forEach((entry) => {
      const video = videoEl.value
      if (!video) return
      if (entry.isIntersecting) video.play().catch(() => {})
      else video.pause()
    })
  }, { threshold: 0.6 })
  if (cardEl.value) observer.observe(cardEl.value)

  if (getToken()) {
    try {
      const detail = await api.clip(props.clip.id)
      liked.value = !!detail.liked
      if (detail.clip) {
        likeCount.value = detail.clip.like_count ?? likeCount.value
        commentCount.value = detail.clip.comment_count ?? commentCount.value
      }
    } catch { /* 详情 optional */ }
  }
})

onBeforeUnmount(() => observer?.disconnect())

function togglePlay() {
  const video = videoEl.value
  if (!video) return
  if (video.paused) video.play().catch(() => {})
  else video.pause()
}

function toggleMute() {
  muted.value = !muted.value
  if (videoEl.value) videoEl.value.muted = muted.value
}

async function toggleLike() {
  if (!getToken()) return emit('need-login')
  if (busy.value) return
  busy.value = true
  try {
    const data = liked.value ? await api.unlike(props.clip.id) : await api.like(props.clip.id)
    liked.value = !!data.liked
    likeCount.value = data.like_count ?? likeCount.value
  } catch (error) {
    emit('toast', error.message)
  } finally {
    busy.value = false
  }
}

async function toggleComments() {
  showComments.value = !showComments.value
  if (!showComments.value) return
  try {
    const data = await api.comments(props.clip.id)
    comments.value = data.items || []
  } catch (error) {
    emit('toast', error.message)
  }
}

async function sendComment() {
  const content = draft.value.trim()
  if (!content) return
  if (!getToken()) return emit('need-login')
  try {
    const data = await api.addComment(props.clip.id, content)
    comments.value.push(data.comment)
    commentCount.value++
    draft.value = ''
  } catch (error) {
    emit('toast', error.message)
  }
}

async function removeComment(id) {
  try {
    await api.deleteComment(id)
    comments.value = comments.value.filter((item) => item.id !== id)
    commentCount.value = Math.max(0, commentCount.value - 1)
  } catch (error) {
    emit('toast', error.message)
  }
}

function timeAgo(ms) {
  if (!ms) return ''
  const seconds = Math.max(0, Math.floor((Date.now() - Number(ms)) / 1000))
  if (seconds < 60) return '刚刚'
  if (seconds < 3600) return `${Math.floor(seconds / 60)} 分钟前`
  if (seconds < 86400) return `${Math.floor(seconds / 3600)} 小时前`
  return `${Math.floor(seconds / 86400)} 天前`
}
</script>

<template>
  <article ref="cardEl" class="clip-card">
    <video
      ref="videoEl"
      class="clip-video"
      :src="mediaUrl(clip.play_url)"
      :poster="mediaUrl(clip.cover_url)"
      muted
      loop
      playsinline
      preload="metadata"
      @click="togglePlay"
    />

    <div class="clip-shade" />

    <!-- 热榜排名角标：前三名用主题色高亮 -->
    <div v-if="rank > 0" class="rank-badge" :class="{ top: rank <= 3 }">
      <span class="rank-no">NO.</span>{{ rank }}
    </div>

    <div class="clip-meta">
      <button class="author-line" @click="emit('author', clip.author_id)">
        <span class="author-avatar">{{ (clip.author_name || '?').slice(0, 1).toUpperCase() }}</span>
        <span>@{{ clip.author_name || '匿名' }}</span>
      </button>
      <h3>{{ clip.title || '无标题' }}</h3>
      <p>{{ clip.description }}</p>
      <div class="clip-time">{{ timeAgo(clip.created_at) }}</div>
    </div>

    <div class="clip-actions">
      <button class="action" :class="{ active: liked }" :disabled="busy" @click="toggleLike">
        <span class="action-icon">{{ liked ? '♥' : '♡' }}</span>
        <span>{{ likeCount }}</span>
      </button>
      <button class="action" @click="toggleComments">
        <span class="action-icon">◌</span>
        <span>{{ commentCount }}</span>
      </button>
      <button class="action" @click="toggleMute">
        <span class="action-icon">{{ muted ? '🔇' : '🔊' }}</span>
        <span>声音</span>
      </button>
    </div>

    <transition name="slide">
      <section v-if="showComments" class="comment-drawer">
        <header>
          <strong>评论 {{ comments.length }}</strong>
          <button class="icon-btn" @click="toggleComments">✕</button>
        </header>
        <div v-if="comments.length" class="comment-list">
          <div v-for="item in comments" :key="item.id" class="comment-row">
            <div>
              <b>@{{ item.username }}</b>
              <span>{{ item.content }}</span>
            </div>
            <button v-if="getToken()" class="text-btn" @click="removeComment(item.id)">删除</button>
          </div>
        </div>
        <p v-else class="empty">还没有评论，来抢首条。</p>
        <form class="comment-form" @submit.prevent="sendComment">
          <input v-model="draft" placeholder="说点什么…" maxlength="200" />
          <button type="submit">发送</button>
        </form>
      </section>
    </transition>
  </article>
</template>
