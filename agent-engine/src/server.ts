import { timingSafeEqual } from "node:crypto";
import { join } from "node:path";
import { runPiTurn, type PiStreamFrame, type PiTurnRequest } from "./session.ts";

export interface AgentPiServerOptions {
  host?: string;
  port?: number;
  internalToken: string;
  sessionsDir: string;
  agentDir: string;
  defaultToolExecuteUrl: string;
  idleExitMs?: number;
  onTurn?: (
    req: PiTurnRequest,
    emit: (frame: PiStreamFrame) => void | Promise<void>,
    abortSignal?: AbortSignal,
  ) => Promise<void>;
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

  const turnHandler =
    options.onTurn ??
    ((req, emit, signal) =>
      runPiTurn(
        req,
        {
          sessionsDir: options.sessionsDir,
          agentDir: options.agentDir,
          defaultToolExecuteUrl: options.defaultToolExecuteUrl,
          defaultInternalToken: options.internalToken,
        },
        emit,
        signal,
      ));

  const server = Bun.serve({
    hostname: host,
    port,
    idleTimeout: 255,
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

        if (!turnReq?.message || !turnReq?.llm?.model || !turnReq?.llm?.api_key) {
          return Response.json({ error: "missing message or llm configuration" }, { status: 400 });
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
            try {
              await turnHandler(turnReq, writeFrame, req.signal);
            } catch (err) {
              const message = err instanceof Error ? err.message : String(err);
              writeFrame({ type: "error", error: message, recoverable: true });
            } finally {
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
