import { describe, expect, test } from "bun:test";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { createAgentSession, DefaultResourceLoader, SessionManager, SettingsManager } from "@earendil-works/pi-coding-agent";
import { loadMcpConfigSummary } from "./mcp.ts";
import { WebDAVNoteAdapter } from "./notes.ts";
import { discoverAgentResources, readRegisteredSkillContent } from "./resources.ts";
import { createAgentPiServer } from "./server.ts";
import { buildSystemPrompt, compactPiSession, createEventBriefContextGuardExtension, DEFAULT_PI_USER_AGENT, EMPTY_MESSAGE_WITH_IMAGES_PROMPT, resolvePromptText, runPiTurn, toPiImages } from "./session.ts";
import { PHASE_TOOL_ALLOWLIST, createAllowedTools, createSkillReadTool, invokeGoInternalTool } from "./tools.ts";

describe("phase1/2 tool allowlist and proxy", () => {
  test("filters enabled tools strictly against allowlist and exposes zero builtin shell/fs tools", () => {
    const tools = createAllowedTools(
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
      ["feed_recent", "source_latest", "history_query", "memory_recall", "proactive_rules_manage", "bash", "read", "write", "edit"],
    );

    const names = tools.map((t) => t.name);
    expect(names).toEqual(["feed_recent", "source_latest", "history_query", "memory_recall", "proactive_rules_manage"]);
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

describe("skills and extension loader", () => {
  test("discovers bundled intel skills and validates skill_read", async () => {
    const skillsDir = resolve(dirname(import.meta.dir), "skills");
    const discovered = discoverAgentResources({
      skillsDirs: [skillsDir],
      extensionsDirs: [],
      extensionsEnabled: true,
    });
    expect(discovered.skills.map((s) => s.name).sort()).toEqual(["daily-digest", "event-research", "intel-triage", "proactive-watch"]);

    const digestBody = readRegisteredSkillContent(discovered.skills, "daily-digest");
    expect(digestBody).toContain("feed_recent");
    expect(() => readRegisteredSkillContent(discovered.skills, "../etc/passwd")).toThrow();

    const readTool = createSkillReadTool(discovered.skills);
    const okRes = await readTool.execute("c1", { name: "proactive-watch" }, undefined, undefined, {} as never);
    expect(okRes.details).toEqual({ ok: true, skill: "proactive-watch" });
    expect((okRes.content[0] as { text: string }).text).toContain("NO_PUSH:");

    const badRes = await readTool.execute("c2", { name: "unknown-skill" }, undefined, undefined, {} as never);
    expect((badRes.details as { ok: boolean }).ok).toBe(false);
  });

  test("loads custom Pi extension plugins while keeping builtin shell/fs tools disabled", async () => {
    const tmp = mkdtempSync(join(tmpdir(), "mf-pi-ext-"));
    const extDir = join(tmp, "extensions");
    mkdirSync(extDir, { recursive: true });
    writeFileSync(
      join(extDir, "hello-plugin.ts"),
      `import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { Type } from "typebox";
export default function (pi: ExtensionAPI) {
  pi.registerTool({
    name: "plugin_echo",
    label: "Plugin Echo",
    description: "Test extension tool",
    parameters: Type.Object({ text: Type.String() }),
    execute: async (_id, params) => ({
      content: [{ type: "text", text: "echo:" + params.text }],
      details: {},
    }),
  });
}
`,
    );

    try {
      const discovered = discoverAgentResources({
        skillsDirs: [resolve(dirname(import.meta.dir), "skills")],
        extensionsDirs: [extDir],
        extensionsEnabled: true,
      });
      expect(discovered.extensionPaths.length).toBe(1);

      const settingsManager = SettingsManager.inMemory();
      const loader = new DefaultResourceLoader({
        cwd: tmp,
        agentDir: join(tmp, ".agent"),
        settingsManager,
        noExtensions: false,
        disabledBuiltinExtensions: ["mcp"],
        additionalExtensionPaths: discovered.extensionPaths,
        noSkills: false,
        additionalSkillPaths: discovered.skillDirs,
        skillsOverride: () => ({ skills: discovered.skills, diagnostics: [] }),
        noPromptTemplates: true,
        noThemes: true,
        noContextFiles: true,
      });
      await loader.reload();

      const { session } = await createAgentSession({
        cwd: tmp,
        agentDir: join(tmp, ".agent"),
        noTools: "builtin",
        customTools: [createSkillReadTool(discovered.skills)],
        resourceLoader: loader,
        sessionManager: SessionManager.inMemory(tmp),
        settingsManager,
      });
      try {
        const active = session.getActiveToolNames();
        expect(active).toContain("plugin_echo");
        expect(active).toContain("skill_read");
        expect(active).not.toContain("bash");
        expect(active).not.toContain("read");
        expect(active).not.toContain("write");
        expect(active).not.toContain("edit");
      } finally {
        session.dispose();
      }
    } finally {
      rmSync(tmp, { recursive: true, force: true });
    }
  });
});

describe("agent-engine HTTP server", () => {
  test("healthz works, /v1/turns & /v1/capabilities enforce token, and streams NDJSON frames", async () => {
    const tmp = mkdtempSync(join(tmpdir(), "mf-pi-test-"));
    const instance = createAgentPiServer({
      port: 0,
      internalToken: "secret-xyz",
      sessionsDir: tmp,
      agentDir: join(tmp, ".state"),
      skillsDirs: [resolve(dirname(import.meta.dir), "skills")],
      extensionsDirs: [resolve(dirname(import.meta.dir), "extensions")],
      extensionsEnabled: true,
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

      const capUnauth = await fetch(`${baseUrl}/v1/capabilities`);
      expect(capUnauth.status).toBe(401);

      const capRes = await fetch(`${baseUrl}/v1/capabilities`, {
        headers: { "X-Internal-Agent-Token": "secret-xyz" },
      });
      expect(capRes.status).toBe(200);
      const capJson = (await capRes.json()) as {
        skills: Array<{ name: string }>;
        extensions_enabled: boolean;
        mcp: { enabled: boolean; servers: unknown[] };
      };
      expect(capJson.extensions_enabled).toBe(true);
      expect(capJson.mcp.enabled).toBe(true);
      expect(Array.isArray(capJson.mcp.servers)).toBe(true);
      expect(capJson.skills.map((s) => s.name).sort()).toEqual(["daily-digest", "event-research", "intel-triage", "proactive-watch"]);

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
      expect(lines.map((l) => l.type)).toEqual(["turn_started", "thinking_delta", "text_delta", "done"]);
      expect(lines[3].reply).toBe("你好，primary:user:1");
    } finally {
      instance.stop();
      rmSync(tmp, { recursive: true, force: true });
    }
  });
});

describe("phase4 mcp config and webdav adapter reservation", () => {
  test("parses enabled read-only mcp servers and skips disabled ones", () => {
    const tmp = mkdtempSync(join(tmpdir(), "mf-mcp-test-"));
    const cfgPath = join(tmp, "mcp.json");
    const agentDir = join(tmp, "agent");
    writeFileSync(
      cfgPath,
      JSON.stringify({
        mcpServers: {
          arxiv: { enabled: true, url: "https://arxiv.example/mcp", exposure: "direct", description: "arXiv" },
          disabledOne: { enabled: false, url: "https://disabled.example/mcp" },
        },
      }),
    );
    try {
      const summary = loadMcpConfigSummary({ configPath: cfgPath, agentDir, enabled: true });
      expect(summary.enabled).toBe(true);
      expect(summary.servers.map((s) => s.name)).toEqual(["arxiv"]);
      expect(summary.servers[0]?.transport).toBe("http");
    } finally {
      rmSync(tmp, { recursive: true, force: true });
    }
  });

  test("webdav note adapter returns unconfigured when env is absent", async () => {
    const adapter = new WebDAVNoteAdapter({ baseUrl: "" });
    expect(adapter.isConfigured()).toBe(false);
    const res = await adapter.putNote("AI/test.md", "# Test");
    expect(res.uploaded).toBe(false);
    expect(res.reason).toBe("webdav_not_configured");
  });

  test("createAllowedTools includes Phase 4 write and note tools", () => {
    const tools = createAllowedTools(
      {
        userId: 1,
        sessionId: 1,
        turnId: 1,
        controllerRunId: 1,
        channel: "web",
        message: "test",
        toolExecuteUrl: "http://127.0.0.1:60001/internal/agent-tools/execute",
        internalToken: "tok",
      },
      ["source_manage", "item_favorite", "note_export_markdown", "notification_send", "slack_manage"],
    );
    expect(tools.map((t) => t.name)).toEqual([
      "source_manage",
      "item_favorite",
      "note_export_markdown",
      "notification_send",
      "slack_manage",
    ]);
  });

  test("createAllowedTools includes keenable read-only tools in research guard sessions", () => {
    const tools = createAllowedTools(
      {
        userId: 1,
        sessionId: 1,
        turnId: 1,
        controllerRunId: 1,
        channel: "event_research",
        message: "test",
        toolExecuteUrl: "http://127.0.0.1:60001/internal/agent-tools/execute",
        internalToken: "tok",
      },
      ["keenable_search", "keenable_fetch", "slack_manage"],
      { readOnlyMemory: true },
    );
    expect(tools.map((t) => t.name)).toEqual(["keenable_search", "keenable_fetch"]);
  });

  test("buildSystemPrompt includes Keenable priority, search backend status and MCP distinction", () => {
    const prompt = buildSystemPrompt(
      {
        session_key: "primary:user:1",
        session_id: 1,
        turn_id: 1,
        user_id: 1,
        controller_run_id: 1,
        channel: "web",
        message: "hi",
        web_search_mode: "auto",
        search_backend_context: "当前联网模式：auto（自动联网）\n当前默认搜索后端：Keenable（已启用，今日已用 2/100，剩余额度 12.50）\n当前默认正文提取后端：Keenable（keenable_fetch）",
        enabled_tools: ["keenable_search", "keenable_fetch", "web_search", "web_extract"],
        llm: { provider: "magpie", base_url: "http://127.0.0.1:1/v1", api_key: "k", model: "m" },
      },
      false,
      [],
    );
    expect(prompt).toContain("<search_backend_status>");
    expect(prompt).toContain("当前默认搜索后端：Keenable");
    expect(prompt).toContain("</search_backend_status>");
    expect(prompt).toContain("默认优先调用");
    expect(prompt).toContain("keenable_search");
    expect(prompt).toContain("keenable_fetch");
    expect(prompt).toContain("保留原始链接");
    expect(prompt).toContain("web_search");
    expect(prompt).toContain("web_extract");
    expect(prompt).toContain("不要把内置搜索工具与 MCP 混为一谈");
  });

  test("Keenable tools precede web fallback tools in allowlist and descriptions", () => {
    const allowlist = [...PHASE_TOOL_ALLOWLIST];
    expect(allowlist.indexOf("keenable_search")).toBeLessThan(allowlist.indexOf("web_search"));
    expect(allowlist.indexOf("keenable_fetch")).toBeLessThan(allowlist.indexOf("web_extract"));

    const tools = createAllowedTools(
      {
        userId: 1,
        sessionId: 2,
        turnId: 3,
        controllerRunId: 4,
        channel: "web",
        message: "查资料",
        toolExecuteUrl: "http://127.0.0.1:60001/internal/agent-tools/execute",
        internalToken: "tok",
      },
      ["keenable_search", "keenable_fetch", "web_search", "web_extract"],
    );
    expect(tools.map((tool) => tool.name)).toEqual(["keenable_search", "keenable_fetch", "web_search", "web_extract"]);
    const byName = Object.fromEntries(tools.map((tool) => [tool.name, tool]));
    expect(byName.keenable_search.description).toContain("默认首选");
    expect(byName.keenable_fetch.description).toContain("默认首选");
    expect(byName.web_search.description).toContain("回退");
    expect(byName.web_extract.description).toContain("回退");
  });

  test("createAllowedTools hides slack_manage in read-only research guard sessions", () => {
    const tools = createAllowedTools(
      {
        userId: 1,
        sessionId: 1,
        turnId: 1,
        controllerRunId: 1,
        channel: "event_research",
        message: "test",
        toolExecuteUrl: "http://127.0.0.1:60001/internal/agent-tools/execute",
        internalToken: "tok",
      },
      ["notification_send", "slack_manage"],
      { readOnlyMemory: true },
    );
    expect(tools.map((t) => t.name)).toEqual(["notification_send"]);
  });

  test("runPiTurn sends MF/1.0 User-Agent header to upstream LLM", async () => {
    const tmp = mkdtempSync(join(tmpdir(), "mf-pi-ua-test-"));
    let observedUserAgent = "";
    const mockLLM = Bun.serve({
      port: 0,
      hostname: "127.0.0.1",
      fetch(req) {
        observedUserAgent = req.headers.get("user-agent") || "";
        const sse = [
          `data: ${JSON.stringify({ id: "cmpl-ua", object: "chat.completion.chunk", created: 1, model: "test-model", choices: [{ index: 0, delta: { role: "assistant", content: "ok" }, finish_reason: null }] })}\n\n`,
          `data: ${JSON.stringify({ id: "cmpl-ua", object: "chat.completion.chunk", created: 1, model: "test-model", choices: [{ index: 0, delta: {}, finish_reason: "stop" }], usage: { prompt_tokens: 2, completion_tokens: 1, total_tokens: 3 } })}\n\n`,
          "data: [DONE]\n\n",
        ].join("");
        return new Response(sse, { status: 200, headers: { "content-type": "text/event-stream" } });
      },
    });

    try {
      const frames: string[] = [];
      await runPiTurn(
        {
          session_key: "primary:user:1",
          session_id: 1,
          turn_id: 1,
          user_id: 1,
          controller_run_id: 1,
          channel: "web",
          message: "ping",
          enabled_tools: [],
          llm: {
            provider: "magpie",
            base_url: `http://127.0.0.1:${mockLLM.port}/v1`,
            api_key: "dummy",
            model: "test-model",
          },
        },
        {
          sessionsDir: join(tmp, "sessions"),
          agentDir: join(tmp, "agent"),
          skillsDirs: [resolve(dirname(import.meta.dir), "skills")],
          extensionsDirs: [resolve(dirname(import.meta.dir), "extensions")],
          extensionsEnabled: false,
          mcpEnabled: false,
          defaultToolExecuteUrl: "http://127.0.0.1:60001/internal/agent-tools/execute",
          defaultInternalToken: "tok",
        },
        async (frame) => {
          frames.push(frame.type);
        },
      );
      expect(observedUserAgent).toBe(DEFAULT_PI_USER_AGENT);
      expect(frames).toContain("done");
    } finally {
      mockLLM.stop(true);
      rmSync(tmp, { recursive: true, force: true });
    }
  });

  test("buildSystemPrompt forbids exposing internal IDs and technical fields", () => {
    const prompt = buildSystemPrompt(
      {
        session_key: "primary:user:1",
        session_id: 1,
        turn_id: 1,
        user_id: 1,
        controller_run_id: 1,
        channel: "wechat_ilink",
        message: "hi",
        enabled_tools: [],
        llm: { provider: "magpie", base_url: "http://127.0.0.1:1/v1", api_key: "k", model: "m" },
      },
      false,
      [],
    );
    expect(prompt).toContain("不要提及系统内部编号");
    expect(prompt).toContain("rule_id");
    expect(prompt).toContain("market_quote");
    expect(prompt).toContain("同渠道去重");
    expect(prompt).toContain("slack");
  });

  test("buildSystemPrompt adds Slack Block Kit formatting and tool usage guidance", () => {
    const prompt = buildSystemPrompt(
      {
        session_key: "primary:user:1",
        session_id: 1,
        turn_id: 1,
        user_id: 1,
        controller_run_id: 1,
        channel: "slack",
        message: "hi",
        enabled_tools: ["notification_send", "slack_manage"],
        llm: { provider: "magpie", base_url: "http://127.0.0.1:1/v1", api_key: "k", model: "m" },
      },
      false,
      [],
    );
    expect(prompt).toContain("Slack 排版与工具使用规范");
    expect(prompt).toContain("标准 Markdown");
    expect(prompt).toContain("**粗体**");
    expect(prompt).toContain("| 列1 | 列2 |");
    expect(prompt).toContain("render_chart(auto_sign_color=true)");
    expect(prompt).toContain('slack_manage(action="upload_image", image_id=...)');
    expect(prompt).toContain("markdown block");
    expect(prompt).toContain("rich_text block");
    expect(prompt).toContain('slack_manage(action="update")');
    expect(prompt).toContain('slack_manage(action="upload_text")');
    expect(prompt).toContain('notification_send(channel="slack")');
    expect(prompt).not.toContain("避免 Markdown 管道表格");
  });

  test("buildSystemPrompt shows Slack guidance when Slack tools are enabled outside Slack", () => {
    const prompt = buildSystemPrompt(
      {
        session_key: "primary:user:1",
        session_id: 1,
        turn_id: 1,
        user_id: 1,
        controller_run_id: 1,
        channel: "web",
        message: "hi",
        enabled_tools: ["notification_send"],
        llm: { provider: "magpie", base_url: "http://127.0.0.1:1/v1", api_key: "k", model: "m" },
      },
      false,
      [],
    );
    expect(prompt).toContain("Slack 排版与工具使用规范");
    expect(prompt).toContain("| 列1 | 列2 |");
  });

  test("createAllowedTools exposes all four financial market tools", () => {
    const tools = createAllowedTools(
      {
        userId: 1,
        sessionId: 2,
        turnId: 3,
        controllerRunId: 4,
        channel: "wechat_ilink",
        message: "查英伟达股价",
        toolExecuteUrl: "http://127.0.0.1:60001/internal/agent-tools/execute",
        internalToken: "tok",
      },
      ["market_quote", "market_history", "market_fundamentals", "market_macro"],
    );
    expect(tools.map((t) => t.name)).toEqual([
      "market_quote",
      "market_history",
      "market_fundamentals",
      "market_macro",
    ]);
  });

  test("POST /v1/turns flushes response headers immediately before slow turn emits frames", async () => {
    const tmp = mkdtempSync(join(tmpdir(), "mf-pi-flush-test-"));
    const instance = createAgentPiServer({
      port: 0,
      internalToken: "tok-flush",
      sessionsDir: tmp,
      agentDir: join(tmp, ".state"),
      skillsDirs: [resolve(dirname(import.meta.dir), "skills")],
      extensionsDirs: [resolve(dirname(import.meta.dir), "extensions")],
      extensionsEnabled: false,
      mcpEnabled: false,
      defaultToolExecuteUrl: "http://127.0.0.1:60001/internal/agent-tools/execute",
      idleExitMs: 0,
      onTurn: async (_req, emit) => {
        await Bun.sleep(450);
        await emit({ type: "text_delta", delta: "delayed-ok" });
        await emit({ type: "done", reply: "delayed-ok" });
      },
    });
    try {
      const baseUrl = `http://127.0.0.1:${instance.server.port}`;
      const t0 = Date.now();
      const res = await fetch(`${baseUrl}/v1/turns`, {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          "X-Internal-Agent-Token": "tok-flush",
        },
        body: JSON.stringify({
          session_key: "primary:user:1",
          session_id: 1,
          turn_id: 1,
          user_id: 1,
          controller_run_id: 1,
          channel: "web",
          message: "hi",
          enabled_tools: [],
          llm: { provider: "openai", base_url: "https://example.invalid/v1", api_key: "k", model: "m" },
        }),
      });
      const headerMs = Date.now() - t0;
      expect(res.status).toBe(200);
      expect(headerMs).toBeLessThan(200);
      const frames = (await res.text()).trim().split("\n").map((l) => JSON.parse(l) as { type: string; reply?: string });
      expect(frames.map((f) => f.type)).toEqual(["turn_started", "text_delta", "done"]);
      expect(frames[2]?.reply).toBe("delayed-ok");
    } finally {
      instance.stop();
      rmSync(tmp, { recursive: true, force: true });
    }
  });

  test("POST /v1/sessions/compact enforces auth, validates payload, and invokes onCompact", async () => {
    const tmp = mkdtempSync(join(tmpdir(), "mf-pi-compact-test-"));
    let seenKey = "";
    const instance = createAgentPiServer({
      port: 0,
      internalToken: "tok-compact",
      sessionsDir: tmp,
      agentDir: join(tmp, ".state"),
      skillsDirs: [resolve(dirname(import.meta.dir), "skills")],
      extensionsDirs: [resolve(dirname(import.meta.dir), "extensions")],
      extensionsEnabled: false,
      mcpEnabled: false,
      defaultToolExecuteUrl: "http://127.0.0.1:60001/internal/agent-tools/execute",
      idleExitMs: 0,
      onCompact: async (req) => {
        seenKey = req.session_key;
        if (req.force) {
          return {
            status: "compacted",
            session_file: join(tmp, "s.jsonl"),
            file_bytes_before: 4_000_000,
            file_bytes_after: 500_000,
            idle_ms: 1_200_000,
            tokens_before: 222_000,
            tokens_after: 28_000,
            summary_preview: "摘要预览",
          };
        }
        return {
          status: "skipped",
          reason: "below_threshold",
          file_bytes_before: 50_000,
          file_bytes_after: 50_000,
          idle_ms: 1_200_000,
          tokens_before: 12_000,
          tokens_after: 12_000,
        };
      },
    });
    try {
      const baseUrl = `http://127.0.0.1:${instance.server.port}`;

      const unauth = await fetch(`${baseUrl}/v1/sessions/compact`, { method: "POST" });
      expect(unauth.status).toBe(401);

      const badReq = await fetch(`${baseUrl}/v1/sessions/compact`, {
        method: "POST",
        headers: { "Content-Type": "application/json", "X-Internal-Agent-Token": "tok-compact" },
        body: JSON.stringify({ session_key: "" }),
      });
      expect(badReq.status).toBe(400);

      const okRes = await fetch(`${baseUrl}/v1/sessions/compact`, {
        method: "POST",
        headers: { "Content-Type": "application/json", "X-Internal-Agent-Token": "tok-compact" },
        body: JSON.stringify({
          session_key: "primary:user:1",
          force: true,
          llm: { provider: "magpie", base_url: "https://example.invalid/v1", api_key: "k", model: "m" },
        }),
      });
      expect(okRes.status).toBe(200);
      expect(seenKey).toBe("primary:user:1");
      const okJson = (await okRes.json()) as { status: string; tokens_before: number; tokens_after: number };
      expect(okJson.status).toBe("compacted");
      expect(okJson.tokens_before).toBe(222_000);
      expect(okJson.tokens_after).toBe(28_000);

      const skipRes = await fetch(`${baseUrl}/v1/sessions/compact`, {
        method: "POST",
        headers: { "Content-Type": "application/json", "X-Internal-Agent-Token": "tok-compact" },
        body: JSON.stringify({
          session_key: "primary:user:1",
          force: false,
          llm: { provider: "magpie", base_url: "https://example.invalid/v1", api_key: "k", model: "m" },
        }),
      });
      expect(skipRes.status).toBe(200);
      const skipJson = (await skipRes.json()) as { status: string; reason: string };
      expect(skipJson.status).toBe("skipped");
      expect(skipJson.reason).toBe("below_threshold");
    } finally {
      instance.stop();
      rmSync(tmp, { recursive: true, force: true });
    }
  });

  test("compactPiSession ignores historical append-only bytes before latest compaction", async () => {
    const tmp = mkdtempSync(join(tmpdir(), "mf-pi-compact-append-"));
    const sessKey = "primary:user:1";
    const sessDir = join(tmp, "primary_user_1");
    mkdirSync(sessDir, { recursive: true });
    const bigPad = "x".repeat(2_200_000);
    const jsonlLines = [
      JSON.stringify({ type: "session", version: 3, id: "s-1", timestamp: "2026-12-19T01:00:00.000Z", cwd: sessDir }),
      JSON.stringify({
        type: "message",
        id: "m-old",
        parentId: null,
        timestamp: "2026-12-19T01:01:00.000Z",
        message: { role: "user", content: [{ type: "text", text: bigPad }], timestamp: 1797642060000 },
      }),
      JSON.stringify({
        type: "compaction",
        id: "c-1",
        parentId: "m-old",
        timestamp: "2026-12-19T03:00:00.000Z",
        summary: "已压缩摘要",
        firstKeptEntryId: "m-new",
        tokensBefore: 224960,
      }),
      JSON.stringify({
        type: "message",
        id: "m-new",
        parentId: "c-1",
        timestamp: "2026-12-19T03:20:00.000Z",
        message: {
          role: "assistant",
          content: [{ type: "text", text: "最新回复" }],
          usage: { input: 200, output: 100, cacheRead: 59700, totalTokens: 60000 },
          stopReason: "stop",
          timestamp: 1797650400000,
        },
      }),
    ];
    writeFileSync(join(sessDir, "2026-12-19T01-00-00-000Z_s-1.jsonl"), jsonlLines.join("\n") + "\n", "utf-8");

    try {
      const res = await compactPiSession(
        {
          session_key: sessKey,
          min_tokens: 120_000,
          min_file_bytes: 2 * 1024 * 1024,
          min_idle_ms: 0,
          llm: { provider: "magpie", base_url: "https://example.invalid/v1", api_key: "k", model: "m" },
        },
        {
          sessionsDir: tmp,
          agentDir: join(tmp, ".state"),
          skillsDirs: [],
          extensionsDirs: [],
          extensionsEnabled: false,
          mcpEnabled: false,
          defaultToolExecuteUrl: "http://127.0.0.1:60001/internal/agent-tools/execute",
          defaultInternalToken: "tok",
        },
      );
      expect(res.status).toBe("skipped");
      expect(res.reason).toBe("below_threshold");
      expect(res.tokens_before).toBe(60_000);
      expect(res.file_bytes_before).toBeGreaterThan(2 * 1024 * 1024);
    } finally {
      rmSync(tmp, { recursive: true, force: true });
    }
  });

  test("createAllowedTools forwards Go tool images as multimodal content blocks", async () => {
    const pngB64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=";
    const oversizedB64 = "A".repeat(7_200_000);
    const mockFetch = (async () => Response.json({
      code: 0,
      message: "ok",
      data: {
        ok: true,
        tool: "render_chart",
        capability: "chart.render",
        content: "图表已生成 visual_audit: scheme=cn",
        images: [
          { data: pngB64, mime_type: "image/png", name: "chart.png" },
          { data: "", mime_type: "image/png" },
          { data: oversizedB64, mime_type: "image/png" },
        ],
      },
    })) as typeof fetch;

    const [renderTool] = createAllowedTools(
      {
        userId: 1,
        sessionId: 1,
        turnId: 1,
        controllerRunId: 1,
        channel: "slack",
        message: "draw chart",
        toolExecuteUrl: "http://127.0.0.1:60001/internal/agent-tools/execute",
        internalToken: "tok",
        fetchFn: mockFetch,
      },
      ["render_chart"],
    );
    expect(renderTool).toBeDefined();
    const res = await renderTool!.execute("call_chart", {
      categories: ["半导体"],
      series: [{ name: "涨跌", values: [1.5] }],
    }, undefined, undefined, undefined as never);
    expect(res.isError).toBe(false);
    expect(res.content).toEqual([
      { type: "text", text: "图表已生成 visual_audit: scheme=cn" },
      { type: "image", data: pngB64, mimeType: "image/png" },
    ]);
  });

  test("createEventBriefContextGuardExtension prunes only historical toolResult images", async () => {
    let contextHandler: ((event: { messages: unknown[] }) => Promise<{ messages: unknown[] } | undefined>) | undefined;
    const ext = createEventBriefContextGuardExtension();
    ext({
      on(eventName: string, handler: (event: { messages: unknown[] }) => Promise<{ messages: unknown[] } | undefined>) {
        if (eventName === "context") contextHandler = handler;
      },
    } as never);
    expect(contextHandler).toBeDefined();

    const messages = [
      {
        role: "user",
        content: [
          { type: "text", text: "old user with image" },
          { type: "image", data: "USER_IMG", mimeType: "image/png" },
        ],
      },
      {
        role: "toolResult",
        toolCallId: "t1",
        content: [
          { type: "text", text: "old chart summary" },
          { type: "image", data: "OLD_TOOL_IMG", mimeType: "image/png" },
        ],
      },
      {
        role: "toolResult",
        toolCallId: "t2",
        content: [{ type: "image", data: "OLD_IMAGE_ONLY", mimeType: "image/png" }],
      },
      {
        role: "user",
        content: "current user message",
      },
      {
        role: "toolResult",
        toolCallId: "t3",
        content: [
          { type: "text", text: "current chart summary" },
          { type: "image", data: "CURRENT_TOOL_IMG", mimeType: "image/png" },
        ],
      },
    ];

    const out = await contextHandler!({ messages });
    expect(out).toBeDefined();
    const next = out!.messages as Array<{ role: string; content: unknown }>;
    expect(next).toHaveLength(5);
    // User image untouched
    expect(next[0]!.content).toEqual([
      { type: "text", text: "old user with image" },
      { type: "image", data: "USER_IMG", mimeType: "image/png" },
    ]);
    // Historical toolResult image stripped, text preserved
    expect(next[1]!.content).toEqual([{ type: "text", text: "old chart summary" }]);
    // Image-only historical toolResult keeps placeholder text
    expect(next[2]!.content).toEqual([{ type: "text", text: "[历史工具图片已略去以节省上下文]" }]);
    // Current turn toolResult image preserved
    expect(next[4]!.content).toEqual([
      { type: "text", text: "current chart summary" },
      { type: "image", data: "CURRENT_TOOL_IMG", mimeType: "image/png" },
    ]);
  });
});
