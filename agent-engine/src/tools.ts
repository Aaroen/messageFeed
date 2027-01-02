import type { ToolDefinition } from "@earendil-works/pi-coding-agent";
import type { Skill } from "@earendil-works/pi-coding-agent";
import { Type } from "typebox";
import { createMcpManageTool } from "./mcp_manage.ts";
import { combineAbortSignals, type ToolExecutionGuard } from "./research_guard.ts";
import { readRegisteredSkillContent } from "./resources.ts";

export interface ToolCallbackContext {
  userId: number;
  sessionId: number;
  turnId: number;
  controllerRunId: number;
  channel: string;
  message: string;
  requestId?: string;
  traceId?: string;
  toolExecuteUrl: string;
  internalToken: string;
  fetchFn?: typeof fetch;
}

export const PHASE_TOOL_ALLOWLIST = [
  "feed_recent",
  "source_latest",
  "item_get",
  "source_refresh",
  "history_query",
  "memory_recall",
  "keenable_search",
  "keenable_fetch",
  "web_search",
  "web_extract",
  "proactive_rules_manage",
  "source_manage",
  "mcp_manage",
  "item_favorite",
  "note_export_markdown",
  "notification_send",
  "slack_manage",
  "render_chart",
  "market_quote",
  "market_history",
  "market_fundamentals",
  "market_macro",
  "market_alert_manage",
  "event_research_get",
  "event_watch_manage",
] as const;

export const PHASE1_TOOL_ALLOWLIST = PHASE_TOOL_ALLOWLIST;

export type AllowedToolName = (typeof PHASE_TOOL_ALLOWLIST)[number];
export type Phase1ToolName = AllowedToolName;

interface ToolSpec {
  name: AllowedToolName;
  label: string;
  description: string;
  promptSnippet: string;
  parameters: ReturnType<typeof Type.Object>;
}

