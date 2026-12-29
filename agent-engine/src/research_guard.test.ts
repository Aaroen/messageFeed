import { describe, expect, test } from "bun:test";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { SessionManager } from "@earendil-works/pi-coding-agent";
import { canonicalToolCallKey, extractUrls, ResearchGuardController } from "./research_guard.ts";
import { appendPiSessionEntry, runPiTurn } from "./session.ts";
import { createAgentPiServer } from "./server.ts";
import { createAllowedTools } from "./tools.ts";

describe("ResearchGuardController", () => {
  test("blocks duplicate canonical tool calls and failed URLs", () => {
    const guard = new ResearchGuardController({ soft_tool_calls: 5, hard_tool_calls: 8 });
    expect(canonicalToolCallKey("web_search", { b: 2, a: " hi  there " })).toBe(
      canonicalToolCallKey("WEB_SEARCH", { a: "hi there", b: 2 }),
    );

    expect(guard.beforeCall("web_search", { query: "OpenAI", limit: 5 }).allow).toBe(true);
    const dup = guard.beforeCall("web_search", { limit: 5, query: "  OpenAI " });
    expect(dup.allow).toBe(false);
    expect(dup.duplicate).toBe(true);

    expect(guard.beforeCall("web_extract", { url: "https://example.com/paywall/" }).allow).toBe(true);
    guard.afterCall("web_extract", { url: "https://example.com/paywall/" }, "HTTP 403 Forbidden", true);
    const retryFailed = guard.beforeCall("web_extract", { url: "https://example.com/paywall" });
    expect(retryFailed.allow).toBe(false);
    expect(retryFailed.duplicate).toBe(true);
    expect(guard.getMeta().blocked_duplicates).toBe(2);
  });

  test("triggers soft wrap-up on budget and consecutive errors", () => {
    let softHits = 0;
    const guard = new ResearchGuardController(
      { soft_tool_calls: 2, hard_tool_calls: 4, max_consecutive_errors: 3 },
      { onSoftBudgetReached: () => { softHits += 1; } },
    );

    expect(guard.beforeCall("feed_recent", { query: "a" }).allow).toBe(true);
    expect(guard.afterCall("feed_recent", { query: "a" }, "see https://openai.com/news/test。", false).triggerWrapUp).toBeUndefined();
    expect(guard.beforeCall("feed_recent", { query: "b" }).allow).toBe(true);
    const res = guard.afterCall("feed_recent", { query: "b" }, "ok", false);
    expect(res.triggerWrapUp).toBe(true);
    expect(softHits).toBe(1);
    expect(guard.isWrapUpTriggered()).toBe(true);
    expect(guard.beforeCall("feed_recent", { query: "c" }).allow).toBe(false);
    expect(guard.getMeta().observed_urls).toContain("https://openai.com/news/test");

    let errSoftHits = 0;
    const errGuard = new ResearchGuardController(
      { soft_tool_calls: 10, hard_tool_calls: 12, max_consecutive_errors: 2 },
      { onSoftBudgetReached: () => { errSoftHits += 1; } },
    );
    errGuard.beforeCall("web_extract", { url: "https://a.example" });
    errGuard.afterCall("web_extract", { url: "https://a.example" }, "boom", true);
    errGuard.beforeCall("web_extract", { url: "https://b.example" });
    const errWrap = errGuard.afterCall("web_extract", { url: "https://b.example" }, "boom", true);
    expect(errWrap.triggerWrapUp).toBe(true);
    expect(errSoftHits).toBe(1);
  });

  test("read-only memory_recall blocks save/delete before Go callback", async () => {
    let fetchCount = 0;
    const tools = createAllowedTools(
      {
        userId: 1,
        sessionId: 0,
        turnId: 0,
        controllerRunId: 0,
        channel: "event_research",
        message: "test",
        toolExecuteUrl: "http://127.0.0.1:9999/internal/agent-tools/execute",
        internalToken: "tok",
        fetchFn: (async () => {
          fetchCount += 1;
          return new Response(JSON.stringify({ ok: true, content: "ok" }), { status: 200 });
        }) as unknown as typeof fetch,
      },
      ["memory_recall"],
      { readOnlyMemory: true },
    );
    expect(tools.length).toBe(1);
    const saveRes = await tools[0].execute("c1", { action: "save", content: "hack" });
    expect(saveRes.isError).toBe(true);
    expect(fetchCount).toBe(0);

    const recallRes = await tools[0].execute("c2", { action: "recall", query: "prefs" });
    expect(recallRes.isError).toBe(false);
    expect(fetchCount).toBe(1);
  });

  test("extractUrls trims trailing Chinese and ASCII punctuation", () => {
    const urls = extractUrls("参考 (https://sec.gov/filing/123)，以及 https://openai.com/index/abc.");
    expect(urls).toEqual(["https://sec.gov/filing/123", "https://openai.com/index/abc"]);
  });
});

