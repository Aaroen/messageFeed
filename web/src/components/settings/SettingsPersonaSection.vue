<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ArrowLeft, Heart, Plus, Search, Trash2 } from '@lucide/vue'
import { getUserProfile, updateUserProfile, type UserProfile } from '@/api/auth'
import { createAgentMemory, deleteAgentMemory, listAgentMemories, type AgentMemoryBlock } from '@/api/agent'
import { formatAPIError } from '@/api/client'

const emit = defineEmits<{ error: [message: string] }>()

type PersonaView = 'overview' | 'persona' | 'memory'

const view = ref<PersonaView>('overview')
const loading = ref(false)
const saving = ref(false)
const notice = ref('')

const profile = ref<UserProfile | null>(null)
const agentNotes = ref('')
const replyStyle = ref('plain_text_short')

const memories = ref<AgentMemoryBlock[]>([])
const memoriesLoading = ref(false)
const memoryQuery = ref('')
const newMemoryTitle = ref('')
const newMemoryContent = ref('')
const newMemoryImportance = ref(60)
const creatingMemory = ref(false)

const replyStyles = [
  { value: 'plain_text_short', label: '简洁纯文本' },
  { value: 'plain_text_long', label: '详细纯文本' },
  { value: 'markdown', label: 'Markdown 结构化' },
]

const personaUpdatedAt = computed(() => formatCardDate(profile.value?.updated_at))
const latestMemoryAt = computed(() => {
  let latest = ''
  for (const memory of memories.value) {
    const candidate = memory.updated_at || memory.created_at || ''
    if (candidate > latest) latest = candidate
  }
  return formatCardDate(latest)
})

function formatCardDate(value?: string) {
  if (!value) return '暂无记录'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return '暂无记录'
  const month = String(date.getMonth() + 1).padStart(2, '0')
  const day = String(date.getDate()).padStart(2, '0')
  const year = String(date.getFullYear()).slice(-2)
  return `${month}.${day}.${year}`
}

async function loadProfile() {
  loading.value = true
  emit('error', '')
  try {
    const result = await getUserProfile()
    profile.value = result
    agentNotes.value = result.agent_notes || ''
    replyStyle.value = result.reply_style || 'plain_text_short'
  } catch (cause) {
    emit('error', formatAPIError(cause))
  } finally {
    loading.value = false
  }
}

