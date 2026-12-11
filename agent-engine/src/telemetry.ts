export type ContextBreakdownCategory = "system" | "tools" | "skills" | "results" | "history";

export interface ContextBreakdownItem {
  id: string;
  name: string;
  category: ContextBreakdownCategory;
  tokens: number;
  count: number;
  tag?: string;
  snippet?: string;
}

export interface PiCompactionInfo {
  tokens_before: number;
  tokens_after: number;
}

export interface PiUsageStep {
  step_index: number;
  turn_index?: number;
  label: string;
  model_provider: string;
  model: string;
  input_tokens: number;
  output_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
  reasoning_tokens: number;
  total_tokens: number;
  cost_total: number;
  cost_total_from_provider: boolean;
  context_tokens: number;
  context_window: number;
  context_percent: number;
  cache_hit_ratio: number;
  ttft_ms: number;
  ttct_ms: number;
  thinking_ms: number;
  tool_ms: number;
  total_ms: number;
  tokens_per_sec: number;
  context_breakdown: ContextBreakdownItem[];
  cache_miss_reason?: string;
  message_entry_id?: string;
  response_id?: string;
}

export interface PiUsageSummary {
  step_count: number;
  total_input_tokens: number;
  total_output_tokens: number;
  total_cache_read_tokens: number;
  total_cache_write_tokens: number;
  total_reasoning_tokens: number;
  total_tokens: number;
  total_cost: number;
  peak_context_tokens: number;
  context_window: number;
  context_percent: number;
  cache_hit_ratio: number;
  ttft_ms: number;
  ttct_ms: number;
  thinking_ms: number;
  tool_ms: number;
  total_ms: number;
  tokens_per_sec: number;
  compaction?: PiCompactionInfo;
}

export function estimateTextTokens(text: string): number {
  if (!text) return 0;
  let cjk = 0;
  let other = 0;
  for (let i = 0; i < text.length; i++) {
    const code = text.charCodeAt(i);
    if (
      (code >= 0x4e00 && code <= 0x9fff) ||
      (code >= 0x3400 && code <= 0x4dbf) ||
      (code >= 0x3000 && code <= 0x303f) ||
      (code >= 0xff00 && code <= 0xffef)
    ) {
      cjk++;
    } else {
      other++;
    }
  }
  return Math.max(1, Math.ceil(cjk * 0.72 + other * 0.28));
}

export function truncateSnippet(text: string, maxChars = 200): string {
  const cleaned = (text || "").replace(/\s+/g, " ").trim();
  if (cleaned.length <= maxChars) return cleaned;
  return cleaned.slice(0, maxChars) + "…";
}

function extractTagSection(source: string, tag: string): { content: string; rest: string } {
  const regex = new RegExp(`<${tag}[^>]*>[\\s\\S]*?<\\/${tag}>`, "g");
  const matches = source.match(regex);
  if (!matches || matches.length === 0) {
    return { content: "", rest: source };
  }
  return {
    content: matches.join("\n"),
    rest: source.replace(regex, "").trim(),
  };
}

function extractMessageText(message: unknown): string {
  if (!message || typeof message !== "object") return "";
  const content = (message as { content?: unknown }).content;
  if (typeof content === "string") return content;
  if (!Array.isArray(content)) return "";
  const parts: string[] = [];
  for (const block of content) {
    if (!block || typeof block !== "object") continue;
    const b = block as { type?: string; text?: string; thinking?: string; name?: string; arguments?: unknown };
    if (b.type === "text" && typeof b.text === "string") {
      parts.push(b.text);
    } else if (b.type === "thinking" && typeof b.thinking === "string") {
      parts.push(b.thinking);
    } else if (b.type === "toolCall" && typeof b.name === "string") {
      parts.push(`${b.name}(${JSON.stringify(b.arguments ?? {})})`);
    }
  }
  return parts.join("\n");
}

export interface ToolSchemaLike {
  name: string;
  description?: string;
  parameters?: unknown;
}

