import type { ToolDefinition } from "@earendil-works/pi-coding-agent";
import { Type } from "typebox";

export interface ToolCallbackContext {
  userId: number;
  sessionId: number;
  turnId: number;
  controllerRunId: number;
  channel: string;
  message: string;
  requestId?: string;
  traceId?: string;
  toolExecuteUrl: string;
  internalToken: string;
  fetchFn?: typeof fetch;
}

export const PHASE1_TOOL_ALLOWLIST = [
  "feed_recent",
  "source_latest",
  "history_query",
  "memory_recall",
  "web_search",
  "web_extract",
] as const;

export type Phase1ToolName = (typeof PHASE1_TOOL_ALLOWLIST)[number];

interface ToolSpec {
  name: Phase1ToolName;
  label: string;
  description: string;
  promptSnippet: string;
  parameters: ReturnType<typeof Type.Object>;
}

const TOOL_SPECS: Record<Phase1ToolName, ToolSpec> = {
  feed_recent: {
    name: "feed_recent",
    label: "查询最近资讯",
    description: "读取当前用户最近订阅的资讯条目，可按关键词、小时窗口、来源或分类筛选。",
    promptSnippet: "Query user's recent subscribed feed items with optional keyword, hours, source_name, category filters.",
    parameters: Type.Object({
      query: Type.Optional(Type.String({ description: "关键词过滤，多个词用空格分隔。" })),
      hours: Type.Optional(Type.Integer({ description: "回溯小时数，例如 24 或 72。" })),
      limit: Type.Optional(Type.Integer({ description: "返回条数上限，建议 5-20。" })),
      source_name: Type.Optional(Type.String({ description: "按订阅源名称过滤。" })),
      category: Type.Optional(Type.String({ description: "按订阅分类过滤。" })),
    }),
  },
  source_latest: {
    name: "source_latest",
    label: "查询来源最新条目",
    description: "按来源名称或来源 ID 查询该订阅源的最新条目内容。",
    promptSnippet: "Fetch latest items from a specific feed source by source_name or source_id.",
    parameters: Type.Object({
      source_name: Type.Optional(Type.String({ description: "订阅源名称或别名。" })),
      source_id: Type.Optional(Type.Integer({ description: "订阅源 ID。" })),
      limit: Type.Optional(Type.Integer({ description: "返回条数上限。" })),
      hours: Type.Optional(Type.Integer({ description: "回溯小时数。" })),
      query: Type.Optional(Type.String({ description: "可选关键词过滤。" })),
    }),
  },
  history_query: {
    name: "history_query",
    label: "查询历史聊天",
    description: "按关键词、时间范围或会话边界检索当前用户的长期会话历史。",
    promptSnippet: "Search or inspect user's conversation history by mode (search, time_range, earliest, latest), query, or time_hint.",
    parameters: Type.Object({
      mode: Type.Optional(
        Type.Union([
          Type.Literal("search"),
          Type.Literal("time_range"),
          Type.Literal("earliest"),
          Type.Literal("latest"),
        ], { description: "查询模式，默认 search。" }),
      ),
      query: Type.Optional(Type.String({ description: "搜索关键词，earliest/latest 模式可留空。" })),
      time_hint: Type.Optional(Type.String({ description: "自然语言时间范围，例如 昨天、上周。" })),
      role: Type.Optional(
        Type.Union([Type.Literal("user"), Type.Literal("assistant")], {
          description: "可选按角色过滤。",
        }),
      ),
      limit: Type.Optional(Type.Integer({ description: "返回条数，默认 8，最大 20。" })),
    }),
  },
  memory_recall: {
    name: "memory_recall",
    label: "检索记忆事实",
    description: "从用户的长期事实记忆库召回相关偏好、规则、订阅背景和历史结论。",
    promptSnippet: "Recall long-term user facts, preferences, and persistent context.",
    parameters: Type.Object({
      query: Type.String({ description: "检索问题或关键词。" }),
      limit: Type.Optional(Type.Integer({ description: "召回数量上限，默认 6。" })),
    }),
  },
  web_search: {
    name: "web_search",
    label: "联网搜索",
    description: "使用搜索引擎检索互联网上的最新资料、新闻和公开事实。",
    promptSnippet: "Search the web for latest news, docs, or external facts.",
    parameters: Type.Object({
      query: Type.String({ description: "搜索引擎查询词。" }),
      limit: Type.Optional(Type.Integer({ description: "返回结果数量，默认 5。" })),
    }),
  },
  web_extract: {
    name: "web_extract",
    label: "提取网页正文",
    description: "抓取指定 URL 的网页正文内容以便深入阅读和引用。",
    promptSnippet: "Extract readable page content from a target HTTP/HTTPS URL.",
    parameters: Type.Object({
      url: Type.String({ description: "目标网页 URL。" }),
      max_chars: Type.Optional(Type.Integer({ description: "正文截取最大字符数。" })),
    }),
  },
};

