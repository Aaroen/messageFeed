<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'

import { getCurrentAuth, registerWithInvite } from '@/api/auth'
import { formatAPIError } from '@/api/client'

const route = useRoute()
const router = useRouter()
const inviteCode = ref('')
const username = ref('')
const displayName = ref('')
const email = ref('')
const password = ref('')
const loading = ref(false)
const registrationEnabled = ref(true)
const errorMessage = ref('')
let viewActive = true

const redirectPath = computed(() => {
  const value = route.query.redirect
  if (typeof value === 'string' && value.startsWith('/') && !value.startsWith('//')) {
    return value
  }
  return '/recommendations'
})

async function submitRegister() {
  const invite = inviteCode.value.trim()
  const nextUsername = username.value.trim()
  const nextPassword = password.value
  if (!invite) {
    errorMessage.value = '邀请码为必填项'
    return
  }
  if (!nextUsername) {
    errorMessage.value = '账号为必填项'
    return
  }
  if (!nextPassword) {
    errorMessage.value = '密码为必填项'
    return
  }
  if (nextPassword.length < 6) {
    errorMessage.value = '密码至少需要 6 位'
    return
  }
  loading.value = true
  errorMessage.value = ''
  try {
    await registerWithInvite({
      invite_code: invite,
      username: nextUsername,
      password: nextPassword,
      display_name: displayName.value.trim(),
      email: email.value.trim(),
    })
    await router.replace(redirectPath.value)
  } catch (error) {
    errorMessage.value = formatAPIError(error)
  } finally {
    loading.value = false
  }
}

async function goLogin() {
  await router.push({ name: 'login', query: { redirect: redirectPath.value } })
}

onMounted(async () => {
  try {
    const auth = await getCurrentAuth()
    if (!viewActive) {
      return
    }
    registrationEnabled.value = auth.registration_enabled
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
    <form class="settings-panel auth-panel" novalidate @submit.prevent="submitRegister">
      <div class="auth-brand">
        <div class="auth-brand__mark" aria-hidden="true">MF</div>
        <div>
          <div class="settings-panel__title">创建账号</div>
          <div class="settings-panel__meta">使用管理员生成的邀请码加入 messageFeed</div>
        </div>
      </div>

      <div v-if="errorMessage" class="settings-inline-alert settings-inline-alert--error" role="alert">
        {{ errorMessage }}
      </div>

      <div v-if="!registrationEnabled" class="settings-inline-alert settings-inline-alert--warning">
        注册入口尚未就绪
      </div>

      <label class="settings-field">
        <span class="settings-field__label">邀请码<sup class="settings-required-mark" aria-hidden="true">*</sup></span>
        <input
          v-model="inviteCode"
          class="settings-input"
          type="text"
          autocomplete="one-time-code"
          placeholder="粘贴邀请码"
          required
          aria-required="true"
        />
      </label>

      <label class="settings-field">
        <span class="settings-field__label">账号<sup class="settings-required-mark" aria-hidden="true">*</sup></span>
        <input
          v-model="username"
          class="settings-input"
          type="text"
          autocomplete="username"
          placeholder="设置登录用户名"
          required
          aria-required="true"
        />
      </label>

      <label class="settings-field">
        <span>显示名</span>
        <input v-model="displayName" class="settings-input" type="text" autocomplete="name" placeholder="可选" />
      </label>

      <label class="settings-field">
        <span>邮箱</span>
        <input v-model="email" class="settings-input" type="email" autocomplete="email" placeholder="可选" />
      </label>

      <label class="settings-field">
        <span class="settings-field__label">密码<sup class="settings-required-mark" aria-hidden="true">*</sup></span>
        <input
          v-model="password"
          class="settings-input"
          type="password"
          minlength="6"
          autocomplete="new-password"
          placeholder="至少 6 位字符"
          required
          aria-required="true"
        />
      </label>

      <button class="settings-action-button settings-action-button--primary auth-submit-button" type="submit" :disabled="loading || !registrationEnabled">
        {{ loading ? '注册中…' : '创建账号' }}
      </button>

      <button class="settings-link-button" type="button" @click="goLogin">
        已有账号，返回登录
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
