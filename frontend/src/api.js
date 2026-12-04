const BASE = '/api/v1'
const TOKEN_KEY = 'cliploop_token'

let token = localStorage.getItem(TOKEN_KEY) || ''

export function setToken(value) {
  token = value || ''
  if (token) localStorage.setItem(TOKEN_KEY, token)
  else localStorage.removeItem(TOKEN_KEY)
}

export function getToken() {
  return token
}

export function mediaUrl(path) {
  // 相对路径走 Vite 的 /static 代理，避免后端还要配 CORS
  return path || ''
}

async function request(path, options = {}) {
  const { method = 'GET', body, auth = false } = options
  const headers = {}
  if (token) headers.Authorization = `Bearer ${token}`
  let payload
  if (body instanceof FormData) {
    payload = body
  } else if (body !== undefined) {
    headers['Content-Type'] = 'application/json'
    payload = JSON.stringify(body)
  }

  let res
  try {
    res = await fetch(BASE + path, { method, headers, body: payload })
  } catch {
    throw new Error('连不上后端，先确认 8902 已启动')
  }

  const text = await res.text()
  let data = null
  try {
    data = text ? JSON.parse(text) : null
  } catch {
    data = { error: text || `HTTP ${res.status}` }
  }
  if (!res.ok) {
    if (res.status === 401 && auth) setToken('')
    throw new Error(data?.error || `HTTP ${res.status}`)
  }
  return data
}

export const api = {
  register: (body) => request('/auth/register', { method: 'POST', body }),
  login: (body) => request('/auth/login', { method: 'POST', body }),
  me: () => request('/auth/me', { auth: true }),

  feed: (cursor = 0, limit = 10) => request(`/clips?cursor=${cursor}&limit=${limit}`),
  hot: (limit = 10) => request(`/clips/hot?limit=${limit}`),
  following: (cursor = 0, limit = 10) => request(`/clips/following?cursor=${cursor}&limit=${limit}`, { auth: true }),
  clip: (id) => request(`/clips/${id}`),
  publish: (form) => request('/clips', { method: 'POST', body: form, auth: true }),

  like: (id) => request(`/clips/${id}/like`, { method: 'PUT', auth: true }),
  unlike: (id) => request(`/clips/${id}/like`, { method: 'DELETE', auth: true }),
  comments: (id) => request(`/clips/${id}/comments`),
  addComment: (id, content) => request(`/clips/${id}/comments`, { method: 'POST', body: { content }, auth: true }),
  deleteComment: (id) => request(`/comments/${id}`, { method: 'DELETE', auth: true }),

  follow: (id) => request(`/users/${id}/follow`, { method: 'PUT', auth: true }),
  unfollow: (id) => request(`/users/${id}/follow`, { method: 'DELETE', auth: true }),
  user: (id) => request(`/users/${id}`),
  userClips: (id, limit = 20) => request(`/users/${id}/clips?limit=${limit}`),
  myLikes: () => request('/me/likes', { auth: true })
}
