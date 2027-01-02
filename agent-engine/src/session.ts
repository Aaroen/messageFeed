import { existsSync, mkdirSync, readdirSync, rmSync, statSync } from "node:fs";
import { join } from "node:path";
import {
  createAgentSession,
  createMcpExtension,
  DefaultResourceLoader,
  ModelRuntime,
  SessionManager,
  SettingsManager,
  type AgentSessionEvent,
  type ExtensionFactory,
  type Skill,
} from "@earendil-works/pi-coding-agent";
import { loadGeneratedMcpConfig, writeTurnMcpConfig } from "./mcp.ts";
import { resolveMcpConfigPath } from "./mcp_admin.ts";
import { ResearchGuardController, type PiResearchGuardConfig, type ResearchMeta } from "./research_guard.ts";
import { discoverAgentResources, readRegisteredSkillContent } from "./resources.ts";
import { createSkillManageTool } from "./skill_manage.ts";
import {
  createAllowedTools,
  createSkillReadTool,
  resolveToolTimeoutMs,
  wrapToolWithTimeout,
  type ToolCallbackContext,
} from "./tools.ts";
import {
  buildContextBreakdown,
  extractNumber,
  summarizeUsageSteps,
  type PiCompactionInfo,
  type PiUsageStep,
  type PiUsageSummary,
} from "./telemetry.ts";

export interface PiTurnLLMConfig {
  provider: string;
  base_url: string;
  api_key: string;
  model: string;
  model_key?: string;
  reasoning_effort?: string;
  context_window?: number;
  max_tokens?: number;
}

export interface PiTurnHistoryItem {
  role: "user" | "assistant";
  content: string;
}

export interface PiTurnCapabilities {
  skills?: {
    allow_write?: boolean;
  };
  mcp?: {
    allowed_servers?: string[];
  };
}

export interface PiTurnRequest {
  session_key: string;
  session_id: number;
  turn_id: number;
  user_id: number;
  controller_run_id: number;
  channel: string;
  message: string;
  images?: PiTurnImageInput[];
  user_context?: string;
  web_search_mode?: string;
  search_backend_context?: string;
  enabled_tools: string[];
  active_skill?: string;
  proactive?: {
    trigger_kind?: string;
    rule_name?: string;
    rule_id?: number;
  };
  research_guard?: PiResearchGuardConfig;
  request_id?: string;
  trace_id?: string;
  capabilities?: PiTurnCapabilities;
  llm: PiTurnLLMConfig;
  history?: PiTurnHistoryItem[];
  callback?: {
    tool_execute_url?: string;
    internal_token?: string;
  };
}

export interface PiTurnImageInput {
  data: string;
  mime_type: string;
  name?: string;
}

export interface PiStreamFrame {
  type: "turn_started" | "heartbeat" | "compaction_start" | "steer_applied" | "steer_reset" | "thinking_delta" | "text_delta" | "tool_start" | "tool_end" | "usage_step" | "done" | "error";
  delta?: string;
  tool_name?: string;
  tool_call_id?: string;
  arguments?: Record<string, unknown>;
  result?: string;
  is_error?: boolean;
  duration_ms?: number;
  reply?: string;
  model_key?: string;
  pi_session_file?: string;
  usage?: Record<string, unknown>;
  usage_step?: PiUsageStep;
  usage_steps?: PiUsageStep[];
  usage_summary?: PiUsageSummary;
  research_meta?: ResearchMeta;
  error?: string;
  recoverable?: boolean;
}

export interface PiSessionAppendRequest {
  session_key: string;
  custom_type?: string;
  content: string;
  display?: boolean;
  details?: Record<string, unknown>;
}

export interface PiSessionAppendResult {
  status: "appended" | "skipped";
  reason?: string;
  entry_id?: string;
  session_file?: string;
}

export interface PiSteerRequest {
  session_key: string;
  message?: string;
  images?: PiTurnImageInput[];
  mode?: "steer" | "followUp";
}

export interface PiSteerResult {
  status: "steered" | "not_active";
  reason?: string;
  turn_id?: number;
}

interface ActivePiSessionHandle {
  session: {
    readonly isStreaming?: boolean;
    steer(text: string, images?: PiImageContent[]): Promise<unknown>;
    followUp(text: string, images?: PiImageContent[]): Promise<unknown>;
  };
  turnId: number;
  markSteered: (displayText: string) => void;
}

export interface PiCompactRequest {
  session_key: string;
  llm: PiTurnLLMConfig;
  min_tokens?: number;
  min_file_bytes?: number;
  min_idle_ms?: number;
  force?: boolean;
  custom_instructions?: string;
}

export interface PiCompactResult {
  status: "compacted" | "skipped";
  reason?: string;
  session_file?: string;
  file_bytes_before: number;
  file_bytes_after: number;
  idle_ms: number;
  tokens_before: number;
  tokens_after: number;
  summary_preview?: string;
}

const DEFAULT_COMPACT_INSTRUCTIONS =
  "请用精炼的中文结构化摘要总结历史对话，务必完整保留：1）用户的长期偏好、语言风格与推送渠道约定；2）当前活跃的定时/主动规则与未完成任务；3）最近一次重要结论与关键事实。丢弃已过期的旧新闻明细、工具中间日志及历史截图冗余描述。";

function findLatestSessionFile(sessionDir: string): string | null {
  if (!existsSync(sessionDir)) return null;
  let latestPath: string | null = null;
  let latestMtime = -1;
  for (const name of readdirSync(sessionDir)) {
    if (!name.endsWith(".jsonl")) continue;
    const full = join(sessionDir, name);
    try {
      const st = statSync(full);
      if (st.isFile() && st.mtimeMs >= latestMtime) {
        latestMtime = st.mtimeMs;
        latestPath = full;
      }
    } catch {
      // ignore vanished file
    }
  }
  return latestPath;
}

function measureActiveSession(entries: readonly unknown[]): { tokens: number; activeBytes: number } {
  let latestTokens = 0;
  let activeBytes = 0;
  for (let i = entries.length - 1; i >= 0; i -= 1) {
    const entry = entries[i] as { type?: string; message?: { role?: string; usage?: Record<string, unknown> } } | undefined;
    if (!entry) continue;
    if (entry.type === "compaction") {
      break;
    }
    try {
      activeBytes += JSON.stringify(entry).length;
    } catch {
      // ignore unserializable entry
    }
    if (latestTokens === 0 && entry.type === "message" && entry.message?.role === "assistant") {
      const usage = entry.message.usage ?? {};
      const total =
        extractNumber(usage, "totalTokens", "total_tokens") ||
        extractNumber(usage, "input", "input_tokens", "prompt_tokens") +
          extractNumber(usage, "output", "output_tokens", "completion_tokens") +
          extractNumber(usage, "cacheRead", "cache_read", "cached_tokens") +
          extractNumber(usage, "cacheWrite", "cache_write");
      if (total > 0) {
        latestTokens = Math.round(total);
      }
    }
  }
  return {
    tokens: latestTokens > 0 ? latestTokens : Math.round(activeBytes / 4),
    activeBytes,
  };
}

export interface PiSessionRuntimeOptions {
  sessionsDir: string;
  agentDir: string;
  skillsDirs: string[];
  skillsWriteDir?: string;
  extensionsDirs: string[];
  extensionsEnabled?: boolean;
  mcpConfigPath?: string;
  mcpEnabled?: boolean;
  defaultToolExecuteUrl: string;
  defaultInternalToken: string;
  fetchFn?: typeof fetch;
}

