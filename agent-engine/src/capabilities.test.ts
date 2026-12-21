import { describe, expect, test } from "bun:test";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { loadGeneratedMcpConfig, loadMcpConfigSummary, writeTurnMcpConfig } from "./mcp.ts";
import { resolveTurnCapabilities, runPiTurn } from "./session.ts";
import { createSkillManageTool } from "./skill_manage.ts";

function startMockLLM(onRequest?: (body: {
  tools?: Array<{ function?: { name?: string } }>;
}) => void) {
  const server = Bun.serve({
    port: 0,
    hostname: "127.0.0.1",
    async fetch(req) {
      if (onRequest) {
        const body = (await req.json()) as { tools?: Array<{ function?: { name?: string } }> };
        onRequest(body);
      }
      const sse = [
        `data: ${JSON.stringify({ id: "cmpl-test", object: "chat.completion.chunk", created: 1, model: "test-model", choices: [{ index: 0, delta: { role: "assistant", content: "ok" }, finish_reason: null }] })}\n\n`,
        `data: ${JSON.stringify({ id: "cmpl-test", object: "chat.completion.chunk", created: 1, model: "test-model", choices: [{ index: 0, delta: {}, finish_reason: "stop" }], usage: { prompt_tokens: 2, completion_tokens: 1, total_tokens: 3 } })}\n\n`,
        "data: [DONE]\n\n",
      ].join("");
      return new Response(sse, { status: 200, headers: { "content-type": "text/event-stream" } });
    },
  });
  return {
    baseUrl: `http://127.0.0.1:${server.port}/v1`,
    stop: () => server.stop(true),
  };
}

