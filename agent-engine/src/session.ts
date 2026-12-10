import { mkdirSync } from "node:fs";
import { join } from "node:path";
import {
  createAgentSession,
  createMcpExtension,
  DefaultResourceLoader,
  ModelRuntime,
  SessionManager,
  SettingsManager,
  type AgentSessionEvent,
  type Skill,
} from "@earendil-works/pi-coding-agent";
import { loadMcpConfigSummary } from "./mcp.ts";
import { discoverAgentResources, readRegisteredSkillContent } from "./resources.ts";
import { createAllowedTools, createSkillReadTool, type ToolCallbackContext } from "./tools.ts";

export interface PiTurnLLMConfig {
  provider: string;
  base_url: string;
  api_key: string;
  model: string;
  model_key?: string;
  reasoning_effort?: string;
}

export interface PiTurnHistoryItem {
  role: "user" | "assistant";
  content: string;
}

export interface PiTurnRequest {
  session_key: string;
  session_id: number;
  turn_id: number;
  user_id: number;
  controller_run_id: number;
  channel: string;
  message: string;
  user_context?: string;
  web_search_mode?: string;
  enabled_tools: string[];
  active_skill?: string;
  proactive?: {
    trigger_kind?: string;
    rule_name?: string;
    rule_id?: number;
  };
  request_id?: string;
  trace_id?: string;
  llm: PiTurnLLMConfig;
  history?: PiTurnHistoryItem[];
  callback?: {
    tool_execute_url?: string;
    internal_token?: string;
  };
}

export interface PiStreamFrame {
  type: "thinking_delta" | "text_delta" | "tool_start" | "tool_end" | "done" | "error";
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
  error?: string;
  recoverable?: boolean;
}

export interface PiSessionRuntimeOptions {
  sessionsDir: string;
  agentDir: string;
  skillsDirs: string[];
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

function buildSystemPrompt(req: PiTurnRequest, includeHistorySeed: boolean, skills: readonly Skill[]): string {
  const lines = [
    "你是 messageFeed 个人资讯与知识助手（Pi 引擎运行态）。",
    "回答准则：简洁、准确、诚实、引用真实查到的条目与来源；无法获取的信息明确说明原因，不要编造。",
    "仅使用当前注册给你的只读资讯、历史记忆、主动规则管理与联网工具；若需要最新订阅条目优先调用 feed_recent 或 source_latest，若需要互联网资料调用 web_search / web_extract。",
    `当前入口渠道：${req.channel || "web"}（会话键：${req.session_key}）。`,
  ];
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
  if (req.proactive) {
    lines.push(
      `\n<proactive_context>\n本次为主动引擎触发（trigger_kind=${req.proactive.trigger_kind || "schedule"}, rule=${req.proactive.rule_name || ""}, rule_id=${req.proactive.rule_id || 0}）。最终输出将仅尝试投递到 Slack，若无高价值新进展请按技能要求返回 NO_PUSH: <原因>。\n</proactive_context>`,
    );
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

async function withSessionLock<T>(sessionKey: string, fn: () => Promise<T>): Promise<T> {
  const previous = sessionLocks.get(sessionKey) ?? Promise.resolve();
  let release!: () => void;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  const chained = previous.then(() => gate);
  sessionLocks.set(sessionKey, chained);

  await previous;
  try {
    return await fn();
  } finally {
    release();
    if (sessionLocks.get(sessionKey) === chained) {
      sessionLocks.delete(sessionKey);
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
          input: ["text"],
          cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 },
          contextWindow: 128000,
          maxTokens: 8192,
        },
      ],
    });
    await modelRuntime.setRuntimeApiKey(providerSlug, req.llm.api_key);
    const model = modelRuntime.getModel(providerSlug, req.llm.model);
    if (!model) {
      throw new Error(`failed to resolve model ${providerSlug}/${req.llm.model}`);
    }