async function loadMemories() {
  memoriesLoading.value = true
  emit('error', '')
  try {
    memories.value = await listAgentMemories({ query: memoryQuery.value.trim() || undefined, limit: 50 })
  } catch (cause) {
    emit('error', formatAPIError(cause))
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
  notice.value = ''
  emit('error', '')
  try {
    const saved = await updateUserProfile({
      ...profile.value,
      agent_notes: agentNotes.value,
      reply_style: replyStyle.value,
    })
    profile.value = saved
    agentNotes.value = saved.agent_notes || ''
    replyStyle.value = saved.reply_style || 'plain_text_short'
    notice.value = '人设与回复风格已保存，下一轮对话立即生效。'
  } catch (cause) {
    emit('error', formatAPIError(cause))
  } finally {
    saving.value = false
  }
}

async function addMemory() {
  const content = newMemoryContent.value.trim()
  if (!content) {
    emit('error', '请填写记忆内容')
    return
  }
  creatingMemory.value = true
  notice.value = ''
  emit('error', '')
  try {
    await createAgentMemory({
      title: newMemoryTitle.value.trim() || undefined,
      content,
      importance: newMemoryImportance.value,
    })
    newMemoryTitle.value = ''
    newMemoryContent.value = ''
    await loadMemories()
    notice.value = '长期记忆已写入。'
  } catch (cause) {
    emit('error', formatAPIError(cause))
  } finally {
    creatingMemory.value = false
  }
}

async function removeMemory(id: number) {
  notice.value = ''
  emit('error', '')
  try {
    await deleteAgentMemory(id)
    await loadMemories()
    notice.value = '长期记忆已删除。'
  } catch (cause) {
    emit('error', formatAPIError(cause))
  }
}

function openView(next: PersonaView) {
  notice.value = ''
  view.value = next
}

function backToOverview() {
  notice.value = ''
  view.value = 'overview'
  void refresh()
}

onMounted(() => {
  void refresh()
})

defineExpose({ refresh })
</script>

<template>
  <section class="persona-section">
    <div v-if="notice" class="persona-notice" role="status">{{ notice }}</div>

    <div v-if="view === 'overview'" class="persona-cards">
      <button type="button" class="persona-card persona-card--persona" @click="openView('persona')">
        <span class="persona-card-glow" aria-hidden="true" />
        <span class="persona-card-noise" aria-hidden="true" />
        <span class="persona-card-content">
          <strong>人设</strong>
          <span class="persona-card-subtitle">系统人格与回复风格</span>
        </span>
        <span class="persona-card-footer">
          <span class="persona-card-date">{{ loading ? '读取中' : personaUpdatedAt }}</span>
          <Heart aria-hidden="true" />
        </span>
      </button>

      <button type="button" class="persona-card persona-card--memory" @click="openView('memory')">
        <span class="persona-card-glow" aria-hidden="true" />
        <span class="persona-card-noise" aria-hidden="true" />
        <span class="persona-card-content">
          <strong>记忆</strong>
          <span class="persona-card-subtitle">长期记忆 · {{ memoriesLoading ? '读取中' : `${memories.length} 条` }}</span>
        </span>
        <span class="persona-card-footer">
          <span class="persona-card-date">{{ memoriesLoading ? '读取中' : latestMemoryAt }}</span>
          <Heart aria-hidden="true" />
        </span>
      </button>
    </div>

    <div v-else-if="view === 'persona'" class="persona-detail">
      <button type="button" class="persona-back" @click="backToOverview">
        <ArrowLeft aria-hidden="true" />
        <span>返回</span>
      </button>
      <header class="persona-detail-head">
        <h2>人设</h2>
        <p>这里的内容会作为用户上下文注入助手系统提示词，对后续每一轮对话生效。</p>
      </header>
      <label class="persona-field">
        <span>人设与自定义指令</span>
        <textarea
          v-model="agentNotes"
          rows="8"
          placeholder="例如：你是我的技术情报助理，回答先给结论再给依据，不使用客套话。"
          :disabled="loading"
        />
      </label>
      <label class="persona-field persona-field--inline">
        <span>回复风格</span>
        <select v-model="replyStyle" :disabled="loading">
          <option v-for="style in replyStyles" :key="style.value" :value="style.value">{{ style.label }}</option>
        </select>
      </label>
      <div class="persona-detail-actions">
        <button type="button" class="persona-primary" :disabled="saving || loading" @click="savePersona">
          {{ saving ? '保存中…' : '保存人设' }}
        </button>
        <span class="persona-hint">最近更新：{{ personaUpdatedAt }}</span>
      </div>
    </div>

    <div v-else class="persona-detail">
      <button type="button" class="persona-back" @click="backToOverview">
        <ArrowLeft aria-hidden="true" />
        <span>返回</span>
      </button>
      <header class="persona-detail-head">
        <h2>记忆</h2>
        <p>助手在对话中会自动召回这些条目，也可以在这里手动维护。</p>
      </header>

      <div class="persona-search">
        <Search aria-hidden="true" />
        <input v-model="memoryQuery" type="search" placeholder="按关键词过滤记忆" @keydown.enter.prevent="loadMemories" />
        <button type="button" :disabled="memoriesLoading" @click="loadMemories">{{ memoriesLoading ? '检索中' : '检索' }}</button>
      </div>

      <div class="persona-memory-form">
        <input v-model="newMemoryTitle" type="text" maxlength="120" placeholder="标题（可选）" />
        <textarea v-model="newMemoryContent" rows="3" placeholder="需要长期记住的事实、偏好或结论" />
        <div class="persona-memory-form-actions">
          <label class="persona-importance">
            <span>重要性 {{ newMemoryImportance }}</span>
            <input v-model.number="newMemoryImportance" type="range" min="0" max="100" step="10" />
          </label>
          <button type="button" class="persona-primary" :disabled="creatingMemory" @click="addMemory">
            <Plus aria-hidden="true" />
            {{ creatingMemory ? '写入中…' : '新增记忆' }}
          </button>
        </div>
      </div>

      <div class="persona-memories">
        <p v-if="memoriesLoading" class="persona-hint">正在读取记忆…</p>
        <p v-else-if="!memories.length" class="persona-hint">暂无符合条件的长期记忆。</p>
        <article v-for="memory in memories" :key="memory.id" class="persona-memory">
          <div class="persona-memory-head">
            <strong>{{ memory.title }}</strong>
            <span>{{ memory.memory_kind }} · 重要性 {{ memory.importance }} · {{ formatCardDate(memory.updated_at || memory.created_at) }}</span>
            <button type="button" :aria-label="`删除记忆 ${memory.title}`" title="删除该记忆" @click="removeMemory(memory.id)">
              <Trash2 aria-hidden="true" />
            </button>
          </div>
          <p>{{ memory.content }}</p>
        </article>
      </div>
    </div>
  </section>
</template>

<style scoped>
.persona-section { display: grid; gap: 16px; }
.persona-cards { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 18px; }
.persona-card { position: relative; isolation: isolate; display: flex; flex-direction: column; justify-content: space-between; min-height: 232px; padding: 26px 26px 22px; border: 0; border-radius: 22px; color: #fff; text-align: start; cursor: pointer; overflow: hidden; transition: transform 220ms cubic-bezier(.2, .75, .25, 1), box-shadow 220ms ease; box-shadow: 0 12px 30px -18px rgb(15 23 42 / 55%); }
.persona-card:hover { transform: translateY(-4px); box-shadow: 0 22px 44px -20px rgb(15 23 42 / 60%); }
.persona-card:focus-visible { outline: 2px solid var(--mf-primary, #6366f1); outline-offset: 3px; }
.persona-card--persona { background: radial-gradient(120% 120% at 12% 8%, #f2545b 0%, #d81f45 34%, #9b0f38 68%, #5c0722 100%); }
.persona-card--memory { background: radial-gradient(120% 120% at 88% 6%, #5b8def 0%, #2f57c8 32%, #1c3390 66%, #0b1750 100%); }
.persona-card-glow { position: absolute; inset: -30% -20% auto auto; width: 78%; height: 130%; background: radial-gradient(closest-side, rgb(255 255 255 / 26%), transparent 72%); filter: blur(6px); z-index: -1; }
.persona-card-noise { position: absolute; inset: 0; z-index: -1; opacity: .18; mix-blend-mode: soft-light; background-image: url("data:image/svg+xml;utf8,<svg xmlns='http://www.w3.org/2000/svg' width='160' height='160'><filter id='n'><feTurbulence type='fractalNoise' baseFrequency='0.85' numOctaves='3' stitchTiles='stitch'/></filter><rect width='160' height='160' filter='url(%23n)' opacity='0.55'/></svg>"); background-size: 160px 160px; }
.persona-card-content { display: grid; gap: 8px; }
.persona-card-content strong { font-size: clamp(30px, 3.4vw, 42px); font-weight: 750; letter-spacing: -.5px; line-height: 1.1; }
.persona-card-subtitle { font-size: 13px; font-weight: 500; color: rgb(255 255 255 / 78%); }
.persona-card-footer { display: flex; align-items: flex-end; justify-content: space-between; gap: 12px; margin-top: 26px; }
.persona-card-date { font-size: 12.5px; font-weight: 550; letter-spacing: .6px; color: rgb(255 255 255 / 72%); }
.persona-card-footer svg { width: 22px; height: 22px; color: rgb(255 255 255 / 86%); }
.persona-detail { display: grid; gap: 14px; }
.persona-back { display: inline-flex; align-items: center; gap: 6px; align-self: start; padding: 5px 10px 5px 6px; border: 1px solid var(--mf-border); border-radius: 999px; background: transparent; color: var(--mf-text-muted); font: inherit; font-size: 12.5px; cursor: pointer; }
.persona-back:hover { color: var(--mf-text); border-color: var(--mf-border-strong, var(--mf-border)); }
.persona-back svg { width: 14px; height: 14px; }
.persona-detail-head h2 { margin: 0; font-size: 18px; font-weight: 650; }
.persona-detail-head p { margin: 6px 0 0; font-size: 12.5px; line-height: 1.7; color: var(--mf-text-muted); }
.persona-field { display: grid; gap: 6px; font-size: 12px; color: var(--mf-text-muted); }
.persona-field--inline { max-width: 320px; }
.persona-field textarea, .persona-field select, .persona-search input, .persona-memory-form input[type='text'], .persona-memory-form textarea { width: 100%; padding: 10px 12px; border: 1px solid var(--mf-border); border-radius: 10px; background: var(--mf-surface); color: var(--mf-text); font: inherit; font-size: 13px; line-height: 1.65; resize: vertical; }
.persona-field textarea:focus, .persona-field select:focus, .persona-search input:focus, .persona-memory-form input:focus, .persona-memory-form textarea:focus { outline: none; border-color: var(--mf-accent-border, var(--mf-primary)); }
.persona-detail-actions { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; }
.persona-primary { display: inline-flex; align-items: center; gap: 6px; padding: 9px 16px; border: 0; border-radius: 10px; background: var(--mf-text); color: var(--mf-surface); font: inherit; font-size: 13px; font-weight: 600; cursor: pointer; }
.persona-primary:disabled { opacity: .5; cursor: default; }
.persona-primary svg { width: 15px; height: 15px; }
.persona-hint { font-size: 12px; color: var(--mf-text-muted); }
.persona-search { display: flex; align-items: center; gap: 8px; padding: 6px 8px 6px 12px; border: 1px solid var(--mf-border); border-radius: 12px; background: var(--mf-surface); }
.persona-search svg { width: 15px; height: 15px; color: var(--mf-text-muted); flex: none; }
.persona-search input { flex: 1; min-width: 0; border: 0; background: transparent; padding: 4px 0; }
.persona-search input:focus { outline: none; }
.persona-search button { flex: none; padding: 5px 12px; border: 1px solid var(--mf-border); border-radius: 8px; background: var(--mf-surface-muted); color: var(--mf-text); font: inherit; font-size: 12px; cursor: pointer; }
.persona-memory-form { display: grid; gap: 8px; padding: 14px; border: 1px solid var(--mf-border); border-radius: 14px; background: color-mix(in oklab, var(--mf-surface-muted) 60%, transparent); }
.persona-memory-form-actions { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; }
.persona-importance { display: inline-flex; align-items: center; gap: 10px; font-size: 12px; color: var(--mf-text-muted); }
.persona-importance input { width: 130px; }
.persona-memories { display: grid; gap: 10px; }
.persona-memory { padding: 12px 14px; border: 1px solid var(--mf-border); border-radius: 12px; background: var(--mf-surface); }
.persona-memory-head { display: flex; align-items: center; gap: 10px; }
.persona-memory-head strong { flex: none; font-size: 13px; font-weight: 600; }
.persona-memory-head span { flex: 1; min-width: 0; font-size: 11.5px; color: var(--mf-text-muted); }
.persona-memory-head button { display: grid; place-items: center; width: 26px; height: 26px; border: 0; border-radius: 6px; background: transparent; color: var(--mf-danger, #f85149); cursor: pointer; }
.persona-memory-head button:hover { background: color-mix(in oklab, var(--mf-danger, #f85149) 14%, transparent); }
.persona-memory-head svg { width: 14px; height: 14px; }
.persona-memory p { margin: 6px 0 0; font-size: 12.5px; line-height: 1.7; color: var(--mf-text); white-space: pre-wrap; overflow-wrap: anywhere; }
.persona-notice { padding: 9px 12px; border-radius: 10px; background: var(--mf-success-bg); color: var(--mf-success); font-size: 12.5px; }
@media (max-width: 899px) {
  .persona-cards { grid-template-columns: minmax(0, 1fr); }
  .persona-card { min-height: 190px; }
}
@media (prefers-reduced-motion: reduce) {
  .persona-card { transition: none; }
  .persona-card:hover { transform: none; }
}
</style>
