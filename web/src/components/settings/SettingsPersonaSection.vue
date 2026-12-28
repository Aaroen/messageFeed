<script setup lang="ts">
import { computed, defineAsyncComponent, onMounted, ref, watch } from 'vue'
import { ArrowLeft, Bookmark, Check, ChevronDown, Layers, Plus, Search, Sparkles, Trash2, X } from '@lucide/vue'
import { getUserProfile, updateUserProfile, type UserProfile } from '@/api/auth'
import { createAgentMemory, deleteAgentMemory, listAgentMemories, type AgentMemoryBlock } from '@/api/agent'
import { formatAPIError } from '@/api/client'

const SettingsContextSection = defineAsyncComponent(() => import('@/components/settings/SettingsContextSection.vue'))

type PersonaView = 'overview' | 'persona' | 'memory' | 'context'

const props = withDefaults(defineProps<{
  isOwner?: boolean
  initialView?: PersonaView
}>(), {
  isOwner: false,
  initialView: 'overview',
})

const emit = defineEmits<{ error: [message: string] }>()
const contextSectionRef = ref<{ refresh?: () => Promise<void> | void } | null>(null)

const MEMORY_KIND_LABELS: Record<string, string> = {
  preference: '偏好',
  decision: '决策',
  fact: '事实',
  rule: '规则',
  summary: '总结',
  identity: '身份',
  goal: '目标',
  constraint: '约束',
  topic: '主题',
  plan: '计划',
  insight: '洞察',
}

const MEMORY_KIND_TONES = ['preference', 'decision', 'fact', 'rule', 'summary']

const REPLY_STYLES = [
  { value: 'plain_text_short', label: '简洁纯文本', hint: '短句直给，适合快速扫读' },
  { value: 'plain_text_long', label: '详细纯文本', hint: '保留推理与背景说明' },
  { value: 'markdown', label: 'Markdown 结构化', hint: '分节、列表与代码块' },
]

const view = ref<PersonaView>(props.initialView === 'context' && !props.isOwner ? 'overview' : props.initialView)
const loading = ref(false)
const saving = ref(false)
const notice = ref('')

const profile = ref<UserProfile | null>(null)
const agentNotes = ref('')
const replyStyle = ref('plain_text_short')

const memories = ref<AgentMemoryBlock[]>([])
const memoriesLoading = ref(false)
const memoryQuery = ref('')
const memoryKeyword = ref('')
const activeKind = ref('all')
const confirmingMemoryID = ref(0)
const expandedMemoryIDs = ref<number[]>([])

const memoryFormOpen = ref(false)
const newMemoryTitle = ref('')
const newMemoryContent = ref('')
const newMemoryImportance = ref(60)
const creatingMemory = ref(false)

const personaUpdatedAt = computed(() => formatCardDate(profile.value?.updated_at))
const latestMemoryAt = computed(() => {
  let latest = ''
  for (const memory of memories.value) {
    const candidate = memory.updated_at || memory.created_at || ''
    if (candidate > latest) latest = candidate
  }
  return formatCardDate(latest)
})

const kindCounts = computed(() => {
  const counts = new Map<string, number>()
  for (const memory of memories.value) {
    const key = memory.memory_kind || 'other'
    counts.set(key, (counts.get(key) ?? 0) + 1)
  }
  return counts
})

const kindChips = computed(() => {
  const chips = [{ key: 'all', label: '全部', count: memories.value.length }]
  const rendered = new Set(['all'])
  for (const kind of MEMORY_KIND_TONES) {
    const count = kindCounts.value.get(kind) ?? 0
    if (count <= 0) continue
    chips.push({ key: kind, label: MEMORY_KIND_LABELS[kind] ?? kind, count })
    rendered.add(kind)
  }
  for (const [kind, count] of kindCounts.value) {
    if (rendered.has(kind) || kind === 'other') continue
    chips.push({ key: kind, label: MEMORY_KIND_LABELS[kind] ?? kind, count })
    rendered.add(kind)
  }
  return chips
})

const filteredMemories = computed(() =>
  activeKind.value === 'all' ? memories.value : memories.value.filter((memory) => (memory.memory_kind || 'other') === activeKind.value),
)

function formatCardDate(value?: string) {
  if (!value) return '暂无记录'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return '暂无记录'
  const month = String(date.getMonth() + 1).padStart(2, '0')
  const day = String(date.getDate()).padStart(2, '0')
  const year = String(date.getFullYear()).slice(-2)
  return `${month}.${day}.${year}`
}

function kindLabel(kind?: string) {
  const key = kind || 'other'
  return MEMORY_KIND_LABELS[key] ?? key
}

function kindTone(kind?: string) {
  const key = kind || 'other'
  return MEMORY_KIND_TONES.includes(key) ? key : 'other'
}

function trimmedTitle(memory: AgentMemoryBlock) {
  return (memory.title || '').trim().replace(/[.。…]+$/, '').trim()
}

function bodyText(memory: AgentMemoryBlock) {
  return (memory.content || '').trim()
}

// 标题与正文高度重合时不再重复渲染标题。
function shouldRenderTitle(memory: AgentMemoryBlock) {
  const title = trimmedTitle(memory)
  const body = bodyText(memory)
  if (!title || !body) return false
  if (title === body) return false
  const normalizedTitle = title.replace(/\s+/g, '')
  const normalizedBody = body.replace(/\s+/g, '')
  if (normalizedTitle === normalizedBody) return false
  return !(normalizedTitle.length >= 4 && normalizedBody.startsWith(normalizedTitle))
}

