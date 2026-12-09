<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { bindSlackAccount, disableAuthBinding, getSlackSettings, listUsers, saveSlackSettings, type AdminUser, type CurrentAuth, type SlackSettingsStatus } from '@/api/auth'
import { formatAPIError } from '@/api/client'

const props = defineProps<{
  authStatus: CurrentAuth | null
  isOwner: boolean
}>()

const emit = defineEmits<{
  updated: []
  error: [message: string]
}>()

const users = ref<AdminUser[]>([])
const slackSettings = ref<SlackSettingsStatus | null>(null)
const slackSettingsLoading = ref(false)
const slackSettingsSaving = ref(false)
const slackBotToken = ref('')
const slackAppToken = ref('')
const slackSettingsError = ref('')
const slackSettingsMessage = ref('')
const slackBindingUser = ref<number | null>(null)
const slackMemberID = ref('')
const slackBindingSaving = ref(false)
const slackBindingError = ref('')
const slackBindingMessage = ref('')
const bindingActionID = ref<number | null>(null)

const slackBindings = computed(() => props.authStatus?.bindings.filter((binding) => binding.provider === 'slack') ?? [])
const activeSlackUsers = computed(() => users.value.filter((user) => user.status === 'active'))

async function refresh() {
  if (!props.isOwner) return
  slackBindingUser.value ??= props.authStatus?.user?.id ?? null
  slackSettingsLoading.value = true
  slackSettingsError.value = ''
  try {
    const [settings, userList] = await Promise.all([getSlackSettings(), listUsers()])
    slackSettings.value = settings
    users.value = userList
  } catch (error) {
    slackSettingsError.value = formatAPIError(error)
  } finally {
    slackSettingsLoading.value = false
  }
}

async function updateSlackConnection() {
  if (slackSettingsSaving.value) return
  slackSettingsSaving.value = true
  slackSettingsError.value = ''
  slackSettingsMessage.value = ''
  try {
    slackSettings.value = await saveSlackSettings({ bot_token: slackBotToken.value, app_token: slackAppToken.value })
    slackBotToken.value = ''
    slackAppToken.value = ''
    slackSettingsMessage.value = 'Slack 凭据已验证并保存，可以绑定账号。'
  } catch (error) {
    slackSettingsError.value = formatAPIError(error)
  } finally {
    slackSettingsSaving.value = false
  }
}

async function submitSlackBinding() {
  const settings = slackSettings.value
  const userID = slackBindingUser.value
  if (slackBindingSaving.value || !userID || !settings?.team_id || !settings.bot_user_id) return
  slackBindingSaving.value = true
  slackBindingError.value = ''
  slackBindingMessage.value = ''
  try {
    const result = await bindSlackAccount(userID, {
      team_id: settings.team_id,
      bot_user_id: settings.bot_user_id,
      slack_user_id: slackMemberID.value,
    })
    const user = activeSlackUsers.value.find((entry) => entry.id === userID)
    slackMemberID.value = ''
    slackBindingMessage.value = `Slack 成员 ${result.external_user_id} 已绑定到 ${user?.display_name || user?.username || userID}。`
    emit('updated')
  } catch (error) {
    slackBindingError.value = formatAPIError(error)
  } finally {
    slackBindingSaving.value = false
  }
}

async function disableBinding(id: number) {
  bindingActionID.value = id
  emit('error', '')
  try {
    await disableAuthBinding(id)
    emit('updated')
  } catch (error) {
    emit('error', formatAPIError(error))
  } finally {
    bindingActionID.value = null
  }
}

onMounted(() => { void refresh() })
defineExpose({ refresh })
</script>

