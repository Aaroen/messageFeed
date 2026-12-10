import { describe, expect, test } from "bun:test";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createAgentPiServer } from "./server.ts";
import { createPhase1Tools, invokeGoInternalTool } from "./tools.ts";

describe("phase1 tool allowlist and proxy", () => {
  test("filters enabled tools strictly against Phase 1 allowlist and exposes zero builtin shell/fs tools", () => {
    const tools = createPhase1Tools(
      {
        userId: 1,
        sessionId: 2,
        turnId: 3,
        controllerRunId: 4,
        channel: "web",
        message: "hello",
        toolExecuteUrl: "http://127.0.0.1:60001/internal/agent-tools/execute",
        internalToken: "tok",
      },
      ["feed_recent", "source_latest", "history_query", "memory_recall", "bash", "read", "write", "edit"],
    );

    const names = tools.map((t) => t.name);
    expect(names).toEqual(["feed_recent", "source_latest", "history_query", "memory_recall"]);
    expect(names).not.toContain("web_search");
    expect(names).not.toContain("bash");
    expect(names).not.toContain("read");
  });

  test("unwraps Go handler envelope and forwards X-Internal-Agent-Token", async () => {
    let seenToken = "";
    let seenBody: Record<string, unknown> = {};
    const mockFetch = (async (_url: string | URL | Request, init?: RequestInit) => {
      const headers = new Headers(init?.headers);
      seenToken = headers.get("X-Internal-Agent-Token") ?? "";
      seenBody = JSON.parse(String(init?.body ?? "{}")) as Record<string, unknown>;
      return Response.json({
        code: 0,
        message: "ok",
        data: {
          ok: true,
          tool: "feed_recent",
          capability: "feed.query_recent_items",
          content: "1. Go 1.26 released",
        },
      });
    }) as typeof fetch;

    const res = await invokeGoInternalTool(
      {
        userId: 7,
        sessionId: 12,
        turnId: 34,
        controllerRunId: 56,
        channel: "slack",
        message: "最近有什么新闻",
        toolExecuteUrl: "http://127.0.0.1:60001/internal/agent-tools/execute",
        internalToken: "secret-tok",
        fetchFn: mockFetch,
      },
      "feed_recent",
      "call_abc",
      { limit: 5 },
    );

    expect(seenToken).toBe("secret-tok");
    expect(seenBody.user_id).toBe(7);
    expect(seenBody.tool).toBe("feed_recent");
    expect(seenBody.controller_run_id).toBe(56);
    expect(res.ok).toBe(true);
    expect(res.capability).toBe("feed.query_recent_items");
    expect(res.text).toBe("1. Go 1.26 released");
  });
});

describe("agent-engine HTTP server", () => {
  test("healthz works, /v1/turns enforces token, and streams NDJSON frames", async () => {
    const tmp = mkdtempSync(join(tmpdir(), "mf-pi-test-"));
    const instance = createAgentPiServer({
      port: 0,
      internalToken: "secret-xyz",
      sessionsDir: tmp,
      agentDir: join(tmp, ".state"),
      defaultToolExecuteUrl: "http://127.0.0.1:60001/internal/agent-tools/execute",
      idleExitMs: 0,
      onTurn: async (req, emit) => {
        await emit({ type: "thinking_delta", delta: "思考中" });
        await emit({ type: "text_delta", delta: "你好，" + req.session_key });
        await emit({
          type: "done",
          reply: "你好，" + req.session_key,
          model_key: req.llm.model_key,
          pi_session_file: join(tmp, "test.jsonl"),
        });
      },
    });

    try {
      const baseUrl = `http://127.0.0.1:${instance.server.port}`;

      const healthRes = await fetch(`${baseUrl}/healthz`);
      expect(healthRes.status).toBe(200);
      const healthJson = (await healthRes.json()) as { ok: boolean; active_turns: number };
      expect(healthJson.ok).toBe(true);

      const unauthRes = await fetch(`${baseUrl}/v1/turns`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({}),
      });
      expect(unauthRes.status).toBe(401);

      const streamRes = await fetch(`${baseUrl}/v1/turns`, {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          "X-Internal-Agent-Token": "secret-xyz",
        },
        body: JSON.stringify({
          session_key: "primary:user:1",
          session_id: 1,
          turn_id: 2,
          user_id: 1,
          controller_run_id: 3,
          channel: "web",
          message: "hi",
          enabled_tools: ["feed_recent"],
          llm: {
            provider: "openai",
            base_url: "https://example.invalid/v1",
            api_key: "k",
            model: "m",
            model_key: "openai/m",
          },
        }),
      });
      expect(streamRes.status).toBe(200);
      const text = await streamRes.text();
      const lines = text.trim().split("\n").map((line) => JSON.parse(line));
      expect(lines.map((l) => l.type)).toEqual(["thinking_delta", "text_delta", "done"]);
      expect(lines[2].reply).toBe("你好，primary:user:1");
    } finally {
      instance.stop();
      rmSync(tmp, { recursive: true, force: true });
    }
  });
});