export interface InternalToolEnvelope {
  code?: number;
  message?: string;
  data?: {
    ok?: boolean;
    tool?: string;
    capability?: string;
    content?: string;
    structured_content?: Record<string, unknown>;
    error?: string;
  };
  ok?: boolean;
  tool?: string;
  capability?: string;
  content?: string;
  structured_content?: Record<string, unknown>;
  error?: string;
}

export async function invokeGoInternalTool(
  ctx: ToolCallbackContext,
  toolName: Phase1ToolName,
  toolCallId: string,
  params: Record<string, unknown>,
  signal?: AbortSignal,
): Promise<{ text: string; ok: boolean; capability: string; error?: string }> {
  const fetchImpl = ctx.fetchFn ?? fetch;
  const resp = await fetchImpl(ctx.toolExecuteUrl, {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      "X-Internal-Agent-Token": ctx.internalToken,
    },
    body: JSON.stringify({
      user_id: ctx.userId,
      session_id: ctx.sessionId,
      turn_id: ctx.turnId,
      controller_run_id: ctx.controllerRunId,
      call_id: toolCallId,
      tool: toolName,
      arguments: params ?? {},
      message: ctx.message,
      request_id: ctx.requestId ?? "",
      trace_id: ctx.traceId ?? "",
      provider: ctx.channel || "web",
    }),
    signal,
  });

  const rawText = await resp.text();
  let parsed: InternalToolEnvelope | undefined;
  try {
    parsed = rawText ? (JSON.parse(rawText) as InternalToolEnvelope) : undefined;
  } catch {
    parsed = undefined;
  }

  if (!resp.ok) {
    const errMsg = parsed?.message || parsed?.error || rawText || `HTTP ${resp.status}`;
    throw new Error(`internal tool HTTP ${resp.status}: ${errMsg}`);
  }

  const payload = parsed?.data ?? parsed;
  const ok = payload?.ok !== false;
  const capability = payload?.capability ?? toolName;
  const error = payload?.error;
  const content = (payload?.content ?? "").trim() || (error ? `工具返回错误: ${error}` : "未返回文本结果。");
  return { text: content, ok, capability, error };
}

export function createPhase1Tools(
  ctx: ToolCallbackContext,
  enabledTools?: readonly string[],
): ToolDefinition[] {
  const requested = enabledTools && enabledTools.length > 0
    ? enabledTools
    : [...PHASE1_TOOL_ALLOWLIST];

  const seen = new Set<Phase1ToolName>();
  const definitions: ToolDefinition[] = [];

  for (const rawName of requested) {
    const name = rawName.trim() as Phase1ToolName;
    if (!Object.prototype.hasOwnProperty.call(TOOL_SPECS, name) || seen.has(name)) {
      continue;
    }
    seen.add(name);
    const spec = TOOL_SPECS[name];
    definitions.push({
      name: spec.name,
      label: spec.label,
      description: spec.description,
      promptSnippet: spec.promptSnippet,
      parameters: spec.parameters,
      execute: async (toolCallId, params, signal) => {
        const res = await invokeGoInternalTool(
          ctx,
          spec.name,
          toolCallId,
          (params ?? {}) as Record<string, unknown>,
          signal,
        );
        return {
          content: [{ type: "text", text: res.text }],
          details: {
            ok: res.ok,
            capability: res.capability,
            error: res.error,
          },
          isError: !res.ok,
        };
      },
    });
  }

  return definitions;
}
