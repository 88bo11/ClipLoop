<script setup>
import { ref, watch, nextTick, onMounted, onBeforeUnmount } from 'vue'
import { api, getToken, setToken } from './api'
import ClipCard from './components/ClipCard.vue'
import ComposePanel from './components/ComposePanel.vue'

const tab = ref('discover')
const clips = ref([])
const cursor = ref(0)
const hasMore = ref(true)
const loading = ref(false)
const hotClips = ref([])
const me = ref(null)
const profile = ref(null)
const profileClips = ref([])
const profileId = ref(0)
const showAuth = ref(false)
const showCompose = ref(false)
const authMode = ref('login')
const authForm = ref({ username: '', password: '' })
const notice = ref('')
let noticeTimer

function toast(message) {
  notice.value = message
  clearTimeout(noticeTimer)
  noticeTimer = setTimeout(() => { notice.value = '' }, 2600)
}

function needLogin() {
  authMode.value = 'login'
  showAuth.value = true
}

// 使用提示：只在第一次打开网站时弹一次（localStorage 记账），之后不再打扰。
// 想每次打开都弹：把下面的取值改成 ref(true) 即可。
const TIPS_KEY = 'cliploop_tips_seen'
const showTips = ref(!localStorage.getItem(TIPS_KEY))

function closeTips() {
  showTips.value = false
  localStorage.setItem(TIPS_KEY, '1')
}

async function loadFeed(reset = true) {
  if (loading.value) return
  loading.value = true
  try {
    const before = reset ? 0 : cursor.value
    const data = tab.value === 'hot'
      ? await api.hot(30)
      : tab.value === 'following'
        ? await api.following(before, 10)
        : await api.feed(before, 10)
    const items = data.items || []
    clips.value = reset ? items : [...clips.value, ...items]
    cursor.value = data.next_cursor || 0
    hasMore.value = tab.value !== 'hot' && items.length > 0 && cursor.value !== 0
    // 换 tab / 重新加载后回到第一屏。必须在列表渲染完成（nextTick）之后再滚：
    // 之前放在 fetch 前执行，会在 DOM 替换瞬间被浏览器的滚动锚定拉回旧位置
    if (reset) {
      await nextTick()
      gridEl.value?.scrollTo({ top: 0 })
    }
  } catch (error) {
    if (error.message.includes('登录')) needLogin()
    else toast(error.message)
  } finally {
    loading.value = false
  }
}

async function loadMe() {
  if (!getToken()) { me.value = null; return }
  try {
    me.value = await api.me()
  } catch {
    setToken('')
    me.value = null
  }
}

async function loadProfile(id) {
  if (!id) return
  profileId.value = id
  try {
    profile.value = await api.user(id)
    const data = await api.userClips(id)
    profileClips.value = data.items || []
  } catch (error) {
    toast(error.message)
  }
}

watch(tab, (value) => {
  if (value === 'profile') {
    if (!me.value) return needLogin()
    loadProfile(profileId.value || me.value.id)
  } else {
    loadFeed(true)
  }
})

onMounted(async () => {
  await loadMe()
  await loadFeed(true)
})

async function submitAuth() {
  const { username, password } = authForm.value
  if (!username || !password) return toast('账号密码都要填')
  try {
    const data = authMode.value === 'login'
      ? await api.login({ username, password })
      : await api.register({ username, password })
    setToken(data.token)
    showAuth.value = false
    authForm.value = { username: '', password: '' }
    await loadMe()
    toast(`欢迎，${data.username}`)
    profileId.value = data.id
    if (tab.value === 'profile') loadProfile(data.id)
  } catch (error) {
    toast(error.message)
  }
}

function logout() {
  setToken('')
  me.value = null
  profile.value = null
  toast('已退出')
  if (tab.value === 'profile' || tab.value === 'following') tab.value = 'discover'
  else loadFeed(true)
}

function openAuthor(id) {
  profileId.value = id
  tab.value = 'profile'
}

// 无限滚动：哨兵 div 贴在 Feed 列表末尾，滚到底（或内容不满一屏）就自动翻页。
// 代替原来的「再刷一批」按钮 —— 整屏沉浸式布局里浮层按钮会挡住视频。
const sentinelEl = ref(null)
let feedObserver
const gridEl = ref(null)
function setGridRef(el) {
  gridEl.value = el
}

function setSentinelRef(el) {
  sentinelEl.value = el
  // v-for 重新渲染会换哨兵元素，函数 ref 每次挂载都重新 observe
  if (el && feedObserver) feedObserver.observe(el)
}

onMounted(() => {
  feedObserver = new IntersectionObserver((entries) => {
    if (!entries.some((entry) => entry.isIntersecting)) return
    // hasMore=false（不足一页 / 热榜不分页）就不再加载
    if (hasMore.value && !loading.value) loadFeed(false)
  })
  if (sentinelEl.value) feedObserver.observe(sentinelEl.value)
})

onBeforeUnmount(() => feedObserver?.disconnect())

async function toggleFollow() {
  if (!getToken()) return needLogin()
  if (!profile.value) return
  try {
    const target = profileId.value
    const data = profile.value.followed
      ? await api.unfollow(target)
      : await api.follow(target)
    profile.value.followed = data.following
    profile.value.follower_count = data.follower_count
  } catch (error) {
    toast(error.message)
  }
}