const BUILTIN_FORBIDDEN_TOOLS = new Set(["bash", "read", "write", "edit", "grep", "find", "ls", "powershell"]);
export const DEFAULT_PI_USER_AGENT = "MF/1.0";
const sessionLocks = new Map<string, Promise<void>>();
const activeSessions = new Map<string, ActivePiSessionHandle>();

export function sanitizeSessionKey(rawKey: string): string {
  const trimmed = (rawKey || "default").trim();
  const safe = trimmed.replace(/[^a-zA-Z0-9._-]/g, "_");
  return safe || "default";
}

function mapThinkingLevel(raw?: string): "off" | "minimal" | "low" | "medium" | "high" {
  switch ((raw || "").trim().toLowerCase()) {
    case "minimal":
      return "minimal";
    case "low":
      return "low";
    case "high":
    case "xhigh":
      return "high";
    case "medium":
      return "medium";
    default:
      return "off";
  }
}

export interface PiImageContent {
  type: "image";
  data: string;
  mimeType: string;
}

export const EMPTY_MESSAGE_WITH_IMAGES_PROMPT = "请结合我上传的图片回答。";

export interface ResolvedTurnCapabilities {
  allowSkillWrite: boolean;
  allowedMcpServers: string[];
}

// 未携带或显式 null 的 capabilities 一律按无能力处理，避免侧车或 Go 分步发布期间越权。
export function resolveTurnCapabilities(req: Pick<PiTurnRequest, "capabilities">): ResolvedTurnCapabilities {
  if (req.capabilities == null) {
    return { allowSkillWrite: false, allowedMcpServers: [] };
  }
  const allowed = Array.isArray(req.capabilities.mcp?.allowed_servers)
    ? req.capabilities.mcp.allowed_servers.filter((name): name is string => typeof name === "string")
    : [];
  return {
    allowSkillWrite: Boolean(req.capabilities.skills?.allow_write),
    allowedMcpServers: allowed.map((name) => name.trim()).filter(Boolean),
  };
}

export function toPiImages(images?: PiTurnImageInput[]): PiImageContent[] {
  if (!Array.isArray(images) || images.length === 0) {
    return [];
  }
  const output: PiImageContent[] = [];
  for (const image of images) {
    const data = typeof image?.data === "string" ? image.data.trim() : "";
    if (!data) continue;
    const mimeType = (typeof image?.mime_type === "string" ? image.mime_type.trim() : "") || "image/png";
    output.push({ type: "image", data, mimeType });
  }
  return output;
}

export function resolvePromptText(req: { message?: string; images?: PiTurnImageInput[] }): string {
  const text = (req.message || "").trim();
  if (text) return text;
  return toPiImages(req.images).length > 0 ? EMPTY_MESSAGE_WITH_IMAGES_PROMPT : "";
}

const EVENT_RESEARCH_BRIEF_CUSTOM_TYPE = "event_research_brief";
const PUSHED_EVENT_PREFIXES = ["[事件研究简报]", "[系统已主动推送"];

function extractMessageText(content: unknown): string {
  if (typeof content === "string") return content;
  if (!Array.isArray(content)) return "";
  return content
    .filter((item): item is { type?: string; text?: string } => Boolean(item && typeof item === "object"))
    .filter((item) => item.type === "text" && typeof item.text === "string")
    .map((item) => item.text ?? "")
    .join("\n");
}

function isPushedEventBriefText(text: string): boolean {
  const trimmed = text.trimStart();
  return PUSHED_EVENT_PREFIXES.some((prefix) => trimmed.startsWith(prefix));
}

function isPushedEventBriefCustomMessage(message: unknown): boolean {
  if (!message || typeof message !== "object") return false;
  const candidate = message as { role?: unknown; customType?: unknown; content?: unknown };
  if (candidate.role !== "custom") return false;
  if (candidate.customType === EVENT_RESEARCH_BRIEF_CUSTOM_TYPE) return true;
  return isPushedEventBriefText(extractMessageText(candidate.content));
}

const PRUNED_TOOL_IMAGE_PLACEHOLDER = "[历史工具图片已略去以节省上下文]";

function stripImagesFromToolResult(message: unknown): { message: unknown; changed: boolean } {
  if (!message || typeof message !== "object") return { message, changed: false };
  const candidate = message as { role?: unknown; content?: unknown };
  if (candidate.role !== "toolResult" || !Array.isArray(candidate.content)) {
    return { message, changed: false };
  }
  const hasImage = candidate.content.some(
    (part) => part && typeof part === "object" && (part as { type?: unknown }).type === "image",
  );
  if (!hasImage) {
    return { message, changed: false };
  }
  const kept = candidate.content.filter(
    (part) => !(part && typeof part === "object" && (part as { type?: unknown }).type === "image"),
  );
  const nextContent = kept.length > 0
    ? kept
    : [{ type: "text", text: PRUNED_TOOL_IMAGE_PLACEHOLDER }];
  return {
    message: { ...candidate, content: nextContent },
    changed: true,
  };
}

// 运行态兜底：
// 1) 将历史 JSONL 中遗留的 event_research_brief custom_message 从 LLM 对话上下文剔除，
//    防止 Pi SDK 的 convertToLlm() 把后台推送简报误转为 role="user" 消息。
// 2) 仅保留当前轮（最后一条真实 user 消息之后）toolResult 中的图片块，
//    将历史轮次 toolResult 图片剔除以避免 base64 PNG 跨轮膨胀。
export function createEventBriefContextGuardExtension(): ExtensionFactory {
  return (pi) => {
    pi.on("context", async (event) => {
      const filtered = event.messages.filter((message) => !isPushedEventBriefCustomMessage(message));
      let changed = filtered.length !== event.messages.length;
      let lastUserIndex = -1;
      for (let i = filtered.length - 1; i >= 0; i -= 1) {
        const candidate = filtered[i] as { role?: unknown } | null | undefined;
        if (candidate && candidate.role === "user") {
          lastUserIndex = i;
          break;
        }
      }
      const nextMessages = lastUserIndex >= 0
        ? filtered.map((message, index) => {
            if (index >= lastUserIndex) return message;
            const stripped = stripImagesFromToolResult(message);
            if (stripped.changed) changed = true;
            return stripped.message as typeof message;
          })
        : filtered;
      if (!changed) {
        return undefined;
      }
      return { messages: nextMessages };
    });
  };
}