export function buildContextBreakdown(params: {
  systemPrompt: string;
  tools: ToolSchemaLike[];
  sessionEntries: unknown[];
  currentMessage: string;
  targetInputTokens?: number;
}): ContextBreakdownItem[] {
  const items: ContextBreakdownItem[] = [];
  let remainingPrompt = params.systemPrompt || "";

  // 1. Skills sections inside system prompt
  const availSkills = extractTagSection(remainingPrompt, "available_skills");
  remainingPrompt = availSkills.rest;
  const activeSkill = extractTagSection(remainingPrompt, "active_skill");
  remainingPrompt = activeSkill.rest;
  const combinedSkills = [availSkills.content, activeSkill.content].filter(Boolean).join("\n");
  if (combinedSkills) {
    items.push({
      id: "skills-catalog",
      name: activeSkill.content ? "技能目录与激活技能" : "技能目录",
      category: "skills",
      tokens: estimateTextTokens(combinedSkills),
      count: (availSkills.content ? 1 : 0) + (activeSkill.content ? 1 : 0),
      snippet: truncateSnippet(combinedSkills),
    });
  }

  // 2. User context / proactive / prior conversation sections inside system prompt
  const userCtx = extractTagSection(remainingPrompt, "user_context");
  remainingPrompt = userCtx.rest;
  const proactiveCtx = extractTagSection(remainingPrompt, "proactive_context");
  remainingPrompt = proactiveCtx.rest;
  const priorConv = extractTagSection(remainingPrompt, "prior_conversation");
  remainingPrompt = priorConv.rest;

  if (userCtx.content) {
    items.push({
      id: "history-user-context",
      name: "用户上下文与记忆",
      category: "history",
      tokens: estimateTextTokens(userCtx.content),
      count: 1,
      tag: "memory",
      snippet: truncateSnippet(userCtx.content),
    });
  }
  if (proactiveCtx.content) {
    items.push({
      id: "system-proactive-ctx",
      name: "主动引擎上下文",
      category: "system",
      tokens: estimateTextTokens(proactiveCtx.content),
      count: 1,
      snippet: truncateSnippet(proactiveCtx.content),
    });
  }
  if (priorConv.content) {
    items.push({
      id: "history-prior-seed",
      name: "历史会话摘要",
      category: "history",
      tokens: estimateTextTokens(priorConv.content),
      count: 1,
      tag: "seed",
      snippet: truncateSnippet(priorConv.content),
    });
  }

  // 3. Core system prompt
  if (remainingPrompt.trim()) {
    items.push({
      id: "system-base",
      name: "agent 提示词",
      category: "system",
      tokens: estimateTextTokens(remainingPrompt),
      count: 1,
      snippet: truncateSnippet(remainingPrompt),
    });
  }

  // 4. Tool schemas
  if (params.tools.length > 0) {
    const toolEntries = params.tools
      .map((t) => {
        const serialized = JSON.stringify({
          name: t.name,
          description: t.description || "",
          parameters: t.parameters ?? {},
        });
        return {
          name: t.name,
          tokens: estimateTextTokens(serialized),
          snippet: truncateSnippet(`${t.name}: ${t.description || ""}`),
        };
      })
      .sort((a, b) => b.tokens - a.tokens);

    for (const tool of toolEntries.slice(0, 3)) {
      items.push({
        id: `tool-schema-${tool.name}`,
        name: tool.name,
        category: "tools",
        tokens: tool.tokens,
        count: 1,
        tag: "schema",
        snippet: tool.snippet,
      });
    }
    if (toolEntries.length > 3) {
      const restTools = toolEntries.slice(3);
      items.push({
        id: "tool-schema-others",
        name: `其余 ${restTools.length} 个工具`,
        category: "tools",
        tokens: restTools.reduce((acc, t) => acc + t.tokens, 0),
        count: restTools.length,
        tag: "schema",
        snippet: truncateSnippet(restTools.map((t) => t.name).join(", ")),
      });
    }
  }

  // 5. Session messages: tool results (grouped by tool name) + conversation turns
  const toolResultGroups = new Map<string, { tokens: number; count: number; snippet: string }>();
  const turnHistory: Array<{ turnNo: number; tokens: number; snippet: string }> = [];
  let turnNo = 0;

  for (const entry of params.sessionEntries) {
    if (!entry || typeof entry !== "object") continue;
    const e = entry as { type?: string; message?: unknown };
    if (e.type !== "message" || !e.message || typeof e.message !== "object") continue;
    const msg = e.message as { role?: string; toolName?: string };
    const text = extractMessageText(msg);
    if (!text) continue;
    const tok = estimateTextTokens(text);

    if (msg.role === "toolResult" || msg.role === "tool") {
      const tName = (msg.toolName || "tool").trim();
      const existing = toolResultGroups.get(tName);
      if (existing) {
        existing.tokens += tok;
        existing.count += 1;
      } else {
        toolResultGroups.set(tName, { tokens: tok, count: 1, snippet: truncateSnippet(text) });
      }
    } else if (msg.role === "user") {
      turnNo += 1;
      turnHistory.push({ turnNo, tokens: tok, snippet: truncateSnippet(`用户：${text}`) });
    } else if (msg.role === "assistant") {
      if (turnHistory.length === 0) {
        turnNo = 1;
        turnHistory.push({ turnNo, tokens: tok, snippet: truncateSnippet(`助理：${text}`) });
      } else {
        const last = turnHistory[turnHistory.length - 1]!;
        last.tokens += tok;
      }
    }
  }

  if (turnHistory.length === 0 && params.currentMessage.trim()) {
    turnHistory.push({
      turnNo: 1,
      tokens: estimateTextTokens(params.currentMessage),
      snippet: truncateSnippet(`用户：${params.currentMessage}`),
    });
  }

  for (const [toolName, agg] of toolResultGroups.entries()) {
    items.push({
      id: `tool-result-${toolName}`,
      name: toolName,
      category: "results",
      tokens: agg.tokens,
      count: agg.count,
      tag: agg.count > 1 ? `×${agg.count} result` : "result",
      snippet: agg.snippet,
    });
  }

  for (const th of turnHistory) {
    items.push({
      id: `history-turn-${th.turnNo}`,
      name: `第 ${th.turnNo} 轮`,
      category: "history",
      tokens: th.tokens,
      count: 1,
      snippet: th.snippet,
    });
  }

  // Proportionally align estimated breakdown tokens to provider's real prompt tokens if available
  const target = params.targetInputTokens ?? 0;
  const rawTotal = items.reduce((acc, i) => acc + i.tokens, 0);
  if (target > 0 && rawTotal > 0) {
    const scale = target / rawTotal;
    for (const item of items) {
      item.tokens = Math.max(1, Math.round(item.tokens * scale));
    }
  }

  return items.sort((a, b) => b.tokens - a.tokens);
}