    const sessionManager = SessionManager.continueRecent(sessionDir, sessionDir);
    const isFreshPiSession = sessionManager.buildSessionProjection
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
    const mcpSummary = loadMcpConfigSummary({
      configPath: runtimeOpts.mcpConfigPath,
      agentDir: runtimeOpts.agentDir,
      enabled: runtimeOpts.mcpEnabled,
    });
    const useMcpExtension = mcpSummary.enabled && mcpSummary.servers.length > 0;

    const allowedTools = createAllowedTools(callbackCtx, req.enabled_tools);
    const customTools =
      resources.skills.length > 0
        ? [...allowedTools, createSkillReadTool(resources.skills)]
        : allowedTools;

    const settingsManager = SettingsManager.inMemory();
    const resourceLoader = new DefaultResourceLoader({
      cwd: sessionDir,
      agentDir: runtimeOpts.agentDir,
      settingsManager,
      noExtensions: runtimeOpts.extensionsEnabled === false && !useMcpExtension,
      disabledBuiltinExtensions: useMcpExtension ? [] : ["mcp"],
      extensionFactories: useMcpExtension ? [createMcpExtension()] : [],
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
      systemPrompt: buildSystemPrompt(req, isFreshPiSession, resources.skills),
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
    if (useMcpExtension && typeof session.bindExtensions === "function") {
      await session.bindExtensions({});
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
    let lastUsage: Record<string, unknown> | undefined;
    let streamError = "";

    const unsubscribe = session.subscribe((event: AgentSessionEvent) => {
      if (event.type === "message_update") {
        const sub = event.assistantMessageEvent;
        if (sub.type === "thinking_delta" && sub.delta) {
          void emit({ type: "thinking_delta", delta: sub.delta });
        } else if (sub.type === "text_delta" && sub.delta) {
          textStreamed += sub.delta;
          void emit({ type: "text_delta", delta: sub.delta });
        } else if (sub.type === "error") {
          const msgObj = sub.error as { errorMessage?: string } | undefined;
          streamError = msgObj?.errorMessage || "model stream failed";
        }
      } else if (event.type === "tool_execution_start") {
        void emit({
          type: "tool_start",
          tool_name: event.toolName,
          tool_call_id: event.toolCallId,
          arguments: (event.args ?? {}) as Record<string, unknown>,
        });
      } else if (event.type === "tool_execution_end") {
        void emit({
          type: "tool_end",
          tool_name: event.toolName,
          tool_call_id: event.toolCallId,
          result: formatToolResultText(event.result),
          is_error: Boolean(event.isError),
          duration_ms: typeof event.durationMs === "number" ? Math.round(event.durationMs) : undefined,
        });
      } else if (event.type === "message_end") {
        const msg = event.message as { role?: string; usage?: Record<string, unknown>; errorMessage?: string; stopReason?: string };
        if (msg?.role === "assistant") {
          if (msg.usage) lastUsage = msg.usage;
          const extracted = extractTextFromAssistantMessage(msg);
          if (extracted) {
            lastAssistantText = extracted;
          }
          if (msg.stopReason === "error" && msg.errorMessage) {
            streamError = msg.errorMessage;
          }
        }
      }
    });

    const onAbort = () => {
      void session.abort();
    };
    abortSignal?.addEventListener("abort", onAbort, { once: true });

    try {
      await session.prompt(req.message, { expandPromptTemplates: true });
      const finalReply = (textStreamed || lastAssistantText).trim();
      if (!finalReply) {
        await emit({
          type: "error",
          error: streamError || "pi session produced empty response",
          recoverable: textStreamed.length === 0,
        });
        return;
      }
      await emit({
        type: "done",
        reply: finalReply,
        model_key: req.llm.model_key || `${req.llm.provider}/${req.llm.model}`,
        pi_session_file: sessionManager.getSessionFile() || sessionDir,
        usage: lastUsage,
      });
    } finally {
      abortSignal?.removeEventListener("abort", onAbort);
      unsubscribe();
      session.dispose();
    }
  });
}