export function collectRecentPushedEventBriefs(
  sessionManager: { getBranch?: () => readonly unknown[]; getEntries?: () => readonly unknown[] },
  nowMs: number = Date.now(),
  maxItems: number = 6,
  maxAgeMs: number = 24 * 60 * 60 * 1000,
  maxTotalChars: number = 1600,
): string[] {
  const rawEntries = typeof sessionManager.getBranch === "function"
    ? sessionManager.getBranch()
    : typeof sessionManager.getEntries === "function"
      ? sessionManager.getEntries()
      : [];
  const cutoffMs = nowMs - maxAgeMs;
  const collected: string[] = [];
  for (const raw of rawEntries) {
    if (!raw || typeof raw !== "object") continue;
    const entry = raw as {
      type?: unknown;
      customType?: unknown;
      timestamp?: unknown;
      content?: unknown;
      data?: { content?: unknown; appended_at?: unknown } | null;
    };
    let text = "";
    if (entry.type === "custom" && entry.customType === EVENT_RESEARCH_BRIEF_CUSTOM_TYPE) {
      text = extractMessageText(entry.data?.content);
    } else if (entry.type === "custom_message" && entry.customType === EVENT_RESEARCH_BRIEF_CUSTOM_TYPE) {
      text = extractMessageText(entry.content);
    } else {
      continue;
    }
    const rawTs = typeof entry.timestamp === "string"
      ? entry.timestamp
      : typeof entry.data?.appended_at === "string"
        ? entry.data.appended_at
        : "";
    if (rawTs) {
      const parsedMs = Date.parse(rawTs);
      if (Number.isFinite(parsedMs) && parsedMs < cutoffMs) {
        continue;
      }
    }
    const normalized = text.replace(/\s+/g, " ").trim();
    if (!normalized) continue;
    const clipped = normalized.length > 220 ? normalized.slice(0, 217) + "..." : normalized;
    collected.push(clipped);
  }
  const recent = collected.slice(-Math.max(0, maxItems));
  const bounded: string[] = [];
  let usedChars = 0;
  for (let i = recent.length - 1; i >= 0; i -= 1) {
    const item = recent[i]!;
    if (bounded.length > 0 && usedChars + item.length > maxTotalChars) {
      break;
    }
    bounded.push(item.length > maxTotalChars ? item.slice(0, maxTotalChars - 3) + "..." : item);
    usedChars += item.length;
  }
  return bounded.reverse();
}

export function buildSystemPrompt(
  req: PiTurnRequest,
  includeHistorySeed: boolean,
  skills: readonly Skill[],
  pushedEventBriefs: readonly string[] = [],
): string {
  const lines = [
    "你是 messageFeed 个人资讯与知识助手（Pi 引擎运行态）。",
    "回答准则：简洁、准确、诚实、引用真实查到的条目与来源；无法获取的信息明确说明原因，不要编造。",
    "表达规范：向用户汇报或确认操作结果时，不要提及系统内部编号、数据库 ID 或技术字段（例如 #9、#10、#16、#18、rule_id、memory_id、importance=95、target_channel、wechat_ilink 等），一律用自然语言名称描述（如“每日早报”“每日晚报”“推送偏好记忆”“个人微信”），除非用户明确要求查看内部编号。",
    "仅使用当前注册给你的资讯、历史记忆、金融行情、主动规则、订阅管理、收藏、笔记与联网工具；若需要最新订阅条目优先调用 feed_recent 或 source_latest，需要正文用 item_get。",
    "联网搜索与正文抓取优先级：若工具列表包含 keenable_search / keenable_fetch，联网搜索和网页正文提取默认优先调用它们，引用时保留原始链接；仅在返回未配置、超限、余额不足、退避或失败时再回退 web_search / web_extract；若工具列表未包含 keenable_search / keenable_fetch，则直接使用 web_search / web_extract。",
    "搜索后端说明：回答用户询问“你现在用什么搜索引擎/搜索后端”时，直接依据 <search_backend_status> 状态块如实回答当前默认后端、回退后端与 Keenable 状态，不要猜测，也不要把内置搜索工具与 MCP 混为一谈；MCP 是独立扩展，MCP 配置为空不代表没有搜索后端。",
    "金融数据规范：凡涉及实时股价、指数点位、涨跌幅、汇率、黄金原油与加密货币价格、公司估值/财报或宏观经济指标（CPI、利率、美债收益率、非农/GDP 等），必须调用 market_quote / market_history / market_fundamentals / market_macro 获取实时或官方权威数据，并在回答中标明准确时间、币种与市场状态（是否盘前/盘后/休市/延迟），禁止直接拿新闻标题或历史记忆猜测最新报价。",
    "长期记忆可用 memory_recall（action=recall 召回，action=list 查看，action=save 新增，action=delete 删除）；用户告知需要长期记住的偏好时应主动保存。",
    "主动推送规则修改请使用 proactive_rules_manage 的 update 动作，而不是删除后重建，以保留运行历史。",
    "行情监控规则：当用户希望监控股票、指数、外汇或加密货币的价格或涨跌幅阈值（如“涨跌破 2% 提醒我”、“破 10 万提醒”）时，优先使用 market_alert_manage 创建确定性 30 秒边缘触发规则（默认 direct_push 为 0-token 直推，需要分析时选 wake_agent，支持 step_pct 阶梯提醒），不要用定时 LLM cron 轮询行情。",
    `当前入口渠道：${req.channel || "web"}（会话键：${req.session_key}）。`,
    "同渠道去重与防误重推：当当前入口渠道已经是 wechat_ilink（个人微信对话）、slack（Slack 对话）或 web（网页对话）时，回复当前用户请直接输出最终内容，严禁调用 notification_send 向当前会话主动补推新闻或重推已推送简报（即使传入 blocks 也不允许）；notification_send 仅用于主动定时/事件任务或跨频道推送；交互会话中的原生图表/table/线程消息仅在用户明确要求时使用 slack_manage(action=\"post\")。",
  ];
  const slackToolsEnabled = Array.isArray(req.enabled_tools)
    && (req.enabled_tools.includes("slack_manage") || req.enabled_tools.includes("notification_send"));
  if (req.channel === "slack" || slackToolsEnabled) {
    lines.push(
      "Slack 排版与工具使用规范：Slack 通道已默认启用 Block Kit markdown 块，直接使用标准 Markdown（**粗体**、# 标题、| 列1 | 列2 | 管道表格、语言高亮代码块、列表与分隔线），Slack 会自动渲染原生表格与富文本，不要再为迁就旧版 mrkdwn 把表格拆成纯文本列表或手工改成单星号。",
      "Slack 图表与富文本规范：需要精确配色（如 A 股红涨绿跌板块柱图）、零值不留空、高清内联不折叠或超过 2 张图时，优先调用 render_chart(auto_sign_color=true) 生成出版级 PNG（默认 light 研报浅色纸感；板块/多标的涨跌排行优先用 chart_type=\"horizontal_bar\" + sort=\"desc\"，标题与副标题保持简洁，不要重复写日期或“红涨绿跌”）。render_chart 默认返回图片预览与 visual_audit 供你直接目视自检，上传前务必核查中英字重统一无方块、无裁切/无重叠、红涨绿跌与数值正负及 visual_audit 一致、0.00% 为中性灰；若发现问题请调整参数（如 chart_type、sort、sub_labels、show_summary、theme、width/height）重新调用 render_chart 修正（最多 2 轮），确认无误后再用 slack_manage(action=\"upload_image\", image_id=...) 发出。混合 blocks 中正文段落优先使用 Slack 原生 markdown block（支持标准 **粗体**、列表与代码块，总上限 12,000 字符）或 rich_text block（rich_text_section 显式 style:{\"bold\":true}，不受中文星号分词影响，table 单元格亦支持 rich_text 加粗）。原生 table 块上限 100 行 / 20 列 / 10,000 字符。",
      "Slack 管理工具习惯：需要原地刷新消息或状态看板时用 slack_manage(action=\"update\")；需要发送较长文件、CSV、代码或报告附件时用 slack_manage(action=\"upload_text\")；需要发图时用 slack_manage(action=\"upload_image\")（传 image_id 或 file_path，不要在文本里贴本地路径，且 Slack App 需具备 files:write 权限并 Reinstall to Workspace）；需要查看频道历史或线程上下文时用 slack_manage(action=\"history\" / \"thread\")；需要轻量确认时用 slack_manage(action=\"react\")。",
      "Slack 同渠道去重：在 Slack 对话中回复当前用户内容（包括带 Markdown 表格的最终答案）直接输出最终回复即可，严禁调用 notification_send(channel=\"slack\")（无论是否带 blocks 或 thread_ts）重复发送或顺手补推新闻；仅在用户明确要求原生图表/自定义 Block Kit、上传文件、回复指定线程时使用 slack_manage，或仅在跨频道/主动任务场景调用 notification_send。",
    );
  }
  if (skills.length > 0) {
    const catalog = skills.map((skill) => `- ${skill.name}: ${skill.description}`).join("\n");
    lines.push(
      "\n<available_skills>\n以下为当前已加载的专属技能。如果用户请求匹配某个技能且下文未直接展开其正文，请先调用 `skill_read` 读取完整步骤再执行：\n" +
        catalog +
        "\n</available_skills>",
    );
  }
  if (req.active_skill && req.active_skill.trim()) {
    try {
      const skillBody = readRegisteredSkillContent(skills, req.active_skill);
      lines.push(`\n<active_skill name="${req.active_skill.trim()}">\n${skillBody}\n</active_skill>`);
    } catch {
      // ignore unknown active_skill override
    }
  }
  const isResearchTurn = req.channel === "event_research" || Boolean(req.research_guard);
  if (req.proactive) {
    lines.push(
      `\n<proactive_context>\n本次为主动引擎触发（trigger_kind=${req.proactive.trigger_kind || "schedule"}, rule=${req.proactive.rule_name || ""}, rule_id=${req.proactive.rule_id || 0}）。\n如需向目标渠道（个人微信或 Slack）推送内容，请调用 \`notification_send\` 发送纯净正文（不要附加元信息、抓取统计或寒暄）。调用后你的最终回复**仅展示在网页主会话**，可用来汇报执行过程、源异常与优化建议，不会再次重复推送。\n若无值得推送的新进展，请直接回复 \`NO_PUSH: <原因>\`。\n</proactive_context>`,
    );
  }
  if (isResearchTurn) {
    lines.push(
      "\n<research_mode>\n本次为完全隔离的后台事件核实会话（只读核实，禁止修改记忆、规则或发送外部通知）。\n你的最终回复必须且只能是一个合法 JSON 对象，字段严格遵循 event-research 技能说明；严禁输出 JSON 之外的多余解释，严禁编造任何未出现在本轮工具或触发事件中的 URL 或数字。\n</research_mode>",
    );
  }
  if (!isResearchTurn && pushedEventBriefs.length > 0) {
    const renderedBriefs = pushedEventBriefs.map((item) => `- ${item}`).join("\n");
    lines.push(
      "\n<already_pushed_events>\n以下条目均已由后台主动引擎核实并推送给用户，**不是用户发送的消息**。除非用户在最新一条消息中明确点名追问其中某条，否则严禁主动回复、总结、处理、复述或再次调用推送工具发送它们；若用户明确追问某条细节，可结合此归档或调用 `event_research_get` 直接在当前对话中回答：\n" +
        renderedBriefs +
        "\n</already_pushed_events>",
    );
  }
  if (req.search_backend_context && req.search_backend_context.trim()) {
    lines.push("\n<search_backend_status>\n" + req.search_backend_context.trim() + "\n</search_backend_status>");
  }
  if (req.user_context && req.user_context.trim()) {
    lines.push("\n<user_context>\n" + req.user_context.trim() + "\n</user_context>");
  }
  if (includeHistorySeed && req.history && req.history.length > 0) {
    const rendered = req.history
      .map((item) => `[${item.role}] ${item.content.trim()}`)
      .join("\n");
    lines.push("\n<prior_conversation>\n以下是历史对话摘要，用于保持连续性：\n" + rendered + "\n</prior_conversation>");
  }
  return lines.join("\n");
}

