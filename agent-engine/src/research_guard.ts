export interface PiResearchGuardConfig {
  soft_tool_calls?: number;
  hard_tool_calls?: number;
  soft_duration_ms?: number;
  hard_duration_ms?: number;
  per_tool_timeout_ms?: number;
  step_idle_timeout_ms?: number;
  max_consecutive_errors?: number;
  wrap_up_timeout_ms?: number;
  ephemeral_cleanup?: boolean;
  read_only_memory?: boolean;
}

export interface ResearchMeta {
  tool_calls_count: number;
  wrap_up_triggered: boolean;
  blocked_duplicates: number;
  observed_urls: string[];
}

export interface ToolGuardDecision {
  allow: boolean;
  message?: string;
  duplicate?: boolean;
  wrapUp?: boolean;
}

export interface ToolExecutionGuard {
  perToolTimeoutMs: number;
  beforeCall(toolName: string, params: Record<string, unknown>): ToolGuardDecision;
  afterCall(
    toolName: string,
    params: Record<string, unknown>,
    resultText: string,
    isError: boolean,
  ): { appendNotice?: string; triggerWrapUp?: boolean };
  triggerWrapUp(reason: string): void;
  isWrapUpTriggered(): boolean;
  getMeta(): ResearchMeta;
  recordObservedUrls(text: string): void;
}

const URL_PATTERN = /https?:\/\/[^\s)\]"'<>，。；、！？【】《》]+/gi;
const FAILED_URL_ERROR_PATTERN = /\b(401|403|404|410|429|500|502|503|paywall|forbidden|unauthorized|not found|timeout|timed out|abort|captcha|blocked)\b/i;

function normalizeCanonicalValue(value: unknown): unknown {
  if (value === null || value === undefined) return value;
  if (typeof value === "string") {
    return value.trim().replace(/\s+/g, " ");
  }
  if (Array.isArray(value)) {
    return value.map((item) => normalizeCanonicalValue(item));
  }
  if (typeof value === "object") {
    const out: Record<string, unknown> = {};
    for (const key of Object.keys(value as Record<string, unknown>).sort()) {
      const v = (value as Record<string, unknown>)[key];
      if (v !== undefined) {
        out[key] = normalizeCanonicalValue(v);
      }
    }
    return out;
  }
  return value;
}

export function canonicalToolCallKey(toolName: string, params: Record<string, unknown>): string {
  const normalizedName = (toolName || "").trim().toLowerCase();
  return `${normalizedName}:${JSON.stringify(normalizeCanonicalValue(params ?? {}))}`;
}

export function normalizeUrlKey(rawUrl: string): string {
  const trimmed = (rawUrl || "").trim().replace(/[.,;:!?)\]]+$/, "");
  if (!trimmed) return "";
  try {
    const u = new URL(trimmed);
    u.hash = "";
    const host = u.hostname.toLowerCase();
    const path = u.pathname.replace(/\/+$/, "") || "/";
    return `${u.protocol}//${host}${path}${u.search}`;
  } catch {
    return trimmed.toLowerCase();
  }
}

export function extractUrls(text: string): string[] {
  if (!text) return [];
  const matches = text.match(URL_PATTERN) ?? [];
  const seen = new Set<string>();
  const out: string[] = [];
  for (const raw of matches) {
    const cleaned = raw.replace(/[.,;:!?)\]]+$/, "");
    if (!cleaned || seen.has(cleaned)) continue;
    seen.add(cleaned);
    out.push(cleaned);
  }
  return out;
}

export function isFailedFetchMessage(text: string): boolean {
  return FAILED_URL_ERROR_PATTERN.test(text || "");
}

export function combineAbortSignals(primary?: AbortSignal, timeoutMs?: number): {
  signal?: AbortSignal;
  cleanup: () => void;
} {
  if (!timeoutMs || timeoutMs <= 0) {
    return { signal: primary, cleanup: () => {} };
  }
  const controller = new AbortController();
  const timer = setTimeout(() => {
    controller.abort(new Error(`tool call timed out after ${timeoutMs}ms`));
  }, timeoutMs);
  if (typeof timer.unref === "function") {
    timer.unref();
  }
  const onPrimaryAbort = () => {
    controller.abort(primary?.reason);
  };
  if (primary) {
    if (primary.aborted) {
      clearTimeout(timer);
      controller.abort(primary.reason);
      return { signal: controller.signal, cleanup: () => {} };
    }
    primary.addEventListener("abort", onPrimaryAbort, { once: true });
  }
  return {
    signal: controller.signal,
    cleanup: () => {
      clearTimeout(timer);
      primary?.removeEventListener("abort", onPrimaryAbort);
    },
  };
}

export class ResearchGuardController implements ToolExecutionGuard {
  readonly softToolCalls: number;
  readonly hardToolCalls: number;
  readonly softDurationMs: number;
  readonly hardDurationMs: number;
  readonly perToolTimeoutMs: number;
  readonly stepIdleTimeoutMs: number;
  readonly maxConsecutiveErrors: number;
  readonly wrapUpTimeoutMs: number;

  private toolCallsCount = 0;
  private consecutiveErrors = 0;
  private blockedDuplicates = 0;
  private wrapUpTriggered = false;
  private postWrapUpBlocks = 0;
  private seenCallKeys = new Set<string>();
  private failedUrlKeys = new Set<string>();
  private observedUrls = new Set<string>();
  private onSoftBudgetReached?: (reason: string) => void;
  private onHardAbort?: (reason: string) => void;

