<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { AxiosError } from 'axios'
import { X } from '@lucide/vue'
import { apiClient, formatAPIError } from '@/api/client'

type APIEnvelope<Data> = { data: Data }
type Publisher = { book_id: string; title: string }
type Article = { title: string; url: string }

const emit = defineEmits<{ subscribed: []; openSource: [source: { id: number; name: string; kind: 'subscriptions' }] }>()
const endpoint = '/api/v1/community/wechat'
const available = ref(false)
const connected = ref(false)
const pending = ref(false)
const error = ref('')
const qrCode = ref('')
const challenge = ref('')
const otp = ref('')
const otpError = ref('')
const submittingOTP = ref(false)
const dialog = ref<HTMLDialogElement | null>(null)
const publishers = ref<Publisher[] | null>(null)
const currentPublisher = ref<Publisher | null>(null)
const articles = ref<Article[] | null>(null)
const subscription = ref<{ id: number; name: string; itemCount: number } | null>(null)
const lifecycle = new AbortController()
let loginRequest: AbortController | undefined
let pollTimer: ReturnType<typeof setTimeout> | undefined

onMounted(async () => {
  try {
    const response = await apiClient.get<APIEnvelope<{ connected: boolean }>>(endpoint, { signal: lifecycle.signal })
    available.value = true
    connected.value = response.data.data.connected
  } catch (cause) {
    if (lifecycle.signal.aborted || (cause instanceof AxiosError && [401, 404].includes(cause.response?.status ?? 0))) return
    available.value = true
    error.value = formatAPIError(cause)
  }
})

function closeBackdrop(event: MouseEvent) {
  if (event.target === dialog.value) dialog.value?.close()
}

function closeLogin() {
  loginRequest?.abort()
  clearTimeout(pollTimer)
  qrCode.value = ''
  challenge.value = ''
  otp.value = ''
  otpError.value = ''
}

onUnmounted(() => {
  lifecycle.abort()
  closeLogin()
})

async function openLogin() {
  if (pending.value) return
  const request = new AbortController()
  loginRequest = request
  pending.value = true
  error.value = ''
  dialog.value?.showModal()
  try {
    const response = await apiClient.post<APIEnvelope<{ qr_code: string }>>(`${endpoint}/login`, {}, { signal: request.signal, timeout: 38000 })
    qrCode.value = response.data.data.qr_code
    pollLogin(request.signal, Date.now() + 300000)
  } catch (cause) {
    if (!request.signal.aborted) {
      dialog.value?.close()
      error.value = formatAPIError(cause)
    }
  } finally {
    pending.value = false
  }
}

function pollLogin(signal: AbortSignal, expiresAt: number) {
  pollTimer = setTimeout(async () => {
    if (signal.aborted) return
    if (Date.now() >= expiresAt) {
      dialog.value?.close()
      error.value = '二维码已过期，请重新发起扫码。'
      return
    }
    try {
      const response = await apiClient.get<APIEnvelope<{ connected: boolean; challenge?: string }>>(`${endpoint}/login`, { signal })
      if (response.data.data.connected) {
        connected.value = true
        dialog.value?.close()
        await loadPublishers()
        return
      }
      const nextChallenge = response.data.data.challenge ?? ''
      if (nextChallenge === 'COOKIE_INVALID') {
        dialog.value?.close()
        error.value = '微信授权未能保存，请重新扫码。'
        return
      }
      challenge.value = nextChallenge
      if (nextChallenge === 'OTP_EXPIRED') return
      pollLogin(signal, expiresAt)
    } catch (cause) {
      if (!signal.aborted) {
        dialog.value?.close()
        error.value = formatAPIError(cause)
      }
    }
  }, 3000)
}

async function submitOTP() {
  const signal = loginRequest?.signal
  if (!signal || signal.aborted || submittingOTP.value || challenge.value === 'OTP_CHECKING') return
  submittingOTP.value = true
  otpError.value = ''
  try {
    await apiClient.post(`${endpoint}/login/otp`, { otp: otp.value }, { signal })
    challenge.value = 'OTP_CHECKING'
    otp.value = ''
  } catch (cause) {
    if (!signal.aborted) otpError.value = formatAPIError(cause)
  } finally {
    submittingOTP.value = false
  }
}

async function loadPublishers() {
  if (pending.value) return
  pending.value = true
  error.value = ''
  try {
    const response = await apiClient.get<APIEnvelope<Publisher[]>>(`${endpoint}/publishers`, { signal: lifecycle.signal, timeout: 38000 })
    publishers.value = response.data.data
    currentPublisher.value = null
    articles.value = null
    subscription.value = null
  } catch (cause) {
    if (!lifecycle.signal.aborted) error.value = formatAPIError(cause)
  } finally {
    pending.value = false
  }
}