describe("sidecar capabilities and MCP isolation", () => {
  test("missing or null capabilities fail closed while explicit capabilities enforce strict limits", () => {
    expect(resolveTurnCapabilities({})).toEqual({ allowSkillWrite: false, allowedMcpServers: [] });
    expect(resolveTurnCapabilities({ capabilities: null as unknown as undefined })).toEqual({ allowSkillWrite: false, allowedMcpServers: [] });
    expect(resolveTurnCapabilities({
      capabilities: {
        skills: { allow_write: false },
        mcp: { allowed_servers: [] },
      },
    })).toEqual({ allowSkillWrite: false, allowedMcpServers: [] });
    expect(resolveTurnCapabilities({
      capabilities: {
        skills: { allow_write: true },
        mcp: { allowed_servers: ["*"] },
      },
    })).toEqual({ allowSkillWrite: true, allowedMcpServers: ["*"] });
    expect(resolveTurnCapabilities({ capabilities: { skills: { allow_write: true } } })).toEqual({
      allowSkillWrite: true,
      allowedMcpServers: [],
    });
  });

  test("missing scope defaults to owner_only and filters before writing isolated config", () => {
    const tmp = mkdtempSync(join(tmpdir(), "mf-mcp-isolation-"));
    const sourcePath = join(tmp, "source-mcp.json");
    const sharedAgentDir = join(tmp, "agent");
    const turnDir = join(tmp, ".mcp-turn-1");
    writeFileSync(
      sourcePath,
      JSON.stringify({
        mcpServers: {
          ownerDefault: { enabled: true, url: "https://owner-default.example/mcp" },
          ownerExplicit: { enabled: true, command: "owner-cmd", scope: "owner_only" },
          sharedOne: {
            enabled: true,
            url: "https://shared.example/mcp",
            scope: "shared",
            headers: { Authorization: "Bearer test" },
          },
          sharedDisabled: { enabled: false, url: "https://disabled.example/mcp", scope: "shared" },
        },
      }),
    );
    try {
      const ownerSummary = loadMcpConfigSummary({
        configPath: sourcePath,
        agentDir: sharedAgentDir,
        enabled: true,
        allowedServers: ["*"],
      });
      expect(ownerSummary.servers.map((s) => s.name).sort()).toEqual(["ownerDefault", "ownerExplicit", "sharedOne"]);

      const missingScopeSummary = loadMcpConfigSummary({
        configPath: sourcePath,
        agentDir: sharedAgentDir,
        enabled: true,
        allowedServers: ["ownerDefault", "ownerExplicit"],
      });
      expect(missingScopeSummary.servers).toEqual([]);

      const memberSummary = writeTurnMcpConfig({
        configPath: sourcePath,
        agentDir: sharedAgentDir,
        enabled: true,
        allowedServers: ["ownerDefault", "sharedOne"],
        targetAgentDir: turnDir,
      });
      expect(memberSummary.servers.map((s) => s.name)).toEqual(["sharedOne"]);
      expect(existsSync(join(sharedAgentDir, "mcp.json"))).toBe(false);

      const isolatedRaw = JSON.parse(readFileSync(join(turnDir, "mcp.json"), "utf-8")) as {
        mcpServers: Record<string, Record<string, unknown>>;
      };
      expect(Object.keys(isolatedRaw.mcpServers)).toEqual(["sharedOne"]);
      expect(isolatedRaw.mcpServers.sharedOne.scope).toBeUndefined();
      expect(isolatedRaw.mcpServers.sharedOne.headers).toEqual({ Authorization: "Bearer test" });
      expect(loadGeneratedMcpConfig(join(turnDir, "mcp.json")).servers.map((s) => s.name)).toEqual(["sharedOne"]);

      const emptyDir = join(tmp, ".mcp-turn-empty");
      const emptySummary = writeTurnMcpConfig({
        configPath: sourcePath,
        agentDir: sharedAgentDir,
        enabled: true,
        allowedServers: [],
        targetAgentDir: emptyDir,
      });
      expect(emptySummary.servers).toEqual([]);
      expect(existsSync(emptyDir)).toBe(false);
      expect(existsSync(join(sharedAgentDir, "mcp.json"))).toBe(false);
    } finally {
      rmSync(tmp, { recursive: true, force: true });
    }
  });

  test("member capabilities block skill writes and MCP while legacy request still exposes skill_manage", async () => {
    const tmp = mkdtempSync(join(tmpdir(), "mf-capabilities-turn-"));
    const sharedAgentDir = join(tmp, "agent");
    const skillsWriteDir = join(tmp, "skills");
    mkdirSync(skillsWriteDir, { recursive: true });
    const sourceMcpPath = join(tmp, "source-mcp.json");
    writeFileSync(
      sourceMcpPath,
      JSON.stringify({
        mcpServers: {
          sharedOne: { enabled: true, url: "https://shared.example/mcp", scope: "shared" },
        },
      }),
    );

    const deniedSkillTool = createSkillManageTool({ skillsDir: skillsWriteDir, allowWrite: false });
    const denied = await deniedSkillTool.execute("call-1", {
      action: "upsert",
      slug: "member-skill",
      description: "不应写入",
      content: "不应写入",
    });
    expect(denied.isError).toBe(true);
    expect(existsSync(join(skillsWriteDir, "member-skill", "SKILL.md"))).toBe(false);

    const observedTools: string[][] = [];
    const mockLLM = startMockLLM((body) => {
      observedTools.push((body.tools ?? []).map((tool) => tool.function?.name ?? "").filter(Boolean));
    });
    try {
      const baseReq = {
        session_key: "primary:user:2",
        session_id: 2,
        turn_id: 1,
        user_id: 2,
        controller_run_id: 1,
        channel: "web",
        message: "ping",
        enabled_tools: ["feed_recent"],
        llm: {
          provider: "magpie",
          base_url: mockLLM.baseUrl,
          api_key: "dummy",
          model: "test-model",
        },
      };
      await runPiTurn(
        {
          ...baseReq,
          capabilities: {
            skills: { allow_write: false },
            mcp: { allowed_servers: [] },
          },
        },
        {
          sessionsDir: join(tmp, "sessions"),
          agentDir: sharedAgentDir,
          skillsDirs: [],
          skillsWriteDir,
          extensionsDirs: [],
          extensionsEnabled: false,
          mcpConfigPath: sourceMcpPath,
          mcpEnabled: true,
          defaultToolExecuteUrl: "http://127.0.0.1:60001/internal/agent-tools/execute",
          defaultInternalToken: "tok",
        },
        () => {},
      );
      expect(observedTools[0]).not.toContain("skill_manage");
      expect(existsSync(join(sharedAgentDir, "mcp.json"))).toBe(false);
      expect(existsSync(join(tmp, "sessions", "primary_user_2", ".mcp-turn-1"))).toBe(false);

      await runPiTurn(
        {
          ...baseReq,
          turn_id: 2,
          capabilities: {
            skills: { allow_write: false },
            mcp: { allowed_servers: ["sharedOne"] },
          },
        },
        {
          sessionsDir: join(tmp, "sessions"),
          agentDir: sharedAgentDir,
          skillsDirs: [],
          skillsWriteDir,
          extensionsDirs: [],
          extensionsEnabled: false,
          mcpConfigPath: sourceMcpPath,
          mcpEnabled: true,
          defaultToolExecuteUrl: "http://127.0.0.1:60001/internal/agent-tools/execute",
          defaultInternalToken: "tok",
        },
        () => {},
      );
      expect(observedTools[1]).not.toContain("skill_manage");
      expect(existsSync(join(sharedAgentDir, "mcp.json"))).toBe(false);
      expect(existsSync(join(tmp, "sessions", "primary_user_2", ".mcp-turn-2"))).toBe(false);

      const ownerRuntimeOpts = {
        sessionsDir: join(tmp, "sessions"),
        agentDir: sharedAgentDir,
        skillsDirs: [],
        skillsWriteDir,
        extensionsDirs: [],
        extensionsEnabled: false,
        mcpEnabled: false,
        defaultToolExecuteUrl: "http://127.0.0.1:60001/internal/agent-tools/execute",
        defaultInternalToken: "tok",
      };
      await runPiTurn(
        { ...baseReq, session_key: "primary:user:1", user_id: 1, session_id: 1, turn_id: 3 },
        ownerRuntimeOpts,
        () => {},
      );
      expect(observedTools[2]).not.toContain("skill_manage");

      await runPiTurn(
        {
          ...baseReq,
          session_key: "primary:user:1",
          user_id: 1,
          session_id: 1,
          turn_id: 4,
          capabilities: { skills: { allow_write: true }, mcp: { allowed_servers: ["*"] } },
        },
        ownerRuntimeOpts,
        () => {},
      );
      expect(observedTools[3]).toContain("skill_manage");
    } finally {
      mockLLM.stop();
      rmSync(tmp, { recursive: true, force: true });
    }
  });
});
