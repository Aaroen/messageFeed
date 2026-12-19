import { timingSafeEqual } from "node:crypto";
import { dirname, join, resolve } from "node:path";
import { DefaultResourceLoader, SettingsManager } from "@earendil-works/pi-coding-agent";
import { loadMcpConfigSummary } from "./mcp.ts";
import { applyMcpChange, describeMcpConfig, resolveMcpConfigPath, type McpApplyInput } from "./mcp_admin.ts";
import { discoverAgentResources } from "./resources.ts";
import {
  appendPiSessionEntry,
  compactPiSession,
  runPiTurn,
  steerPiSession,
  type PiCompactRequest,
  type PiCompactResult,
  type PiSessionAppendRequest,
  type PiSessionAppendResult,
  type PiSteerRequest,
  type PiSteerResult,
  type PiStreamFrame,
  type PiTurnRequest,
} from "./session.ts";

export interface AgentPiServerOptions {
  host?: string;
  port?: number;
  internalToken: string;
  sessionsDir: string;
  agentDir: string;
  skillsDirs?: string[];
  extensionsDirs?: string[];
  extensionsEnabled?: boolean;
  mcpConfigPath?: string;
  mcpEnabled?: boolean;
  defaultToolExecuteUrl: string;
  idleExitMs?: number;
  onTurn?: (
    req: PiTurnRequest,
    emit: (frame: PiStreamFrame) => void | Promise<void>,
    abortSignal?: AbortSignal,
  ) => Promise<void>;
  onCompact?: (req: PiCompactRequest, abortSignal?: AbortSignal) => Promise<PiCompactResult>;
  onAppend?: (req: PiSessionAppendRequest) => Promise<PiSessionAppendResult>;
  onSteer?: (req: PiSteerRequest) => Promise<PiSteerResult>;
  onIdleExit?: () => void;
}

function tokenMatches(provided: string | null, expected: string): boolean {
  if (!expected) return false;
  if (!provided) return false;
  const a = Buffer.from(provided.trim());
  const b = Buffer.from(expected);
  if (a.length !== b.length) return false;
  return timingSafeEqual(a, b);
}

