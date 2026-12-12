<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { X, Trash2, Plus } from '@lucide/vue'
import { getUserProfile, updateUserProfile, type UserProfile } from '@/api/auth'
import { createAgentMemory, deleteAgentMemory, listAgentMemories, type AgentMemoryBlock } from '@/api/agent'
import { formatAPIError } from '@/api/client'

const open = defineModel<boolean>('open', { default: false })

const loading = ref(false)
const saving = ref(false)
const error = ref('')
const notice = ref('')
const profile = ref<UserProfile | null>(null)
const agentNotes = ref('')
const replyStyle = ref('')

const memories = ref<AgentMemoryBlock[]>([])
const memoriesLoading = ref(false)
const newMemoryContent = ref('')
const newMemoryTitle = ref('')
const newMemoryImportance = ref(60)
const creatingMemory = ref(false)

const replyStyles = [
  { value: 'plain_text_short', label: '简洁纯文本' },
  { value: 'plain_text_long', label: '详细纯文本' },
  { value: 'markdown', label: 'Markdown 结构化' },
]

async function loadProfile() {
  loading.value = true
  error.value = ''
  try {
    const result = await getUserProfile()
    profile.value = result
    agentNotes.value = result.agent_notes || ''
    replyStyle.value = result.reply_style || 'plain_text_short'
  } catch (cause) {
    error.value = formatAPIError(cause)
  } finally {
    loading.value = false
  }
}

async function loadMemories() {
  memoriesLoading.value = true
  error.value = ''
  try {
    memories.value = await listAgentMemories({ limit: 50 })
  } catch (cause) {
    error.value = formatAPIError(cause)
  } finally {
    memoriesLoading.value = false
  }
}

async function refresh() {
  await Promise.all([loadProfile(), loadMemories()])
}

async function savePersona() {
  if (!profile.value) return
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    const saved = await updateUserProfile({
      ...profile.value,
      agent_notes: agentNotes.value,
      reply_style: replyStyle.value,
    })
    profile.value = saved
    agentNotes.value = saved.agent_notes || ''
    replyStyle.value = saved.reply_style || 'plain_text_short'
    notice.value = '助理人格与回复偏好已保存，下一轮对话立即生效。'
  } catch (cause) {
    error.value = formatAPIError(cause)
  } finally {
    saving.value = false
  }
}

async function addMemory() {
  const content = newMemoryContent.value.trim()
  if (!content) {
    error.value = '请填写记忆内容'
    return
  }
  creatingMemory.value = true
  error.value = ''
  notice.value = ''
  try {
    await createAgentMemory({
      title: newMemoryTitle.value.trim() || undefined,
      content,
      importance: newMemoryImportance.value,
    })
    newMemoryContent.value = ''
    newMemoryTitle.value = ''
    await loadMemories()
    notice.value = '长期记忆已写入。'
  } catch (cause) {
    error.value = formatAPIError(cause)
  } finally {
    creatingMemory.value = false
  }
}

async function removeMemory(id: number) {
  error.value = ''
  notice.value = ''
  try {
    await deleteAgentMemory(id)
    await loadMemories()
    notice.value = '长期记忆已删除。'
  } catch (cause) {
    error.value = formatAPIError(cause)
  }
}

onMounted(() => {
  void refresh()
})

function close() {
  open.value = false
}
</script>