const TOOL_SPECS: Record<AllowedToolName, ToolSpec> = {
  feed_recent: {
    name: "feed_recent",
    label: "查询最近资讯",
    description: "读取当前用户最近订阅的资讯条目，可按关键词、小时窗口、来源、分类或分页筛选。",
    promptSnippet: "Query user's recent subscribed feed items with optional keyword, hours, source_name, category, limit and offset filters.",
    parameters: Type.Object({
      query: Type.Optional(Type.String({ description: "关键词过滤，多个词用空格分隔。" })),
      hours: Type.Optional(Type.Integer({ description: "回溯小时数，例如 24 或 72。" })),
      limit: Type.Optional(Type.Integer({ description: "返回条数上限，最大 50（默认 20）。" })),
      offset: Type.Optional(Type.Integer({ description: "分页偏移量，默认 0。" })),
      source_name: Type.Optional(Type.String({ description: "按订阅源名称过滤。" })),
      category: Type.Optional(Type.String({ description: "按订阅分类标签过滤。" })),
    }),
  },
  source_latest: {
    name: "source_latest",
    label: "查询来源最新条目",
    description: "按来源名称或来源 ID 查询该订阅源的最新条目内容。",
    promptSnippet: "Fetch latest items from a specific feed source by source_name or source_id.",
    parameters: Type.Object({
      source_name: Type.Optional(Type.String({ description: "订阅源名称或别名。" })),
      source_id: Type.Optional(Type.Integer({ description: "订阅源 ID。" })),
      limit: Type.Optional(Type.Integer({ description: "返回条数上限，最大 50。" })),
      offset: Type.Optional(Type.Integer({ description: "分页偏移量，默认 0。" })),
      hours: Type.Optional(Type.Integer({ description: "回溯小时数。" })),
      category: Type.Optional(Type.String({ description: "按订阅分类标签过滤。" })),
      query: Type.Optional(Type.String({ description: "可选关键词过滤。" })),
    }),
  },
  item_get: {
    name: "item_get",
    label: "读取文章全文",
    description: "按文章 ID 读取单篇条目的标题、来源、链接、发布时间与正文，用于深入阅读与引用。",
    promptSnippet: "Read one feed item's full metadata and body by item_id.",
    parameters: Type.Object({
      item_id: Type.Integer({ description: "文章 ID（feed_recent / source_latest 返回的条目 ID）。" }),
      max_chars: Type.Optional(Type.Integer({ description: "正文截取最大字符数，默认 8000。" })),
    }),
  },
  history_query: {
    name: "history_query",
    label: "查询历史聊天",
    description: "按关键词、时间范围或会话边界检索当前用户的长期会话历史。",
    promptSnippet: "Search or inspect user's conversation history by mode (search, time_range, earliest, latest), query, or time_hint.",
    parameters: Type.Object({
      mode: Type.Optional(
        Type.Union([
          Type.Literal("search"),
          Type.Literal("time_range"),
          Type.Literal("earliest"),
          Type.Literal("latest"),
        ], { description: "查询模式，默认 search。" }),
      ),
      query: Type.Optional(Type.String({ description: "搜索关键词，earliest/latest 模式可留空。" })),
      time_hint: Type.Optional(Type.String({ description: "自然语言时间范围，例如 昨天、上周。" })),
      role: Type.Optional(
        Type.Union([Type.Literal("user"), Type.Literal("assistant")], {
          description: "可选按角色过滤。",
        }),
      ),
      limit: Type.Optional(Type.Integer({ description: "返回条数，默认 8，最大 20。" })),
      offset: Type.Optional(Type.Integer({ description: "分页偏移量，默认 0。" })),
      before_entry_id: Type.Optional(Type.Integer({ description: "只返回该 transcript 条目之前的内容（向前翻页）。" })),
      after_entry_id: Type.Optional(Type.Integer({ description: "只返回该 transcript 条目之后的内容（向后翻页）。" })),
    }),
  },
  memory_recall: {
    name: "memory_recall",
    label: "长期记忆召回与管理",
    description: "从用户的长期事实记忆库召回相关偏好、规则、订阅背景和历史结论；也可列出、新增或删除长期记忆条目。",
    promptSnippet:
      "Recall long-term user facts (default), or list/save/delete long-term memory entries via action.",
    parameters: Type.Object({
      action: Type.Optional(
        Type.Union([
          Type.Literal("recall"),
          Type.Literal("list"),
          Type.Literal("save"),
          Type.Literal("delete"),
        ], { description: "操作类型，默认 recall。" }),
      ),
      query: Type.Optional(Type.String({ description: "检索问题或关键词；list 时作为可选过滤条件。" })),
      limit: Type.Optional(Type.Integer({ description: "返回条数上限：recall 语义召回默认 8、最大 20；list 列表模式默认 20、最大 50。" })),
      offset: Type.Optional(Type.Integer({ description: "list 时的分页偏移量。" })),
      memory_id: Type.Optional(Type.Integer({ description: "delete 时必填的长期记忆条目 ID。" })),
      memory_kind: Type.Optional(Type.String({ description: "save 时的记忆类别，默认 preference。" })),
      title: Type.Optional(Type.String({ description: "save 时的简短标题。" })),
      content: Type.Optional(Type.String({ description: "save 时的记忆正文。" })),
      importance: Type.Optional(Type.Integer({ description: "save 时的重要性 0-100，默认 50。" })),
    }),
  },
  keenable_search: {
    name: "keenable_search",
    label: "Keenable 搜索",
    description: "当已注册时作为默认首选互联网搜索工具，使用 Keenable 搜索实时或深度互联网资料，返回标题、原始链接、发布时间与摘要。",
    promptSnippet: "Default preferred web search tool when registered: search with Keenable for realtime or pro results and preserve original URLs.",
    parameters: Type.Object({
      query: Type.String({ description: "搜索关键词。" }),
      mode: Type.Optional(
        Type.Union([Type.Literal("realtime"), Type.Literal("pro")], {
          description: "搜索模式：realtime 实时或 pro 深度，默认 pro。",
        }),
      ),
      max_results: Type.Optional(Type.Integer({ description: "返回结果数量，1-50。" })),
      published_after: Type.Optional(Type.String({ description: "发布时间过滤，例如 24h 或 ISO 时间。" })),
      snippet_max_length: Type.Optional(Type.Integer({ description: "摘要最大长度，180-10000。" })),
    }),
  },
  keenable_fetch: {
    name: "keenable_fetch",
    label: "Keenable 正文抓取",
    description: "当已注册时作为默认首选的网页正文提取工具，使用 Keenable 抓取一个或多个网页的干净 Markdown 正文，返回每条结果的原始链接、标题、正文与截断状态。",
    promptSnippet: "Default preferred page extraction tool when registered: fetch clean Markdown content from one or more public URLs with Keenable, preserving original URLs.",
    parameters: Type.Object({
      urls: Type.Array(Type.String(), { description: "需要抓取正文的 http/https URL 列表，1-20 个。" }),
      max_chars: Type.Optional(Type.Integer({ description: "正文最大字符数。" })),
      prompt: Type.Optional(Type.String({ description: "可选抓取提示词。" })),
    }),
  },
  web_search: {
    name: "web_search",
    label: "联网搜索（回退）",
    description: "备用联网搜索工具：当 keenable_search 已注册时，仅在 Keenable 未配置、超限、余额不足、退避或失败时作为回退；未注册 Keenable 时作为默认搜索工具。使用搜索引擎检索互联网上的最新资料、新闻和公开事实。",
    promptSnippet: "Fallback web search tool when keenable_search is registered (use only if keenable is unavailable, limited, or fails); default search tool when Keenable is not configured.",
    parameters: Type.Object({
      query: Type.String({ description: "搜索引擎查询词。" }),
      limit: Type.Optional(Type.Integer({ description: "返回结果数量，默认 5。" })),
    }),
  },
  web_extract: {
    name: "web_extract",
    label: "提取网页正文（回退）",
    description: "备用网页正文提取工具：当 keenable_fetch 已注册时，仅在 Keenable 不可用、超限、退避或失败时作为回退；未注册 Keenable 时作为默认正文提取工具。抓取指定 URL 的网页正文内容以便深入阅读和引用。",
    promptSnippet: "Fallback page extraction tool when keenable_fetch is registered; default extraction tool when Keenable is not configured.",
    parameters: Type.Object({
      url: Type.String({ description: "目标网页 URL。" }),
      max_chars: Type.Optional(Type.Integer({ description: "正文截取最大字符数。" })),
    }),
  },
  proactive_rules_manage: {
    name: "proactive_rules_manage",
    label: "管理主动推送规则",
    description:
      "查看、创建、修改、启停、删除或立即触发当前用户的主动定时/事件 Slack 推送规则（支持每日日报与主题盯盘）。修改时只传需要变更的字段；keywords 传空数组表示清空关键词，target_channel 传空字符串表示改回自动解析。",
    promptSnippet:
      "Manage user's proactive Slack notification rules (list, create, update, toggle, delete, run_now). Prefer update over delete+recreate to preserve run history.",
    parameters: Type.Object({
      action: Type.Union([
        Type.Literal("list"),
        Type.Literal("runs"),
        Type.Literal("create"),
        Type.Literal("update"),
        Type.Literal("toggle"),
        Type.Literal("delete"),
        Type.Literal("run_now"),
      ], { description: "操作类型（list 含最近执行摘要与耗时；runs 查询执行明细）。" }),
      limit: Type.Optional(Type.Integer({ description: "runs 返回条数上限，默认 10，最大 30。" })),
      rule_id: Type.Optional(Type.Integer({ description: "规则 ID（update/toggle/delete/run_now 时必填）。" })),
      name: Type.Optional(Type.String({ description: "规则名称，例如 每日 AI 日报。" })),
      rule_type: Type.Optional(
        Type.Union([
          Type.Literal("daily_digest"),
          Type.Literal("topic_watch"),
          Type.Literal("custom_prompt"),
        ], { description: "规则类型。" }),
      ),
      trigger_kind: Type.Optional(
        Type.Union([Type.Literal("schedule"), Type.Literal("event")], {
          description: "触发模式：schedule 定时或 event 关键词事件。",
        }),
      ),
      skill_name: Type.Optional(
        Type.String({ description: "关联执行的 Skill 名称，例如 daily-digest、proactive-watch、intel-triage。" }),
      ),
      schedule_cron: Type.Optional(Type.String({ description: "5段 Cron 表达式（如 0 8 * * *）或周期表达式（如 every:2h）。" })),
      timezone: Type.Optional(Type.String({ description: "IANA 时区，例如 Asia/Shanghai。" })),
      prompt_template: Type.Optional(Type.String({ description: "追加给主动巡检的补充指令。" })),
      keywords: Type.Optional(Type.Array(Type.String(), { description: "事件盯盘关键词列表；传空数组表示清空。" })),
      target_channel: Type.Optional(Type.String({ description: "目标 Slack 频道 ID；传空字符串表示改回自动解析。" })),
      cooldown_minutes: Type.Optional(Type.Integer({ description: "事件触发冷却分钟数，默认 60。" })),
      enabled: Type.Optional(Type.Boolean({ description: "是否启用规则。" })),
    }),
  },
  source_refresh: {
    name: "source_refresh",
    label: "主动拉取最新条目",
    description: "立即抓取指定订阅源、指定分类或全部订阅源的最新条目并写入本地库，随后可用 feed_recent / source_latest 读取。内置冷却去抖，冷却期内不会重复请求上游。",
    promptSnippet:
      "Refresh upstream feeds now (scope: source/category/all) so the newest items become queryable. Built-in cooldown: 2 minutes per source, 5 minutes for full refresh.",
    parameters: Type.Object({
      scope: Type.Optional(
        Type.Union([Type.Literal("source"), Type.Literal("category"), Type.Literal("all")], {
          description: "抓取范围，默认 all。",
        }),
      ),
      source_id: Type.Optional(Type.Integer({ description: "scope=source 时的订阅源 ID。" })),
      source_name: Type.Optional(Type.String({ description: "scope=source 时的订阅源名称（可模糊匹配）。" })),
      category: Type.Optional(Type.String({ description: "scope=category 时的分类标签。" })),
    }),
  },
  source_manage: {
    name: "source_manage",
    label: "管理订阅源",
    description:
      "list 与 test 动作无需审批：list 列出已有订阅源，test 对给定 URL 做一次只读试抓取与解析；add / enable / disable / update / delete 会生成 15 分钟审批链接，用户确认后才会写入数据库。",
    promptSnippet:
      "List sources or test a feed URL without approval, or request add/enable/disable/update/delete of a feed source (requires user approval link confirmation).",
    parameters: Type.Object({
      action: Type.Union(
        [
          Type.Literal("list"),
          Type.Literal("add"),
          Type.Literal("enable"),
          Type.Literal("disable"),
          Type.Literal("update"),
          Type.Literal("delete"),
          Type.Literal("test"),
        ],
        { description: "操作类型：list / test / add / enable / disable / update / delete。" },
      ),
      url: Type.Optional(Type.String({ description: "订阅源 RSS/Atom HTTP(S) URL（add / test 时必填）。" })),
      source_id: Type.Optional(Type.Integer({ description: "已有订阅源 ID（enable/disable/update/delete 时必填）。" })),
      name: Type.Optional(Type.String({ description: "订阅源名称（add/update 时可选）。" })),
      category: Type.Optional(Type.String({ description: "订阅分类标签（可选；list 时作为过滤条件）。" })),
      fetch_interval_seconds: Type.Optional(Type.Integer({ description: "抓取间隔秒数（update 时可选）。" })),
      enabled: Type.Optional(Type.Boolean({ description: "是否启用（update 时可选）。" })),
    }),
  },
  mcp_manage: {
    name: "mcp_manage",
    label: "管理 MCP 服务器",
    description:
      "查看当前 MCP 配置与状态无需审批；add / update / toggle / delete 会生成 15 分钟审批链接（展示脱敏后的配置差异），用户确认后由宿主写入 mcp.json 并热加载。",
    promptSnippet:
      "Inspect MCP servers without approval, or request add/update/toggle/delete of an MCP server (requires user approval; secrets are masked).",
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
        { description: "操作类型：list / status 无需审批；add / update / toggle / delete 需要审批。" },
      ),
      name: Type.Optional(Type.String({ description: "MCP 服务器名称（add/update/toggle/delete 时必填）。" })),
      url: Type.Optional(Type.String({ description: "HTTP 传输的服务器地址（http/https）。" })),
      command: Type.Optional(Type.String({ description: "stdio 传输的启动命令。" })),
      args: Type.Optional(Type.Array(Type.String(), { description: "stdio 启动命令参数。" })),
      env: Type.Optional(Type.Record(Type.String(), Type.String(), { description: "stdio 环境变量。" })),
      headers: Type.Optional(Type.Record(Type.String(), Type.String(), { description: "HTTP 请求头。" })),
      exposure: Type.Optional(Type.String({ description: "暴露方式，默认 codemode。" })),
      description: Type.Optional(Type.String({ description: "服务器用途说明。" })),
      enabled: Type.Optional(Type.Boolean({ description: "是否启用（toggle 时必填）。" })),
    }),
  },
  item_favorite: {
    name: "item_favorite",
    label: "标记文章收藏",
    description: "list 动作无需审批，列出已收藏条目；set 动作为收藏或取消收藏，将生成审批确认链接，用户确认后生效。",
    promptSnippet: "List favorite items without approval, or request favoriting/unfavoriting a feed item (requires user approval link confirmation).",
    parameters: Type.Object({
      action: Type.Optional(
        Type.Union([Type.Literal("list"), Type.Literal("set")], {
          description: "操作类型：list 列出收藏（默认）；set 收藏或取消收藏。",
        }),
      ),
      item_id: Type.Optional(Type.Integer({ description: "文章 ID（set 时必填）。" })),
      favorite: Type.Optional(Type.Boolean({ description: "true 为收藏，false 为取消收藏，默认 true。" })),
      title: Type.Optional(Type.String({ description: "文章标题（便于审批页展示）。" })),
      limit: Type.Optional(Type.Integer({ description: "list 时返回条数上限，默认 20，最大 50。" })),
      offset: Type.Optional(Type.Integer({ description: "list 时分页偏移量。" })),
    }),
  },
  note_export_markdown: {
    name: "note_export_markdown",
    label: "导出与浏览 Obsidian Markdown 笔记",
    description:
      "export 生成带 YAML frontmatter 与引用来源的标准化 Obsidian Markdown 笔记并保存为产物；list 与 get 为只读动作，用于取回已导出的笔记。",
    promptSnippet:
      "Export a structured Obsidian-compatible Markdown note, or list/get previously exported notes.",
    parameters: Type.Object({
      action: Type.Optional(
        Type.Union([Type.Literal("export"), Type.Literal("list"), Type.Literal("get")], {
          description: "操作类型：export 生成笔记（默认）；list 列出已导出笔记；get 读取指定产物完整 Markdown。",
        }),
      ),
      artifact_id: Type.Optional(Type.Integer({ description: "get 时必填的产物 ID。" })),
      limit: Type.Optional(Type.Integer({ description: "list 时返回条数上限，默认 20，最大 50。" })),
      offset: Type.Optional(Type.Integer({ description: "list 时分页偏移量。" })),
      title: Type.Optional(Type.String({ description: "笔记标题（export 时必填）。" })),
      body_markdown: Type.Optional(Type.String({ description: "笔记 Markdown 正文（export 时必填）。" })),
      summary: Type.Optional(Type.String({ description: "一句话摘要。" })),
      tags: Type.Optional(Type.Array(Type.String(), { description: "Obsidian 标签列表。" })),
      folder: Type.Optional(Type.String({ description: "目标目录，默认 messageFeed/Inbox。" })),
      sources: Type.Optional(
        Type.Array(
          Type.Object({
            title: Type.Optional(Type.String()),
            url: Type.Optional(Type.String()),
            source_name: Type.Optional(Type.String()),
          }),
          { description: "参考来源列表。" },
        ),
      ),
    }),
  },
  notification_send: {
    name: "notification_send",
    label: "发送消息推送",
    description:
      "send 动作直接向 Slack、个人微信（wechat_ilink）、企业微信或通用 Webhook 发送主动任务推送或跨频道消息；history 动作查询历史发送记录。注意：在交互式 Slack 或个人微信（wechat_ilink）对话中，严禁调用 notification_send 向当前会话发送或重推内容（即使传入 blocks 或 thread_ts 也不允许），请直接输出最终回复；仅当用户明确要求 Slack 原生图表/自定义 Block Kit/线程回复时才调用 slack_manage(action=\"post\")。",
    promptSnippet:
      "Send an immediate notification or alert to Slack, WeChat Work, or a Webhook, or query past notification records via action=history.",
    parameters: Type.Object({
      action: Type.Optional(
        Type.Union([Type.Literal("send"), Type.Literal("history")], {
          description: "操作类型：send 发送消息（默认）；history 查询历史发送记录。",
        }),
      ),
      limit: Type.Optional(Type.Integer({ description: "history 时返回条数上限，默认 20，最大 50。" })),
      offset: Type.Optional(Type.Integer({ description: "history 时分页偏移量。" })),
      channel: Type.Optional(
        Type.Union([
          Type.Literal("slack"),
          Type.Literal("wechat_ilink"),
          Type.Literal("wechat_work"),
          Type.Literal("webhook"),
        ], { description: "推送平台，默认 slack；传 wechat_ilink 推个人微信（异常时自动回落 Slack）；传入 webhook_url 时自动识别为 webhook。" }),
      ),
      title: Type.Optional(Type.String({ description: "消息或提醒标题（可选）。" })),
      message: Type.Optional(Type.String({ description: "要发送的正文内容（send 时必填，支持 Markdown/纯文本）。" })),
      target: Type.Optional(Type.String({ description: "目标标识：Slack 频道 ID（留空自动使用默认或最近对话频道）、企微成员 ID 或 Webhook URL。" })),
      webhook_url: Type.Optional(Type.String({ description: "通用 Webhook 的公网 HTTP/HTTPS 地址（channel=webhook 时使用）。" })),
      webhook_format: Type.Optional(
        Type.Union([
          Type.Literal("auto"),
          Type.Literal("slack"),
          Type.Literal("feishu"),
          Type.Literal("dingtalk"),
          Type.Literal("discord"),
          Type.Literal("generic"),
        ], { description: "Webhook 消息体格式，默认 auto 按域名自动适配。" }),
      ),
      severity: Type.Optional(
        Type.Union([
          Type.Literal("info"),
          Type.Literal("warning"),
          Type.Literal("critical"),
        ], { description: "提醒级别：info / warning / critical，默认 info。" }),
      ),
      thread_ts: Type.Optional(Type.String({ description: "可选：Slack 线程时间戳，用于回复到指定线程。" })),
      blocks: Type.Optional(
        Type.Array(Type.Record(Type.String(), Type.Any()), {
          description:
            "仅 channel=slack 时生效的自定义 Slack Block Kit 块数组，用于主动定时/事件推送原生图表 data_visualization（单条消息最多 2 张）、原生 table 块（上限 100 行/20 列/10000 字符）或精细富文本；普通文本无需填写，Slack 已自动启用 markdown block。",
        }),
      ),
    }),
  },
  slack_manage: {
    name: "slack_manage",
    label: "管理 Slack 消息与频道",
    description:
      "发送支持标准 Markdown 或自定义 Slack Block Kit（markdown、原生 table、data_visualization 折线/柱状/饼图/面积图，单条最多 2 张图表）的消息，原地更新/删除消息、添加表情回应、列出频道与私信、读取频道历史/线程回复，上传最大 2MB 的纯文本文件（报告、CSV、Markdown、代码、JSON），以及上传最大 10MB 的图片（upload_image，需要 Slack App 具备 files:write 权限）。Slack 中发图必须使用 slack_manage 的 upload_image 动作（传 image_id 或 file_path），不要在文本里贴本地路径；当前 Slack 对话中回复普通内容（含 Markdown 表格）应直接输出最终回复，不要用 slack_manage(action=\"post\") 重复发送；仅在需要原生图表/自定义 Block Kit、上传文件、回复指定线程、跨频道推送或主动任务时调用。",
    promptSnippet:
      "Manage Slack via Web API: post Markdown or custom Block Kit messages (table, data_visualization), update/delete messages, add reactions, list channels/DMs, read channel history and thread replies, upload text files up to 2MB, or upload images up to 10MB via upload_image (image_id or file_path, requires files:write).",
    parameters: Type.Object({
      action: Type.Union(
        [
          Type.Literal("post"),
          Type.Literal("update"),
          Type.Literal("delete"),
          Type.Literal("react"),
          Type.Literal("channels"),
          Type.Literal("history"),
          Type.Literal("thread"),
          Type.Literal("upload_text"),
          Type.Literal("upload_image"),
        ],
        { description: "操作类型：post / update / delete / react / channels / history / thread / upload_text / upload_image。" },
      ),
      channel: Type.Optional(
        Type.String({
          description: "Slack 频道 ID 或私信 ID；post 留空自动解析当前用户默认或最近绑定频道，其余操作通常必填。",
        }),
      ),
      thread_ts: Type.Optional(Type.String({ description: "可选：Slack 线程时间戳，用于在线程内发送消息或上传文件。" })),
      text: Type.Optional(
        Type.String({
          description: "消息文本；post/update 可直接使用标准 Markdown（**粗体**、# 标题、| 列1 | 列2 | 管道表格、代码块、列表），Slack 已默认启用 markdown block 自动渲染。",
        }),
      ),
      ts: Type.Optional(Type.String({ description: "目标消息时间戳（update/delete/react/thread 时必填）。" })),
      emoji: Type.Optional(Type.String({ description: "react 时添加的表情名称，例如 white_check_mark 或 :white_check_mark:。" })),
      name: Type.Optional(Type.String({ description: "react 时表情名称的兼容字段（emoji 为空时使用）。" })),
      types: Type.Optional(Type.String({ description: "channels 时频道类型列表，默认 public_channel,private_channel,im。" })),
      limit: Type.Optional(Type.Integer({ description: "channels/history/thread 返回条数上限，history/thread 默认 20、最大 100。" })),
      oldest: Type.Optional(Type.String({ description: "history 时起始时间戳（可选）。" })),
      latest: Type.Optional(Type.String({ description: "history 时结束时间戳（可选）。" })),
      filename: Type.Optional(Type.String({ description: "upload_text / upload_image 时文件名（upload_text 必填），例如 report.csv、summary.md 或 chart.png。" })),
      image_id: Type.Optional(
        Type.String({
          description: "upload_image 时当前用户已上传图片的 image_id（/api/v1/agent/uploads/<文件名> 或文件名），与 file_path 二选一。",
        }),
      ),
      file_path: Type.Optional(
        Type.String({
          description: "upload_image 时当前用户上传目录内的相对图片路径，与 image_id 二选一；禁止 .. 路径穿越与远程 URL。",
        }),
      ),
      title: Type.Optional(Type.String({ description: "upload_text / upload_image 时文件标题（可选）。" })),
      content: Type.Optional(Type.String({ description: "upload_text 时纯文本内容（必填，上限 2MB）。" })),
      initial_comment: Type.Optional(Type.String({ description: "upload_text / upload_image 时附带的说明文字（可选）。" })),
      blocks: Type.Optional(
        Type.Array(Type.Record(Type.String(), Type.Any()), {
          description:
            "Slack Block Kit 块数组，用于 post/update 原生图表 data_visualization（单条最多 2 张）或原生 table 块等；示例：[{\"type\":\"markdown\",\"text\":\"**标题**\"}] 或 [{\"type\":\"data_visualization\",...}]。",
        }),
      ),
    }),
  },
  market_quote: {
    name: "market_quote",
    label: "查询金融实时报价与代码",
    description:
      "查询美股、港股、A股、全球指数（标普500/纳指/恒指/上证）、黄金原油、外汇、加密货币及 Hyperliquid 24/7 永续合约（标普永续 xyz:SP500、纳指永续 xyz:XYZ100、黄金永续 xyz:GOLD、白银永续 xyz:SILVER、WTI原油永续 xyz:CL、布伦特原油永续 xyz:BRENTOIL）与黄金代币 PAXG-USD 的最新报价与时间戳；也可通过 action=search 搜索股票代码。支持中文别名如 英伟达、腾讯、茅台、黄金、比特币、标普永续、黄金永续、PAXG。休市日引用永续报价时须标明「加密永续周末参考口径、非官方现货、周一开盘可能回补」。",
    promptSnippet:
      "Fetch live or latest closing quotes for US/HK/CN stocks, indices, commodities, FX, crypto, and Hyperliquid 24/7 perpetuals (标普永续/xyz:SP500, 纳指永续/xyz:XYZ100, 黄金永续/xyz:GOLD, 白银永续/xyz:SILVER, WTI原油永续/xyz:CL, 布伦特原油永续/xyz:BRENTOIL) plus tokenized gold PAXG-USD (or search ticker symbols). When quoting perps on market holidays or weekends, label them as 加密永续周末参考口径、非官方现货、周一开盘可能回补.",
    parameters: Type.Object({
      action: Type.Optional(
        Type.Union([Type.Literal("quote"), Type.Literal("search")], {
          description: "quote 查询行情（默认）；search 搜索代码。",
        }),
      ),
      symbols: Type.Optional(
        Type.Array(Type.String(), {
          description: "要批量查询的代码或中文名称列表（最多 30 个），例如 [\"NVDA\", \"0700.HK\", \"茅台\", \"^GSPC\", \"黄金\"]。",
        }),
      ),
      query: Type.Optional(Type.String({ description: "单个代码/名称或 search 关键词。" })),
      limit: Type.Optional(Type.Integer({ description: "search 返回条数上限，默认 6。" })),
      force_refresh: Type.Optional(Type.Boolean({ description: "是否绕过 20 秒行情缓存强制重新拉取最新快照。" })),
    }),
  },
  market_history: {
    name: "market_history",
    label: "查询金融历史K线",
    description: "查询股票、指数、黄金/原油或加密货币在指定时间窗与周期的历史 K 线及区间涨跌幅。",
    promptSnippet: "Fetch historical OHLCV bars and period return for a financial symbol.",
    parameters: Type.Object({
      symbol: Type.Optional(Type.String({ description: "单个股票/指数代码或中文名称，例如 NVDA、0700.HK、000300.SS、HSTECH.HK、^GSPC。" })),
      symbols: Type.Optional(Type.Array(Type.String(), { description: "批量查询代码列表（最多 15 个，并发抓取）。" })),
      days: Type.Optional(Type.Integer({ description: "自定义回溯天数（1-365），优先于 range。" })),
      range: Type.Optional(
        Type.Union([
          Type.Literal("1d"),
          Type.Literal("5d"),
          Type.Literal("10d"),
          Type.Literal("1mo"),
          Type.Literal("3mo"),
          Type.Literal("6mo"),
          Type.Literal("1y"),
          Type.Literal("2y"),
          Type.Literal("5y"),
        ], { description: "时间范围，默认 1mo。" }),
      ),
      interval: Type.Optional(
        Type.Union([
          Type.Literal("5m"),
          Type.Literal("15m"),
          Type.Literal("1h"),
          Type.Literal("1d"),
          Type.Literal("1wk"),
          Type.Literal("1mo"),
        ], { description: "K 线周期，留空时按 range 自动匹配（日内 15m/1h，多日 1d/1wk）。" }),
      ),
    }),
  },
  render_chart: {
    name: "render_chart",
    label: "渲染图表 PNG",
    description:
      "纯 Go 服务端生成出版级极简风格柱状图、水平柱状图或折线图 PNG（默认浅色研报纸感，也支持纯黑终端风 dark；板块/多标的涨跌排行推荐 horizontal_bar + sort=\"desc\"），保存到用户上传目录并返回 image_id、visual_audit 与图像预览供你目视自检；确认无误后再调用 slack_manage(action=\"upload_image\", image_id=...) 上传到 Slack。",
    promptSnippet:
      "Render a HiDPI PNG chart (bar, horizontal_bar, line) with sub_labels, sort, summary strip, CN/US sign colors, visual_audit and image preview for self-inspection before slack_manage(upload_image).",
    parameters: Type.Object({
      chart_type: Type.Optional(
        Type.Union([
          Type.Literal("bar"),
          Type.Literal("horizontal_bar"),
          Type.Literal("line"),
        ], { description: "图表类型，默认 bar；板块或多标的涨跌排行推荐 horizontal_bar。" }),
      ),
      title: Type.Optional(Type.String({ description: "图表标题。" })),
      subtitle: Type.Optional(Type.String({ description: "副标题（例如时间口径/基准）。" })),
      footnote: Type.Optional(Type.String({ description: "底部脚注（例如数据来源）。" })),
      unit: Type.Optional(Type.String({ description: "数值单位，如 %。" })),
      theme: Type.Optional(Type.Union([Type.Literal("light"), Type.Literal("dark")], { description: "配色主题：light=研报浅色纸感（默认），dark=纯中性暗黑终端风。" })),
      categories: Type.Array(Type.String(), { description: "类目标签列表（1-30 个）。" }),
      sub_labels: Type.Optional(Type.Array(Type.String(), { description: "可选二级标签（长度须等于 categories，如现价/代码/时间）。" })),
      series: Type.Array(
        Type.Object({
          name: Type.String(),
          values: Type.Array(Type.Number()),
          color: Type.Optional(Type.String()),
          bar_colors: Type.Optional(Type.Array(Type.String())),
        }),
        { description: "数据系列列表（values 长度须等于 categories）。" },
      ),
      auto_sign_color: Type.Optional(Type.Boolean({ description: "仅 bar/horizontal_bar 适用：按正负值自动着红绿色（A 股板块图推荐 true；0.00% 自动用中性灰）。" })),
      color_scheme: Type.Optional(Type.Union([Type.Literal("cn"), Type.Literal("us")], { description: "仅 bar/horizontal_bar 配合 auto_sign_color：cn=红涨绿跌（默认），us=绿涨红跌。" })),
      sort: Type.Optional(Type.Union([Type.Literal("none"), Type.Literal("desc"), Type.Literal("asc")], { description: "仅 bar/horizontal_bar 适用：按首个系列数值排序（默认 none）。" })),
      show_values: Type.Optional(Type.Boolean({ description: "是否直接标注数值（默认 true，含 0.00%）。" })),
      show_summary: Type.Optional(Type.Boolean({ description: "仅单系列 bar/horizontal_bar 默认 true：是否展示顶部摘要栏。" })),
      summary_text: Type.Optional(Type.String({ description: "可选自定义顶部摘要文案。" })),
      reference_lines: Type.Optional(
        Type.Array(
          Type.Object({
            value: Type.Number({ description: "参考线数值（自动纳入坐标轴范围）。" }),
            label: Type.Optional(Type.String({ description: "可选参考线标签，如 MA20 3915 或 均值 +0.79%。" })),
            color: Type.Optional(Type.String({ description: "可选十六进制颜色。" })),
            dashed: Type.Optional(Type.Boolean({ description: "是否虚线，默认 true。" })),
          }),
          { description: "可选参考线（bar/line 画水平线，horizontal_bar 画垂直线，最多 6 条）。" },
        ),
      ),
      annotations: Type.Optional(
        Type.Array(
          Type.Object({
            category: Type.Optional(Type.String({ description: "精确匹配的类目名（与 category_index 二选一）。" })),
            category_index: Type.Optional(Type.Integer({ description: "0-based 类目索引（与 category 二选一）。" })),
            series_index: Type.Optional(Type.Integer({ description: "系列索引，默认 0。" })),
            label: Type.String({ description: "简短标注文本，如 政策出台 / 领涨。" }),
            color: Type.Optional(Type.String({ description: "可选十六进制颜色。" })),
          }),
          { description: "可选数据点或柱条标注（最多 8 条；sort 后自动随数据重排）。" },
        ),
      ),
      inspect: Type.Optional(Type.Boolean({ description: "是否把生成的 PNG 附带在工具结果中供目视自检（默认 true）。" })),
      width: Type.Optional(Type.Integer({ description: "宽度像素，默认 1280（640-2000）。" })),
      height: Type.Optional(Type.Integer({ description: "高度像素，默认 720（400-1800；horizontal_bar 留空按行数自适应，含 sub_labels 560-1500，无 520-1400）。" })),
    }),
  },
  market_fundamentals: {
    name: "market_fundamentals",
    label: "查询公司基本面与官方财报",
    description: "查询美股估值指标（市值/PE/PB/ROE/52周高低）、最近财报日程以及 SEC EDGAR 官方 10-K/10-Q 财务报表；港股/A股返回基础估值与市值。",
    promptSnippet: "Fetch company valuation metrics, earnings calendar, and SEC EDGAR official 10-K/10-Q financial statements.",
    parameters: Type.Object({
      symbol: Type.String({ description: "公司代码或名称（必填），例如 NVDA、AAPL、腾讯、茅台。" }),
    }),
  },
  market_macro: {
    name: "market_macro",
    label: "查询宏观经济与官方汇率",
    description:
      "查询美联储 FRED 官方宏观经济指标（如 DFF 联邦基金利率、CPIAUCSL/美国CPI、PCEPILFE 核心PCE、PAYEMS 非农就业、UNRATE 失业率、DGS10 十年期美债收益率、GDP、M2SL），或查询央行官方汇率（action=fx）。",
    promptSnippet: "Fetch Federal Reserve (FRED) macroeconomic series or official ECB foreign exchange rates.",
    parameters: Type.Object({
      action: Type.Optional(
        Type.Union([Type.Literal("series"), Type.Literal("search"), Type.Literal("fx")], {
          description: "series 查询指定指标（默认）；search 搜索指标编号；fx 查询官方汇率。",
        }),
      ),
      series_id: Type.Optional(Type.String({ description: "FRED 指标 ID 或中文别名，例如 CPI、利率、DGS10、UNRATE、PAYEMS。" })),
      query: Type.Optional(Type.String({ description: "search 搜索词，或指标别名。" })),
      limit: Type.Optional(Type.Integer({ description: "返回最近观测期数，默认 12。" })),
      base: Type.Optional(Type.String({ description: "fx 基准币种，默认 USD。" })),
      targets: Type.Optional(Type.Array(Type.String(), { description: "fx 目标币种列表，如 [\"CNY\", \"HKD\", \"JPY\"]。" })),
    }),
  },
  market_alert_manage: {
    name: "market_alert_manage",
    label: "管理行情告警规则",
    description:
      "查看、创建、更新、启停或删除当前用户的确定性行情告警规则。支持价格或涨跌幅阈值、阶梯档位 step_pct、迟滞 hysteresis、冷却 cooldown_minutes，以及 direct_push（0-token 直推）或 wake_agent（唤醒 Agent 分析）两种动作模式。",
    promptSnippet:
      "Manage deterministic 30s market alert rules for a user's symbols (price or change percent thresholds, step_pct ladder, hysteresis, cooldown, direct_push or wake_agent). Prefer this over LLM cron polling.",
    parameters: Type.Object({
      action: Type.Union(
        [Type.Literal("list"), Type.Literal("create"), Type.Literal("update"), Type.Literal("delete"), Type.Literal("toggle")],
        { description: "操作类型：list / create / update / delete / toggle。" },
      ),
      id: Type.Optional(Type.Integer({ description: "规则 ID（update/delete/toggle 时必填）。" })),
      name: Type.Optional(Type.String({ description: "规则名称。" })),
      symbol: Type.Optional(Type.String({ description: "标的代码，例如 AAPL、000001、BTC、USDCNY。" })),
      condition_type: Type.Optional(
        Type.Union(
          [
            Type.Literal("change_pct_abs_gte"),
            Type.Literal("change_pct_gte"),
            Type.Literal("change_pct_lte"),
            Type.Literal("price_gte"),
            Type.Literal("price_lte"),
          ],
          { description: "触发条件类型。" },
        ),
      ),
      threshold: Type.Optional(Type.Number({ description: "阈值，涨跌幅条件为百分比，价格条件为价格数值。" })),
      step_pct: Type.Optional(Type.Number({ description: "阶梯档位步长（百分比），按交易日重置；0 表示不启用阶梯。" })),
      hysteresis: Type.Optional(Type.Number({ description: "迟滞防抖幅度，默认 0.1。" })),
      cooldown_minutes: Type.Optional(Type.Integer({ description: "触发冷却分钟数，默认 30。" })),
      action_mode: Type.Optional(
        Type.Union([Type.Literal("direct_push"), Type.Literal("wake_agent")], {
          description: "direct_push 为 0-token 直推；wake_agent 为唤醒 Agent 分析。",
        }),
      ),
      prompt_template: Type.Optional(Type.String({ description: "可选推送或唤醒提示词模板，支持 {{symbol}}、{{price}}、{{change_pct}}、{{threshold}}、{{level}} 等占位符。" })),
      enabled: Type.Optional(Type.Boolean({ description: "是否启用规则。" })),
    }),
  },
  event_research_get: {
    name: "event_research_get",
    label: "查询事件研报",
    description: "只读查询事件边缘引擎的聚类事件与深度核实研报详情，用于用户追问已推送突发事件的证据链与背景。",
    promptSnippet: "Inspect recent event clusters or a specific cluster's full verification report and evidence URLs.",
    parameters: Type.Object({
      cluster_id: Type.Optional(Type.Integer({ description: "指定事件聚类 ID；不填则返回近期事件列表。" })),
      status: Type.Optional(Type.String({ description: "可选状态过滤：pushed、watch、shadow_logged、dropped、deferred_quiet、deferred_channel。" })),
      limit: Type.Optional(Type.Integer({ description: "返回条数上限，默认 10，最大 30。" })),
    }),
  },
  event_watch_manage: {
    name: "event_watch_manage",
    label: "管理事件主动引擎",
    description:
      "查看或调整事件边缘驱动主动研究助理的配置、每日配额、三阶段模型（triage_model/research_model/verifier_model）、必盯/屏蔽清单、静默突破策略，查看近期筛选/推送事件或手动触发复查。",
    promptSnippet:
      "Manage event-driven proactive research assistant settings, watchlist/blocklist, 3-stage models, event listing, and manual rechecks.",
    parameters: Type.Object({
      action: Type.Union(
        [
          Type.Literal("status"),
          Type.Literal("list_events"),
          Type.Literal("get_settings"),
          Type.Literal("update_settings"),
          Type.Literal("add_watchlist"),
          Type.Literal("remove_watchlist"),
          Type.Literal("add_blocklist"),
          Type.Literal("remove_blocklist"),
          Type.Literal("recheck"),
        ],
        { description: "操作类型。" },
      ),
      enabled: Type.Optional(Type.Boolean({ description: "是否启用事件边缘引擎。" })),
      mode: Type.Optional(Type.Union([Type.Literal("live"), Type.Literal("shadow")], { description: "运行模式：live 自动推送 / shadow 影子记录。" })),
      triage_threshold: Type.Optional(Type.Integer({ description: "初筛阈值 0-100（默认 85）。" })),
      critical_threshold: Type.Optional(Type.Integer({ description: "极端重大突发阈值 0-100（默认 92）。" })),
      daily_research_limit: Type.Optional(Type.Integer({ description: "每日深度研究上限（默认 25）。" })),
      daily_push_limit: Type.Optional(Type.Integer({ description: "每日微信突发推送上限（默认 10）。" })),
      allow_critical_break_quiet: Type.Optional(Type.Boolean({ description: "是否允许一手确认极端突发突破静默时段。" })),
      allow_unverified_rumor_push: Type.Optional(Type.Boolean({ description: "是否允许高热度未证实传闻先行快报并自动挂复查。" })),
      triage_model: Type.Optional(Type.String({ description: "初筛快模型（空字符串表示跟随默认模型）。" })),
      research_model: Type.Optional(Type.String({ description: "深度研究主力模型（空字符串表示跟随默认模型）。" })),
      verifier_model: Type.Optional(Type.String({ description: "独立终审 Critic 模型（空字符串表示跟随默认模型）。" })),
      target_channel: Type.Optional(Type.String({ description: "事件突发推送主渠道：空字符串表示跟随全局默认，可选 auto / slack / wechat_ilink 或 Slack 频道 ID。" })),
      fallback_channel: Type.Optional(Type.String({ description: "主渠道异常时的兜底渠道：空字符串表示跟随全局，可选 none / slack / wechat_ilink。" })),
      keywords: Type.Optional(Type.Array(Type.String(), { description: "添加或移除的必盯/屏蔽关键词列表。" })),
      source_ids: Type.Optional(Type.Array(Type.Integer(), { description: "添加或移除的必盯/屏蔽订阅源 ID 列表。" })),
      status: Type.Optional(Type.String({ description: "list_events 可选状态过滤。" })),
      limit: Type.Optional(Type.Integer({ description: "list_events 返回上限。" })),
      cluster_id: Type.Optional(Type.Integer({ description: "recheck 必填的事件聚类 ID。" })),
    }),
  },
};

