import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import type { LoadedMcpConfig, McpServerConfig } from "@earendil-works/pi-coding-agent";

export interface McpServerSummary {
  name: string;
  transport: "http" | "stdio";
  exposure: string;
  description: string;
}

export interface McpConfigSummary {
  enabled: boolean;
  configPath: string;
  servers: McpServerSummary[];
}

interface RawMcpServerConfig {
  enabled?: boolean;
  url?: string;
  command?: string;
  exposure?: string;
  description?: string;
  scope?: string;
  [key: string]: unknown;
}

interface RawMcpConfig {
  mcpServers?: Record<string, RawMcpServerConfig>;
  autoEnableCodemode?: unknown;
  [key: string]: unknown;
}

export interface McpConfigOptions {
  configPath?: string;
  agentDir: string;
  enabled?: boolean;
  allowedServers?: string[];
}

export interface WriteTurnMcpConfigOptions extends McpConfigOptions {
  targetAgentDir: string;
}

function normalizeAllowedServers(allowedServers?: string[]): string[] {
  if (!Array.isArray(allowedServers)) {
    return ["*"];
  }
  return allowedServers
    .filter((name): name is string => typeof name === "string")
    .map((name) => name.trim())
    .filter(Boolean);
}

function isServerAllowed(name: string, cfg: RawMcpServerConfig | undefined, allowedServers: string[]): boolean {
  if (!cfg || cfg.enabled === false) {
    return false;
  }
  if (allowedServers.includes("*")) {
    return true;
  }
  // 缺失或非法 scope 一律按 owner_only 处理，避免配置遗漏导致共享泄漏。
  const scope = cfg.scope === "shared" ? "shared" : "owner_only";
  return scope === "shared" && allowedServers.includes(name);
}

function readEnabledServers(options: McpConfigOptions): {
  enabled: boolean;
  absConfig: string;
  parsed?: RawMcpConfig;
  names: Array<[string, RawMcpServerConfig]>;
  summaries: McpServerSummary[];
} {
  const enabled = options.enabled !== false;
  const candidatePath = (options.configPath || "").trim() || join(options.agentDir, "mcp.json");
  const absConfig = resolve(candidatePath);
  const empty = { enabled, absConfig, names: [] as Array<[string, RawMcpServerConfig]>, summaries: [] as McpServerSummary[] };
  if (!enabled || !existsSync(absConfig)) {
    return empty;
  }

  let parsed: RawMcpConfig | undefined;
  try {
    const raw = readFileSync(absConfig, "utf-8");
    parsed = raw.trim() ? (JSON.parse(raw) as RawMcpConfig) : undefined;
  } catch {
    return empty;
  }

  const allowedServers = normalizeAllowedServers(options.allowedServers);
  const names: Array<[string, RawMcpServerConfig]> = [];
  const summaries: McpServerSummary[] = [];
  for (const [name, cfg] of Object.entries(parsed?.mcpServers ?? {})) {
    if (!isServerAllowed(name, cfg, allowedServers)) {
      continue;
    }
    names.push([name, cfg]);
    summaries.push({
      name,
      transport: cfg.url ? "http" : "stdio",
      exposure: (cfg.exposure || "codemode").trim(),
      description: (cfg.description || "").trim(),
    });
  }
  return { enabled, absConfig, parsed, names, summaries };
}

export function loadMcpConfigSummary(options: McpConfigOptions): McpConfigSummary {
  const selected = readEnabledServers(options);
  return {
    enabled: selected.enabled,
    configPath: selected.absConfig,
    servers: selected.summaries,
  };
}

// 按本轮能力白名单把过滤后的最小配置写入独立目录，避免多用户共享 agentDir/mcp.json。
export function writeTurnMcpConfig(options: WriteTurnMcpConfigOptions): McpConfigSummary {
  const selected = readEnabledServers(options);
  if (selected.summaries.length === 0) {
    return {
      enabled: selected.enabled,
      configPath: selected.absConfig,
      servers: [],
    };
  }

  const filteredServers: Record<string, RawMcpServerConfig> = {};
  for (const [name, cfg] of selected.names) {
    const clean: RawMcpServerConfig = { ...cfg };
    delete clean.scope;
    filteredServers[name] = clean;
  }
  const output: RawMcpConfig = { mcpServers: filteredServers };
  if (typeof selected.parsed?.autoEnableCodemode === "boolean") {
    output.autoEnableCodemode = selected.parsed.autoEnableCodemode;
  }

  const targetConfig = join(options.targetAgentDir, "mcp.json");
  mkdirSync(dirname(targetConfig), { recursive: true });
  writeFileSync(targetConfig, JSON.stringify(output, null, 2) + "\n", "utf-8");
  return {
    enabled: selected.enabled,
    configPath: selected.absConfig,
    servers: selected.summaries,
  };
}

// 供 createMcpExtension 的 loadConfig 读取单轮隔离配置，避免扩展回退到共享 agentDir。
export function loadGeneratedMcpConfig(configPath: string): LoadedMcpConfig {
  const absConfig = resolve(configPath);
  if (!existsSync(absConfig)) {
    return { servers: [], errors: [] };
  }
  let parsed: RawMcpConfig | undefined;
  try {
    const raw = readFileSync(absConfig, "utf-8");
    parsed = raw.trim() ? (JSON.parse(raw) as RawMcpConfig) : undefined;
  } catch (err) {
    const message = err instanceof Error ? err.message : String(err);
    return { servers: [], errors: [`${absConfig}: ${message}`] };
  }

  const servers: LoadedMcpConfig["servers"] = [];
  for (const [name, cfg] of Object.entries(parsed?.mcpServers ?? {})) {
    if (!cfg || cfg.enabled === false) {
      continue;
    }
    const clean: RawMcpServerConfig = { ...cfg };
    delete clean.scope;
    servers.push({
      name,
      config: clean as unknown as McpServerConfig,
      source: absConfig,
      scope: "global",
    });
  }
  return {
    servers,
    errors: [],
    ...(typeof parsed?.autoEnableCodemode === "boolean" ? { autoEnableCodemode: parsed.autoEnableCodemode } : {}),
  };
}