function extractTextFromAssistantMessage(message: unknown): string {
  if (!message || typeof message !== "object") return "";
  const content = (message as { content?: unknown }).content;
  if (!Array.isArray(content)) return "";
  return content
    .filter((block): block is { type?: string; text?: string } => Boolean(block && typeof block === "object"))
    .filter((block) => block.type === "text" && typeof block.text === "string")
    .map((block) => block.text ?? "")
    .join("");
}

function formatToolResultText(result: unknown): string {
  if (typeof result === "string") return result;
  if (!result || typeof result !== "object") return "";
  const content = (result as { content?: unknown }).content;
  if (Array.isArray(content)) {
    const texts = content
      .filter((item): item is { text?: string } => Boolean(item && typeof item === "object"))
      .map((item) => item.text ?? "")
      .filter(Boolean);
    if (texts.length > 0) return texts.join("\n");
  }
  try {
    return JSON.stringify(result);
  } catch {
    return String(result);
  }
}

export async function withSessionLock<T>(
  sessionKey: string,
  fn: () => Promise<T>,
  abortSignal?: AbortSignal,
): Promise<T> {
  if (abortSignal?.aborted) {
    throw abortSignal.reason ?? new Error("aborted before acquiring session lock");
  }
  const previous = sessionLocks.get(sessionKey) ?? Promise.resolve();
  let release!: () => void;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  const chained = previous.then(() => gate);
  sessionLocks.set(sessionKey, chained);

  let abortedWhileWaiting = false;
  try {
    if (abortSignal) {
      await new Promise<void>((resolve, reject) => {
        const onAbort = () => {
          abortedWhileWaiting = true;
          reject(abortSignal.reason ?? new Error("aborted while waiting for session lock"));
        };
        if (abortSignal.aborted) {
          onAbort();
          return;
        }
        abortSignal.addEventListener("abort", onAbort, { once: true });
        previous.then(
          () => {
            abortSignal.removeEventListener("abort", onAbort);
            resolve();
          },
          (err) => {
            abortSignal.removeEventListener("abort", onAbort);
            reject(err);
          },
        );
      });
    } else {
      await previous;
    }
    if (abortSignal?.aborted) {
      abortedWhileWaiting = true;
      throw abortSignal.reason ?? new Error("aborted before running session task");
    }
    return await fn();
  } finally {
    if (abortedWhileWaiting) {
      void previous.finally(() => {
        release();
        if (sessionLocks.get(sessionKey) === chained) {
          sessionLocks.delete(sessionKey);
        }
      });
    } else {
      release();
      if (sessionLocks.get(sessionKey) === chained) {
        sessionLocks.delete(sessionKey);
      }
    }
  }
}

