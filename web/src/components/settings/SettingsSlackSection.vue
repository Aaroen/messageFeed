<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  bindSlackAccount,
  deleteSlackSettings,
  disableAuthBinding,
  getSlackSettings,
  listUsers,
  saveSlackSettings,
  testSlackSettings,
  type AdminUser,
  type CurrentAuth,
  type SlackSettingsStatus,
} from '@/api/auth'
import { formatAPIError } from '@/api/client'

const props = defineProps<{
  authStatus: CurrentAuth | null
  isOwner: boolean
}>()

const emit = defineEmits<{
  updated: []
  error: [message: string]
}>()

const botTokenScopes = [
  'files:read',
  'files:write',
  'chat:write',
  'im:history',
  'app_mentions:read',
  'channels:read',
  'channels:history',
  'reactions:write',
]
const appTokenScopes = ['connections:write']

const users = ref<AdminUser[]>([])
const slackSettings = ref<SlackSettingsStatus | null>(null)
const slackSettingsLoading = ref(false)
const slackSettingsSaving = ref(false)
const slackTesting = ref(false)
const slackDeleting = ref(false)
const slackBotToken = ref('')
const slackAppToken = ref('')
const slackDefaultChannel = ref('')
const slackEnabled = ref(true)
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
const hasUserCredentials = computed(() => Boolean(slackSettings.value?.configured && slackSettings.value.source === 'user'))
const tokensRequired = computed(() => !hasUserCredentials.value)
const slackStatusLabel = computed(() => {
  if (slackSettingsLoading.value && !slackSettings.value) return '正在读取配置'
  const settings = slackSettings.value
  if (!settings?.configured) return '尚未配置'
  const source = settings.source === 'environment' ? '环境变量' : '个人配置'
  const state = settings.enabled ? '已启用' : '已停用'
  return `${source} · ${state} · 工作区 ${settings.team_id || '未知'}`
})

function applyStatus(next: SlackSettingsStatus) {
  slackSettings.value = next
  slackEnabled.value = next.enabled
  slackDefaultChannel.value = next.default_channel_id ?? ''
  slackBotToken.value = ''
  slackAppToken.value = ''
}

async function refresh() {
  slackSettingsLoading.value = true
  slackSettingsError.value = ''
  try {
    applyStatus(await getSlackSettings())
    if (props.isOwner) {
      slackBindingUser.value ??= props.authStatus?.user?.id ?? null
      users.value = await listUsers()
    }
  } catch (error) {
    slackSettingsError.value = formatAPIError(error)
  } finally {
    slackSettingsLoading.value = false
  }
}

async function updateSlackConnection() {
  if (slackSettingsSaving.value) return
  slackSettingsError.value = ''
  slackSettingsMessage.value = ''
  if (tokensRequired.value && (!slackBotToken.value || !slackAppToken.value)) {
    slackSettingsError.value = '请填写有效的 Bot Token 和 App Token'
    return
  }
  slackSettingsSaving.value = true
  try {
    const saved = await saveSlackSettings({
      bot_token: slackBotToken.value,
      app_token: slackAppToken.value,
      default_channel_id: slackDefaultChannel.value,
      enabled: slackEnabled.value,
    })
    applyStatus(saved)
    slackSettingsMessage.value = 'Slack 配置已保存。'
    emit('updated')
  } catch (error) {
    slackSettingsError.value = formatAPIError(error)
  } finally {
    slackSettingsSaving.value = false
  }
}

async function testSlackConnection() {
  if (slackTesting.value) return
  slackSettingsError.value = ''
  slackSettingsMessage.value = ''
  slackTesting.value = true
  try {
    const status = await testSlackSettings()
    applyStatus(status)
    slackSettingsMessage.value = `连接测试成功，工作区 ${status.team_id || '未知'}。`
  } catch (error) {
    slackSettingsError.value = formatAPIError(error)
  } finally {
    slackTesting.value = false
  }
}