describe("appendPiSessionEntry and /v1/sessions/append", () => {
  test("skips missing session and appends custom message into existing JSONL", async () => {
    const root = mkdtempSync(join(tmpdir(), "mf-append-test-"));
    try {
      const opts = {
        sessionsDir: join(root, "sessions"),
        agentDir: join(root, "agent"),
        skillsDirs: [],
        extensionsDirs: [],
        defaultToolExecuteUrl: "http://127.0.0.1:9999",
        defaultInternalToken: "secret",
      };
      const missing = await appendPiSessionEntry(
        { session_key: "primary:user:999", content: "brief" },
        opts,
      );
      expect(missing.status).toBe("skipped");
      expect(missing.reason).toBe("no_existing_session");

      const sessionDir = join(opts.sessionsDir, "primary_user_1");
      const mgr = SessionManager.create(sessionDir, sessionDir);
      mgr.appendMessage({ role: "user", content: [{ type: "text", text: "hi" }], timestamp: Date.now() });
      const file = mgr.getSessionFile();
      expect(file).toBeTruthy();

      const appended = await appendPiSessionEntry(
        {
          session_key: "primary:user:1",
          custom_type: "event_research_brief",
          content: "[事件研究简报] 测试突发",
          details: { cluster_id: 42 },
        },
        opts,
      );
      expect(appended.status).toBe("appended");
      expect(appended.entry_id).toBeTruthy();

      const raw = readFileSync(file!, "utf8");
      expect(raw).toContain("event_research_brief");
      expect(raw).toContain("[事件研究简报] 测试突发");

      const reloaded = SessionManager.continueRecent(sessionDir, sessionDir);
      const custom = reloaded.getEntries().find((e) => e.type === "custom");
      expect(custom).toBeTruthy();
      expect((custom as { customType?: string }).customType).toBe("event_research_brief");
      expect(reloaded.getEntries().some((e) => e.type === "custom_message")).toBe(false);
      const ctxMessages = reloaded.buildSessionContext().messages as Array<{ role?: string; content?: unknown }>;
      expect(ctxMessages.some((m) => m.role === "custom")).toBe(false);
      expect(ctxMessages.some((m) => m.role === "user" && JSON.stringify(m.content).includes("测试突发"))).toBe(false);

      // Verify HTTP endpoint authentication and validation
      const srv = createAgentPiServer({
        port: 0,
        internalToken: "secret-tok",
        sessionsDir: opts.sessionsDir,
        agentDir: opts.agentDir,
        defaultToolExecuteUrl: opts.defaultToolExecuteUrl,
        idleExitMs: 0,
      });
      try {
        const unauth = await fetch(`http://127.0.0.1:${srv.server.port}/v1/sessions/append`, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ session_key: "primary:user:1", content: "x" }),
        });
        expect(unauth.status).toBe(401);

        const ok = await fetch(`http://127.0.0.1:${srv.server.port}/v1/sessions/append`, {
          method: "POST",
          headers: {
            "Content-Type": "application/json",
            "X-Internal-Agent-Token": "secret-tok",
          },
          body: JSON.stringify({ session_key: "primary:user:1", content: "HTTP brief" }),
        });
        expect(ok.status).toBe(200);
        const body = (await ok.json()) as { status: string };
        expect(body.status).toBe("appended");
      } finally {
        srv.stop();
      }
    } finally {
      rmSync(root, { recursive: true, force: true });
    }
  });
});



