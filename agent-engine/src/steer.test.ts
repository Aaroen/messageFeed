import { describe, expect, test } from "bun:test";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createAgentPiServer } from "./server.ts";

function sseResponse(events: Record<string, unknown>[]): Response {
  const body = events.map((ev) => `data: ${JSON.stringify(ev)}\n\n`).join("") + "data: [DONE]\n\n";
  return new Response(body, {
    status: 200,
    headers: { "Content-Type": "text/event-stream" },
  });
}

describe("POST /v1/sessions/steer", () => {
  test("enforces auth, reports not_active when idle, and steers live Pi turn without aborting", async () => {
    const root = mkdtempSync(join(tmpdir(), "mf-steer-test-"));
    let llmStep = 0;
    let step2SawToolResult = false;
    let step2SawSteerText = false;
    let toolStarted!: () => void;
    const toolStartedPromise = new Promise<void>((resolve) => {
      toolStarted = resolve;
    });

    const mockLLM = Bun.serve({
      port: 0,
      hostname: "127.0.0.1",
      async fetch(req) {
        const raw = await req.text();
        llmStep += 1;
        if (llmStep === 1) {
          return sseResponse([
            {
              id: "cmpl-1",
              object: "chat.completion.chunk",
              model: "mock-model",
              choices: [
                {
                  index: 0,
                  delta: { role: "assistant", content: "PRE_STEER_DRAFT " },
                  finish_reason: null,
                },
              ],
            },
            {
              id: "cmpl-1",
              object: "chat.completion.chunk",
              model: "mock-model",
              choices: [
                {
                  index: 0,
                  delta: {
                    tool_calls: [
                      {
                        index: 0,
                        id: "call_1",
                        type: "function",
                        function: { name: "feed_recent", arguments: "{\"query\":\"nvda\"}" },
                      },
                    ],
                  },
                  finish_reason: "tool_calls",
                },
              ],
            },
          ]);
        }

        step2SawToolResult = raw.includes("TOOL_RESULT_NVDA");
        step2SawSteerText = raw.includes("补充恒生科技");
        return sseResponse([
          {
            id: "cmpl-2",
            object: "chat.completion.chunk",
            model: "mock-model",
            choices: [
              {
                index: 0,
                delta: { role: "assistant", content: "POST_STEER_UNIFIED_REPLY" },
                finish_reason: "stop",
              },
            ],
          },
        ]);
      },
    });

    const mockTool = Bun.serve({
      port: 0,
      hostname: "127.0.0.1",
      async fetch() {
        toolStarted();
        await new Promise((resolve) => setTimeout(resolve, 180));
        return Response.json({ ok: true, capability: "feed.query_recent_items", content: "TOOL_RESULT_NVDA" });
      },
    });

    const srv = createAgentPiServer({
      port: 0,
      internalToken: "steer-secret",
      sessionsDir: join(root, "sessions"),
      agentDir: join(root, "agent"),
      defaultToolExecuteUrl: `http://127.0.0.1:${mockTool.port}/internal/agent-tools/execute`,
      idleExitMs: 0,
    });

    try {
      const unauth = await fetch(`http://127.0.0.1:${srv.server.port}/v1/sessions/steer`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ session_key: "primary:user:1", message: "hi" }),
      });
      expect(unauth.status).toBe(401);

      const idle = await fetch(`http://127.0.0.1:${srv.server.port}/v1/sessions/steer`, {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          "X-Internal-Agent-Token": "steer-secret",
        },
        body: JSON.stringify({ session_key: "primary:user:1", message: "hi" }),
      });
      expect(idle.status).toBe(200);
      expect(((await idle.json()) as { status: string }).status).toBe("not_active");

      const turnPromise = fetch(`http://127.0.0.1:${srv.server.port}/v1/turns`, {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          "X-Internal-Agent-Token": "steer-secret",
        },
        body: JSON.stringify({
          session_key: "primary:user:1",
          session_id: 1,
          turn_id: 777,
          user_id: 1,
          controller_run_id: 1,
          channel: "wechat_ilink",
          message: "查一下英伟达",
          enabled_tools: ["feed_recent"],
          llm: {
            provider: "openai",
            base_url: `http://127.0.0.1:${mockLLM.port}/v1`,
            api_key: "mock-key",
            model: "mock-model",
          },
        }),
      });

      await toolStartedPromise;
      const steerResp = await fetch(`http://127.0.0.1:${srv.server.port}/v1/sessions/steer`, {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          "X-Internal-Agent-Token": "steer-secret",
        },
        body: JSON.stringify({
          session_key: "primary:user:1",
          message: "补充恒生科技",
        }),
      });
      expect(steerResp.status).toBe(200);
      const steerJson = (await steerResp.json()) as { status: string; turn_id?: number };
      expect(steerJson.status).toBe("steered");
      expect(steerJson.turn_id).toBe(777);

      const turnResp = await turnPromise;
      expect(turnResp.status).toBe(200);
      const frames = (await turnResp.text())
        .trim()
        .split("\n")
        .filter(Boolean)
        .map((line) => JSON.parse(line) as { type: string; reply?: string; delta?: string });

      const done = frames.find((f) => f.type === "done");
      expect(done?.reply).toBe("POST_STEER_UNIFIED_REPLY");
      expect(frames.some((f) => f.type === "steer_applied" && f.delta === "补充恒生科技")).toBe(true);
      expect(frames.some((f) => f.type === "steer_reset")).toBe(true);
      expect(step2SawToolResult).toBe(true);
      expect(step2SawSteerText).toBe(true);
    } finally {
      srv.stop();
      mockTool.stop(true);
      mockLLM.stop(true);
      rmSync(root, { recursive: true, force: true });
    }
  });
});
