import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";

const SERVER_NAME_PATTERN = /^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$/;
const SECRET_KEY_PATTERN = /(key|token|secret|password|authorization|cookie|credential)/i;
const MASK = "******";

export interface McpServerConfig {
  enabled?: boolean;
  url?: string;
  command?: string;
  args?: string[];
  exposure?: string;
  description?: string;
  env?: Record<string, string>;
  headers?: Record<string, string>;
}

export interface McpConfigFile {
  mcpServers: Record<string, McpServerConfig>;
}

export interface McpApplyInput {
  action: "upsert" | "toggle" | "delete";
  name: string;
  server?: McpServerConfig;
  enabled?: boolean;
}

export interface McpApplyResult {
  action: string;
  name: string;
  config_path: string;
  servers: string[];
  backup_path?: string;
}

export function resolveMcpConfigPath(configPath: string | undefined, agentDir: string): string {
  const candidate = (configPath || "").trim();
  if (candidate) {
    return resolve(candidate);
  }
  return resolve(join(agentDir, "mcp.json"));
}

export function readMcpConfigFile(configPath: string): McpConfigFile {
  if (!existsSync(configPath)) {
    return { mcpServers: {} };
  }
  const raw = readFileSync(configPath, "utf-8");
  if (!raw.trim()) {
    return { mcpServers: {} };
  }
  const parsed = JSON.parse(raw) as unknown;
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
    throw new Error("mcp.json 顶层必须是 JSON 对象。");
  }
  const servers = (parsed as { mcpServers?: unknown }).mcpServers;
  if (servers === undefined) {
    return { mcpServers: {} };
  }
  if (!servers || typeof servers !== "object" || Array.isArray(servers)) {
    throw new Error("mcp.json 的 mcpServers 必须是 JSON 对象。");
  }
  return { mcpServers: servers as Record<string, McpServerConfig> };
}

function maskRecord(input: Record<string, string> | undefined): Record<string, string> | undefined {
  if (!input) {
    return undefined;
  }
  const masked: Record<string, string> = {};
  for (const [key, value] of Object.entries(input)) {
    masked[key] = SECRET_KEY_PATTERN.test(key) ? MASK : value;
  }
  return masked;
}

export function maskMcpServer(server: McpServerConfig): McpServerConfig {
  return {
    ...server,
    env: maskRecord(server.env),
    headers: maskRecord(server.headers),
  };
}

export function describeMcpConfig(configPath: string, enabled: boolean): {
  enabled: boolean;
  config_path: string;
  exists: boolean;
  servers: Array<{ name: string; enabled: boolean; transport: string; target: string; exposure: string; description: string; env_keys: string[]; header_keys: string[] }>;
} {
  const config = readMcpConfigFile(configPath);
  const servers = Object.entries(config.mcpServers)
    .sort((a, b) => a[0].localeCompare(b[0]))
    .map(([name, server]) => ({
      name,
      enabled: server.enabled !== false,
      transport: server.url ? "http" : "stdio",
      target: server.url ? String(server.url) : [server.command, ...(server.args ?? [])].filter(Boolean).join(" "),
      exposure: (server.exposure || "codemode").trim(),
      description: (server.description || "").trim(),
      env_keys: Object.keys(server.env ?? {}),
      header_keys: Object.keys(server.headers ?? {}),
    }));
  return { enabled, config_path: configPath, exists: existsSync(configPath), servers };
}

function validateServer(name: string, server: McpServerConfig): McpServerConfig {
  const clean: McpServerConfig = {};
  if (server.url !== undefined) {
    const rawUrl = String(server.url).trim();
    let parsed: URL;
    try {
      parsed = new URL(rawUrl);
    } catch {
      throw new Error(`服务器 ${name} 的 url 不是合法 URL。`);
    }
    if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
      throw new Error(`服务器 ${name} 的 url 必须是 http 或 https。`);
    }
    clean.url = rawUrl;
  }
  if (server.command !== undefined) {
    const command = String(server.command).trim();
    if (!command) {
      throw new Error(`服务器 ${name} 的 command 不能为空。`);
    }
    clean.command = command;
  }
  if (!clean.url && !clean.command) {
    throw new Error(`服务器 ${name} 必须提供 url（http 传输）或 command（stdio 传输）。`);
  }
  if (server.args !== undefined) {
    clean.args = server.args.map((item) => String(item));
  }
  if (server.enabled !== undefined) {
    clean.enabled = Boolean(server.enabled);
  }
  if (server.exposure !== undefined) {
    clean.exposure = String(server.exposure).trim() || "codemode";
  }
  if (server.description !== undefined) {
    clean.description = String(server.description).trim();
  }
  if (server.env !== undefined) {
    clean.env = { ...server.env };
  }
  if (server.headers !== undefined) {
    clean.headers = { ...server.headers };
  }
  return clean;
}

export function applyMcpChange(configPath: string, input: McpApplyInput): McpApplyResult {
  const action = String(input.action ?? "").trim();
  const name = String(input.name ?? "").trim();
  if (!SERVER_NAME_PATTERN.test(name)) {
    throw new Error(`服务器名称不合法：${name || "(空)"}，只允许字母、数字、下划线与连字符，长度 1-64。`);
  }
  const config = readMcpConfigFile(configPath);
  let backupPath = "";

  if (action === "upsert") {
    if (!input.server) {
      throw new Error("upsert 操作必须提供 server 配置。");
    }
    const merged: McpServerConfig = { ...(config.mcpServers[name] ?? {}), ...validateServer(name, input.server) };
    config.mcpServers[name] = merged;
  } else if (action === "toggle") {
    if (!Object.prototype.hasOwnProperty.call(config.mcpServers, name)) {
      throw new Error(`服务器 ${name} 不存在。`);
    }
    config.mcpServers[name] = { ...config.mcpServers[name], enabled: input.enabled !== false };
  } else if (action === "delete") {
    if (!Object.prototype.hasOwnProperty.call(config.mcpServers, name)) {
      throw new Error(`服务器 ${name} 不存在。`);
    }
    delete config.mcpServers[name];
  } else {
    throw new Error(`不支持的 action：${action || "(空)"}，允许 upsert / toggle / delete。`);
  }

  if (existsSync(configPath)) {
    backupPath = configPath.replace(/\.json$/i, "") + `.${Date.now()}.bak.json`;
    writeFileSync(backupPath, readFileSync(configPath, "utf-8"), "utf-8");
  }
  mkdirSync(dirname(configPath), { recursive: true });
  writeFileSync(configPath, JSON.stringify(config, null, 2) + "\n", "utf-8");
  readMcpConfigFile(configPath);

  return {
    action,
    name,
    config_path: configPath,
    servers: Object.keys(config.mcpServers).sort(),
    backup_path: backupPath || undefined,
  };
}