<template>
  <div class="settings-section-stack slack-settings">
    <section v-if="isOwner" class="settings-panel">
      <div class="settings-panel__header">
        <div>
          <h2 id="slack-connection-heading" class="settings-panel__title">Slack 应用连接</h2>
          <div class="settings-panel__meta" role="status">
            {{ slackSettingsLoading ? '正在读取配置' : slackSettings?.configured ? `已配置 · 工作区 ${slackSettings.team_id}` : '尚未配置' }}
          </div>
        </div>
      </div>
      <form v-if="slackSettings?.can_save" class="settings-form-grid" method="post" action="/api/v1/admin/config/slack" aria-labelledby="slack-connection-heading" @submit.prevent="updateSlackConnection">
        <p id="slack-token-help" class="settings-panel__meta">先在 Slack 应用中开启 Socket Mode、订阅群聊提及和私聊事件，并安装到工作区。凭据加密保存，页面只显示配置状态。</p>
        <label class="settings-field" for="slack-bot-token">
          <span>Bot Token（必填）</span>
          <input id="slack-bot-token" v-model.trim="slackBotToken" class="settings-input" name="bot_token" type="password" autocomplete="new-password" required pattern="xoxb-.+" maxlength="512" />
          <span class="settings-panel__meta">以 xoxb- 开头，需要 chat:write 权限。</span>
        </label>
        <label class="settings-field" for="slack-app-token">
          <span>App Token（必填）</span>
          <input id="slack-app-token" v-model.trim="slackAppToken" class="settings-input" name="app_token" type="password" autocomplete="new-password" required pattern="xapp-.+" maxlength="512" />
          <span class="settings-panel__meta">以 xapp- 开头，需要 connections:write 权限。</span>
        </label>
        <div><button class="settings-action-button" type="submit" :disabled="slackSettingsSaving">{{ slackSettingsSaving ? '正在验证' : '验证并保存凭据' }}</button></div>
      </form>
      <p v-else-if="slackSettings" class="settings-panel__meta">服务端尚未配置加密密钥，网页保存暂不可用。</p>
      <div v-if="slackSettingsError" class="settings-inline-alert settings-inline-alert--warning" role="alert">{{ slackSettingsError }}</div>
      <div v-if="slackSettingsMessage" class="settings-inline-alert settings-inline-alert--success" role="status">{{ slackSettingsMessage }}</div>
    </section>

    <section v-if="isOwner" class="settings-panel">
      <div class="settings-panel__header"><h2 id="slack-binding-heading" class="settings-panel__title">绑定 Slack 成员</h2></div>
      <form v-if="slackSettings?.configured" class="settings-form-grid" method="post" :action="`/api/v1/admin/users/${slackBindingUser}/slack-binding`" aria-labelledby="slack-binding-heading" @submit.prevent="submitSlackBinding">
        <label class="settings-field" for="slack-binding-user">
          <span>messageFeed 账号（必填）</span>
          <select id="slack-binding-user" v-model="slackBindingUser" name="user_id" class="settings-input" required>
            <option :value="null" disabled>选择账号</option>
            <option v-for="user in activeSlackUsers" :key="user.id" :value="user.id">{{ user.display_name || user.username }} · {{ user.username }}</option>
          </select>
        </label>
        <label class="settings-field" for="slack-member-id">
          <span>Slack 成员 ID（必填）</span>
          <input id="slack-member-id" v-model.trim="slackMemberID" class="settings-input" name="slack_user_id" type="text" autocomplete="off" autocapitalize="none" spellcheck="false" pattern="[A-Z][A-Z0-9]{1,63}" maxlength="64" required aria-describedby="slack-member-help" />
          <span id="slack-member-help" class="settings-panel__meta">在 Slack 打开该成员的个人资料，从更多操作中复制成员 ID。</span>
        </label>
        <div><button class="settings-action-button" type="submit" :disabled="slackBindingSaving">{{ slackBindingSaving ? '正在绑定' : '绑定账号' }}</button></div>
      </form>
      <p v-else class="settings-panel__meta">保存 Slack 凭据后即可绑定成员。</p>
      <div v-if="slackBindingError" class="settings-inline-alert settings-inline-alert--warning" role="alert">{{ slackBindingError }}</div>
      <div v-if="slackBindingMessage" class="settings-inline-alert settings-inline-alert--success" role="status">{{ slackBindingMessage }}</div>
    </section>

    <section class="settings-panel">
      <div class="settings-panel__header"><h2 class="settings-panel__title">我的 Slack 绑定</h2></div>
      <div v-if="slackBindings.length" class="settings-bindings">
        <div v-for="binding in slackBindings" :key="binding.id" class="settings-binding-row">
          <div>
            <div class="settings-binding-row__title">{{ binding.external_user_id }}</div>
            <div class="settings-binding-row__meta">{{ binding.binding_status === 'active' ? '已绑定' : '已禁用' }}</div>
          </div>
          <button class="settings-action-button" type="button" :disabled="bindingActionID === binding.id || binding.binding_status === 'disabled'" @click="disableBinding(binding.id)">禁用绑定</button>
        </div>
      </div>
      <p v-else class="settings-panel__meta">当前账号没有 Slack 绑定。{{ isOwner ? '' : '请联系 messageFeed 所有者绑定。' }}</p>
    </section>
  </div>
</template>