export async function runPiTurn(
  req: PiTurnRequest,
  runtimeOpts: PiSessionRuntimeOptions,
  emit: (frame: PiStreamFrame) => void | Promise<void>,
  abortSignal?: AbortSignal,
): Promise<void> {
  const safeKey = sanitizeSessionKey(req.session_key);

  return withSessionLock(safeKey, async () => {
    const sessionDir = join(runtimeOpts.sessionsDir, safeKey);
    mkdirSync(sessionDir, { recursive: true });
    mkdirSync(runtimeOpts.agentDir, { recursive: true });

    const thinkingLevel = mapThinkingLevel(req.llm.reasoning_effort);
    const providerSlug = "mf-" + (req.llm.provider || "openai").toLowerCase().replace(/[^a-z0-9_-]/g, "_");
    const baseUrl = (req.llm.base_url || "").trim().replace(/\/+$/, "") || "https://api.openai.com/v1";

    const modelRuntime = await ModelRuntime.create({
      authPath: join(runtimeOpts.agentDir, "auth.json"),
      modelsPath: null,
      allowModelNetwork: false,
      refreshOnCreate: false,
    });

    modelRuntime.registerProvider(providerSlug, {
      name: req.llm.provider || "messagefeed",
      baseUrl,
      apiKey: req.llm.api_key,
      api: "openai-completions",
      authHeader: true,
      headers: {
        "User-Agent": DEFAULT_PI_USER_AGENT,
      },
      models: [
        {
          id: req.llm.model,
          name: req.llm.model,
          api: "openai-completions",
          reasoning: thinkingLevel !== "off",
          input: ["text", "image"],
          cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 },
          contextWindow: req.llm.context_window && req.llm.context_window > 0 ? req.llm.context_window : 128000,
          maxTokens: req.llm.max_tokens && req.llm.max_tokens > 0 ? req.llm.max_tokens : 8192,
        },
      ],
    });
    await modelRuntime.setRuntimeApiKey(providerSlug, req.llm.api_key);
    const model = modelRuntime.getModel(providerSlug, req.llm.model);
    if (!model) {
      throw new Error(`failed to resolve model ${providerSlug}/${req.llm.model}`);
    }

    const sessionManager = SessionManager.continueRecent(sessionDir, sessionDir);
    const isFreshPiSession = typeof sessionManager.buildSessionProjection === "function"
      ? (sessionManager.getEntries?.().length ?? 0) === 0
      : true;

    const callbackCtx: ToolCallbackContext = {
      userId: req.user_id,
      sessionId: req.session_id,
      turnId: req.turn_id,
      controllerRunId: req.controller_run_id,
      channel: req.channel,
      message: req.message,
      requestId: req.request_id,
      traceId: req.trace_id,
      toolExecuteUrl: req.callback?.tool_execute_url || runtimeOpts.defaultToolExecuteUrl,
      internalToken: req.callback?.internal_token || runtimeOpts.defaultInternalToken,
      fetchFn: runtimeOpts.fetchFn,
    };

    const resources = discoverAgentResources({
      skillsDirs: runtimeOpts.skillsDirs,
      extensionsDirs: runtimeOpts.extensionsDirs,
      extensionsEnabled: runtimeOpts.extensionsEnabled !== false,
    });
    const isResearchTurn = req.channel === "event_research" || Boolean(req.research_guard);
    const turnCapabilities = resolveTurnCapabilities(req);
    let mcpTurnDir: string | undefined;
    let useMcpExtension = false;
    if (!isResearchTurn && runtimeOpts.mcpEnabled !== false && turnCapabilities.allowedMcpServers.length > 0) {
      const candidateDir = join(sessionDir, `.mcp-turn-${sanitizeSessionKey(String(req.turn_id || 0))}`);
      rmSync(candidateDir, { recursive: true, force: true });
      const mcpSummary = writeTurnMcpConfig({
        configPath: runtimeOpts.mcpConfigPath,
        agentDir: runtimeOpts.agentDir,
        enabled: runtimeOpts.mcpEnabled,
        allowedServers: turnCapabilities.allowedMcpServers,
        targetAgentDir: candidateDir,
      });
      if (mcpSummary.servers.length > 0) {
        mcpTurnDir = candidateDir;
        useMcpExtension = true;
      }
    }

    try {
    let activeSessionRef: { setActiveToolsByName?: (names: string[]) => void; abort: () => Promise<void> } | undefined;
    let wrapUpAbortTimer: ReturnType<typeof setTimeout> | undefined;
    let researchGuard: ResearchGuardController | undefined;
    if (isResearchTurn) {
      researchGuard = new ResearchGuardController(req.research_guard, {
        onSoftBudgetReached: () => {
          try {
            activeSessionRef?.setActiveToolsByName?.([]);
          } catch {
            // session may already be disposing
          }
          if (!wrapUpAbortTimer) {
            const wrapTimeout = researchGuard?.wrapUpTimeoutMs ?? 45_000;
            wrapUpAbortTimer = setTimeout(() => {
              void activeSessionRef?.abort();
            }, wrapTimeout);
            if (typeof wrapUpAbortTimer.unref === "function") {
              wrapUpAbortTimer.unref();
            }
          }
        },
        onHardAbort: () => {
          void activeSessionRef?.abort();
        },
      });
      researchGuard.recordObservedUrls(req.message);
    }

    const allowedTools = createAllowedTools(callbackCtx, req.enabled_tools, {
      skillsDir: runtimeOpts.skillsWriteDir,
      mcpConfigPath: resolveMcpConfigPath(runtimeOpts.mcpConfigPath, runtimeOpts.agentDir),
      mcpEnabled: !isResearchTurn && runtimeOpts.mcpEnabled,
      readOnlyMemory: isResearchTurn ? (req.research_guard?.read_only_memory ?? true) : false,
      toolGuard: researchGuard,
    });
    const skillTools = runtimeOpts.skillsWriteDir && !req.proactive && !isResearchTurn && turnCapabilities.allowSkillWrite
      ? [createSkillManageTool({ skillsDir: runtimeOpts.skillsWriteDir, allowWrite: true })]
      : [];
    const customTools = (
      resources.skills.length > 0 || skillTools.length > 0
        ? [...allowedTools, ...skillTools, createSkillReadTool(resources.skills)]
        : allowedTools
    ).map((tool) => wrapToolWithTimeout(tool, resolveToolTimeoutMs(tool.name, researchGuard?.perToolTimeoutMs)));

    const pushedEventBriefs = collectRecentPushedEventBriefs(sessionManager);
    const resolvedSystemPrompt = buildSystemPrompt(req, isFreshPiSession, resources.skills, pushedEventBriefs);
    const configuredContextWindow = req.llm.context_window && req.llm.context_window > 0 ? req.llm.context_window : 128000;
    const settingsManager = SettingsManager.inMemory();
    const isolatedMcpConfigPath = mcpTurnDir ? join(mcpTurnDir, "mcp.json") : "";
    const extensionFactories: ExtensionFactory[] = [createEventBriefContextGuardExtension()];
    if (useMcpExtension) {
      extensionFactories.push(createMcpExtension({ loadConfig: () => loadGeneratedMcpConfig(isolatedMcpConfigPath) }));
    }
    const resourceLoader = new DefaultResourceLoader({
      cwd: sessionDir,
      agentDir: mcpTurnDir ?? runtimeOpts.agentDir,
      settingsManager,
      noExtensions: runtimeOpts.extensionsEnabled === false && !useMcpExtension,
      disabledBuiltinExtensions: useMcpExtension ? [] : ["mcp"],
      extensionFactories,
      additionalExtensionPaths: resources.extensionPaths,
      noSkills: false,
      additionalSkillPaths: resources.skillDirs,
      skillsOverride: () => ({
        skills: resources.skills,
        diagnostics: resources.diagnostics,
      }),
      noPromptTemplates: true,
      noThemes: true,
      noContextFiles: true,
      systemPrompt: resolvedSystemPrompt,
    });
    await resourceLoader.reload();

    const { session } = await createAgentSession({
      cwd: sessionDir,
      agentDir: runtimeOpts.agentDir,
      modelRuntime,
      model,
      thinkingLevel,
      noTools: customTools.length > 0 || resources.extensionPaths.length > 0 || useMcpExtension ? "builtin" : "all",
      customTools,
      resourceLoader,
      sessionManager,
      settingsManager,
    });
    if (typeof session.bindExtensions === "function") {
      await session.bindExtensions({});
    }
    activeSessionRef = session;

    let softDurationTimer: ReturnType<typeof setTimeout> | undefined;
    let hardDurationTimer: ReturnType<typeof setTimeout> | undefined;
    let stepIdleTimer: ReturnType<typeof setTimeout> | undefined;
    const resetStepIdleTimer = () => {
      if (!researchGuard) return;
      if (stepIdleTimer) clearTimeout(stepIdleTimer);
      stepIdleTimer = setTimeout(() => {
        void session.abort();
      }, researchGuard.stepIdleTimeoutMs);
      if (typeof stepIdleTimer.unref === "function") {
        stepIdleTimer.unref();
      }
    };
    if (researchGuard) {
      softDurationTimer = setTimeout(() => {
        researchGuard?.triggerWrapUp("达到软时长上限");
      }, researchGuard.softDurationMs);
      if (typeof softDurationTimer.unref === "function") softDurationTimer.unref();

      hardDurationTimer = setTimeout(() => {
        void session.abort();
      }, researchGuard.hardDurationMs);
      if (typeof hardDurationTimer.unref === "function") hardDurationTimer.unref();

      resetStepIdleTimer();
    }

    const activeTools = session.getActiveToolNames?.() ?? [];
    for (const toolName of activeTools) {
      if (BUILTIN_FORBIDDEN_TOOLS.has(toolName)) {
        session.dispose();
        throw new Error(`forbidden builtin tool exposed in pi session: ${toolName}`);
      }
    }

    let textStreamed = "";
    let lastAssistantText = "";
    let steeredCount = 0;
    let resetTextOnNextAssistant = false;
    let lastUsage: Record<string, unknown> | undefined;
    let streamError = "";
    const usageSteps: PiUsageStep[] = [];
    let compactionInfo: PiCompactionInfo | undefined;

    let stepIndex = 0;
    let stepStartedAt = 0;
    let stepFirstTokenAt = 0;
    let stepFirstTextAt = 0;
    let stepThinkingStartAt = 0;
    let stepThinkingMs = 0;
    let stepToolMs = 0;
    let stepToolsUsed: string[] = [];

    const sessionHandle: ActivePiSessionHandle = {
      session,
      turnId: req.turn_id,
      markSteered: (displayText: string) => {
        steeredCount += 1;
        resetTextOnNextAssistant = true;
        void emit({ type: "steer_applied", delta: displayText });
      },
    };
    if (req.channel !== "event_research") {
      activeSessions.set(safeKey, sessionHandle);
    }

    const resetStepTimers = () => {
      if (stepStartedAt === 0) {
        stepStartedAt = Date.now();
      }
      stepFirstTokenAt = 0;
      stepFirstTextAt = 0;
      stepThinkingStartAt = 0;
      stepThinkingMs = 0;
    };

    const unsubscribe = session.subscribe((event: AgentSessionEvent) => {
      if (event.type === "turn_start") {
        if (stepStartedAt === 0) {
          stepStartedAt = Date.now();
        }
      } else if (event.type === "message_start") {
        const msg = (event as { message?: { role?: string } }).message;
        if (msg?.role === "user" && stepIndex > 0 && !resetTextOnNextAssistant) {
          steeredCount += 1;
          resetTextOnNextAssistant = true;
        }
        if (!msg || msg.role === "assistant") {
          if (resetTextOnNextAssistant) {
            textStreamed = "";
            lastAssistantText = "";
            resetTextOnNextAssistant = false;
            void emit({ type: "steer_reset" });
          }
          resetStepTimers();
        }
      } else if (event.type === "message_update") {
        const sub = event.assistantMessageEvent;
        const nowMs = Date.now();
        if (sub.type === "thinking_delta" && sub.delta) {
          resetStepIdleTimer();
          if (!stepFirstTokenAt) stepFirstTokenAt = nowMs;
          if (!stepThinkingStartAt) stepThinkingStartAt = nowMs;
          void emit({ type: "thinking_delta", delta: sub.delta });
        } else if (sub.type === "text_delta" && sub.delta) {
          resetStepIdleTimer();
          if (!stepFirstTokenAt) stepFirstTokenAt = nowMs;
          if (!stepFirstTextAt) {
            stepFirstTextAt = nowMs;
            if (stepThinkingStartAt > 0) {
              stepThinkingMs += Math.max(0, nowMs - stepThinkingStartAt);
              stepThinkingStartAt = 0;
            }
          }
          textStreamed += sub.delta;
          void emit({ type: "text_delta", delta: sub.delta });
        } else if (sub.type === "error") {
          const msgObj = sub.error as { errorMessage?: string } | undefined;
          streamError = msgObj?.errorMessage || "model stream failed";
        }
      } else if (event.type === "tool_execution_start") {
        resetStepIdleTimer();
        if (event.toolName) stepToolsUsed.push(event.toolName);
        void emit({
          type: "tool_start",
          tool_name: event.toolName,
          tool_call_id: event.toolCallId,
          arguments: (event.args ?? {}) as Record<string, unknown>,
        });
      } else if (event.type === "tool_execution_end") {
        resetStepIdleTimer();
        const durMs = typeof event.durationMs === "number" ? Math.round(event.durationMs) : 0;
        if (durMs > 0) stepToolMs += durMs;
        void emit({
          type: "tool_end",
          tool_name: event.toolName,
          tool_call_id: event.toolCallId,
          result: formatToolResultText(event.result),
          is_error: Boolean(event.isError),
          duration_ms: typeof event.durationMs === "number" ? Math.round(event.durationMs) : undefined,
        });
      } else if (event.type === "compaction_start") {
        void emit({ type: "compaction_start" });
      } else if (event.type === "compaction_end") {
        const ce = event as { result?: { tokensBefore?: number }; tokensBefore?: number };
        const before = ce.result?.tokensBefore ?? ce.tokensBefore ?? 0;
        const afterUsage = typeof session.getContextUsage === "function" ? session.getContextUsage() : undefined;
        if (before > 0) {
          compactionInfo = {
            tokens_before: before,
            tokens_after: afterUsage?.tokens ?? 0,
          };
        }
      } else if (event.type === "message_end") {
        const msg = event.message as {
          role?: string;
          usage?: Record<string, unknown>;
          errorMessage?: string;
          stopReason?: string;
          model?: string;
          provider?: string;
          responseId?: string;
          durationMs?: number;
        };
        if (msg?.role === "assistant") {
          const endMs = Date.now();
          if (stepThinkingStartAt > 0) {
            stepThinkingMs += Math.max(0, endMs - stepThinkingStartAt);
            stepThinkingStartAt = 0;
          }
          if (msg.usage) lastUsage = msg.usage;
          const extracted = extractTextFromAssistantMessage(msg);
          if (extracted) {
            lastAssistantText = extracted;
          }
          if (msg.stopReason === "error" && msg.errorMessage) {
            streamError = msg.errorMessage;
          }

          stepIndex += 1;
          const usage = msg.usage ?? {};
          const inputTokens = extractNumber(usage, "input", "input_tokens", "prompt_tokens");
          const outputTokens = extractNumber(usage, "output", "output_tokens", "completion_tokens");
          const cacheReadTokens = extractNumber(usage, "cacheRead", "cache_read", "cached_tokens");
          const cacheWriteTokens = extractNumber(usage, "cacheWrite", "cache_write");
          const reasoningTokens = extractNumber(usage, "reasoning", "reasoning_tokens");
          const totalTokens = extractNumber(usage, "totalTokens", "total_tokens") || (inputTokens + outputTokens + cacheReadTokens + cacheWriteTokens);
          const costObj = (usage.cost && typeof usage.cost === "object" ? usage.cost : {}) as Record<string, unknown>;
          const costTotal = extractNumber(costObj, "total");
          const costFromProvider = Boolean(costObj.totalFromProvider);

          const ctxUsage = typeof session.getContextUsage === "function" ? session.getContextUsage() : undefined;
          const promptTotal = inputTokens + cacheReadTokens + cacheWriteTokens;
          const contextTokens = ctxUsage?.tokens && ctxUsage.tokens > 0 ? ctxUsage.tokens : promptTotal;
          const contextWindow = ctxUsage?.contextWindow && ctxUsage.contextWindow > 0 ? ctxUsage.contextWindow : configuredContextWindow;
          const contextPercent = contextWindow > 0 ? Number(((contextTokens / contextWindow) * 100).toFixed(2)) : 0;
          const cacheHitRatio = promptTotal > 0 ? Number((cacheReadTokens / promptTotal).toFixed(4)) : 0;

          const totalMs = typeof msg.durationMs === "number" && msg.durationMs > 0
            ? Math.round(msg.durationMs)
            : Math.max(1, endMs - stepStartedAt);
          const ttftMs = stepFirstTokenAt > 0 ? Math.max(1, stepFirstTokenAt - stepStartedAt) : totalMs;
          const ttctMs = stepFirstTextAt > 0 ? Math.max(0, stepFirstTextAt - stepStartedAt) : ttftMs;
          const genMs = Math.max(1, endMs - (stepFirstTokenAt || stepStartedAt));
          const tokensPerSec = outputTokens > 0 ? Number((outputTokens / (genMs / 1000)).toFixed(1)) : 0;

          const entries = typeof sessionManager.getEntries === "function" ? sessionManager.getEntries() : [];
          const breakdown = buildContextBreakdown({
            systemPrompt: resolvedSystemPrompt,
            tools: customTools.map((t) => ({ name: t.name, description: t.description, parameters: t.parameters })),
            sessionEntries: entries,
            currentMessage: resolvePromptText(req),
            targetInputTokens: contextTokens > 0 ? contextTokens : undefined,
          });

          const stepLabel = stepToolsUsed.length > 0
            ? `Step ${stepIndex} · ${Array.from(new Set(stepToolsUsed)).slice(0, 2).join(" + ")}`
            : `Step ${stepIndex} · 模型回答`;

          let cacheMissReason: string | undefined;
          if (promptTotal > 500 && cacheReadTokens === 0) {
            cacheMissReason = isFreshPiSession ? "首轮对话：正在建立提示词前缀缓存" : "本步未命中提示词缓存（可能因空闲超 TTL 或前缀变化）";
          }

          const stepPayload: PiUsageStep = {
            step_index: stepIndex,
            label: stepLabel,
            model_provider: msg.provider || req.llm.provider,
            model: msg.model || req.llm.model,
            input_tokens: inputTokens,
            output_tokens: outputTokens,
            cache_read_tokens: cacheReadTokens,
            cache_write_tokens: cacheWriteTokens,
            reasoning_tokens: reasoningTokens,
            total_tokens: totalTokens,
            cost_total: costTotal,
            cost_total_from_provider: costFromProvider,
            context_tokens: contextTokens,
            context_window: contextWindow,
            context_percent: contextPercent,
            cache_hit_ratio: cacheHitRatio,
            ttft_ms: ttftMs,
            ttct_ms: ttctMs,
            thinking_ms: stepThinkingMs,
            tool_ms: stepToolMs,
            total_ms: totalMs,
            tokens_per_sec: tokensPerSec,
            context_breakdown: breakdown,
            cache_miss_reason: cacheMissReason,
            response_id: msg.responseId,
          };
          usageSteps.push(stepPayload);
          stepToolMs = 0;
          stepToolsUsed = [];
          stepStartedAt = 0;
          void emit({ type: "usage_step", usage_step: stepPayload });
        }
      }
    });

    const onAbort = () => {
      void session.abort();
    };
    abortSignal?.addEventListener("abort", onAbort, { once: true });

    try {
      stepStartedAt = Date.now();
      await session.prompt(resolvePromptText(req), { expandPromptTemplates: true, images: toPiImages(req.images) });
      const finalReply = (steeredCount > 0 && lastAssistantText.trim()
        ? lastAssistantText
        : textStreamed || lastAssistantText).trim();
      if (!finalReply) {
        await emit({
          type: "error",
          error: streamError || "pi session produced empty response",
          recoverable: textStreamed.length === 0,
        });
        return;
      }
      const usageSummary = summarizeUsageSteps(usageSteps, configuredContextWindow, compactionInfo);
      await emit({
        type: "done",
        reply: finalReply,
        model_key: req.llm.model_key || `${req.llm.provider}/${req.llm.model}`,
        pi_session_file: sessionManager.getSessionFile() || sessionDir,
        usage: lastUsage,
        usage_steps: usageSteps,
        usage_summary: usageSummary,
        research_meta: researchGuard?.getMeta(),
      });
    } finally {
      if (softDurationTimer) clearTimeout(softDurationTimer);
      if (hardDurationTimer) clearTimeout(hardDurationTimer);
      if (stepIdleTimer) clearTimeout(stepIdleTimer);
      if (wrapUpAbortTimer) clearTimeout(wrapUpAbortTimer);
      if (activeSessions.get(safeKey) === sessionHandle) {
        activeSessions.delete(safeKey);
      }
      abortSignal?.removeEventListener("abort", onAbort);
      unsubscribe();
      session.dispose();
      if (req.research_guard?.ephemeral_cleanup) {
        try {
          rmSync(sessionDir, { recursive: true, force: true });
        } catch {
          // ignore cleanup failure
        }
      }
    }
    } finally {
      if (mcpTurnDir) {
        try {
          rmSync(mcpTurnDir, { recursive: true, force: true });
        } catch {
          // ignore cleanup failure
        }
      }
    }
  }, abortSignal);
}