export interface InternalToolImage {
  data: string;
  mime_type: string;
  name?: string;
}

export interface InternalToolEnvelope {
  code?: number;
  message?: string;
  data?: {
    ok?: boolean;
    tool?: string;
    capability?: string;
    content?: string;
    structured_content?: Record<string, unknown>;
    images?: InternalToolImage[];
    error?: string;
  };
  ok?: boolean;
  tool?: string;
  capability?: string;
  content?: string;
  structured_content?: Record<string, unknown>;
  images?: InternalToolImage[];
  error?: string;
}

const MAX_TOOL_IMAGES = 4;
const MAX_TOOL_IMAGE_BYTES = 5 * 1024 * 1024;

function normalizeToolImages(raw: unknown): Array<{ type: "image"; data: string; mimeType: string }> {
  if (!Array.isArray(raw) || raw.length === 0) return [];
  const out: Array<{ type: "image"; data: string; mimeType: string }> = [];
  for (const item of raw) {
    if (out.length >= MAX_TOOL_IMAGES) break;
    if (!item || typeof item !== "object") continue;
    const rec = item as { data?: unknown; mime_type?: unknown; mimeType?: unknown };
    const data = typeof rec.data === "string" ? rec.data.trim() : "";
    if (!data) continue;
    const approxBytes = Math.floor((data.length * 3) / 4);
    if (approxBytes > MAX_TOOL_IMAGE_BYTES) continue;
    const rawMime = typeof rec.mime_type === "string"
      ? rec.mime_type.trim()
      : typeof rec.mimeType === "string"
        ? rec.mimeType.trim()
        : "";
    const mimeType = rawMime && rawMime.toLowerCase().startsWith("image/") ? rawMime : "image/png";
    out.push({ type: "image", data, mimeType });
  }
  return out;
}