  constructor(
    config: PiResearchGuardConfig = {},
    callbacks: {
      onSoftBudgetReached?: (reason: string) => void;
      onHardAbort?: (reason: string) => void;
    } = {},
  ) {
    this.softToolCalls = Math.max(1, config.soft_tool_calls ?? 14);
    this.hardToolCalls = Math.max(this.softToolCalls, config.hard_tool_calls ?? 20);
    this.softDurationMs = Math.max(1_000, config.soft_duration_ms ?? 210_000);
    this.hardDurationMs = Math.max(this.softDurationMs, config.hard_duration_ms ?? 300_000);
    this.perToolTimeoutMs = Math.max(1_000, config.per_tool_timeout_ms ?? 20_000);
    this.stepIdleTimeoutMs = Math.max(5_000, config.step_idle_timeout_ms ?? 60_000);
    this.maxConsecutiveErrors = Math.max(1, config.max_consecutive_errors ?? 3);
    this.wrapUpTimeoutMs = Math.max(5_000, config.wrap_up_timeout_ms ?? 45_000);
    this.onSoftBudgetReached = callbacks.onSoftBudgetReached;
    this.onHardAbort = callbacks.onHardAbort;
  }

  beforeCall(toolName: string, params: Record<string, unknown>): ToolGuardDecision {
    if (this.wrapUpTriggered || this.toolCallsCount >= this.hardToolCalls) {
      if (!this.wrapUpTriggered) {
        this.triggerWrapUp(`达到硬工具预算上限（${this.hardToolCalls}次）`);
      }
      this.postWrapUpBlocks += 1;
      if (this.postWrapUpBlocks >= 3) {
        this.onHardAbort?.("wrap_up_ignored");
      }
      return {
        allow: false,
        wrapUp: true,
        message: "已进入强制收口阶段，工具调用已冻结。请立即基于已获得的证据直接输出最终合法 JSON 裁决（不要再调用任何工具）。",
      };
    }

    const name = (toolName || "").trim().toLowerCase();
    if (name === "web_extract") {
      const targetUrl = typeof params?.url === "string" ? params.url : "";
      const normUrl = normalizeUrlKey(targetUrl);
      if (normUrl && this.failedUrlKeys.has(normUrl)) {
        this.blockedDuplicates += 1;
        return {
          allow: false,
          duplicate: true,
          message: "该 URL 本轮已抓取失败（403/404/超时/付费墙），请勿重复重试，请换其他来源或基于现有证据收敛结论。",
        };
      }
    }

    const key = canonicalToolCallKey(name, params);
    if (this.seenCallKeys.has(key)) {
      this.blockedDuplicates += 1;
      return {
        allow: false,
        duplicate: true,
        message: "已尝试过完全相同的工具参数且无新信息，请换检索角度或直接基于现有证据收敛结论。",
      };
    }

    this.seenCallKeys.add(key);
    this.toolCallsCount += 1;
    return { allow: true };
  }

  afterCall(
    toolName: string,
    params: Record<string, unknown>,
    resultText: string,
    isError: boolean,
  ): { appendNotice?: string; triggerWrapUp?: boolean } {
    const name = (toolName || "").trim().toLowerCase();
    if (resultText && !isError) {
      this.recordObservedUrls(resultText);
    }

    if (isError) {
      this.consecutiveErrors += 1;
      if (name === "web_extract") {
        const targetUrl = typeof params?.url === "string" ? params.url : "";
        const normUrl = normalizeUrlKey(targetUrl);
        if (normUrl) {
          this.failedUrlKeys.add(normUrl);
        }
      }
    } else {
      this.consecutiveErrors = 0;
      if (name === "web_extract" && isFailedFetchMessage(resultText) && resultText.length < 400) {
        const targetUrl = typeof params?.url === "string" ? params.url : "";
        const normUrl = normalizeUrlKey(targetUrl);
        if (normUrl) {
          this.failedUrlKeys.add(normUrl);
        }
      }
    }

    if (!this.wrapUpTriggered) {
      if (this.consecutiveErrors >= this.maxConsecutiveErrors) {
        const reason = `连续 ${this.consecutiveErrors} 次工具调用失败`;
        this.triggerWrapUp(reason);
        return {
          triggerWrapUp: true,
          appendNotice: `\n\n[系统收口指令] ${reason}，已冻结后续工具调用。请立即基于当前已有证据直接输出最终合法 JSON 裁决（证据不足请选择 WATCH 或 DROP）。`,
        };
      }
      if (this.toolCallsCount >= this.softToolCalls) {
        const reason = `已达到软工具预算上限（${this.toolCallsCount}/${this.softToolCalls}）`;
        this.triggerWrapUp(reason);
        return {
          triggerWrapUp: true,
          appendNotice: `\n\n[系统收口指令] ${reason}，已收回工具调用权限。请立即停止检索，基于以上已查到的全部证据直接输出最终合法 JSON 裁决。`,
        };
      }
    }
    return {};
  }

  triggerWrapUp(reason: string): void {
    if (this.wrapUpTriggered) return;
    this.wrapUpTriggered = true;
    this.onSoftBudgetReached?.(reason);
  }

  isWrapUpTriggered(): boolean {
    return this.wrapUpTriggered;
  }

  recordObservedUrls(text: string): void {
    for (const url of extractUrls(text)) {
      if (this.observedUrls.size >= 200) break;
      this.observedUrls.add(url);
    }
  }

  getMeta(): ResearchMeta {
    return {
      tool_calls_count: this.toolCallsCount,
      wrap_up_triggered: this.wrapUpTriggered,
      blocked_duplicates: this.blockedDuplicates,
      observed_urls: Array.from(this.observedUrls),
    };
  }
}
