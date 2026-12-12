import type { ToolDefinition } from "@earendil-works/pi-coding-agent";
import { Type } from "typebox";
import { describeMcpConfig } from "./mcp_admin.ts";
import { invokeGoInternalTool, type ToolCallbackContext } from "./tools.ts";

export interface McpManageOptions {
  configPath: string;
  enabled: boolean;
  callback: ToolCallbackContext;
  onChanged?: () => void | Promise<void>;
}

const APPROVAL_ACTIONS = new Set(["add", "update", "toggle", "delete"]);

export function createMcpManageTool(options: McpManageOptions): ToolDefinition {
  return {
    name: "mcp_manage",
    label: "管理 MCP 服务器",
    description:
      "list / status 直接读取当前 MCP 配置（敏感值脱敏）；add / update / toggle / delete 会转交 Go 生成 15 分钟审批卡片，用户批准后由宿主写入 mcp.json 并热加载。",
    promptSnippet:
      "Inspect MCP servers (list/status) without approval; add/update/toggle/delete require user approval and are applied by the host.",
    parameters: Type.Object({
      action: Type.Union(
        [
          Type.Literal("list"),
          Type.Literal("status"),
          Type.Literal("add"),
          Type.Literal("update"),
          Type.Literal("toggle"),
          Type.Literal("delete"),
        ],
        { description: "操作类型。" },
      ),
      name: Type.Optional(Type.String({ description: "MCP 服务器名称。" })),
      url: Type.Optional(Type.String({ description: "HTTP 传输地址。" })),
      command: Type.Optional(Type.String({ description: "stdio 启动命令。" })),
      args: Type.Optional(Type.Array(Type.String(), { description: "stdio 启动参数。" })),
      env: Type.Optional(Type.Record(Type.String(), Type.String(), { description: "stdio 环境变量。" })),
      headers: Type.Optional(Type.Record(Type.String(), Type.String(), { description: "HTTP 请求头。" })),
      exposure: Type.Optional(Type.String({ description: "暴露方式。" })),
      description: Type.Optional(Type.String({ description: "服务器说明。" })),
      enabled: Type.Optional(Type.Boolean({ description: "toggle 时的目标启用状态。" })),
    }),
    execute: async (toolCallId, params, signal) => {
      const args = (params ?? {}) as Record<string, unknown>;
      const action = String(args.action ?? "").trim();
      if (action === "list" || action === "status") {
        try {
          const summary = describeMcpConfig(options.configPath, options.enabled);
          const text =
            summary.servers.length === 0
              ? `MCP 配置 ${summary.config_path} 中暂无服务器（配置文件${summary.exists ? "存在" : "不存在"}）。`
              : [
                  `MCP 总开关：${summary.enabled ? "启用" : "停用"}；配置文件：${summary.config_path}`,
                  ...summary.servers.map(
                    (server) =>
                      `- ${server.name}［${server.enabled ? "启用" : "停用"}］${server.transport} → ${server.target || "(未配置目标)"}` +
                      `${server.exposure ? `，exposure=${server.exposure}` : ""}` +
                      `${server.description ? `，${server.description}` : ""}` +
                      `${server.env_keys.length > 0 ? `，env=${server.env_keys.join(",")}` : ""}` +
                      `${server.header_keys.length > 0 ? `，headers=${server.header_keys.join(",")}` : ""}`,
                  ),
                ].join("\n");
          return { content: [{ type: "text", text }], details: { ok: true, ...summary } };
        } catch (err) {
          const message = err instanceof Error ? err.message : String(err);
          return {
            content: [{ type: "text", text: `读取 MCP 配置失败: ${message}` }],
            details: { ok: false, error: message },
            isError: true,
          };
        }
      }

      if (!APPROVAL_ACTIONS.has(action)) {
        const message = `不支持的 action：${action || "(空)"}，允许 list / status / add / update / toggle / delete。`;
        return { content: [{ type: "text", text: message }], details: { ok: false, error: message }, isError: true };
      }

      try {
        const res = await invokeGoInternalTool(
          options.callback,
          "mcp_manage",
          toolCallId,
          args,
          signal,
        );
        return {
          content: [{ type: "text", text: res.text }],
          details: { ok: res.ok, capability: res.capability, error: res.error },
          isError: !res.ok,
        };
      } catch (err) {
        const message = err instanceof Error ? err.message : String(err);
        return {
          content: [{ type: "text", text: `MCP 操作失败: ${message}` }],
          details: { ok: false, error: message },
          isError: true,
        };
      }
    },
  };
}