export async function steerPiSession(req: PiSteerRequest): Promise<PiSteerResult> {
  const safeKey = sanitizeSessionKey(req.session_key);
  const handle = activeSessions.get(safeKey);
  if (!handle || !handle.session.isStreaming) {
    return { status: "not_active", reason: "session_not_streaming" };
  }
  const rawText = (req.message || "").trim();
  const piImages = toPiImages(req.images);
  if (!rawText && piImages.length === 0) {
    return { status: "not_active", reason: "empty_input" };
  }
  const wrappedText = rawText
    ? `[用户运行中补充引导，请结合已查到的资料顺势调整方向，融合到最终一次性回复中，不要重复前面已说过的内容：]\n${rawText}`
    : "[用户运行中补充发送了图片，请结合当前进度综合回答。]";
  const displayText = rawText || EMPTY_MESSAGE_WITH_IMAGES_PROMPT;
  if (req.mode === "followUp") {
    await handle.session.followUp(wrappedText, piImages.length > 0 ? piImages : undefined);
  } else {
    await handle.session.steer(wrappedText, piImages.length > 0 ? piImages : undefined);
  }
  handle.markSteered(displayText);
  return { status: "steered", turn_id: handle.turnId };
}

export async function appendPiSessionEntry(
  req: PiSessionAppendRequest,
  runtimeOpts: PiSessionRuntimeOptions,
): Promise<PiSessionAppendResult> {
  const safeKey = sanitizeSessionKey(req.session_key);
  const content = (req.content || "").trim();
  if (!content) {
    return { status: "skipped", reason: "empty_content" };
  }
  return withSessionLock(safeKey, async () => {
    const sessionDir = join(runtimeOpts.sessionsDir, safeKey);
    const sessionFile = findLatestSessionFile(sessionDir);
    if (!sessionFile) {
      return { status: "skipped", reason: "no_existing_session" };
    }
    const sessionManager = SessionManager.continueRecent(sessionDir, sessionDir);
    const entryId = sessionManager.appendCustomEntry(
      (req.custom_type || "").trim() || EVENT_RESEARCH_BRIEF_CUSTOM_TYPE,
      {
        content,
        display: req.display !== false,
        details: req.details,
        appended_at: new Date().toISOString(),
      },
    );
    return {
      status: "appended",
      entry_id: entryId,
      session_file: sessionManager.getSessionFile() || sessionFile,
    };
  });
}