export function createAgentPiServer(options: AgentPiServerOptions) {
  const startedAt = Date.now();
  const host = options.host || "127.0.0.1";
  const port = options.port ?? Number(process.env.AGENT_PI_PORT || 60010);
  const idleExitMs = options.idleExitMs ?? Number(process.env.AGENT_PI_IDLE_EXIT_MS || 600_000);
  let activeTurns = 0;
  let idleTimer: ReturnType<typeof setTimeout> | undefined;

  const scheduleIdleExit = () => {
    if (idleTimer) {
      clearTimeout(idleTimer);
      idleTimer = undefined;
    }
    if (idleExitMs <= 0) return;
    idleTimer = setTimeout(() => {
      if (activeTurns > 0) {
        scheduleIdleExit();
        return;
      }
      if (options.onIdleExit) {
        options.onIdleExit();
      } else {
        server.stop(true);
        process.exit(0);
      }
    }, idleExitMs);
    if (typeof idleTimer.unref === "function") {
      idleTimer.unref();
    }
  };

  const packageRoot = resolve(dirname(import.meta.dir));
  const skillsDirs = options.skillsDirs ?? [join(packageRoot, "skills"), process.env.AGENT_PI_SKILLS_DIR || ""].filter(Boolean);
  const extensionsDirs =
    options.extensionsDirs ?? [join(packageRoot, "extensions"), process.env.AGENT_PI_EXTENSIONS_DIR || ""].filter(Boolean);
  const extensionsEnabled = options.extensionsEnabled ?? process.env.AGENT_PI_EXTENSIONS_ENABLED !== "false";
  const mcpConfigPath = options.mcpConfigPath ?? (process.env.AGENT_PI_MCP_CONFIG_PATH || "").trim();
  const mcpEnabled = options.mcpEnabled ?? process.env.AGENT_PI_MCP_ENABLED !== "false";
  const mcpConfigFile = resolveMcpConfigPath(mcpConfigPath, options.agentDir);
  const skillsWriteDir = resolve((process.env.AGENT_PI_SKILLS_DIR || "").trim() || join(packageRoot, "skills"));

  const buildManifest = async () => {
    const discovered = discoverAgentResources({ skillsDirs, extensionsDirs, extensionsEnabled });
    const loader = new DefaultResourceLoader({
      cwd: options.sessionsDir,
      agentDir: options.agentDir,
      settingsManager: SettingsManager.inMemory(),
      noExtensions: !extensionsEnabled,
      disabledBuiltinExtensions: ["mcp"],
      additionalExtensionPaths: discovered.extensionPaths,
      noSkills: false,
      additionalSkillPaths: discovered.skillDirs,
      skillsOverride: () => ({
        skills: discovered.skills,
        diagnostics: discovered.diagnostics,
      }),
      noPromptTemplates: true,
      noThemes: true,
      noContextFiles: true,
    });
    await loader.reload();
    const extResult = loader.getExtensions();
    return {
      reloaded_at: new Date().toISOString(),
      skills_write_dir: skillsWriteDir,
      skills: discovered.skills.map((s) => ({
        name: s.name,
        description: s.description,
        file_path: s.filePath,
      })),
      extensions_enabled: extensionsEnabled,
      extensions: extResult.extensions.map((ext) => ({
        path: ext.path,
        tools: Array.from(ext.tools.keys()),
      })),
      mcp: describeMcpConfig(mcpConfigFile, mcpEnabled),
      diagnostics: discovered.diagnostics,
    };
  };

  const turnHandler =
    options.onTurn ??
    ((req, emit, signal) =>
      runPiTurn(
        req,
        {
          sessionsDir: options.sessionsDir,
          agentDir: options.agentDir,
          skillsDirs,
          extensionsDirs,
          extensionsEnabled,
          mcpConfigPath,
          mcpEnabled,
          skillsWriteDir,
          defaultToolExecuteUrl: options.defaultToolExecuteUrl,
          defaultInternalToken: options.internalToken,
        },
        emit,
        signal,
      ));

  const compactHandler =
    options.onCompact ??
    ((req, signal) =>
      compactPiSession(
        req,
        {
          sessionsDir: options.sessionsDir,
          agentDir: options.agentDir,
          skillsDirs,
          extensionsDirs,
          extensionsEnabled,
          mcpConfigPath,
          mcpEnabled,
          skillsWriteDir,
          defaultToolExecuteUrl: options.defaultToolExecuteUrl,
          defaultInternalToken: options.internalToken,
        },
        signal,
      ));

  const appendHandler =
    options.onAppend ??
    ((req) =>
      appendPiSessionEntry(req, {
        sessionsDir: options.sessionsDir,
        agentDir: options.agentDir,
        skillsDirs,
        extensionsDirs,
        extensionsEnabled,
        mcpConfigPath,
        mcpEnabled,
        skillsWriteDir,
        defaultToolExecuteUrl: options.defaultToolExecuteUrl,
        defaultInternalToken: options.internalToken,
      }));

  const steerHandler = options.onSteer ?? ((req) => steerPiSession(req));

  const server = Bun.serve({
    hostname: host,
    port,
    idleTimeout: 255,
    // 图片以 base64 随 JSON 上传，请求体上限放宽到 25MB。
    maxRequestBodySize: 25 * 1024 * 1024,
    async fetch(req) {
      const url = new URL(req.url);
      if (req.method === "GET" && url.pathname === "/healthz") {
        scheduleIdleExit();
        return Response.json({
          ok: true,
          active_turns: activeTurns,
          uptime_sec: Math.floor((Date.now() - startedAt) / 1000),
        });
      }

      if (req.method === "GET" && url.pathname === "/v1/capabilities") {
        if (!tokenMatches(req.headers.get("X-Internal-Agent-Token"), options.internalToken)) {
          return Response.json({ error: "unauthorized" }, { status: 401 });
        }
        scheduleIdleExit();
        const manifest = await buildManifest();
        return Response.json({
          skills: manifest.skills,
          extensions_enabled: manifest.extensions_enabled,
          extensions: manifest.extensions,
          mcp: loadMcpConfigSummary({
            configPath: mcpConfigPath,
            agentDir: options.agentDir,
            enabled: mcpEnabled,
          }),
          diagnostics: manifest.diagnostics,
        });
      }

      if (req.method === "POST" && url.pathname === "/v1/reload") {
        if (!tokenMatches(req.headers.get("X-Internal-Agent-Token"), options.internalToken)) {
          return Response.json({ error: "unauthorized" }, { status: 401 });
        }
        scheduleIdleExit();
        return Response.json(await buildManifest());
      }

      if (url.pathname === "/v1/admin/mcp" && req.method === "GET") {
        if (!tokenMatches(req.headers.get("X-Internal-Agent-Token"), options.internalToken)) {
          return Response.json({ error: "unauthorized" }, { status: 401 });
        }
        scheduleIdleExit();
        return Response.json(describeMcpConfig(mcpConfigFile, mcpEnabled));
      }

      if (url.pathname === "/v1/admin/mcp/apply" && req.method === "POST") {
        if (!tokenMatches(req.headers.get("X-Internal-Agent-Token"), options.internalToken)) {
          return Response.json({ error: "unauthorized" }, { status: 401 });
        }
        let payload: McpApplyInput;
        try {
          payload = (await req.json()) as McpApplyInput;
        } catch {
          return Response.json({ error: "invalid json payload" }, { status: 400 });
        }
        scheduleIdleExit();
        let applied;
        try {
          applied = applyMcpChange(mcpConfigFile, payload);
        } catch (err) {
          const message = err instanceof Error ? err.message : String(err);
          return Response.json({ error: message }, { status: 400 });
        }
        const manifest = await buildManifest();
        return Response.json({
          applied,
          mcp: manifest.mcp,
          skills: manifest.skills.map((s) => s.name),
          reloaded_at: manifest.reloaded_at,
        });
      }

      if (req.method === "POST" && url.pathname === "/v1/sessions/steer") {
        if (!tokenMatches(req.headers.get("X-Internal-Agent-Token"), options.internalToken)) {
          return Response.json({ error: "unauthorized" }, { status: 401 });
        }
        let steerReq: PiSteerRequest;
        try {
          steerReq = (await req.json()) as PiSteerRequest;
        } catch {
          return Response.json({ error: "invalid json payload" }, { status: 400 });
        }
        const hasText = typeof steerReq?.message === "string" && steerReq.message.trim() !== "";
        const hasImages = Array.isArray(steerReq?.images) && steerReq.images.length > 0;
        if (!steerReq?.session_key?.trim() || (!hasText && !hasImages)) {
          return Response.json({ error: "missing session_key or message/images" }, { status: 400 });
        }
        scheduleIdleExit();
        try {
          const result = await steerHandler(steerReq);
          return Response.json(result);
        } catch (err) {
          const message = err instanceof Error ? err.message : String(err);
          return Response.json({ error: message }, { status: 500 });
        }
      }

      if (req.method === "POST" && url.pathname === "/v1/sessions/append") {
        if (!tokenMatches(req.headers.get("X-Internal-Agent-Token"), options.internalToken)) {
          return Response.json({ error: "unauthorized" }, { status: 401 });
        }
        let appendReq: PiSessionAppendRequest;
        try {
          appendReq = (await req.json()) as PiSessionAppendRequest;
        } catch {
          return Response.json({ error: "invalid json payload" }, { status: 400 });
        }
        if (!appendReq?.session_key?.trim() || !appendReq?.content?.trim()) {
          return Response.json({ error: "missing session_key or content" }, { status: 400 });
        }
        scheduleIdleExit();
        try {
          const result = await appendHandler(appendReq);
          return Response.json(result);
        } catch (err) {
          const message = err instanceof Error ? err.message : String(err);
          return Response.json({ error: message }, { status: 500 });
        }
      }

      if (req.method === "POST" && url.pathname === "/v1/sessions/compact") {
        if (!tokenMatches(req.headers.get("X-Internal-Agent-Token"), options.internalToken)) {
          return Response.json({ error: "unauthorized" }, { status: 401 });
        }

        let compactReq: PiCompactRequest;
        try {
          compactReq = (await req.json()) as PiCompactRequest;
        } catch {
          return Response.json({ error: "invalid json payload" }, { status: 400 });
        }
        if (!compactReq?.session_key?.trim() || !compactReq?.llm?.model || !compactReq?.llm?.api_key) {
          return Response.json({ error: "missing session_key or llm configuration" }, { status: 400 });
        }

        scheduleIdleExit();
        activeTurns++;
        try {
          const result = await compactHandler(compactReq, req.signal);
          return Response.json(result);
        } catch (err) {
          const message = err instanceof Error ? err.message : String(err);
          return Response.json({ error: message }, { status: 500 });
        } finally {
          activeTurns = Math.max(0, activeTurns - 1);
          scheduleIdleExit();
        }
      }

      if (req.method === "POST" && url.pathname === "/v1/turns") {
        if (!tokenMatches(req.headers.get("X-Internal-Agent-Token"), options.internalToken)) {
          return Response.json({ error: "unauthorized" }, { status: 401 });
        }

        let turnReq: PiTurnRequest;
        try {
          turnReq = (await req.json()) as PiTurnRequest;
        } catch {
          return Response.json({ error: "invalid json payload" }, { status: 400 });
        }

        if (!turnReq?.llm?.model || !turnReq?.llm?.api_key) {
          return Response.json({ error: "missing llm configuration" }, { status: 400 });
        }
        const hasText = typeof turnReq.message === "string" && turnReq.message.trim() !== "";
        const hasImages = Array.isArray(turnReq.images) && turnReq.images.length > 0;
        if (!hasText && !hasImages) {
          return Response.json({ error: "missing message or images" }, { status: 400 });
        }

        scheduleIdleExit();
        activeTurns++;

        const encoder = new TextEncoder();
        const stream = new ReadableStream<Uint8Array>({
          async start(controller) {
            const writeFrame = (frame: PiStreamFrame) => {
              try {
                controller.enqueue(encoder.encode(JSON.stringify(frame) + "\n"));
              } catch {
                // client disconnected
              }
            };
            // 立即刷出首帧，确保 Bun 立刻发送 HTTP 200 响应头，避免 Go ResponseHeaderTimeout 误杀慢启动/压缩。
            writeFrame({ type: "turn_started" });
            const heartbeat = setInterval(() => {
              writeFrame({ type: "heartbeat" });
            }, 15_000);
            if (typeof heartbeat.unref === "function") {
              heartbeat.unref();
            }
            try {
              await turnHandler(turnReq, writeFrame, req.signal);
            } catch (err) {
              const message = err instanceof Error ? err.message : String(err);
              writeFrame({ type: "error", error: message, recoverable: true });
            } finally {
              clearInterval(heartbeat);
              activeTurns = Math.max(0, activeTurns - 1);
              scheduleIdleExit();
              try {
                controller.close();
              } catch {
                // already closed
              }
            }
          },
        });

        return new Response(stream, {
          status: 200,
          headers: {
            "Content-Type": "application/x-ndjson; charset=utf-8",
            "Cache-Control": "no-store",
          },
        });
      }

      return Response.json({ error: "not found" }, { status: 404 });
    },
  });

  scheduleIdleExit();
  return {
    server,
    stop: () => {
      if (idleTimer) clearTimeout(idleTimer);
      server.stop(true);
    },
  };
}

if (import.meta.main) {
  const sessionsDir = process.env.AGENT_PI_SESSIONS_DIR || "/data/messagefeed/pi-sessions";
  const agentDir = process.env.AGENT_PI_STATE_DIR || join(sessionsDir, ".agent-state");
  const internalToken = (process.env.AGENT_INTERNAL_TOOL_TOKEN || "").trim();
  const defaultToolExecuteUrl =
    (process.env.GO_INTERNAL_TOOL_URL || "").trim() || "http://127.0.0.1:60001/internal/agent-tools/execute";

  if (!internalToken) {
    console.error("AGENT_INTERNAL_TOOL_TOKEN is required");
    process.exit(1);
  }

  const instance = createAgentPiServer({
    host: "127.0.0.1",
    port: Number(process.env.AGENT_PI_PORT || 60010),
    internalToken,
    sessionsDir,
    agentDir,
    defaultToolExecuteUrl,
    idleExitMs: Number(process.env.AGENT_PI_IDLE_EXIT_MS || 600_000),
  });
  console.log(`messagefeed-agent-pi listening on http://127.0.0.1:${instance.server.port}`);
}