async function loadArticles(publisher: Publisher) {
  if (pending.value) return
  pending.value = true
  error.value = ''
  currentPublisher.value = publisher
  articles.value = null
  subscription.value = null
  try {
    const response = await apiClient.post<APIEnvelope<Article[]>>(`${endpoint}/publishers/${encodeURIComponent(publisher.book_id)}/articles`, {}, { signal: lifecycle.signal, timeout: 38000 })
    articles.value = response.data.data
  } catch (cause) {
    if (!lifecycle.signal.aborted) error.value = formatAPIError(cause)
  } finally {
    pending.value = false
  }
}

async function subscribePublisher(publisher: Publisher) {
  if (pending.value) return
  pending.value = true
  error.value = ''
  try {
    const response = await apiClient.post<APIEnvelope<{ source_id: number; item_count: number }>>(`${endpoint}/publishers/${encodeURIComponent(publisher.book_id)}/subscribe`, {}, { signal: lifecycle.signal, timeout: 75000 })
    subscription.value = { id: response.data.data.source_id, name: publisher.title, itemCount: response.data.data.item_count }
    emit('subscribed')
  } catch (cause) {
    if (!lifecycle.signal.aborted) error.value = formatAPIError(cause)
  } finally {
    pending.value = false
  }
}
</script>

<template>
  <section v-if="available" class="sources-panel wechat-rss integration-card" aria-label="微信公众号">
    <div class="integration-card__header">
      <div class="integration-card__copy">
        <div class="integration-card__title-row">
          <h2>微信公众号</h2>
          <span class="source-badge" :class="{ 'source-badge--ok': connected }">{{ connected ? '已连接' : '未连接' }}</span>
        </div>
        <p>{{ connected ? '选择公众号，将文章加入订阅信息流。' : '使用微信扫码授权，选择需要订阅的公众号。' }}</p>
      </div>
      <div class="integration-card__actions">
        <button class="sources-button" :class="{ 'sources-button--active': !connected }" type="button" :disabled="pending" @click="openLogin">
          {{ connected ? '重新扫码' : '微信扫码登录' }}
        </button>
        <button v-if="connected" class="sources-button sources-button--active" type="button" :disabled="pending" @click="loadPublishers">
          查看公众号
        </button>
      </div>
    </div>
    <p v-if="error" role="alert" class="settings-inline-alert settings-inline-alert--error">{{ error }}</p>
    <p v-if="pending" role="status" class="sources-import-meta">正在读取微信公众号数据。</p>
    <p v-if="publishers?.length === 0" class="sources-import-meta">微信读书书架中没有公众号。</p>
    <ul v-else-if="publishers?.length" class="wechat-rss__list">
      <li v-for="publisher in publishers" :key="publisher.book_id">
        <button class="sources-button" type="button" :disabled="pending" @click="loadArticles(publisher)">
          {{ publisher.title }}
        </button>
      </li>
    </ul>
    <div v-if="currentPublisher && articles" class="wechat-rss__articles">
      <h3>{{ currentPublisher.title }}</h3>
      <button v-if="subscription" class="sources-button sources-button--active" type="button" @click="emit('openSource', { id: subscription.id, name: subscription.name, kind: 'subscriptions' })">查看订阅信息流</button>
      <button v-else class="sources-button sources-button--active" type="button" :disabled="pending" @click="subscribePublisher(currentPublisher)">加入订阅信息流</button>
      <p v-if="subscription" role="status" class="sources-import-meta">已加入订阅信息流，本次取得 {{ subscription.itemCount }} 篇文章。</p>
      <p v-if="articles.length === 0" class="sources-import-meta">当前未返回可阅读的文章。</p>
      <ul v-else class="wechat-rss__list">
        <li v-for="article in articles" :key="article.url">
          <a :href="article.url" target="_blank" rel="noopener noreferrer">{{ article.title }}</a>
        </li>
      </ul>
    </div>

    <dialog ref="dialog" class="wechat-rss__dialog" aria-labelledby="wechat-rss-login" @close="closeLogin" @click="closeBackdrop">
      <div class="wechat-rss__dialog-card">
        <header class="wechat-rss__dialog-head">
          <h2 id="wechat-rss-login">微信读书扫码授权</h2>
          <button type="button" class="wechat-rss__dialog-close" aria-label="关闭" title="关闭" @click="dialog?.close()">
            <X aria-hidden="true" />
          </button>
        </header>
        <p v-if="!challenge" role="status" class="wechat-rss__dialog-note">{{ qrCode ? '用微信扫一扫，确认后会自动显示公众号。' : '正在获取微信授权二维码…' }}</p>
        <div v-if="qrCode && !challenge" class="wechat-rss__qr-wrap">
          <img :src="qrCode" alt="微信读书授权二维码" width="224" height="224" />
        </div>
        <p v-if="challenge === 'OTP_EXPIRED'" role="alert" class="settings-inline-alert settings-inline-alert--error">验证码已过期，请关闭后重新扫码。</p>
        <form v-else-if="challenge" method="post" :action="`${endpoint}/login/otp`" class="wechat-rss__otp" @submit.prevent="submitOTP">
          <label for="wechat-rss-otp">输入微信显示的验证码</label>
          <input id="wechat-rss-otp" v-model="otp" class="sources-input" name="otp" type="text" inputmode="numeric" autocomplete="one-time-code" enterkeyhint="done" pattern="[0-9]{4,8}" maxlength="8" required />
          <p v-if="otpError || challenge === 'OTP_NOT_MATCH'" role="alert" class="settings-inline-alert settings-inline-alert--error">{{ otpError || '验证码错误，请重新输入。' }}</p>
          <p v-if="challenge === 'OTP_CHECKING'" role="status" class="sources-import-meta">正在验证…</p>
          <button class="sources-button sources-button--active" type="submit" :disabled="submittingOTP || challenge === 'OTP_CHECKING'">提交验证码</button>
        </form>
        <form method="dialog" class="wechat-rss__dialog-foot">
          <button class="sources-button" type="submit" autofocus>关闭</button>
        </form>
      </div>
    </dialog>
  </section>