export async function compactPiSession(
  req: PiCompactRequest,
  runtimeOpts: PiSessionRuntimeOptions,
  abortSignal?: AbortSignal,
): Promise<PiCompactResult> {
  const safeKey = sanitizeSessionKey(req.session_key);
  if (!req.force && sessionLocks.has(safeKey)) {
    return {
      status: "skipped",
      reason: "session_busy",
      file_bytes_before: 0,
      file_bytes_after: 0,
      idle_ms: 0,
      tokens_before: 0,
      tokens_after: 0,
    };
  }

  return withSessionLock(safeKey, async () => {
    const sessionDir = join(runtimeOpts.sessionsDir, safeKey);
    const sessionFile = findLatestSessionFile(sessionDir);
    if (!sessionFile) {
      return {
        status: "skipped",
        reason: "no_session",
        file_bytes_before: 0,
        file_bytes_after: 0,
        idle_ms: 0,
        tokens_before: 0,
        tokens_after: 0,
      };
    }

    const statBefore = statSync(sessionFile);
    const fileBytesBefore = statBefore.size;
    const idleMs = Math.max(0, Math.round(Date.now() - statBefore.mtimeMs));

    if (!req.force && req.min_idle_ms && req.min_idle_ms > 0 && idleMs < req.min_idle_ms) {
      return {
        status: "skipped",
        reason: "session_active",
        session_file: sessionFile,
        file_bytes_before: fileBytesBefore,
        file_bytes_after: fileBytesBefore,
        idle_ms: idleMs,
        tokens_before: 0,
        tokens_after: 0,
      };
    }

    const sessionManager = SessionManager.continueRecent(sessionDir, sessionDir);
    const entries = typeof sessionManager.getEntries === "function" ? sessionManager.getEntries() : [];
    const active = measureActiveSession(entries);
    const tokensBefore = active.tokens;

    if (!req.force) {
      const minTokens = req.min_tokens ?? 80_000;
      const minFileBytes = req.min_file_bytes ?? 0;
      const belowTokens = minTokens <= 0 || tokensBefore < minTokens;
      const belowBytes = minFileBytes <= 0 || active.activeBytes < minFileBytes;
      if (belowTokens && belowBytes) {
        return {
          status: "skipped",
          reason: "below_threshold",
          session_file: sessionFile,
          file_bytes_before: fileBytesBefore,
          file_bytes_after: fileBytesBefore,
          idle_ms: idleMs,
          tokens_before: tokensBefore,
          tokens_after: tokensBefore,
        };
      }
    }

    mkdirSync(runtimeOpts.agentDir, { recursive: true });
    const providerSlug = "mf-" + (req.llm.provider || "openai").toLowerCase().replace(/[^a-z0-9_-]/g, "_");
    const baseUrl = (req.llm.base_url || "").trim().replace(/\/+$/, "") || "https://api.openai.com/v1";
    const configuredContextWindow = req.llm.context_window && req.llm.context_window > 0 ? req.llm.context_window : 128000;

    const modelRuntime = await ModelRuntime.create({
      authPath: join(runtimeOpts.agentDir, "auth.json"),
      modelsPath: null,
      allowModelNetwork: false,
      refreshOnCreate: false,
    });
    modelRuntime.registerProvider(providerSlug, {
      name: req.llm.provider || "messagefeed",
      baseUrl,
      apiKey: req.llm.api_key,
      api: "openai-completions",
      authHeader: true,
      headers: {
        "User-Agent": DEFAULT_PI_USER_AGENT,
      },
      models: [
        {
          id: req.llm.model,
          name: req.llm.model,
          api: "openai-completions",
          reasoning: false,
          input: ["text", "image"],
          cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 },
          contextWindow: configuredContextWindow,
          maxTokens: req.llm.max_tokens && req.llm.max_tokens > 0 ? req.llm.max_tokens : 8192,
        },
      ],
    });
    await modelRuntime.setRuntimeApiKey(providerSlug, req.llm.api_key);
    const model = modelRuntime.getModel(providerSlug, req.llm.model);
    if (!model) {
      throw new Error(`failed to resolve model ${providerSlug}/${req.llm.model}`);
    }

    const settingsManager = SettingsManager.inMemory();
    const resourceLoader = new DefaultResourceLoader({
      cwd: sessionDir,
      agentDir: runtimeOpts.agentDir,
      settingsManager,
      noExtensions: true,
      disabledBuiltinExtensions: ["mcp"],
      noSkills: true,
      noPromptTemplates: true,
      noThemes: true,
      noContextFiles: true,
    });
    await resourceLoader.reload();

    const { session } = await createAgentSession({
      cwd: sessionDir,
      agentDir: runtimeOpts.agentDir,
      modelRuntime,
      model,
      thinkingLevel: "off",
      noTools: "all",
      customTools: [],
      resourceLoader,
      sessionManager,
      settingsManager,
    });

    const onAbort = () => {
      session.abortCompaction?.();
    };
    abortSignal?.addEventListener("abort", onAbort, { once: true });

    try {
      const instructions = (req.custom_instructions || "").trim() || DEFAULT_COMPACT_INSTRUCTIONS;
      let compactRes: { summary?: string; tokensBefore?: number } | undefined;
      try {
        compactRes = (await session.compact(instructions)) as { summary?: string; tokensBefore?: number } | undefined;
      } catch (err) {
        const msg = err instanceof Error ? err.message : String(err);
        if (/nothing to compact|already compacted|not enough|too short/i.test(msg)) {
          return {
            status: "skipped",
            reason: "nothing_to_compact",
            session_file: sessionFile,
            file_bytes_before: fileBytesBefore,
            file_bytes_after: fileBytesBefore,
            idle_ms: idleMs,
            tokens_before: tokensBefore,
            tokens_after: tokensBefore,
          };
        }
        throw err;
      }
      const tokensAfter = session.getContextUsage?.()?.tokens ?? 0;
      const fileBytesAfter = existsSync(sessionFile) ? statSync(sessionFile).size : fileBytesBefore;
      const summary = typeof compactRes?.summary === "string" ? compactRes.summary.trim() : "";
      if (!summary && tokensAfter === tokensBefore) {
        return {
          status: "skipped",
          reason: "nothing_to_compact",
          session_file: sessionFile,
          file_bytes_before: fileBytesBefore,
          file_bytes_after: fileBytesAfter,
          idle_ms: idleMs,
          tokens_before: compactRes?.tokensBefore || tokensBefore,
          tokens_after: tokensAfter,
        };
      }
      return {
        status: "compacted",
        session_file: sessionFile,
        file_bytes_before: fileBytesBefore,
        file_bytes_after: fileBytesAfter,
        idle_ms: idleMs,
        tokens_before: compactRes?.tokensBefore || tokensBefore,
        tokens_after: tokensAfter,
        summary_preview: summary.slice(0, 240),
      };
    } finally {
      abortSignal?.removeEventListener("abort", onAbort);
      session.dispose();
    }
  }, abortSignal);
}
