<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'

import { getCurrentAuth, login } from '@/api/auth'
import { formatAPIError } from '@/api/client'

const route = useRoute()
const router = useRouter()
const username = ref('')
const password = ref('')
const loading = ref(false)
const errorMessage = ref('')
const loginEnabled = ref(true)
let viewActive = true

const redirectPath = computed(() => {
  const value = route.query.redirect
  if (typeof value === 'string' && value.startsWith('/') && !value.startsWith('//')) {
    return value
  }
  return '/recommendations'
})

async function submitLogin() {
  const nextUsername = username.value.trim()
  if (!nextUsername && !password.value) {
    errorMessage.value = '请输入账号和密码'
    return
  }
  if (!nextUsername) {
    errorMessage.value = '请输入账号'
    return
  }
  if (!password.value) {
    errorMessage.value = '请输入密码'
    return
  }
  loading.value = true
  errorMessage.value = ''
  try {
    await login({ username: nextUsername, password: password.value })
    await router.replace(redirectPath.value)
  } catch (error) {
    errorMessage.value = formatAPIError(error)
  } finally {
    loading.value = false
  }
}

async function goRegister() {
  await router.push({ name: 'register', query: { redirect: redirectPath.value } })
}

onMounted(async () => {
  try {
    const auth = await getCurrentAuth()
    if (!viewActive) {
      return
    }
    loginEnabled.value = auth.login_enabled
    if (auth.authenticated) {
      await router.replace(redirectPath.value)
    }
  } catch (error) {
    if (!viewActive) {
      return
    }
    errorMessage.value = formatAPIError(error)
  }
})

onBeforeUnmount(() => {
  viewActive = false
})
</script>

<template>
  <section class="auth-page">
    <form class="settings-panel auth-panel" novalidate @submit.prevent="submitLogin">
      <div class="auth-brand">
        <div class="auth-brand__mark" aria-hidden="true">MF</div>
        <div>
          <div class="settings-panel__title">欢迎回来</div>
          <div class="settings-panel__meta">登录到 messageFeed 工作区</div>
        </div>
      </div>

      <div v-if="errorMessage" class="settings-inline-alert settings-inline-alert--error" role="alert">
        {{ errorMessage }}
      </div>

      <div v-if="!loginEnabled" class="settings-inline-alert settings-inline-alert--warning">
        本地密码登录尚未配置
      </div>

      <label class="settings-field">
        <span class="settings-field__label">账号<sup class="settings-required-mark" aria-hidden="true">*</sup></span>
        <input
          v-model="username"
          class="settings-input"
          type="text"
          autocomplete="username"
          placeholder="输入用户名"
          required
          aria-required="true"
        />
      </label>

      <label class="settings-field">
        <span class="settings-field__label">密码<sup class="settings-required-mark" aria-hidden="true">*</sup></span>
        <input
          v-model="password"
          class="settings-input"
          type="password"
          autocomplete="current-password"
          placeholder="输入密码"
          required
          aria-required="true"
        />
      </label>

      <button class="settings-action-button settings-action-button--primary auth-submit-button" type="submit" :disabled="loading || !loginEnabled">
        {{ loading ? '登录中…' : '登录' }}
      </button>

      <button class="settings-link-button" type="button" @click="goRegister">
        使用邀请码注册账号
      </button>
    </form>
  </section>
</template>

<style scoped>
.auth-brand {
  display: flex;
  align-items: center;
  gap: 12px;
  padding-bottom: 4px;
}

.auth-brand__mark {
  display: grid;
  flex: none;
  width: 40px;
  height: 40px;
  place-items: center;
  border-radius: 12px;
  background: var(--mf-accent);
  color: var(--mf-on-accent);
  font-size: 13px;
  font-weight: 800;
  letter-spacing: 0.02em;
}
</style>