<template>
  <dialog class="assistant-settings-dialog" aria-label="助理设置" :open="open" @click.self="close" @close="open = false">
    <div class="assistant-settings-panel" role="document">
      <header class="assistant-settings-header">
        <div>
          <strong>助理设置</strong>
          <span>人格、回复偏好与长期记忆</span>
        </div>
        <button type="button" class="assistant-settings-close" aria-label="关闭设置" title="关闭设置" @click="close">
          <X aria-hidden="true" />
        </button>
      </header>

      <div class="assistant-settings-body">
        <p v-if="error" class="assistant-settings-error" role="alert">{{ error }}</p>
        <p v-if="notice" class="assistant-settings-notice" role="status">{{ notice }}</p>

        <section class="assistant-settings-section">
          <h3>人格与对话偏好</h3>
          <p class="assistant-settings-hint">这里的内容会作为用户上下文注入助理的系统提示词，对后续每一轮对话生效。</p>
          <label class="assistant-settings-field">
            <span>人设与自定义指令</span>
            <textarea v-model="agentNotes" rows="6" placeholder="例如：你是我的技术情报助理，回答时先给结论，再给依据，不要用客套话。" :disabled="loading" />
          </label>
          <label class="assistant-settings-field">
            <span>回复风格</span>
            <select v-model="replyStyle" :disabled="loading">
              <option v-for="style in replyStyles" :key="style.value" :value="style.value">{{ style.label }}</option>
            </select>
          </label>
          <button type="button" class="assistant-settings-primary" :disabled="saving || loading" @click="savePersona">
            {{ saving ? '保存中…' : '保存人格设置' }}
          </button>
        </section>

        <section class="assistant-settings-section">
          <h3>长期记忆</h3>
          <p class="assistant-settings-hint">助理在对话中会自动召回这里的条目，也可以手动维护。</p>
          <div class="assistant-settings-memory-form">
            <input v-model="newMemoryTitle" type="text" placeholder="标题（可选）" maxlength="120" />
            <textarea v-model="newMemoryContent" rows="3" placeholder="需要长期记住的事实、偏好或结论" />
            <div class="assistant-settings-memory-actions">
              <label class="assistant-settings-importance">
                <span>重要性 {{ newMemoryImportance }}</span>
                <input v-model.number="newMemoryImportance" type="range" min="0" max="100" step="10" />
              </label>
              <button type="button" class="assistant-settings-primary" :disabled="creatingMemory" @click="addMemory">
                <Plus aria-hidden="true" />
                {{ creatingMemory ? '写入中…' : '新增记忆' }}
              </button>
            </div>
          </div>
          <div class="assistant-settings-memories">
            <p v-if="memoriesLoading" class="assistant-settings-hint">正在读取记忆…</p>
            <p v-else-if="!memories.length" class="assistant-settings-hint">暂无长期记忆。</p>
            <article v-for="memory in memories" :key="memory.id" class="assistant-settings-memory">
              <div class="assistant-settings-memory-head">
                <strong>{{ memory.title }}</strong>
                <span>{{ memory.memory_kind }} · 重要性 {{ memory.importance }}</span>
                <button type="button" aria-label="删除该记忆" title="删除该记忆" @click="removeMemory(memory.id)">
                  <Trash2 aria-hidden="true" />
                </button>
              </div>
              <p>{{ memory.content }}</p>
            </article>
          </div>
        </section>
      </div>
    </div>
  </dialog>
</template>

