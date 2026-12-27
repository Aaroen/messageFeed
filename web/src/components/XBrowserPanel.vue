<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, useId } from 'vue'
import { AxiosError } from 'axios'
import { apiClient, formatAPIError } from '@/api/client'

const endpoint = '/api/v1/community/x'
type Envelope<Value> = { data: Value }
type Subscription = { source: { id: number; name: string }; item_count: number }
type Connection = { connected: boolean; mode: 'lightweight' | string; handle?: string }

const emit = defineEmits<{
  subscribed: []
  openSource: [source: { id: number; name: string; kind: 'subscriptions' }]
}>()
defineProps<{ followingSubscribed: boolean }>()

const available = ref(false)
const connected = ref(false)
const handle = ref('')
const credentialsOpen = ref(false)
const credentialPending = ref(false)
const credentialID = useId()
const error = ref('')
const pending = ref(false)
const account = ref('')
const subscription = ref<Subscription | null>(null)
const displayStatus = computed(() =>
  connected.value
    ? (handle.value ? `已连接 @${handle.value}。` : '已连接 X。')
    : '连接 X 账号后可以订阅关注动态和指定账号。',
)
const lifecycle = new AbortController()

function applyStatus(status: Connection) {
  connected.value = status.connected
  handle.value = status.handle || ''
}

async function readStatus(signal: AbortSignal) {
  const response = await apiClient.get<Envelope<Connection>>(endpoint, { signal, timeout: 43000 })
  applyStatus(response.data.data)
  return connected.value
}

async function saveCredentials(event: SubmitEvent) {
  const form = event.currentTarget as HTMLFormElement
  if (credentialPending.value) return
  const fields = new FormData(form)
  credentialPending.value = true
  error.value = ''
  try {
    const response = await apiClient.post<Envelope<Connection>>(`${endpoint}/credentials`, {
      auth_token: String(fields.get('auth_token') || '').trim(),
      ct0: String(fields.get('ct0') || '').trim(),
    }, { signal: lifecycle.signal, timeout: 43000 })
    applyStatus(response.data.data)
    credentialsOpen.value = false
  } catch (cause) {
    if (!lifecycle.signal.aborted) error.value = formatAPIError(cause)
  } finally {
    form.reset()
    credentialPending.value = false
  }
}

async function subscribe(name: string) {
  if (pending.value) return
  error.value = ''
  subscription.value = null
  pending.value = true
  try {
    const response = await apiClient.post<Envelope<Subscription>>(`${endpoint}/subscribe`, { account: name }, {
      signal: lifecycle.signal, timeout: 43000,
    })
    subscription.value = response.data.data
    if (name) account.value = ''
  } catch (cause) {
    if (lifecycle.signal.aborted) return
    if (cause instanceof AxiosError && cause.response?.status === 422) connected.value = false
    error.value = formatAPIError(cause)
  } finally {
    pending.value = false
    if (!lifecycle.signal.aborted) emit('subscribed')
  }
}

onMounted(async () => {
  try {
    await readStatus(lifecycle.signal)
    available.value = true
  } catch (cause) {
    if (lifecycle.signal.aborted || (cause instanceof AxiosError && [401, 404].includes(cause.response?.status ?? 0))) return
    available.value = true
    error.value = formatAPIError(cause)
  }
})

onUnmounted(() => {
  lifecycle.abort()
})
</script>

<template>
  <section v-if="available || error" class="sources-panel x-browser integration-card" aria-label="X">
    <div class="integration-card__header">
      <div class="integration-card__copy">
        <div class="integration-card__title-row">
          <h2>X</h2>
          <span class="source-badge" :class="{ 'source-badge--ok': connected }">{{ connected ? '已连接' : '未连接' }}</span>
        </div>
        <p role="status">{{ displayStatus }}</p>
      </div>
      <div class="integration-card__actions">
        <button
          v-if="available"
          class="sources-button"
          type="button"
          :aria-expanded="credentialsOpen"
          :aria-controls="credentialID"
          :disabled="credentialPending"
          @click="credentialsOpen = !credentialsOpen"
        >
          {{ connected ? '更换 X 凭据' : '配置 X 凭据' }}
        </button>
        <button v-if="connected" class="sources-button" type="button" :disabled="pending" @click="subscribe('')">
          {{ followingSubscribed ? '刷新关注动态' : '订阅关注动态' }}
        </button>
      </div>
    </div>
    <form
      v-if="credentialsOpen"
      :id="credentialID"
      class="x-browser__credentials"
      :action="`${endpoint}/credentials`"
      method="post"
      :aria-labelledby="`${credentialID}-title`"
      :aria-describedby="`${credentialID}-help`"
      @submit.prevent="saveCredentials"
    >
      <strong :id="`${credentialID}-title`">轻量 X Cookie 凭据</strong>
      <p :id="`${credentialID}-help`">仅在服务器内存中校验并加密保存 Cookie；请填写已登录 x.com 后的 auth_token 与 ct0。</p>
      <label :for="`${credentialID}-auth`">auth_token（必填）</label>
      <input :id="`${credentialID}-auth`" class="sources-input" type="password" name="auth_token" autocomplete="off" autocapitalize="none" spellcheck="false" maxlength="512" required />
      <label :for="`${credentialID}-ct0`">ct0（必填）</label>
      <input :id="`${credentialID}-ct0`" class="sources-input" type="password" name="ct0" autocomplete="off" autocapitalize="none" spellcheck="false" maxlength="512" required />
      <button class="sources-button sources-button--active" type="submit" :disabled="credentialPending">{{ credentialPending ? '正在验证…' : '验证并保存' }}</button>
    </form>
    <form v-if="connected" class="x-browser__row" @submit.prevent="subscribe(account)">
      <input v-model.trim="account" class="sources-input" aria-label="X 用户名或列表 ID" placeholder="@用户名 或 list:列表ID" maxlength="29" autocapitalize="none" :spellcheck="false" required />
      <button class="sources-button sources-button--active" type="submit" :disabled="pending">添加订阅</button>
    </form>
    <p v-if="error" class="settings-inline-alert settings-inline-alert--error x-browser__wide" role="alert">{{ error }}</p>
    <p v-if="pending" class="x-browser__wide" role="status">正在同步推文…</p>
    <div v-if="subscription" class="x-browser__row" role="status">
      <span>{{ subscription.source.name }}已同步 {{ subscription.item_count }} 条推文</span>
      <button class="sources-button" type="button" @click="emit('openSource', { ...subscription.source, kind: 'subscriptions' })">查看订阅</button>
    </div>
  </section>
</template>

<style scoped>
.x-browser__row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  width: 100%;
}

.x-browser__row input {
  flex: 1 1 200px;
  min-width: 0;
  font-size: max(16px, 1em);
}

.x-browser__credentials {
  display: grid;
  gap: 8px;
  width: 100%;
}

.x-browser__credentials input {
  min-width: 0;
  min-height: 48px;
  font-size: max(1rem, 1em);
}

.x-browser__credentials button {
  justify-self: start;
}

.x-browser__wide {
  flex-basis: 100%;
}

.x-browser__row p:empty {
  margin: 0;
}
</style>