export const DEFAULT_TOOL_TIMEOUT_MS = 30_000;

export function resolveToolTimeoutMs(toolName: string, overrideMs?: number): number {
  const rawEnv = Number(process.env.AGENT_PI_DEFAULT_TOOL_TIMEOUT_MS ?? "");
  const envDefault = Number.isFinite(rawEnv) && rawEnv > 0
    ? Math.min(120_000, Math.max(5_000, Math.round(rawEnv)))
    : DEFAULT_TOOL_TIMEOUT_MS;
  const normalized = (toolName || "").trim().toLowerCase();
  let baseMs = envDefault;
  if (normalized === "skill_read" || normalized === "skill_manage") {
    baseMs = Math.min(envDefault, 15_000);
  } else if (normalized === "web_search" || normalized === "web_extract" || normalized === "market_fundamentals") {
    baseMs = Math.max(envDefault, 35_000);
  } else if (normalized === "source_refresh" || normalized === "keenable_search" || normalized === "keenable_fetch") {
    baseMs = Math.max(envDefault, 45_000);
  }
  if (overrideMs && overrideMs > 0) {
    return Math.min(baseMs, Math.round(overrideMs));
  }
  return baseMs;
}

function formatToolTimeoutResult(toolName: string, timeoutMs: number) {
  const seconds = Math.max(1, Math.round(timeoutMs / 1000));
  const text = `工具 ${toolName} 执行超时（超过 ${seconds} 秒），已自动中止。请勿继续等待，可改用其他方式或基于已有信息直接回答。`;
  return {
    content: [{ type: "text" as const, text }],
    details: { ok: false, tool: toolName, timed_out: true, timeout_ms: timeoutMs, error: "tool_timeout" },
    isError: true,
  };
}