<style scoped>
.assistant-settings-dialog { position: fixed; inset: 0; z-index: 60; width: 100%; height: 100%; max-width: none; max-height: none; margin: 0; padding: 0; border: 0; background: rgb(0 0 0 / 45%); color: var(--mf-text); display: grid; place-items: center; }
.assistant-settings-dialog:not([open]) { display: none; }
.assistant-settings-panel { width: min(620px, calc(100% - 32px)); max-height: min(84vh, 760px); display: flex; flex-direction: column; border: 1px solid var(--mf-border); border-radius: 14px; background: var(--mf-surface); box-shadow: 0 18px 48px rgb(0 0 0 / 40%); overflow: hidden; }
.assistant-settings-header { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 14px 18px; border-bottom: 1px solid var(--mf-border); }
.assistant-settings-header strong { display: block; font-size: 15px; font-weight: 650; }
.assistant-settings-header span { display: block; margin-top: 2px; font-size: 12px; color: var(--mf-text-muted); }
.assistant-settings-close { display: grid; place-items: center; width: 30px; height: 30px; border: 0; border-radius: 6px; background: transparent; color: var(--mf-text-muted); cursor: pointer; }
.assistant-settings-close:hover { background: var(--mf-surface-muted); color: var(--mf-text); }
.assistant-settings-body { flex: 1; min-height: 0; overflow-y: auto; padding: 16px 18px 20px; display: grid; gap: 22px; }
.assistant-settings-section { display: grid; gap: 10px; }
.assistant-settings-section h3 { margin: 0; font-size: 13px; font-weight: 650; letter-spacing: .2px; color: var(--mf-text); }
.assistant-settings-hint { margin: 0; font-size: 12px; line-height: 1.6; color: var(--mf-text-muted); }
.assistant-settings-field { display: grid; gap: 6px; font-size: 12px; color: var(--mf-text-muted); }
.assistant-settings-field textarea, .assistant-settings-field select, .assistant-settings-memory-form input[type='text'], .assistant-settings-memory-form textarea { width: 100%; padding: 9px 11px; border: 1px solid var(--mf-border); border-radius: 8px; background: var(--mf-surface-muted); color: var(--mf-text); font: inherit; font-size: 13px; line-height: 1.6; resize: vertical; }
.assistant-settings-field textarea:focus, .assistant-settings-field select:focus, .assistant-settings-memory-form input:focus, .assistant-settings-memory-form textarea:focus { outline: none; border-color: var(--mf-accent-border, var(--mf-primary)); }
.assistant-settings-primary { justify-self: start; display: inline-flex; align-items: center; gap: 6px; padding: 8px 14px; border: 0; border-radius: 8px; background: var(--mf-text); color: var(--mf-surface); font: inherit; font-size: 13px; font-weight: 600; cursor: pointer; }
.assistant-settings-primary:disabled { opacity: .5; cursor: default; }
.assistant-settings-primary svg { width: 14px; height: 14px; }
.assistant-settings-memory-form { display: grid; gap: 8px; padding: 12px; border: 1px solid var(--mf-border); border-radius: 10px; background: color-mix(in oklab, var(--mf-surface-muted) 65%, transparent); }
.assistant-settings-memory-actions { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; }
.assistant-settings-importance { display: inline-flex; align-items: center; gap: 8px; font-size: 12px; color: var(--mf-text-muted); }
.assistant-settings-importance input { width: 120px; }
.assistant-settings-memories { display: grid; gap: 8px; }
.assistant-settings-memory { padding: 10px 12px; border: 1px solid var(--mf-border); border-radius: 10px; background: var(--mf-surface-muted); }
.assistant-settings-memory-head { display: flex; align-items: center; gap: 8px; }
.assistant-settings-memory-head strong { flex: none; font-size: 13px; font-weight: 600; }
.assistant-settings-memory-head span { flex: 1; min-width: 0; font-size: 11.5px; color: var(--mf-text-muted); }
.assistant-settings-memory-head button { display: grid; place-items: center; width: 24px; height: 24px; border: 0; border-radius: 5px; background: transparent; color: #f85149; cursor: pointer; }
.assistant-settings-memory-head button:hover { background: rgba(248, 81, 73, 0.14); }
.assistant-settings-memory-head svg { width: 14px; height: 14px; }
.assistant-settings-memory p { margin: 6px 0 0; font-size: 12.5px; line-height: 1.7; color: var(--mf-text); white-space: pre-wrap; overflow-wrap: anywhere; }
.assistant-settings-error { margin: 0; padding: 9px 12px; border-radius: 8px; background: var(--mf-danger-bg); color: var(--mf-danger); font-size: 12.5px; }
.assistant-settings-notice { margin: 0; padding: 9px 12px; border-radius: 8px; background: var(--mf-success-bg); color: var(--mf-success); font-size: 12.5px; }
@media (max-width: 799px) { .assistant-settings-panel { width: 100%; max-height: 100%; height: 100%; border-radius: 0; } }
</style>
