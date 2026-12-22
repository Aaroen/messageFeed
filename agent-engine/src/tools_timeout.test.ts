import { describe, expect, test } from "bun:test";
import type { ToolDefinition } from "@earendil-works/pi-coding-agent";
import { Type } from "typebox";
import { withSessionLock } from "./session.ts";
import { createAllowedTools, resolveToolTimeoutMs, wrapToolWithTimeout } from "./tools.ts";

describe("tool timeout enforcement", () => {
  test("resolveToolTimeoutMs applies per-tool defaults and tighter overrides", () => {
    const prev = process.env.AGENT_PI_DEFAULT_TOOL_TIMEOUT_MS;
    delete process.env.AGENT_PI_DEFAULT_TOOL_TIMEOUT_MS;
    try {
      expect(resolveToolTimeoutMs("notification_send")).toBe(30_000);
      expect(resolveToolTimeoutMs("slack_manage")).toBe(30_000);
      expect(resolveToolTimeoutMs("web_search")).toBe(35_000);
      expect(resolveToolTimeoutMs("web_extract")).toBe(35_000);
      expect(resolveToolTimeoutMs("source_refresh")).toBe(45_000);
      expect(resolveToolTimeoutMs("keenable_search")).toBe(45_000);
      expect(resolveToolTimeoutMs("keenable_fetch")).toBe(45_000);
      expect(resolveToolTimeoutMs("skill_read")).toBe(15_000);
      expect(resolveToolTimeoutMs("notification_send", 20_000)).toBe(20_000);
      expect(resolveToolTimeoutMs("slack_manage", 20_000)).toBe(20_000);
      expect(resolveToolTimeoutMs("keenable_search", 20_000)).toBe(20_000);
      expect(resolveToolTimeoutMs("keenable_fetch", 20_000)).toBe(20_000);
      expect(resolveToolTimeoutMs("skill_read", 20_000)).toBe(15_000);
    } finally {
      if (prev === undefined) delete process.env.AGENT_PI_DEFAULT_TOOL_TIMEOUT_MS;
      else process.env.AGENT_PI_DEFAULT_TOOL_TIMEOUT_MS = prev;
    }
  });

  test("wrapToolWithTimeout aborts a never-resolving tool quickly", async () => {
    const hungTool: ToolDefinition = {
      name: "hung_tool",
      label: "卡住的工具",
      description: "never resolves",
      parameters: Type.Object({}),
      execute: async () => new Promise(() => {}),
    };
    const wrapped = wrapToolWithTimeout(hungTool, 50);
    const start = Date.now();
    const res = await wrapped.execute("call_1", {}, undefined, undefined, undefined as never);
    const elapsed = Date.now() - start;

    expect(elapsed).toBeLessThan(1000);
    expect(res.isError).toBe(true);
    expect((res.details as { timed_out?: boolean; error?: string }).timed_out).toBe(true);
    expect((res.details as { error?: string }).error).toBe("tool_timeout");
    expect(res.content[0]?.type === "text" ? res.content[0].text : "").toContain("执行超时");
  });

  test("createAllowedTools applies timeout even without toolGuard (interactive turn)", async () => {
    const tools = createAllowedTools({
      userId: 1,
      sessionId: 1,
      turnId: 303,
      controllerRunId: 1,
      channel: "wechat_ilink",
      message: "test",
      toolExecuteUrl: "http://127.0.0.1:65535/internal/agent-tools/execute",
      internalToken: "tok",
      fetchFn: (_input, init) =>
        new Promise((_resolve, reject) => {
          init?.signal?.addEventListener("abort", () => {
            reject(init.signal?.reason ?? new Error("aborted"));
          });
        }),
    }, ["proactive_rules_manage"]);

    const wrapped = wrapToolWithTimeout(tools[0]!, 50);
    const start = Date.now();
    const res = await wrapped.execute("call_2", { action: "run_now", rule_id: 9 }, undefined, undefined, undefined as never);
    const elapsed = Date.now() - start;

    expect(elapsed).toBeLessThan(1000);
    expect(res.isError).toBe(true);
    expect((res.details as { timed_out?: boolean }).timed_out).toBe(true);
    expect(res.content[0]?.type === "text" ? res.content[0].text : "").toContain("执行超时");
  });

  test("withSessionLock rejects aborted waiter immediately without blocking behind lock holder", async () => {
    let releaseHolder!: () => void;
    const holderDone = new Promise<void>((resolve) => {
      releaseHolder = resolve;
    });
    const holderStarted = new Promise<void>((resolve) => {
      void withSessionLock("timeout-lock-test", async () => {
        resolve();
        await holderDone;
      });
    });
    await holderStarted;

    const ac = new AbortController();
    let waiterRan = false;
    const waiterPromise = withSessionLock(
      "timeout-lock-test",
      async () => {
        waiterRan = true;
      },
      ac.signal,
    );
    const start = Date.now();
    setTimeout(() => ac.abort(new Error("caller canceled")), 30);

    await expect(waiterPromise).rejects.toThrow("caller canceled");
    expect(Date.now() - start).toBeLessThan(500);
    expect(waiterRan).toBe(false);

    releaseHolder();
    // Ensure a subsequent waiter still acquires the lock cleanly after release.
    let nextRan = false;
    await withSessionLock("timeout-lock-test", async () => {
      nextRan = true;
    });
    expect(nextRan).toBe(true);
  });
});