export function wrapToolWithTimeout(tool: ToolDefinition, timeoutMs: number): ToolDefinition {
  const effectiveTimeoutMs = timeoutMs > 0 ? Math.round(timeoutMs) : resolveToolTimeoutMs(tool.name);
  return {
    ...tool,
    execute: async (toolCallId, params, signal, onUpdate, ctx) => {
      const combined = combineAbortSignals(signal, effectiveTimeoutMs);
      let raceTimer: ReturnType<typeof setTimeout> | undefined;
      let timedOut = false;
      const timeoutPromise = new Promise<never>((_resolve, reject) => {
        raceTimer = setTimeout(() => {
          timedOut = true;
          reject(new Error(`tool call timed out after ${effectiveTimeoutMs}ms`));
        }, effectiveTimeoutMs);
        if (typeof raceTimer.unref === "function") {
          raceTimer.unref();
        }
      });
      try {
        const result = await Promise.race([
          Promise.resolve(tool.execute(toolCallId, params, combined.signal, onUpdate, ctx)),
          timeoutPromise,
        ]);
        if ((timedOut || combined.signal?.aborted) && !signal?.aborted) {
          return formatToolTimeoutResult(tool.name, effectiveTimeoutMs);
        }
        return result;
      } catch (err) {
        if ((timedOut || combined.signal?.aborted) && !signal?.aborted) {
          return formatToolTimeoutResult(tool.name, effectiveTimeoutMs);
        }
        throw err;
      } finally {
        if (raceTimer) clearTimeout(raceTimer);
        combined.cleanup();
      }
    },
  };
}