function isLongMemory(memory: AgentMemoryBlock) {
  const body = bodyText(memory)
  return body.length > 160 || body.split('\n').length > 4
}

function isExpanded(id: number) {
  return expandedMemoryIDs.value.includes(id)
}

function toggleExpanded(id: number) {
  expandedMemoryIDs.value = isExpanded(id)
    ? expandedMemoryIDs.value.filter((item) => item !== id)
    : [...expandedMemoryIDs.value, id]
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
    memoryKeyword.value = memoryQuery.value.trim()
    memories.value = await listAgentMemories({ query: memoryKeyword.value || undefined, limit: 50 })
    if (activeKind.value !== 'all' && !kindCounts.value.has(activeKind.value)) {
      activeKind.value = 'all'
    }
    confirmingMemoryID.value = 0
  } catch (cause) {
    emit('error', formatAPIError(cause))
  } finally {
    memoriesLoading.value = false
  }
}

async function refresh() {
  const tasks: Array<Promise<unknown>> = [loadProfile(), loadMemories()]
  if (props.isOwner && view.value === 'context') {
    const res = contextSectionRef.value?.refresh?.()
    if (res) tasks.push(res)
  }
  await Promise.all(tasks)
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

function openMemoryForm() {
  notice.value = ''
  memoryFormOpen.value = true
}

function cancelMemoryForm() {
  memoryFormOpen.value = false
  newMemoryTitle.value = ''
  newMemoryContent.value = ''
  newMemoryImportance.value = 60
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
    cancelMemoryForm()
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
    confirmingMemoryID.value = 0
    expandedMemoryIDs.value = expandedMemoryIDs.value.filter((item) => item !== id)
    await loadMemories()
    notice.value = '长期记忆已删除。'
  } catch (cause) {
    emit('error', formatAPIError(cause))
  }
}

function requestRemoveMemory(id: number) {
  if (confirmingMemoryID.value === id) {
    void removeMemory(id)
    return
  }
  confirmingMemoryID.value = id
}

function clearSearch() {
  memoryQuery.value = ''
  void loadMemories()
}

function openView(next: PersonaView) {
  notice.value = ''
  confirmingMemoryID.value = 0
  view.value = next
}

function backToOverview() {
  notice.value = ''
  memoryFormOpen.value = false
  confirmingMemoryID.value = 0
  view.value = 'overview'
  void refresh()
}

watch(
  () => [props.initialView, props.isOwner] as const,
  ([nextInitial, owner], prev) => {
    if (nextInitial === 'context') {
      view.value = owner ? 'context' : 'overview'
    } else if ((!owner && view.value === 'context') || (prev?.[0] === 'context' && nextInitial === 'overview')) {
      view.value = 'overview'
    }
  },
  { immediate: true },
)

onMounted(() => {
  void refresh()
})

defineExpose({ refresh })
</script>

