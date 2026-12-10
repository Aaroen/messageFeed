import { copyFileSync, existsSync, mkdirSync, readFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";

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

interface RawMcpConfig {
  mcpServers?: Record<
    string,
    {
      enabled?: boolean;
      url?: string;
      command?: string;
      exposure?: string;
      description?: string;
    }
  >;
}

export function loadMcpConfigSummary(options: {
  configPath?: string;
  agentDir: string;
  enabled?: boolean;
}): McpConfigSummary {
  const enabled = options.enabled !== false;
  const candidatePath = (options.configPath || "").trim() || join(options.agentDir, "mcp.json");
  const absConfig = resolve(candidatePath);

  if (!enabled || !existsSync(absConfig)) {
    return {
      enabled,
      configPath: absConfig,
      servers: [],
    };
  }

  let parsed: RawMcpConfig | undefined;
  try {
    const raw = readFileSync(absConfig, "utf-8");
    parsed = raw.trim() ? (JSON.parse(raw) as RawMcpConfig) : undefined;
  } catch {
    return {
      enabled,
      configPath: absConfig,
      servers: [],
    };
  }

  const servers: McpServerSummary[] = [];
  for (const [name, cfg] of Object.entries(parsed?.mcpServers ?? {})) {
    if (!cfg || cfg.enabled === false) {
      continue;
    }
    const transport: "http" | "stdio" = cfg.url ? "http" : "stdio";
    servers.push({
      name,
      transport,
      exposure: (cfg.exposure || "codemode").trim(),
      description: (cfg.description || "").trim(),
    });
  }

  const targetAgentMcp = resolve(join(options.agentDir, "mcp.json"));
  if (servers.length > 0 && absConfig !== targetAgentMcp) {
    mkdirSync(dirname(targetAgentMcp), { recursive: true });
    copyFileSync(absConfig, targetAgentMcp);
  }

  return {
    enabled,
    configPath: absConfig,
    servers,
  };
}
