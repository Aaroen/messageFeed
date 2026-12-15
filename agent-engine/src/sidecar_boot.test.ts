import { describe, expect, test } from "bun:test";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";

const entry = resolve(import.meta.dir, "server.ts");

async function freePort(): Promise<number> {
  const listener = Bun.listen({ hostname: "127.0.0.1", port: 0, socket: { data() {} } });
  const port = listener.port;
  listener.stop(true);
  return port;
}

async function waitForHealth(url: string, timeoutMs: number): Promise<Response | null> {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      const response = await fetch(url);
      if (response.ok) return response;
    } catch {
      // 侧车尚未开始监听，继续等待。
    }
    await Bun.sleep(100);
  }
  return null;
}

describe("agent-engine sidecar boot", () => {
  test("真实入口在给定端口启动并通过 /healthz 与 /v1/capabilities 校验", async () => {
    const sessionsDir = mkdtempSync(join(tmpdir(), "mf-pi-boot-"));
    const port = await freePort();
    const proc = Bun.spawn({
      cmd: [process.execPath, entry],
      env: {
        ...process.env,
        AGENT_INTERNAL_TOOL_TOKEN: "boot-token",
        AGENT_PI_PORT: String(port),
        AGENT_PI_SESSIONS_DIR: sessionsDir,
        AGENT_PI_STATE_DIR: join(sessionsDir, ".agent-state"),
        AGENT_PI_SKILLS_DIR: join(sessionsDir, "skills"),
        AGENT_PI_EXTENSIONS_DIR: join(sessionsDir, "extensions"),
        AGENT_PI_EXTENSIONS_ENABLED: "false",
        AGENT_PI_MCP_ENABLED: "false",
        // 关闭空闲自退出，保证进程在断言期间常驻。
        AGENT_PI_IDLE_EXIT_MS: "0",
        GO_INTERNAL_TOOL_URL: "http://127.0.0.1:60001/internal/agent-tools/execute",
      },
      stdout: "pipe",
      stderr: "pipe",
    });

    try {
      const health = await waitForHealth(`http://127.0.0.1:${port}/healthz`, 30_000);
      if (!health) {
        const stderr = await new Response(proc.stderr).text();
        throw new Error(`侧车未在 30 秒内启动：${stderr}`);
      }
      const body = (await health.json()) as { ok: boolean; active_turns: number };
      expect(body.ok).toBe(true);
      expect(body.active_turns).toBe(0);

      const unauthorized = await fetch(`http://127.0.0.1:${port}/v1/capabilities`);
      expect(unauthorized.status).toBe(401);

      const capabilities = await fetch(`http://127.0.0.1:${port}/v1/capabilities`, {
        headers: { "X-Internal-Agent-Token": "boot-token" },
      });
      expect(capabilities.status).toBe(200);
      const manifest = (await capabilities.json()) as {
        skills: Array<{ name: string }>;
        extensions_enabled: boolean;
        mcp: { enabled: boolean };
      };
      expect(manifest.extensions_enabled).toBe(false);
      expect(manifest.mcp.enabled).toBe(false);
      expect(Array.isArray(manifest.skills)).toBe(true);
    } finally {
      proc.kill();
      await proc.exited;
      rmSync(sessionsDir, { recursive: true, force: true });
    }
  }, 60_000);

  test("缺少 AGENT_INTERNAL_TOOL_TOKEN 时入口立即失败退出", async () => {
    const sessionsDir = mkdtempSync(join(tmpdir(), "mf-pi-boot-"));
    const port = await freePort();
    const proc = Bun.spawn({
      cmd: [process.execPath, entry],
      env: {
        ...process.env,
        AGENT_INTERNAL_TOOL_TOKEN: "",
        AGENT_PI_PORT: String(port),
        AGENT_PI_SESSIONS_DIR: sessionsDir,
        AGENT_PI_STATE_DIR: join(sessionsDir, ".agent-state"),
        AGENT_PI_IDLE_EXIT_MS: "0",
      },
      stdout: "pipe",
      stderr: "pipe",
    });

    try {
      const code = await proc.exited;
      expect(code).not.toBe(0);
      const stderr = await new Response(proc.stderr).text();
      expect(stderr).toContain("AGENT_INTERNAL_TOOL_TOKEN");
    } finally {
      proc.kill();
      rmSync(sessionsDir, { recursive: true, force: true });
    }
  }, 30_000);
});