export async function invokeGoInternalTool(
  ctx: ToolCallbackContext,
  toolName: Phase1ToolName,
  toolCallId: string,
  params: Record<string, unknown>,
  signal?: AbortSignal,
  timeoutMs?: number,
): Promise<{
  text: string;
  ok: boolean;
  capability: string;
  error?: string;
  images?: Array<{ type: "image"; data: string; mimeType: string }>;
}> {
  const fetchImpl = ctx.fetchFn ?? fetch;
  const fallbackTimeout = signal && !timeoutMs ? undefined : (timeoutMs ?? resolveToolTimeoutMs(toolName));
  const combined = fallbackTimeout ? combineAbortSignals(signal, fallbackTimeout) : { signal, cleanup: () => {} };
  try {
    const resp = await fetchImpl(ctx.toolExecuteUrl, {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        "X-Internal-Agent-Token": ctx.internalToken,
      },
      body: JSON.stringify({
        user_id: ctx.userId,
        session_id: ctx.sessionId,
        turn_id: ctx.turnId,
        controller_run_id: ctx.controllerRunId,
        call_id: toolCallId,
        tool: toolName,
        arguments: params ?? {},
        message: ctx.message,
        request_id: ctx.requestId ?? "",
        trace_id: ctx.traceId ?? "",
        provider: ctx.channel || "web",
      }),
      signal: combined.signal,
    });

    const rawText = await resp.text();
    let parsed: InternalToolEnvelope | undefined;
    try {
      parsed = rawText ? (JSON.parse(rawText) as InternalToolEnvelope) : undefined;
    } catch {
      parsed = undefined;
    }

    if (!resp.ok) {
      const errMsg = parsed?.message || parsed?.error || rawText || `HTTP ${resp.status}`;
      throw new Error(`internal tool HTTP ${resp.status}: ${errMsg}`);
    }

    const payload = parsed?.data ?? parsed;
    const ok = payload?.ok !== false;
    const capability = payload?.capability ?? toolName;
    const error = payload?.error;
    const content = (payload?.content ?? "").trim() || (error ? `工具返回错误: ${error}` : "未返回文本结果。");
    const images = normalizeToolImages(payload?.images);
    if (images.length > 0) {
      return { text: content, ok, capability, error, images };
    }
    return { text: content, ok, capability, error };
  } finally {
    combined.cleanup();
  }
}