async function resetSlackConnection() {
  if (slackDeleting.value) return
  slackSettingsError.value = ''
  slackSettingsMessage.value = ''
  slackDeleting.value = true
  try {
    const status = await deleteSlackSettings()
    applyStatus(status)
    slackSettingsMessage.value = '个人 Slack 配置已删除。'
    emit('updated')
  } catch (error) {
    slackSettingsError.value = formatAPIError(error)
  } finally {
    slackDeleting.value = false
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
    <section class="settings-panel">
      <div class="settings-panel__header">
        <div>
          <h2 id="slack-connection-heading" class="settings-panel__title">Slack 应用连接</h2>
          <div class="settings-panel__meta" role="status">{{ slackStatusLabel }}</div>
        </div>
      </div>
      <form v-if="slackSettings?.can_save" class="settings-form-grid" method="put" action="/api/v1/settings/slack" aria-labelledby="slack-connection-heading" @submit.prevent="updateSlackConnection">
        <p id="slack-token-help" class="settings-panel__meta">每位登录用户可以配置自己的 Slack 应用凭据。凭据使用服务端加密保存，页面只显示掩码与配置状态，永不返回明文。</p>
        <dl v-if="slackSettings?.configured" class="settings-description-list">
          <div>
            <dt>Bot Token</dt>
            <dd>{{ slackSettings.bot_token_masked || '已配置（掩码不可用）' }}</dd>
          </div>
          <div>
            <dt>App Token</dt>
            <dd>{{ slackSettings.app_token_masked || '已配置（掩码不可用）' }}</dd>
          </div>
          <div>
            <dt>配置来源</dt>
            <dd>{{ slackSettings.source === 'environment' ? '环境变量（仅所有者）' : '个人配置' }}</dd>
          </div>
        </dl>
        <label class="settings-field" for="slack-bot-token">
          <span>Bot Token{{ tokensRequired ? '（必填）' : '' }}</span>
          <input id="slack-bot-token" v-model.trim="slackBotToken" class="settings-input" name="bot_token" type="password" autocomplete="new-password" :required="tokensRequired" pattern="xoxb-.+" maxlength="512" />
          <span class="settings-panel__meta">以 xoxb- 开头。{{ tokensRequired ? '需要授予下方 Bot Token Scopes 并安装到工作区。' : '留空则保留已保存的 Bot Token。' }}</span>
        </label>
        <label class="settings-field" for="slack-app-token">
          <span>App Token{{ tokensRequired ? '（必填）' : '' }}</span>
          <input id="slack-app-token" v-model.trim="slackAppToken" class="settings-input" name="app_token" type="password" autocomplete="new-password" :required="tokensRequired" pattern="xapp-.+" maxlength="512" />
          <span class="settings-panel__meta">以 xapp- 开头，需要 App-Level Token Scope connections:write。{{ tokensRequired ? '' : '留空则保留已保存的 App Token。' }}</span>
        </label>
        <label class="settings-field" for="slack-default-channel">
          <span>默认频道 ID</span>
          <input id="slack-default-channel" v-model.trim="slackDefaultChannel" class="settings-input" name="default_channel_id" type="text" autocomplete="off" autocapitalize="none" spellcheck="false" placeholder="C0123456789" maxlength="64" />
          <span class="settings-panel__meta">未指定目标频道时使用的默认推送频道 ID，可留空。</span>
        </label>
        <div class="settings-switch-list">
          <div class="settings-switch-item">
            <div class="settings-switch-item__copy">
              <strong>启用 Slack 通道</strong>
              <span>停用后当前用户不再发送 Slack 消息与推送</span>
            </div>
            <label class="settings-switch">
              <input id="slack-enabled" v-model="slackEnabled" type="checkbox" aria-label="启用 Slack 通道" />
              <span />
            </label>
          </div>
        </div>
        <div class="settings-binding-row__actions">
          <button class="settings-action-button settings-action-button--primary" type="submit" :disabled="slackSettingsSaving">{{ slackSettingsSaving ? '正在验证' : '保存配置' }}</button>
          <button class="settings-action-button" type="button" data-testid="slack-test-connection" :disabled="slackTesting || slackSettingsSaving || !slackSettings?.configured" @click="testSlackConnection">{{ slackTesting ? '正在测试' : '测试连接' }}</button>
          <button class="settings-action-button settings-action-button--danger" type="button" data-testid="slack-delete-settings" :disabled="slackDeleting || slackSettingsSaving || slackSettings?.source !== 'user'" @click="resetSlackConnection">{{ slackDeleting ? '正在删除' : '删除个人配置' }}</button>
        </div>
      </form>
      <p v-else-if="slackSettings" class="settings-panel__meta">服务端尚未配置加密密钥，网页保存暂不可用。</p>
      <div v-if="slackSettingsError" class="settings-inline-alert settings-inline-alert--error" role="alert">{{ slackSettingsError }}</div>
      <div v-if="slackSettingsMessage" class="settings-inline-alert settings-inline-alert--success" role="status">{{ slackSettingsMessage }}</div>
    </section>

    <section class="settings-panel" aria-labelledby="slack-scopes-heading">
      <div class="settings-panel__header">
        <div>
          <h2 id="slack-scopes-heading" class="settings-panel__title">Slack App OAuth Scope 清单</h2>
          <div class="settings-panel__meta">在 Slack App 后台 OAuth &amp; Permissions 页面配置以下权限</div>
        </div>
      </div>
      <dl class="settings-description-list">
        <div>
          <dt>Bot Token Scopes</dt>
          <dd>
            <code v-for="scope in botTokenScopes" :key="scope" class="slack-scope">{{ scope }}</code>
          </dd>
        </div>
        <div>
          <dt>App-Level Token Scope</dt>
          <dd>
            <code v-for="scope in appTokenScopes" :key="scope" class="slack-scope">{{ scope }}</code>
          </dd>
        </div>
      </dl>
      <div class="settings-inline-alert settings-inline-alert--warning" role="note">
        修改 Slack App 的权限后，必须在 Slack App 管理后台点击 <strong>Reinstall to Workspace</strong> 重新安装到工作区，新权限才会生效。
      </div>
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
        <div><button class="settings-action-button settings-action-button--primary" type="submit" :disabled="slackBindingSaving">{{ slackBindingSaving ? '正在绑定' : '绑定账号' }}</button></div>
      </form>
      <p v-else class="settings-panel__meta">保存 Slack 凭据后即可绑定成员。</p>
      <div v-if="slackBindingError" class="settings-inline-alert settings-inline-alert--error" role="alert">{{ slackBindingError }}</div>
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
          <button class="settings-action-button settings-action-button--danger" type="button" :disabled="bindingActionID === binding.id || binding.binding_status === 'disabled'" @click="disableBinding(binding.id)">禁用绑定</button>
        </div>
      </div>
      <p v-else class="settings-panel__meta">当前账号没有 Slack 绑定。{{ isOwner ? '' : '请联系 messageFeed 所有者绑定。' }}</p>
    </section>
  </div>
</template>

<style scoped>
.slack-scope {
  display: inline-block;
  margin: 0 0.4rem 0.4rem 0;
  padding: 0.16rem 0.5rem;
  border: 1px solid var(--mf-border);
  border-radius: 6px;
  background: var(--mf-page);
  color: var(--mf-text);
  font-family: var(--mf-font-mono);
  font-size: 0.84em;
}
</style>