describe("legacy and new event_research_brief isolation in runPiTurn", () => {
  test("strips legacy custom_message briefs from outbound user turns and surfaces read-only archive", async () => {
    const root = mkdtempSync(join(tmpdir(), "mf-brief-isolation-"));
    const capturedRequests: Array<{ messages: Array<{ role?: string; content?: unknown }> }> = [];
    const fakeLLM = Bun.serve({
      port: 0,
      async fetch(req) {
        if (req.url.endsWith("/v1/chat/completions")) {
          const body = (await req.json()) as { messages: Array<{ role?: string; content?: unknown }> };
          capturedRequests.push(body);
          const sse = [
            `data: ${JSON.stringify({ id: "chatcmpl-1", object: "chat.completion.chunk", created: 1, model: "test-model", choices: [{ index: 0, delta: { role: "assistant", content: "测试完成" }, finish_reason: null }] })}`,
            `data: ${JSON.stringify({ id: "chatcmpl-1", object: "chat.completion.chunk", created: 1, model: "test-model", choices: [{ index: 0, delta: {}, finish_reason: "stop" }] })}`,
            "data: [DONE]",
            "",
          ].join("\n\n");
          return new Response(sse, { headers: { "Content-Type": "text/event-stream" } });
        }
        return new Response("not found", { status: 404 });
      },
    });
    try {
      const opts = {
        sessionsDir: join(root, "sessions"),
        agentDir: join(root, "agent"),
        skillsDirs: [],
        extensionsDirs: [],
        extensionsEnabled: false,
        mcpEnabled: false,
        defaultToolExecuteUrl: "http://127.0.0.1:9999",
        defaultInternalToken: "secret",
      };
      const sessionDir = join(opts.sessionsDir, "primary_user_1");
      const mgr = SessionManager.create(sessionDir, sessionDir);
      mgr.appendMessage({ role: "user", content: [{ type: "text", text: "你好" }], timestamp: Date.now() - 60_000 });
      mgr.appendMessage({ role: "assistant", content: [{ type: "text", text: "你好！" }], timestamp: Date.now() - 59_000 });
      // Legacy custom_message that previously leaked as role="user"
      mgr.appendCustomMessageEntry("event_research_brief", "[事件研究简报] 旧版遗留推送 MAGI-2", true);
      // New custom entry
      await appendPiSessionEntry(
        {
          session_key: "primary:user:1",
          custom_type: "event_research_brief",
          content: "[系统已主动推送 · 仅归档参考，非用户发言]\n[事件研究简报] 新版推送 MTT S6000",
        },
        opts,
      );

      await runPiTurn(
        {
          session_key: "primary:user:1",
          user_id: 1,
          session_id: 1,
          turn_id: 2,
          channel: "slack",
          message: "帮我测试搜索",
          enabled_tools: [],
          llm: {
            provider: "openai",
            base_url: `http://127.0.0.1:${fakeLLM.port}/v1`,
            api_key: "sk-test",
            model: "test-model",
          },
        },
        opts,
        () => {},
      );

      expect(capturedRequests.length).toBe(1);
      const messages = capturedRequests[0]!.messages;
      const userMessages = messages.filter((m) => m.role === "user");
      const userSerialized = JSON.stringify(userMessages);
      expect(userSerialized).toContain("帮我测试搜索");
      expect(userSerialized).not.toContain("旧版遗留推送");
      expect(userSerialized).not.toContain("新版推送");
      expect(userSerialized).not.toContain("MAGI-2");
      expect(userSerialized).not.toContain("S6000");

      const systemSerialized = JSON.stringify(messages.filter((m) => m.role === "system"));
      expect(systemSerialized).toContain("<already_pushed_events>");
      expect(systemSerialized).toContain("旧版遗留推送");
      expect(systemSerialized).toContain("新版推送");
      expect(systemSerialized).toContain("不是用户发送的消息");
    } finally {
      fakeLLM.stop(true);
      rmSync(root, { recursive: true, force: true });
    }
  });
});