export interface LocalToolOptions {
  skillsDir?: string;
  mcpConfigPath?: string;
  mcpEnabled?: boolean;
  readOnlyMemory?: boolean;
  toolGuard?: ToolExecutionGuard;
  reload?: () => void | Promise<void>;
}

const READ_ONLY_MEMORY_PARAMS = Type.Object({
  action: Type.Optional(
    Type.Union([Type.Literal("recall"), Type.Literal("list")], {
      description: "只读操作类型：recall 语义召回（默认）或 list 列出长期记忆。",
    }),
  ),
  query: Type.Optional(Type.String({ description: "检索问题或关键词；list 时作为可选过滤条件。" })),
  limit: Type.Optional(Type.Integer({ description: "召回数量上限，默认 6，最大 12。" })),
  offset: Type.Optional(Type.Integer({ description: "list 时的分页偏移量。" })),
});

export function createAllowedTools(
  ctx: ToolCallbackContext,
  enabledTools?: readonly string[],
  local?: LocalToolOptions,
): ToolDefinition[] {
  const requested = enabledTools && enabledTools.length > 0
    ? enabledTools
    : [...PHASE_TOOL_ALLOWLIST];

  const seen = new Set<AllowedToolName>();
  const definitions: ToolDefinition[] = [];
  const guard = local?.toolGuard;
  const readOnlyMemory = Boolean(local?.readOnlyMemory);

  for (const rawName of requested) {
    const name = rawName.trim() as AllowedToolName;
    if (!Object.prototype.hasOwnProperty.call(TOOL_SPECS, name) || seen.has(name)) {
      continue;
    }
    if (readOnlyMemory && name === "slack_manage") {
      continue;
    }
    seen.add(name);
    const spec = TOOL_SPECS[name];
    if (name === "mcp_manage") {
      definitions.push(
        wrapToolWithTimeout(
          createMcpManageTool({
            configPath: local?.mcpConfigPath ?? "",
            enabled: local?.mcpEnabled !== false,
            callback: ctx,
            onChanged: local?.reload,
          }),
          resolveToolTimeoutMs("mcp_manage", guard?.perToolTimeoutMs),
        ),
      );
      continue;
    }
    const isReadOnlyMemoryTool = name === "memory_recall" && readOnlyMemory;
    definitions.push({
      name: spec.name,
      label: spec.label,
      description: isReadOnlyMemoryTool
        ? "只读召回或列出用户的长期偏好与历史结论（当前研究会话禁止修改记忆）。"
        : spec.description,
      promptSnippet: isReadOnlyMemoryTool
        ? "Read-only recall or list of user's long-term facts and preferences."
        : spec.promptSnippet,
      parameters: isReadOnlyMemoryTool ? READ_ONLY_MEMORY_PARAMS : spec.parameters,
      execute: async (toolCallId, params, signal) => {
        const paramObj = (params ?? {}) as Record<string, unknown>;
        if (isReadOnlyMemoryTool) {
          const action = String(paramObj.action ?? "recall").trim().toLowerCase();
          if (action && action !== "recall" && action !== "list") {
            return {
              content: [{ type: "text", text: "当前独立研究会话为只读模式，禁止新增或删除长期记忆。" }],
              details: { ok: false, capability: "memory.fact_recall", error: "read_only_memory" },
              isError: true,
            };
          }
        }
        if (guard) {
          const decision = guard.beforeCall(spec.name, paramObj);
          if (!decision.allow) {
            return {
              content: [{ type: "text", text: decision.message || "工具调用已被护栏拦截。" }],
              details: {
                ok: false,
                capability: spec.name,
                blocked: true,
                duplicate: Boolean(decision.duplicate),
                wrap_up: Boolean(decision.wrapUp),
              },
              isError: true,
            };
          }
        }
        const timeoutMs = resolveToolTimeoutMs(spec.name, guard?.perToolTimeoutMs);
        const combined = combineAbortSignals(signal, timeoutMs);
        try {
          const res = await invokeGoInternalTool(
            ctx,
            spec.name,
            toolCallId,
            paramObj,
            combined.signal,
            timeoutMs,
          );
          let text = res.text;
          if (guard) {
            const after = guard.afterCall(spec.name, paramObj, text, !res.ok);
            if (after.appendNotice) {
              text += after.appendNotice;
            }
          }
          const toolContent: Array<
            | { type: "text"; text: string }
            | { type: "image"; data: string; mimeType: string }
          > = [{ type: "text", text }];
          if (res.images && res.images.length > 0) {
            toolContent.push(...res.images);
          }
          return {
            content: toolContent,
            details: {
              ok: res.ok,
              capability: res.capability,
              error: res.error,
            },
            isError: !res.ok,
          };
        } catch (err) {
          const isTimeout = Boolean(combined.signal?.aborted && !signal?.aborted);
          const message = isTimeout
            ? `工具 ${spec.name} 执行超时（超过 ${Math.max(1, Math.round(timeoutMs / 1000))} 秒），已自动中止。`
            : (err instanceof Error ? err.message : String(err));
          let text = isTimeout ? message : `工具调用失败: ${message}`;
          if (guard) {
            const after = guard.afterCall(spec.name, paramObj, text, true);
            if (after.appendNotice) {
              text += after.appendNotice;
            }
          }
          return {
            content: [{ type: "text", text }],
            details: isTimeout
              ? { ok: false, capability: spec.name, timed_out: true, timeout_ms: timeoutMs, error: "tool_timeout" }
              : { ok: false, capability: spec.name, error: message },
            isError: true,
          };
        } finally {
          combined.cleanup();
        }
      },
    });
  }

  return definitions;
}

export const createPhase1Tools = createAllowedTools;

export function createSkillReadTool(skills: readonly Skill[]): ToolDefinition {
  const names = skills.map((s) => s.name).join(", ");
  return {
    name: "skill_read",
    label: "读取技能说明",
    description: `读取已注册技能的详细工作流说明。可用技能：${names || "无"}。`,
    promptSnippet: "Load full workflow instructions for a registered skill by name before executing it.",
    parameters: Type.Object({
      name: Type.String({ description: "已注册的技能名称（如 daily-digest 或 proactive-watch）。" }),
    }),
    execute: async (_toolCallId, params) => {
      try {
        const skillName = String((params as { name?: unknown })?.name ?? "");
        const content = readRegisteredSkillContent(skills, skillName);
        return {
          content: [{ type: "text", text: content }],
          details: { ok: true, skill: skillName },
        };
      } catch (err) {
        const message = err instanceof Error ? err.message : String(err);
        return {
          content: [{ type: "text", text: `读取技能失败: ${message}` }],
          details: { ok: false, error: message },
          isError: true,
        };
      }
    },
  };
}