function onPublished(clip) {
  if (!clip) return
  tab.value = 'discover'
  loadFeed(true)
  toast('发布成功，已置顶')
}
</script>

<template>
  <div class="app-shell">
    <header class="topbar">
      <div class="brand" @click="tab = 'discover'">
        <span class="brand-mark">◉</span>
        <span>Clip<span class="brand-accent">Loop</span></span>
      </div>

      <nav class="tabs">
        <button :class="{ on: tab === 'discover' }" @click="tab = 'discover'">发现</button>
        <button :class="{ on: tab === 'hot' }" @click="tab = 'hot'">热榜</button>
        <button :class="{ on: tab === 'following' }" @click="tab = 'following'">关注</button>
        <button :class="{ on: tab === 'profile' }" @click="tab = 'profile'">我的</button>
      </nav>

      <div class="user-area">
        <button v-if="me" class="btn primary" @click="showCompose = true">＋ 发布</button>
        <template v-if="me">
          <span class="user-chip">@{{ me.username }}</span>
          <button class="btn ghost small" @click="logout">退出</button>
        </template>
        <button v-else class="btn primary" @click="needLogin">登录 / 注册</button>
      </div>
    </header>

    <main class="main">
      <section v-if="tab === 'profile'" class="profile-view">
        <div v-if="profile" class="profile-head">
          <div class="profile-avatar">{{ (profile.user.username || '?').slice(0, 1).toUpperCase() }}</div>
          <div class="profile-info">
            <h2>@{{ profile.user.username }}</h2>
            <p>{{ profile.user.bio || '这个人很神秘，什么都没写。' }}</p>
            <div class="stats">
              <span><b>{{ profile.clip_count }}</b> 作品</span>
              <span><b>{{ profile.total_likes }}</b> 获赞</span>
              <span><b>{{ profile.follower_count }}</b> 粉丝</span>
              <span><b>{{ profile.following_count }}</b> 关注</span>
            </div>
          </div>
          <button v-if="me && profileId !== me.id" class="btn primary" @click="toggleFollow">
            {{ profile.followed ? '已关注' : '+ 关注' }}
          </button>
        </div>
        <div v-if="profileClips.length" class="clip-grid compact">
          <ClipCard v-for="clip in profileClips" :key="clip.id" :clip="clip" @author="openAuthor" @need-login="needLogin" @toast="toast" />
        </div>
        <p v-else class="empty big">还没有作品，去发布一段吧。</p>
      </section>

      <section v-else class="feed-view">
        <div v-if="clips.length" class="clip-grid" :ref="setGridRef">
          <!-- 热榜页给每条带上名次（index 从 0 → 第 1 名），其他页 rank=0 不显示角标 -->
          <ClipCard
            v-for="(clip, index) in clips"
            :key="clip.id"
            :clip="clip"
            :rank="tab === 'hot' ? index + 1 : 0"
            @author="openAuthor"
            @need-login="needLogin"
            @toast="toast"
          />
          <div :ref="setSentinelRef" class="feed-sentinel" />
        </div>
        <p v-else-if="!loading" class="empty big">还没有视频。登录后点「发布」上传第一个 clip。</p>
      </section>
    </main>

    <ComposePanel v-if="showCompose" @close="showCompose = false" @published="onPublished" @toast="toast" />

    <div v-if="showTips" class="modal-backdrop" @click.self="closeTips">
      <div class="modal tips-modal">
        <header>
          <div>
            <span class="eyebrow">HOW TO USE</span>
            <h2>欢迎来到 ClipLoop</h2>
          </div>
          <button class="icon-btn" @click="closeTips">✕</button>
        </header>
        <ul class="tips-list">
          <li>上下滚动切换视频，进入画面自动播放，点一下视频暂停/继续</li>
          <li>右侧 ♥ 点赞、◌ 看评论；热榜按「赞 +1、评论 +2」实时排</li>
          <li>点头像进作者主页，关注后「关注」页就是他们的最新作品</li>
          <li>右上角「发布」上传 mp4（≤50MB），发完立刻出现在发现页</li>
        </ul>
        <button class="btn primary block" @click="closeTips">开始刷视频</button>
      </div>
    </div>


    <div v-if="showAuth" class="modal-backdrop" @click.self="showAuth = false">
      <div class="modal auth-modal">
        <header>
          <div>
            <span class="eyebrow">CLIPLOOP ID</span>
            <h2>{{ authMode === 'login' ? '欢迎回来' : '创建账号' }}</h2>
          </div>
          <button class="icon-btn" @click="showAuth = false">✕</button>
        </header>
        <label class="field"><span>用户名</span><input v-model="authForm.username" placeholder="neo" @keyup.enter="submitAuth" /></label>
        <label class="field"><span>密码</span><input v-model="authForm.password" type="password" placeholder="至少 6 位" @keyup.enter="submitAuth" /></label>
        <button class="btn primary block" @click="submitAuth">{{ authMode === 'login' ? '登录' : '注册并登录' }}</button>
        <p class="switch">
          {{ authMode === 'login' ? '还没账号？' : '已有账号？' }}
          <button class="text-btn" @click="authMode = authMode === 'login' ? 'register' : 'login'">
            {{ authMode === 'login' ? '去注册' : '去登录' }}
          </button>
        </p>
      </div>
    </div>

    <transition name="toast">
      <div v-if="notice" class="toast">{{ notice }}</div>
    </transition>
  </div>
</template>