</template>

<style scoped>
.wechat-rss__list {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  padding: 0;
  list-style: none;
}

.wechat-rss__articles {
  display: grid;
  gap: 10px;
}

.wechat-rss__articles h3 {
  margin: 0;
  font-size: 14px;
  color: var(--mf-text);
}

.wechat-rss__articles .wechat-rss__list {
  display: grid;
  overflow-wrap: anywhere;
}

.wechat-rss__articles a {
  color: var(--mf-text);
  text-underline-offset: 0.2em;
}

.wechat-rss__dialog {
  position: fixed;
  inset: 0;
  box-sizing: border-box;
  width: 100%;
  height: 100%;
  max-width: none;
  max-height: none;
  margin: 0;
  padding: 16px;
  border: 0;
  background: transparent;
  color: var(--mf-text);
  overflow: auto;
}

.wechat-rss__dialog[open] {
  display: grid;
  place-items: center;
}

.wechat-rss__dialog:modal {
  overscroll-behavior: contain;
}

.wechat-rss__dialog::backdrop {
  overflow: hidden;
  overscroll-behavior: contain;
  background: rgb(0 0 0 / 44%);
}

.wechat-rss__dialog-card {
  box-sizing: border-box;
  display: grid;
  gap: 12px;
  width: min(380px, calc(100vw - 32px));
  padding: 18px 20px;
  border: 1px solid var(--mf-border);
  border-radius: 18px;
  background: var(--mf-surface);
  box-shadow: var(--mf-panel-shadow);
}

.wechat-rss__dialog-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.wechat-rss__dialog-head h2 {
  margin: 0;
  font-size: 15px;
  font-weight: 700;
}

.wechat-rss__dialog-close {
  display: grid;
  place-items: center;
  width: 32px;
  height: 32px;
  padding: 0;
  border: 0;
  border-radius: 50%;
  background: transparent;
  color: var(--mf-text-muted);
  cursor: pointer;
}

.wechat-rss__dialog-close:hover {
  background: var(--mf-surface-muted);
  color: var(--mf-text);
}

.wechat-rss__dialog-close svg {
  width: 16px;
  height: 16px;
}

.wechat-rss__dialog-note {
  margin: 0;
  color: var(--mf-text-muted);
  font-size: 13px;
  line-height: 1.5;
}

.wechat-rss__qr-wrap {
  display: grid;
  place-items: center;
  width: fit-content;
  margin: 4px auto;
  padding: 12px;
  border: 1px solid var(--mf-border);
  border-radius: 14px;
  background: #ffffff;
}

.wechat-rss__qr-wrap img {
  display: block;
  max-width: 100%;
  height: auto;
  border-radius: 8px;
}

.wechat-rss__dialog-foot {
  display: flex;
  justify-content: flex-end;
  margin-top: 4px;
}

.wechat-rss__dialog .wechat-rss__otp {
  display: grid;
  gap: 8px;
  justify-content: stretch;
}

.wechat-rss__otp input {
  width: 100%;
  min-height: 44px;
  font-size: 16px;
}

@media (max-width: 799px) {
  .wechat-rss__dialog {
    padding: 0;
  }

  .wechat-rss__dialog[open] {
    place-items: end stretch;
  }

  .wechat-rss__dialog-card {
    width: 100%;
    padding: 18px 18px calc(18px + var(--mf-safe-bottom, 0px));
    border-radius: 18px 18px 0 0;
    border-bottom: 0;
  }
}
</style>