<template>
  <section class="persona-section">
    <p v-if="notice" class="persona-notice" role="status">{{ notice }}</p>

    <div v-if="view === 'overview'" class="persona-cards">
      <button type="button" class="persona-card persona-card--persona" @click="openView('persona')">
        <span class="persona-card-glow" aria-hidden="true" />
        <span class="persona-card-noise" aria-hidden="true" />
        <span class="persona-card-content">
          <span class="persona-card-kicker">PERSONA · 系统指令</span>
          <strong>人设</strong>
          <span class="persona-card-subtitle">系统人格与回复风格</span>
        </span>
        <span class="persona-card-footer">
          <span class="persona-card-date">{{ loading ? '读取中' : personaUpdatedAt }}</span>
          <span class="persona-card-icon"><Sparkles aria-hidden="true" /></span>
        </span>
      </button>

      <button type="button" class="persona-card persona-card--memory" @click="openView('memory')">
        <span class="persona-card-glow" aria-hidden="true" />
        <span class="persona-card-noise" aria-hidden="true" />
        <span class="persona-card-content">
          <span class="persona-card-kicker">MEMORY · 长期上下文</span>
          <strong>记忆</strong>
          <span class="persona-card-subtitle">长期记忆 · {{ memoriesLoading ? '读取中' : `${memories.length} 条` }}</span>
        </span>
        <span class="persona-card-footer">
          <span class="persona-card-date">{{ memoriesLoading ? '读取中' : latestMemoryAt }}</span>
          <span class="persona-card-icon"><Bookmark aria-hidden="true" /></span>
        </span>
      </button>

      <button
        v-if="isOwner"
        type="button"
        class="persona-card persona-card--context"
        @click="openView('context')"
      >
        <span class="persona-card-glow" aria-hidden="true" />
        <span class="persona-card-noise" aria-hidden="true" />
        <span class="persona-card-content">
          <span class="persona-card-kicker">CONTEXT · 上下文边界</span>
          <strong>上下文边界</strong>
          <span class="persona-card-subtitle">用户上下文隔离、助理会话索引重建与原文记录</span>
        </span>
        <span class="persona-card-footer">
          <span class="persona-card-date">管理员 · 会话与索引</span>
          <span class="persona-card-icon"><Layers aria-hidden="true" /></span>
        </span>
      </button>
    </div>

    <div v-else-if="view === 'context' && isOwner" class="persona-detail">
      <header class="persona-topbar">
        <div class="persona-topbar-main">
          <button type="button" class="persona-back" @click="backToOverview">
            <ArrowLeft aria-hidden="true" />
            <span>返回</span>
          </button>
          <h2>上下文边界</h2>
          <span class="persona-badge">会话与原文管理</span>
        </div>
      </header>

      <SettingsContextSection ref="contextSectionRef" @error="emit('error', $event)" />
    </div>

    <div v-else-if="view === 'persona'" class="persona-detail">
      <header class="persona-topbar">
        <div class="persona-topbar-main">
          <button type="button" class="persona-back" @click="backToOverview">
            <ArrowLeft aria-hidden="true" />
            <span>返回</span>
          </button>
          <h2>人设</h2>
          <span class="persona-badge">人格与回复风格</span>
        </div>
      </header>

      <div class="persona-panel">
        <label class="persona-field">
          <span class="persona-field-label">人设与自定义指令</span>
          <textarea
            v-model="agentNotes"
            rows="8"
            placeholder="例如：你是我的技术情报助理，回答先给结论再给依据，不使用客套话。"
            :disabled="loading"
          />
        </label>

        <div class="persona-field">
          <span class="persona-field-label">回复风格</span>
          <div class="persona-styles" role="radiogroup" aria-label="回复风格">
            <button
              v-for="style in REPLY_STYLES"
              :key="style.value"
              type="button"
              role="radio"
              class="persona-style"
              :class="{ 'is-selected': replyStyle === style.value }"
              :aria-checked="replyStyle === style.value"
              :disabled="loading"
              @click="replyStyle = style.value"
            >
              <span class="persona-style-head">
                <span class="persona-style-dot" aria-hidden="true" />
                <strong>{{ style.label }}</strong>
                <Check v-if="replyStyle === style.value" class="persona-style-check" aria-hidden="true" />
              </span>
              <span class="persona-style-hint">{{ style.hint }}</span>
            </button>
          </div>
        </div>

        <div class="persona-panel-footer">
          <button type="button" class="persona-primary" :disabled="saving || loading" @click="savePersona">
            {{ saving ? '保存中…' : '保存人设' }}
          </button>
          <span class="persona-hint">最近更新：{{ personaUpdatedAt }}</span>
        </div>
      </div>
    </div>

    <div v-else class="persona-detail">
      <header class="persona-topbar">
        <div class="persona-topbar-main">
          <button type="button" class="persona-back" @click="backToOverview">
            <ArrowLeft aria-hidden="true" />
            <span>返回</span>
          </button>
          <h2>记忆</h2>
          <span class="persona-badge">共 {{ memories.length }} 条</span>
        </div>
        <button type="button" class="persona-primary" @click="memoryFormOpen ? cancelMemoryForm() : openMemoryForm()">
          <Plus v-if="!memoryFormOpen" aria-hidden="true" />
          <X v-else aria-hidden="true" />
          {{ memoryFormOpen ? '取消' : '新增记忆' }}
        </button>
      </header>

      <Transition name="persona-expand">
        <div v-if="memoryFormOpen" class="persona-form-card">
          <input v-model="newMemoryTitle" type="text" maxlength="120" placeholder="标题（可选，留空时自动摘要）" />
          <textarea v-model="newMemoryContent" rows="3" placeholder="需要长期记住的事实、偏好或结论" />
          <div class="persona-form-footer">
            <label class="persona-importance">
              <span>重要度 {{ newMemoryImportance }}</span>
              <input v-model.number="newMemoryImportance" type="range" min="0" max="100" step="10" />
            </label>
            <div class="persona-form-actions">
              <button type="button" class="persona-ghost" :disabled="creatingMemory" @click="cancelMemoryForm">取消</button>
              <button type="button" class="persona-primary" :disabled="creatingMemory" @click="addMemory">
                {{ creatingMemory ? '写入中…' : '保存记忆' }}
              </button>
            </div>
          </div>
        </div>
      </Transition>

      <div class="persona-filterbar">
        <div class="persona-kinds" role="tablist" aria-label="记忆类型筛选">
          <button
            v-for="chip in kindChips"
            :key="chip.key"
            type="button"
            role="tab"
            class="persona-kind"
            :class="[`is-${chip.key === 'all' ? 'all' : kindTone(chip.key)}`, { 'is-active': activeKind === chip.key }]"
            :aria-selected="activeKind === chip.key"
            @click="activeKind = chip.key"
          >
            {{ chip.label }}
            <span class="persona-kind-count">{{ chip.count }}</span>
          </button>
        </div>
        <div class="persona-search">
          <Search aria-hidden="true" />
          <input
            v-model="memoryQuery"
            type="search"
            :placeholder="memoryKeyword ? `检索：${memoryKeyword}` : '搜索记忆'"
            @keydown.enter.prevent="loadMemories"
          />
          <button v-if="memoryQuery" type="button" class="persona-search-clear" aria-label="清空检索" title="清空检索" @click="clearSearch">
            <X aria-hidden="true" />
          </button>
          <button v-else type="button" class="persona-search-submit" :disabled="memoriesLoading" @click="loadMemories">检索</button>
        </div>
      </div>

      <div class="persona-memories">
        <div v-if="memoriesLoading" class="persona-placeholder">
          <span class="persona-skeleton" aria-hidden="true" />
          <span class="persona-skeleton" aria-hidden="true" />
          <span class="persona-skeleton" aria-hidden="true" />
          <span class="persona-hint">正在读取记忆…</span>
        </div>
        <div v-else-if="!filteredMemories.length" class="persona-empty">
          <strong>{{ memories.length ? '当前筛选没有匹配的记忆' : '还没有长期记忆' }}</strong>
          <span>{{ memories.length ? '换个类型或清空检索试试。' : '点击右上角「新增记忆」写入第一条。' }}</span>
        </div>
        <template v-else>
          <article v-for="memory in filteredMemories" :key="memory.id" class="persona-memory" :class="{ 'is-confirming': confirmingMemoryID === memory.id }">
          <div class="persona-memory-meta">
            <div class="persona-memory-tags">
              <span class="persona-memory-kind" :class="`is-${kindTone(memory.memory_kind)}`">{{ kindLabel(memory.memory_kind) }}</span>
              <span class="persona-memory-importance" :class="{ 'is-strong': memory.importance >= 80 }">重要度 {{ memory.importance }}</span>
              <span class="persona-memory-date">{{ formatCardDate(memory.updated_at || memory.created_at) }}</span>
            </div>
            <div class="persona-memory-ops" :class="{ 'is-confirming': confirmingMemoryID === memory.id }">
              <template v-if="confirmingMemoryID === memory.id">
                <button type="button" class="persona-memory-confirm" @click="requestRemoveMemory(memory.id)">确认删除</button>
                <button type="button" class="persona-memory-cancel" @click="confirmingMemoryID = 0">取消</button>
              </template>
              <button
                v-else
                type="button"
                class="persona-memory-delete"
                :aria-label="`删除记忆 ${memory.title}`"
                title="删除该记忆"
                @click="requestRemoveMemory(memory.id)"
              >
                <Trash2 aria-hidden="true" />
              </button>
            </div>
          </div>

          <h3 v-if="shouldRenderTitle(memory)" class="persona-memory-title">{{ memory.title }}</h3>
          <p class="persona-memory-body" :class="{ 'is-clamped': isLongMemory(memory) && !isExpanded(memory.id) }">{{ bodyText(memory) }}</p>
          <button v-if="isLongMemory(memory)" type="button" class="persona-memory-toggle" @click="toggleExpanded(memory.id)">
            <ChevronDown :class="{ 'is-open': isExpanded(memory.id) }" aria-hidden="true" />
            {{ isExpanded(memory.id) ? '收起' : '展开' }}
          </button>
          </article>
        </template>
      </div>
    </div>
  </section>