export function extractNumber(obj: Record<string, unknown> | undefined, ...keys: string[]): number {
  if (!obj) return 0;
  for (const key of keys) {
    const val = obj[key];
    if (typeof val === "number" && Number.isFinite(val)) return val;
  }
  return 0;
}

export function summarizeUsageSteps(
  steps: PiUsageStep[],
  defaultContextWindow: number,
  compaction?: PiCompactionInfo,
): PiUsageSummary {
  if (steps.length === 0) {
    return {
      step_count: 0,
      total_input_tokens: 0,
      total_output_tokens: 0,
      total_cache_read_tokens: 0,
      total_cache_write_tokens: 0,
      total_reasoning_tokens: 0,
      total_tokens: 0,
      total_cost: 0,
      peak_context_tokens: 0,
      context_window: defaultContextWindow,
      context_percent: 0,
      cache_hit_ratio: 0,
      ttft_ms: 0,
      ttct_ms: 0,
      thinking_ms: 0,
      tool_ms: 0,
      total_ms: 0,
      tokens_per_sec: 0,
      compaction,
    };
  }

  let totalInput = 0;
  let totalOutput = 0;
  let totalCacheRead = 0;
  let totalCacheWrite = 0;
  let totalReasoning = 0;
  let totalTokens = 0;
  let totalCost = 0;
  let peakContext = 0;
  let contextWindow = defaultContextWindow;
  let totalThinkingMs = 0;
  let totalToolMs = 0;
  let totalMs = 0;

  for (const s of steps) {
    totalInput += s.input_tokens;
    totalOutput += s.output_tokens;
    totalCacheRead += s.cache_read_tokens;
    totalCacheWrite += s.cache_write_tokens;
    totalReasoning += s.reasoning_tokens;
    totalTokens += s.total_tokens;
    totalCost += s.cost_total;
    if (s.context_tokens > peakContext) peakContext = s.context_tokens;
    if (s.context_window > 0) contextWindow = s.context_window;
    totalThinkingMs += s.thinking_ms;
    totalToolMs += s.tool_ms;
    totalMs += s.total_ms;
  }

  const first = steps[0]!;
  const last = steps[steps.length - 1]!;
  const cacheDenom = totalInput + totalCacheRead + totalCacheWrite;
  const cacheHitRatio = cacheDenom > 0 ? totalCacheRead / cacheDenom : 0;
  const contextPercent = contextWindow > 0 ? (peakContext / contextWindow) * 100 : 0;

  return {
    step_count: steps.length,
    total_input_tokens: totalInput,
    total_output_tokens: totalOutput,
    total_cache_read_tokens: totalCacheRead,
    total_cache_write_tokens: totalCacheWrite,
    total_reasoning_tokens: totalReasoning,
    total_tokens: totalTokens,
    total_cost: totalCost,
    peak_context_tokens: peakContext,
    context_window: contextWindow,
    context_percent: Number(contextPercent.toFixed(2)),
    cache_hit_ratio: Number(cacheHitRatio.toFixed(4)),
    ttft_ms: first.ttft_ms,
    ttct_ms: last.ttct_ms,
    thinking_ms: totalThinkingMs,
    tool_ms: totalToolMs,
    total_ms: totalMs,
    tokens_per_sec: last.tokens_per_sec,
    compaction,
  };
}