</template>

<style scoped>
.persona-section { display: grid; gap: 16px; }
.persona-cards { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 18px; }

/* Monochrome Black-and-White Gradient + iOS 26 Liquid Glass Hero Cards */
.persona-card {
  position: relative;
  isolation: isolate;
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  min-height: 232px;
  padding: 26px 26px 22px;
  border: 1px solid transparent;
  border-radius: 22px;
  text-align: start;
  cursor: pointer;
  overflow: hidden;
  -webkit-backdrop-filter: blur(22px) saturate(165%);
  backdrop-filter: blur(22px) saturate(165%);
  transition:
    transform 220ms cubic-bezier(.2, .75, .25, 1),
    box-shadow 220ms ease,
    border-color 220ms ease;
}

.persona-card::after {
  content: '';
  position: absolute;
  inset: 0;
  border-radius: inherit;
  padding: 1.25px;
  background: linear-gradient(
    135deg,
    rgba(255, 255, 255, 0.72) 0%,
    rgba(255, 255, 255, 0.16) 38%,
    rgba(255, 255, 255, 0.05) 64%,
    rgba(255, 255, 255, 0.48) 100%
  );
  -webkit-mask: linear-gradient(#fff 0 0) content-box, linear-gradient(#fff 0 0);
  -webkit-mask-composite: xor;
  mask: linear-gradient(#fff 0 0) content-box, linear-gradient(#fff 0 0);
  mask-composite: exclude;
  pointer-events: none;
  z-index: 2;
}

.persona-card:hover {
  transform: translateY(-4px);
}

.persona-card:focus-visible {
  outline: 2px solid var(--mf-accent);
  outline-offset: 3px;
}

/* Light mode: Obsidian Smoked Glass (Persona) + Pearl Alabaster Glass (Memory) */
.persona-card--persona {
  color: #f8f9fb;
  background:
    radial-gradient(125% 115% at 14% 6%, rgba(255, 255, 255, 0.22) 0%, rgba(255, 255, 255, 0.04) 40%, transparent 68%),
    linear-gradient(142deg, #101216 0%, #242830 48%, #474e5c 100%);
  box-shadow:
    inset 0 1px 1.2px rgba(255, 255, 255, 0.34),
    inset 0 -1px 1px rgba(0, 0, 0, 0.28),
    0 14px 34px -16px rgba(15, 23, 42, 0.45);
}

.persona-card--persona:hover {
  box-shadow:
    inset 0 1px 1.4px rgba(255, 255, 255, 0.44),
    inset 0 -1px 1px rgba(0, 0, 0, 0.32),
    0 22px 44px -18px rgba(15, 23, 42, 0.56);
}

.persona-card--memory {
  color: #111318;
  border-color: rgba(15, 23, 42, 0.1);
  background:
    radial-gradient(120% 115% at 86% 6%, rgba(255, 255, 255, 0.96) 0%, rgba(255, 255, 255, 0.42) 44%, transparent 72%),
    linear-gradient(142deg, rgba(255, 255, 255, 0.94) 0%, rgba(232, 236, 242, 0.88) 52%, rgba(203, 209, 219, 0.84) 100%);
  box-shadow:
    inset 0 1px 1.4px rgba(255, 255, 255, 0.95),
    inset 0 -1px 1px rgba(15, 23, 42, 0.06),
    0 12px 30px -16px rgba(15, 23, 42, 0.16);
}

.persona-card--memory:hover {
  border-color: rgba(15, 23, 42, 0.18);
  box-shadow:
    inset 0 1px 1.5px rgba(255, 255, 255, 1),
    inset 0 -1px 1px rgba(15, 23, 42, 0.08),
    0 20px 40px -18px rgba(15, 23, 42, 0.24);
}

.persona-card--memory::after {
  background: linear-gradient(
    135deg,
    rgba(255, 255, 255, 0.98) 0%,
    rgba(255, 255, 255, 0.36) 38%,
    rgba(15, 23, 42, 0.08) 66%,
    rgba(255, 255, 255, 0.84) 100%
  );
}

.persona-card--context {
  grid-column: 1 / -1;
  min-height: 158px;
  color: #16181d;
  border-color: rgba(17, 19, 24, 0.1);
  background:
    radial-gradient(110% 130% at 92% 10%, rgba(255, 255, 255, 0.94) 0%, rgba(255, 255, 255, 0.44) 44%, transparent 74%),
    linear-gradient(138deg, rgba(244, 246, 250, 0.94) 0%, rgba(226, 230, 238, 0.86) 52%, rgba(208, 214, 224, 0.82) 100%);
  box-shadow:
    inset 0 1px 1.4px rgba(255, 255, 255, 0.95),
    inset 0 -1px 1px rgba(15, 23, 42, 0.08),
    0 18px 36px -18px rgba(15, 23, 42, 0.22);
}

.persona-card--context::after {
  background: linear-gradient(
    135deg,
    rgba(255, 255, 255, 0.96) 0%,
    rgba(255, 255, 255, 0.34) 38%,
    rgba(15, 23, 42, 0.08) 66%,
    rgba(255, 255, 255, 0.82) 100%
  );
}

/* Dark mode: Deep Graphite Liquid Glass + Luminous Silver-Smoke Liquid Glass */
:global(html[data-theme='dark']) .persona-card--persona {
  color: #f8f8f8;
  border-color: rgba(255, 255, 255, 0.08);
  background:
    radial-gradient(125% 115% at 14% 6%, rgba(255, 255, 255, 0.24) 0%, rgba(255, 255, 255, 0.05) 42%, transparent 68%),
    linear-gradient(142deg, rgba(48, 51, 58, 0.74) 0%, rgba(22, 23, 26, 0.88) 52%, rgba(8, 8, 10, 0.96) 100%);
  box-shadow:
    inset 0 1px 1.2px rgba(255, 255, 255, 0.3),
    inset 0 -1px 1px rgba(0, 0, 0, 0.45),
    0 16px 36px -16px rgba(0, 0, 0, 0.72);
}

:global(html[data-theme='dark']) .persona-card--memory {
  color: #f5f5f5;
  border-color: rgba(255, 255, 255, 0.14);
  background:
    radial-gradient(125% 115% at 86% 6%, rgba(255, 255, 255, 0.34) 0%, rgba(255, 255, 255, 0.11) 42%, transparent 72%),
    linear-gradient(142deg, rgba(112, 117, 126, 0.44) 0%, rgba(44, 46, 52, 0.72) 52%, rgba(16, 17, 20, 0.92) 100%);
  box-shadow:
    inset 0 1px 1.4px rgba(255, 255, 255, 0.42),
    inset 0 -1px 1px rgba(0, 0, 0, 0.42),
    0 16px 36px -16px rgba(0, 0, 0, 0.68);
}

:global(html[data-theme='dark']) .persona-card--memory::after,
:global(html[data-theme='dark']) .persona-card--context::after {
  background: linear-gradient(
    135deg,
    rgba(255, 255, 255, 0.52) 0%,
    rgba(255, 255, 255, 0.15) 38%,
    rgba(255, 255, 255, 0.05) 64%,
    rgba(255, 255, 255, 0.34) 100%
  );
}

:global(html[data-theme='dark']) .persona-card--context {
  color: #f4f5f7;
  border-color: rgba(255, 255, 255, 0.12);
  background:
    radial-gradient(115% 130% at 90% 8%, rgba(255, 255, 255, 0.24) 0%, rgba(255, 255, 255, 0.08) 44%, transparent 72%),
    linear-gradient(138deg, rgba(74, 78, 88, 0.54) 0%, rgba(30, 32, 37, 0.82) 54%, rgba(12, 13, 16, 0.94) 100%);
  box-shadow:
    inset 0 1px 1.3px rgba(255, 255, 255, 0.34),
    inset 0 -1px 1px rgba(0, 0, 0, 0.44),
    0 16px 36px -16px rgba(0, 0, 0, 0.7);
}

.persona-card-glow {
  position: absolute;
  inset: -28% -18% auto auto;
  width: 78%;
  height: 125%;
  background: radial-gradient(closest-side, rgba(255, 255, 255, 0.24), transparent 72%);
  filter: blur(8px);
  z-index: -1;
}

.persona-card--memory .persona-card-glow {
  inset: -26% auto auto -16%;
  background: radial-gradient(closest-side, rgba(255, 255, 255, 0.55), transparent 72%);
}

:global(html[data-theme='dark']) .persona-card--memory .persona-card-glow {
  background: radial-gradient(closest-side, rgba(255, 255, 255, 0.22), transparent 72%);
}

.persona-card-noise {
  position: absolute;
  inset: 0;
  z-index: -1;
  opacity: 0.14;
  mix-blend-mode: soft-light;
  background-image: url("data:image/svg+xml;utf8,<svg xmlns='http://www.w3.org/2000/svg' width='160' height='160'><filter id='n'><feTurbulence type='fractalNoise' baseFrequency='0.85' numOctaves='3' stitchTiles='stitch'/></filter><rect width='160' height='160' filter='url(%23n)' opacity='0.55'/></svg>");
  background-size: 160px 160px;
}

.persona-card-content { display: grid; gap: 6px; }
.persona-card-kicker { font-size: 10.5px; font-weight: 680; letter-spacing: 0.12em; opacity: 0.58; text-transform: uppercase; }
.persona-card-content strong { font-size: clamp(30px, 3.4vw, 40px); font-weight: 760; letter-spacing: -.5px; line-height: 1.1; }
.persona-card-subtitle { font-size: 13px; font-weight: 520; opacity: 0.76; }
.persona-card-footer { display: flex; align-items: flex-end; justify-content: space-between; gap: 12px; margin-top: 26px; }
.persona-card-date { font-size: 12.5px; font-weight: 560; letter-spacing: .5px; opacity: 0.68; font-variant-numeric: tabular-nums; }
.persona-card-icon {
  display: grid;
  place-items: center;
  width: 36px;
  height: 36px;
  border-radius: 50%;
  background: rgba(255, 255, 255, 0.14);
  border: 1px solid rgba(255, 255, 255, 0.24);
  -webkit-backdrop-filter: blur(12px);
  backdrop-filter: blur(12px);
}
.persona-card--memory .persona-card-icon,
.persona-card--context .persona-card-icon {
  background: rgba(17, 19, 24, 0.06);
  border-color: rgba(17, 19, 24, 0.12);
}
:global(html[data-theme='dark']) .persona-card--memory .persona-card-icon,
:global(html[data-theme='dark']) .persona-card--context .persona-card-icon {
  background: rgba(255, 255, 255, 0.14);
  border-color: rgba(255, 255, 255, 0.24);
}
.persona-card-icon svg { width: 17px; height: 17px; opacity: 0.9; }

.persona-detail { display: grid; gap: 14px; }
.persona-topbar { display: flex; align-items: center; justify-content: space-between; gap: 14px; flex-wrap: wrap; }
.persona-topbar-main { display: flex; align-items: center; gap: 10px; min-width: 0; }
.persona-topbar-main h2 { margin: 0; font-size: 18px; font-weight: 650; }
.persona-back { display: inline-flex; align-items: center; gap: 5px; flex: none; padding: 6px 12px 6px 8px; border: 1px solid var(--mf-border); border-radius: 999px; background: var(--mf-surface); color: var(--mf-text-muted); font: inherit; font-size: 12.5px; cursor: pointer; transition: color 140ms ease, border-color 140ms ease, background 140ms ease; }
.persona-back:hover { color: var(--mf-text); background: var(--mf-surface-muted); border-color: var(--mf-border-strong); }
.persona-back svg { width: 14px; height: 14px; }
.persona-badge { flex: none; padding: 2px 9px; border-radius: 999px; background: var(--mf-accent-soft); color: var(--mf-primary-strong); font-size: 11.5px; font-weight: 600; }

.persona-panel { display: grid; gap: 18px; padding: clamp(14px, 2vw, 22px); border: 1px solid var(--mf-border); border-radius: 14px; background: var(--mf-surface); box-shadow: var(--mf-card-shadow); }
.persona-field { display: grid; gap: 8px; }
.persona-field-label { font-size: 12px; font-weight: 650; letter-spacing: .2px; color: var(--mf-text-muted); }
.persona-field textarea { width: 100%; padding: 12px 14px; border: 1px solid var(--mf-border); border-radius: 10px; background: var(--mf-page); color: var(--mf-text); font: inherit; font-size: 13.5px; line-height: 1.7; resize: vertical; }
.persona-field textarea:focus { outline: none; border-color: var(--mf-accent); box-shadow: 0 0 0 3px var(--mf-accent-soft); }
.persona-styles { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 10px; }
.persona-style { display: grid; gap: 6px; padding: 13px 14px; border: 1px solid var(--mf-border); border-radius: 12px; background: var(--mf-page); color: var(--mf-text); text-align: start; cursor: pointer; transition: border-color 140ms ease, background 140ms ease, transform 140ms ease; }
.persona-style:hover:not(:disabled) { border-color: var(--mf-border-strong); transform: translateY(-1px); }
.persona-style.is-selected { border-color: var(--mf-accent); background: var(--mf-accent-soft); }
.persona-style:disabled { opacity: .6; cursor: default; }
.persona-style-head { display: flex; align-items: center; gap: 8px; font-size: 13px; }
.persona-style-head strong { font-weight: 640; }
.persona-style-dot { width: 9px; height: 9px; flex: none; border-radius: 50%; border: 1.5px solid var(--mf-border-strong); }
.persona-style.is-selected .persona-style-dot { border-color: var(--mf-accent); background: var(--mf-accent); }
.persona-style-check { width: 14px; height: 14px; margin-inline-start: auto; color: var(--mf-accent); }
.persona-style-hint { font-size: 11.5px; line-height: 1.5; color: var(--mf-text-muted); }
.persona-panel-footer { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; }
.persona-primary { display: inline-flex; align-items: center; justify-content: center; gap: 6px; flex: none; min-height: 36px; padding: 0 16px; border: 1px solid var(--mf-accent); border-radius: 10px; background: var(--mf-accent); color: var(--mf-on-accent); font: inherit; font-size: 13px; font-weight: 650; cursor: pointer; transition: opacity 140ms ease; }
.persona-primary:hover:not(:disabled) { opacity: 0.88; }
.persona-primary:disabled { opacity: .5; cursor: default; }
.persona-primary svg { width: 15px; height: 15px; }
.persona-ghost { min-height: 36px; padding: 0 14px; border: 1px solid var(--mf-border-strong); border-radius: 10px; background: var(--mf-surface); color: var(--mf-text); font: inherit; font-size: 13px; font-weight: 600; cursor: pointer; }
.persona-ghost:hover:not(:disabled) { background: var(--mf-surface-muted); }
.persona-ghost:disabled { opacity: .5; cursor: default; }
.persona-hint { font-size: 12px; color: var(--mf-text-muted); }

.persona-form-card { display: grid; gap: 10px; padding: 16px; border: 1px solid var(--mf-accent-border); border-radius: 14px; background: var(--mf-surface); box-shadow: var(--mf-card-shadow); }
.persona-form-card input[type='text'], .persona-form-card textarea { width: 100%; padding: 10px 13px; border: 1px solid var(--mf-border); border-radius: 10px; background: var(--mf-page); color: var(--mf-text); font: inherit; font-size: 13.5px; line-height: 1.65; resize: vertical; }
.persona-form-card input:focus, .persona-form-card textarea:focus { outline: none; border-color: var(--mf-accent); box-shadow: 0 0 0 3px var(--mf-accent-soft); }
.persona-form-footer { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; }
.persona-form-actions { display: flex; align-items: center; gap: 8px; }
.persona-importance { display: inline-flex; align-items: center; gap: 10px; font-size: 12px; color: var(--mf-text-muted); }
.persona-importance input { width: 130px; }
.persona-expand-enter-active, .persona-expand-leave-active { transition: opacity 160ms ease, transform 160ms ease; }
.persona-expand-enter-from, .persona-expand-leave-to { opacity: 0; transform: translateY(-6px); }

.persona-filterbar { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; }
.persona-kinds { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; min-width: 0; }
.persona-kind { display: inline-flex; align-items: center; gap: 6px; padding: 5px 10px; border: 1px solid var(--mf-border); border-radius: 999px; background: var(--mf-surface); color: var(--mf-text-muted); font: inherit; font-size: 12px; font-weight: 560; cursor: pointer; transition: color 140ms ease, border-color 140ms ease, background 140ms ease; }
.persona-kind:hover { color: var(--mf-text); border-color: var(--mf-border-strong); }
.persona-kind.is-active { color: var(--mf-on-accent); border-color: var(--mf-accent); background: var(--mf-accent); }
.persona-kind-count { padding: 0 5px; border-radius: 999px; background: color-mix(in oklab, currentColor 14%, transparent); font-size: 10.5px; font-weight: 600; }
.persona-search { display: flex; align-items: center; gap: 6px; flex: none; padding: 4px 6px 4px 10px; border: 1px solid var(--mf-border); border-radius: 10px; background: var(--mf-surface); min-width: 220px; }
.persona-search svg { width: 14px; height: 14px; flex: none; color: var(--mf-text-muted); }
.persona-search input { flex: 1; min-width: 0; border: 0; background: transparent; padding: 4px 0; color: var(--mf-text); font: inherit; font-size: 13px; }
.persona-search input:focus { outline: none; }
.persona-search input::-webkit-search-cancel-button { display: none; }
.persona-search-clear, .persona-search-submit { flex: none; display: grid; place-items: center; padding: 4px 9px; border: 0; border-radius: 7px; background: transparent; color: var(--mf-text-muted); font: inherit; font-size: 12px; cursor: pointer; }
.persona-search-clear:hover, .persona-search-submit:hover:not(:disabled) { background: var(--mf-surface-muted); color: var(--mf-text); }
.persona-search-clear svg { width: 14px; height: 14px; }

.persona-memories { display: grid; gap: 10px; }
.persona-memory { display: grid; gap: 8px; padding: 16px 18px; border: 1px solid var(--mf-border); border-radius: 14px; background: var(--mf-surface); box-shadow: var(--mf-card-shadow); transition: border-color 160ms ease, box-shadow 160ms ease; }
.persona-memory:hover { border-color: var(--mf-border-strong); }
.persona-memory.is-confirming { border-color: var(--mf-danger-border); }
.persona-memory-meta { display: flex; align-items: center; justify-content: space-between; gap: 10px; flex-wrap: wrap; }
.persona-memory-tags { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; min-width: 0; }
.persona-memory-kind { padding: 2px 9px; border-radius: 999px; font-size: 11.5px; font-weight: 600; }
.persona-memory-kind.is-preference { background: color-mix(in oklab, var(--mf-chart-5) 16%, transparent); color: var(--mf-chart-5); }
.persona-memory-kind.is-decision { background: color-mix(in oklab, var(--mf-chart-1) 16%, transparent); color: var(--mf-chart-1); }
.persona-memory-kind.is-fact { background: color-mix(in oklab, var(--mf-chart-2) 16%, transparent); color: var(--mf-chart-2); }
.persona-memory-kind.is-rule { background: color-mix(in oklab, var(--mf-chart-4) 18%, transparent); color: var(--mf-chart-4); }
.persona-memory-kind.is-summary { background: color-mix(in oklab, var(--mf-text-muted) 18%, transparent); color: var(--mf-text-muted); }
.persona-memory-kind.is-other { background: color-mix(in oklab, var(--mf-text-muted) 16%, transparent); color: var(--mf-text-muted); }
.persona-memory-importance { padding: 2px 8px; border-radius: 999px; border: 1px solid var(--mf-border); font-size: 11.5px; color: var(--mf-text-muted); font-variant-numeric: tabular-nums; }
.persona-memory-importance.is-strong { color: var(--mf-primary-strong); border-color: var(--mf-accent-border); background: var(--mf-accent-soft); font-weight: 620; }
.persona-memory-date { font-size: 11.5px; color: var(--mf-text-muted); font-variant-numeric: tabular-nums; letter-spacing: .4px; }
.persona-memory-ops { display: flex; align-items: center; gap: 6px; flex: none; }
.persona-memory-delete { display: grid; place-items: center; width: 30px; height: 30px; border: 0; border-radius: 8px; background: transparent; color: var(--mf-text-muted); opacity: 0; cursor: pointer; transition: opacity 140ms ease, background 140ms ease, color 140ms ease; }
.persona-memory:hover .persona-memory-delete, .persona-memory:focus-within .persona-memory-delete { opacity: 1; }
.persona-memory-delete:hover { background: var(--mf-danger-bg); color: var(--mf-danger); }
.persona-memory-delete svg { width: 15px; height: 15px; }
.persona-memory-confirm { padding: 5px 10px; border: 1px solid var(--mf-danger-border); border-radius: 8px; background: var(--mf-danger-bg); color: var(--mf-danger); font: inherit; font-size: 12px; font-weight: 640; cursor: pointer; }
.persona-memory-cancel { padding: 5px 10px; border: 1px solid var(--mf-border); border-radius: 8px; background: transparent; color: var(--mf-text-muted); font: inherit; font-size: 12px; cursor: pointer; }
.persona-memory-title { margin: 0; font-size: 13.5px; font-weight: 650; line-height: 1.5; overflow-wrap: anywhere; }
.persona-memory-body { margin: 0; font-size: 13px; line-height: 1.75; color: var(--mf-text); white-space: pre-wrap; overflow-wrap: anywhere; }
.persona-memory-body.is-clamped { display: -webkit-box; -webkit-line-clamp: 3; -webkit-box-orient: vertical; overflow: hidden; }
.persona-memory-toggle { display: inline-flex; align-items: center; gap: 4px; justify-self: start; padding: 2px 0; border: 0; background: transparent; color: var(--mf-primary-strong); font: inherit; font-size: 12px; font-weight: 560; cursor: pointer; }
.persona-memory-toggle svg { width: 13px; height: 13px; transition: transform 140ms ease; }
.persona-memory-toggle svg.is-open { transform: rotate(180deg); }

.persona-placeholder { display: grid; gap: 8px; padding: 16px 18px; border: 1px dashed var(--mf-border); border-radius: 14px; }
.persona-skeleton { display: block; height: 10px; border-radius: 999px; background: color-mix(in oklab, var(--mf-text-muted) 14%, transparent); }
.persona-skeleton:nth-child(2) { width: 82%; }
.persona-skeleton:nth-child(3) { width: 64%; }
.persona-empty { display: grid; gap: 6px; padding: 26px 20px; border: 1px dashed var(--mf-border); border-radius: 14px; text-align: center; background: var(--mf-surface); }
.persona-empty strong { font-size: 13.5px; font-weight: 640; }
.persona-empty span { font-size: 12.5px; color: var(--mf-text-muted); }
.persona-notice { margin: 0; padding: 10px 12px; border: 1px solid var(--mf-success-border); border-radius: 10px; background: var(--mf-success-bg); color: var(--mf-success); font-size: 13px; font-weight: 620; }

@media (max-width: 799px), (pointer: coarse) {
  .persona-memory-delete {
    opacity: 1;
    width: 36px;
    height: 36px;
  }
}

@media (max-width: 899px) {
  .persona-cards { grid-template-columns: minmax(0, 1fr); }
  .persona-card { min-height: 184px; }
  .persona-card--context { grid-column: auto; min-height: 164px; }
  .persona-styles { grid-template-columns: minmax(0, 1fr); }
  .persona-search { min-width: 0; width: 100%; }
}
@media (max-width: 799px) {
  .persona-section { gap: 12px; }
  .persona-card { padding: 22px 20px 18px; border-radius: 18px; }
  .persona-panel { padding: 14px; gap: 14px; }
  .persona-form-card { padding: 14px; }
  .persona-memory { padding: 14px; }
  .persona-importance { width: 100%; }
  .persona-importance input { width: 100%; min-width: 0; }
  .persona-field textarea,
  .persona-form-card input[type='text'],
  .persona-form-card textarea,
  .persona-search input { font-size: 16px; }
  .persona-memory-ops { flex-wrap: wrap; }
}
@media (prefers-reduced-motion: reduce) {
  .persona-card, .persona-memory, .persona-style, .persona-expand-enter-active, .persona-expand-leave-active { transition: none; }
  .persona-card:hover, .persona-style:hover:not(:disabled) { transform: none; }
}
</style>
