package agent

import (
	"context"
	"encoding/json"
	"messagefeed/internal/llm"
	"sort"
	"strings"
)

type CapabilityMode string

const (
	CapabilityModeCore     CapabilityMode = "core"
	CapabilityModeDeferred CapabilityMode = "deferred"
	CapabilityModeHidden   CapabilityMode = "hidden"
)

type CapabilityRisk string

const (
	CapabilityRiskLow    CapabilityRisk = "low"
	CapabilityRiskMedium CapabilityRisk = "medium"
	CapabilityRiskHigh   CapabilityRisk = "high"
)

type PolicyDecision string

const (
	PolicyDecisionAllow     PolicyDecision = "allow"
	PolicyDecisionPrompt    PolicyDecision = "prompt"
	PolicyDecisionForbidden PolicyDecision = "forbidden"
)

type Capability struct {
	Key            string
	Version        int
	Name           string
	Description    string
	Mode           CapabilityMode
	Risk           CapabilityRisk
	DataDomain     string
	Mutates        bool
	ExternalAccess bool
	Schedulable    bool
	Reusable       bool
	InputSchema    map[string]any
}

func (capability Capability) ValidateArguments(raw string) error {
	definition, err := json.Marshal(capability.MCPDescriptor().InputSchema)
	if err != nil {
		return err
	}
	if strings.TrimSpace(raw) == "" {
		raw = "{}"
	}
	schema := llm.OutputSchema{Name: capability.Key, Schema: definition}
	_, err = schema.Validate(raw)
	return err
}

type CapabilityRegistry struct {
	byKey map[string]Capability
}

func NewP0CapabilityRegistry() *CapabilityRegistry {
	registry := &CapabilityRegistry{byKey: map[string]Capability{}}
	registry.Register(Capability{
		Key:         "feed.query_recent_items",
		Name:        "查询最近资讯",
		Description: "读取当前用户最近订阅条目。",
		Mode:        CapabilityModeCore,
		Risk:        CapabilityRiskLow,
		DataDomain:  "local_feed",
		Reusable:    true,
		InputSchema: feedItemQueryInputSchema(false),
	})
	registry.Register(Capability{
		Key:         "source.query_latest_items",
		Name:        "查询来源最新条目",
		Description: "按来源名称或来源 ID 读取最新条目。",
		Mode:        CapabilityModeCore,
		Risk:        CapabilityRiskLow,
		DataDomain:  "local_feed",
		Reusable:    true,
		InputSchema: feedItemQueryInputSchema(true),
	})
	registry.Register(Capability{
		Key:         "conversation.query_history",
		Name:        "查询历史聊天",
		Description: "按关键词、时间、角色或会话边界读取当前用户长期会话的历史聊天原文。",
		Mode:        CapabilityModeCore,
		Risk:        CapabilityRiskLow,
		DataDomain:  "long_term_memory",
		Reusable:    true,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"mode": map[string]any{
					"type":        "string",
					"description": "查询模式。search 为关键词或普通历史查询；time_range 为按时间范围查询；earliest 用于查询当前 session 最早聊天；latest 用于查询当前 session 最新聊天。",
					"enum":        []string{"search", "time_range", "earliest", "latest"},
				},
				"query": map[string]any{
					"type":        "string",
					"description": "搜索关键词，多个关键词使用空格分隔，匹配任意关键词。earliest/latest 模式通常留空。",
				},
				"time_hint": map[string]any{
					"type":        "string",
					"description": "自然语言时间表达，例如昨天、今天上午、上周、2026-06-23 晚上。仅在需要时间过滤时填写。",
				},
				"role": map[string]any{
					"type":        "string",
					"description": "可选角色过滤，允许 user 或 assistant。",
					"enum":        []string{"user", "assistant"},
				},
				"limit": map[string]any{
					"type":        "integer",
					"description": "返回历史原文条数，默认 8，最大 20。",
					"minimum":     1,
					"maximum":     20,
				},
				"offset": map[string]any{
					"type":        "integer",
					"description": "分页偏移量，默认为 0。",
					"minimum":     0,
				},
				"before_entry_id": map[string]any{
					"type":        "integer",
					"description": "只返回该 transcript 条目之前的内容（向前翻页）。",
				},
				"after_entry_id": map[string]any{
					"type":        "integer",
					"description": "只返回该 transcript 条目之后的内容（向后翻页）。",
				},
			},
		},
	})
	registry.Register(Capability{
		Key:         "memory.fact_recall",
		Name:        "召回长期事实索引",
		Description: "使用全文、向量和关系扩展混合召回当前用户长期事实索引，返回可溯源证据片段。适用于 RAG、偏好、决策和历史事实核验。",
		Mode:        CapabilityModeCore,
		Risk:        CapabilityRiskLow,
		DataDomain:  "long_term_memory",
		Reusable:    true,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type":        "string",
					"enum":        []string{"recall", "list", "save", "delete"},
					"description": "recall 语义召回（默认）；list 列出长期记忆条目；save 新增一条长期记忆；delete 删除指定记忆。",
				},
				"memory_id": map[string]any{
					"type":        "integer",
					"description": "delete 时必填的长期记忆条目 ID。",
					"minimum":     1,
				},
				"memory_kind": map[string]any{
					"type":        "string",
					"description": "save 时的记忆类别，默认 preference。",
				},
				"title": map[string]any{
					"type":        "string",
					"description": "save 时的简短标题。",
				},
				"content": map[string]any{
					"type":        "string",
					"description": "save 时的记忆正文，应完整描述需要长期保留的事实。",
				},
				"importance": map[string]any{
					"type":        "integer",
					"description": "save 时的重要性 0-100，默认 50。",
					"minimum":     0,
					"maximum":     100,
				},
				"mode": map[string]any{
					"type":        "string",
					"description": "召回模式，默认 hybrid。",
					"enum":        []string{"search", "semantic", "hybrid"},
				},
				"query": map[string]any{
					"type":        "string",
					"description": "用于长期事实索引召回的自然语言查询；list 时作为可选关键词过滤。",
				},
				"limit": map[string]any{
					"type":        "integer",
					"description": "返回片段或条目数量：recall 语义召回默认 8、最大 20；list 列表模式默认 20、最大 50。",
					"minimum":     1,
					"maximum":     50,
				},
				"offset": map[string]any{
					"type":        "integer",
					"description": "list 时的分页偏移量。",
					"minimum":     0,
				},
			},
		},
	})
	registry.Register(Capability{
		Key:            "x.follow_user",
		Name:           "关注 X 用户",
		Description:    "为关注指定 X 用户创建审批，请把审批链接原样交给用户。",
		Mode:           CapabilityModeDeferred,
		Risk:           CapabilityRiskMedium,
		DataDomain:     "x_account",
		Mutates:        true,
		ExternalAccess: true,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"handle": map[string]any{
					"type":        "string",
					"description": "要关注的 X 用户名（可带或不带 @ 前缀）。",
				},
			},
			"required": []string{"handle"},
		},
	})
	registry.Register(Capability{
		Key:            "x.unfollow_user",
		Name:           "取消关注 X 用户",
		Description:    "为取消关注指定 X 用户创建审批，请把审批链接原样交给用户。",
		Mode:           CapabilityModeDeferred,
		Risk:           CapabilityRiskMedium,
		DataDomain:     "x_account",
		Mutates:        true,
		ExternalAccess: true,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"handle": map[string]any{
					"type":        "string",
					"description": "要取消关注的 X 用户名（可带或不带 @ 前缀）。",
				},
			},
			"required": []string{"handle"},
		},
	})
	registry.Register(Capability{
		Key:         "agent.schedule_message",
		Name:        "定时发送消息",
		Description: "兼容旧入口：创建当前企微用户的定时提醒或定时发送消息任务。新任务应优先使用 agent.schedule_task。",
		Mode:        CapabilityModeDeferred,
		Risk:        CapabilityRiskMedium,
		DataDomain:  "notification",
		Mutates:     true,
		Schedulable: true,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"task_type": map[string]any{
					"type":        "string",
					"description": "任务类型，reminder 为提醒，send_message 为定时发送消息。",
					"enum":        []string{"reminder", "send_message"},
				},
				"content": map[string]any{
					"type":        "string",
					"description": "到时发送给当前企微用户的文本内容。",
				},
				"scheduled_at": map[string]any{
					"type":        "string",
					"description": "模型归一化后的明确发送时间，优先使用 RFC3339，例如 2026-06-24T21:55:00+08:00。创建任务时优先填写该字段。",
				},
				"time_hint": map[string]any{
					"type":        "string",
					"description": "原始自然语言时间表达，仅作为辅助证据，例如今天晚上9点55、明天上午9点。",
				},
				"time_zone": map[string]any{
					"type":        "string",
					"description": "用于解释 scheduled_at 或 time_hint 的时区，默认 Asia/Shanghai。",
				},
				"importance": map[string]any{
					"type":        "string",
					"description": "重要性。",
					"enum":        []string{"normal", "high"},
				},
				"confirmed": map[string]any{
					"type":        "boolean",
					"description": "仅当用户已经明确确认创建该定时任务时才为 true。用户回复确认上一轮待创建提醒时，必须重新调用本工具并设为 true。",
				},
			},
			"required": []string{"task_type", "content"},
		},
	})
	registry.Register(Capability{
		Key:         "agent.schedule_task",
		Name:        "创建定时 Agent 任务",
		Description: "创建当前用户的定时 Agent 任务。任务到点后应复用 controller run 闭环执行，可用于提醒、定时检索、定时总结和定时汇报。默认需要用户明确确认。",
		Mode:        CapabilityModeDeferred,
		Risk:        CapabilityRiskMedium,
		DataDomain:  "scheduled_task",
		Mutates:     true,
		Schedulable: true,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"task_type": map[string]any{
					"type":        "string",
					"description": "任务类型，例如 reminder、send_message、digest、research 或 agent_task。",
				},
				"goal": map[string]any{
					"type":        "string",
					"description": "到点后 controller run 需要完成的目标。",
				},
				"content": map[string]any{
					"type":        "string",
					"description": "兼容提醒类任务的用户可见内容；如果 goal 为空，可作为 goal 使用。",
				},
				"scheduled_at": map[string]any{
					"type":        "string",
					"description": "模型归一化后的明确触发时间，优先使用 RFC3339。",
				},
				"time_hint": map[string]any{
					"type":        "string",
					"description": "原始自然语言时间表达，仅作为辅助证据。",
				},
				"time_zone": map[string]any{
					"type":        "string",
					"description": "用于解释 scheduled_at 或 time_hint 的时区，默认 Asia/Shanghai。",
				},
				"target_channel": map[string]any{
					"type":        "string",
					"description": "结果投递通道。Slack 会话默认使用 slack。",
				},
				"freshness_policy": map[string]any{
					"type":        "string",
					"description": "到点执行时的信息新鲜度策略，默认 latest_at_run。",
				},
				"allowed_capabilities": map[string]any{
					"type":        "array",
					"description": "到点任务允许使用的 capability key 列表。",
					"items":       map[string]any{"type": "string"},
				},
				"confirmed": map[string]any{
					"type":        "boolean",
					"description": "仅当用户已经明确确认创建该定时任务时才为 true。",
				},
			},
			"required": []string{"task_type", "goal"},
		},
	})
	registry.Register(Capability{
		Key:         "agent.proactive_rules",
		Name:        "管理主动推送规则",
		Description: "查看、创建、修改、启停、删除或立即运行当前用户的主动定时或关键词事件推送规则。",
		Mode:        CapabilityModeCore,
		Risk:        CapabilityRiskMedium,
		DataDomain:  "agent_proactive",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":           map[string]any{"type": "string", "enum": []string{"list", "create", "update", "toggle", "delete", "run_now"}},
				"rule_id":          map[string]any{"type": "integer", "description": "规则 ID，update/toggle/delete/run_now 必填。"},
				"name":             map[string]any{"type": "string"},
				"rule_type":        map[string]any{"type": "string", "enum": []string{"daily_digest", "topic_watch", "custom_prompt"}},
				"trigger_kind":     map[string]any{"type": "string", "enum": []string{"schedule", "event"}},
				"skill_name":       map[string]any{"type": "string", "description": "关联执行的 Skill 名称，例如 daily-digest、proactive-watch、intel-triage。"},
				"schedule_cron":    map[string]any{"type": "string"},
				"timezone":         map[string]any{"type": "string"},
				"prompt_template":  map[string]any{"type": "string"},
				"keywords":         map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "事件盯盘关键词列表；传空数组表示清空。"},
				"target_channel":   map[string]any{"type": "string", "description": "目标 Slack 频道 ID；传空字符串表示清空自动解析。"},
				"cooldown_minutes": map[string]any{"type": "integer"},
				"enabled":          map[string]any{"type": "boolean"},
			},
			"required": []string{"action"},
		},
	})
	registry.Register(Capability{
		Key:         "source.refresh",
		Name:        "触发订阅源抓取",
		Description: "立即拉取指定订阅源、某个分类或全部启用订阅源的最新条目，写入本地库后可直接用 source_latest 读取。",
		Mode:        CapabilityModeCore,
		Risk:        CapabilityRiskLow,
		DataDomain:  "local_feed",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"scope":       map[string]any{"type": "string", "enum": []string{"source", "category", "all"}},
				"source_id":   map[string]any{"type": "integer"},
				"source_name": map[string]any{"type": "string"},
				"category":    map[string]any{"type": "string"},
			},
		},
	})
	registry.Register(Capability{
		Key:         "source.manage_subscription",
		Name:        "管理订阅源",
		Description: "查看订阅源列表或试抓、新增、修改、启用、停用、删除 RSS 订阅源；list 与 test 为只读直接返回，其余动作需用户在审批页面确认后才实际执行。",
		Mode:        CapabilityModeCore,
		Risk:        CapabilityRiskMedium,
		DataDomain:  "local_feed",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":                 map[string]any{"type": "string", "enum": []string{"list", "test", "add", "enable", "disable", "update", "delete"}},
				"url":                    map[string]any{"type": "string"},
				"source_id":              map[string]any{"type": "integer"},
				"name":                   map[string]any{"type": "string"},
				"category":               map[string]any{"type": "string"},
				"fetch_interval_seconds": map[string]any{"type": "integer"},
				"enabled":                map[string]any{"type": "boolean"},
			},
			"required": []string{"action"},
		},
	})
	registry.Register(Capability{
		Key:         "mcp.manage",
		Name:        "管理 MCP 服务器",
		Description: "查看或修改 Pi 引擎的 MCP 服务器配置；list/status 直接返回，add/update/toggle/delete 需用户在审批页面确认后才写入 mcp.json 并热加载。",
		Mode:        CapabilityModeCore,
		Risk:        CapabilityRiskHigh,
		DataDomain:  "agent_runtime",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":      map[string]any{"type": "string", "enum": []string{"list", "status", "add", "update", "toggle", "delete"}},
				"name":        map[string]any{"type": "string"},
				"url":         map[string]any{"type": "string"},
				"command":     map[string]any{"type": "string"},
				"args":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"env":         map[string]any{"type": "object"},
				"headers":     map[string]any{"type": "object"},
				"exposure":    map[string]any{"type": "string"},
				"description": map[string]any{"type": "string"},
				"enabled":     map[string]any{"type": "boolean"},
			},
			"required": []string{"action"},
		},
	})
	registry.Register(Capability{
		Key:         "item.set_favorite",
		Name:        "标记文章收藏",
		Description: "查看已收藏条目，或收藏/取消收藏指定的资讯条目（list 直接返回，set 需用户在审批页面确认后才实际执行）。",
		Mode:        CapabilityModeCore,
		Risk:        CapabilityRiskLow,
		DataDomain:  "local_feed",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":   map[string]any{"type": "string", "enum": []string{"list", "set"}, "description": "list 列出已收藏条目；set 为收藏或取消收藏（需审批）。"},
				"item_id":  map[string]any{"type": "integer"},
				"favorite": map[string]any{"type": "boolean"},
				"title":    map[string]any{"type": "string"},
				"limit":    map[string]any{"type": "integer", "minimum": 1, "maximum": 50},
				"offset":   map[string]any{"type": "integer", "minimum": 0},
			},
		},
	})
	registry.Register(Capability{
		Key:         "item.get_full_text",
		Name:        "读取单篇文章全文",
		Description: "按文章 ID 读取该条目的标题、来源、链接、发布时间与正文全文，用于深入阅读与引用。",
		Mode:        CapabilityModeCore,
		Risk:        CapabilityRiskLow,
		DataDomain:  "local_feed",
		Reusable:    true,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"item_id":   map[string]any{"type": "integer", "description": "文章 ID（feed_recent / source_latest 返回的条目 ID）。", "minimum": 1},
				"max_chars": map[string]any{"type": "integer", "minimum": 500, "maximum": 20000},
			},
			"required": []string{"item_id"},
		},
	})
	registry.Register(Capability{
		Key:         "note.export_markdown",
		Name:        "导出 Obsidian Markdown 笔记",
		Description: "生成带 YAML frontmatter 与引用来源的标准化 Obsidian Markdown 笔记并持久化为会话产物；list 与 get 为只读操作。",
		Mode:        CapabilityModeCore,
		Risk:        CapabilityRiskLow,
		DataDomain:  "local_note",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":        map[string]any{"type": "string", "enum": []string{"export", "list", "get"}, "description": "export 生成笔记；list 列出已导出笔记；get 读取指定产物完整 Markdown。"},
				"artifact_id":   map[string]any{"type": "integer", "description": "get 时必填的产物 ID。"},
				"limit":         map[string]any{"type": "integer", "minimum": 1, "maximum": 50},
				"offset":        map[string]any{"type": "integer", "minimum": 0},
				"title":         map[string]any{"type": "string"},
				"body_markdown": map[string]any{"type": "string"},
				"summary":       map[string]any{"type": "string"},
				"tags":          map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"folder":        map[string]any{"type": "string"},
				"sources": map[string]any{
					"type": "array",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"title":       map[string]any{"type": "string"},
							"url":         map[string]any{"type": "string"},
							"source_name": map[string]any{"type": "string"},
						},
					},
				},
			},
			"required": []string{},
		},
	})
	registry.Register(Capability{
		Key:            "notification.send_message",
		Name:           "直接发送消息推送",
		Description:    "直接向 Slack、企业微信或通用 Webhook（如飞书、钉钉、Discord、Slack Incoming Webhook）实时发送消息或大事件提醒，无需创建定时规则或等待审批；action=history 可查看历史发送记录。",
		Mode:           CapabilityModeCore,
		Risk:           CapabilityRiskLow,
		DataDomain:     "notification",
		ExternalAccess: true,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":         map[string]any{"type": "string", "enum": []string{"send", "history"}, "description": "send 发送消息（默认）；history 查询历史发送记录。"},
				"limit":          map[string]any{"type": "integer", "minimum": 1, "maximum": 50},
				"offset":         map[string]any{"type": "integer", "minimum": 0},
				"channel":        map[string]any{"type": "string", "enum": []string{"slack", "wechat_ilink", "wechat_work", "webhook"}},
				"title":          map[string]any{"type": "string"},
				"message":        map[string]any{"type": "string"},
				"target":         map[string]any{"type": "string"},
				"webhook_url":    map[string]any{"type": "string"},
				"webhook_format": map[string]any{"type": "string", "enum": []string{"auto", "slack", "feishu", "dingtalk", "discord", "generic"}},
				"severity":       map[string]any{"type": "string", "enum": []string{"info", "warning", "critical"}},
				"thread_ts":      map[string]any{"type": "string"},
				"blocks": map[string]any{
					"type":        "array",
					"description": "仅 channel=slack 时生效的自定义 Slack Block Kit 块数组，例如 markdown、table、data_visualization。",
					"items":       map[string]any{"type": "object"},
				},
			},
			"required": []string{},
		},
	})
	registry.Register(Capability{
		Key:            "slack.manage",
		Name:           "管理 Slack 消息与频道",
		Description:    "向 Slack 发送 Block Kit 消息、原地更新、删除、添加表情回应、列出频道与私信、读取频道历史与线程回复，以及上传最大 2MB 的纯文本文件和最大 10MB 的图片（upload_image，需要 files:write 权限）。",
		Mode:           CapabilityModeCore,
		Risk:           CapabilityRiskMedium,
		DataDomain:     "notification",
		Mutates:        true,
		ExternalAccess: true,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":          map[string]any{"type": "string", "enum": []string{"post", "update", "delete", "react", "channels", "history", "thread", "upload_text", "upload_image"}},
				"channel":         map[string]any{"type": "string"},
				"thread_ts":       map[string]any{"type": "string"},
				"text":            map[string]any{"type": "string"},
				"ts":              map[string]any{"type": "string"},
				"emoji":           map[string]any{"type": "string"},
				"name":            map[string]any{"type": "string"},
				"types":           map[string]any{"type": "string"},
				"limit":           map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
				"oldest":          map[string]any{"type": "string"},
				"latest":          map[string]any{"type": "string"},
				"filename":        map[string]any{"type": "string"},
				"image_id":        map[string]any{"type": "string", "description": "upload_image 时当前用户上传图片的 image_id（如 /api/v1/agent/uploads/<文件名> 或文件名），与 file_path 二选一。"},
				"file_path":       map[string]any{"type": "string", "description": "upload_image 时当前用户上传目录内的相对图片路径，与 image_id 二选一，禁止 .. 与远程 URL。"},
				"title":           map[string]any{"type": "string"},
				"content":         map[string]any{"type": "string"},
				"initial_comment": map[string]any{"type": "string"},
				"blocks": map[string]any{
					"type":        "array",
					"description": "Slack Block Kit 块数组，支持 markdown、table、data_visualization 等。",
					"items":       map[string]any{"type": "object"},
				},
			},
			"required": []string{"action"},
		},
	})
	registry.Register(Capability{
		Key:            "web.search",
		Name:           "搜索网页",
		Description:    "搜索公开网页，提供来源和摘要。支持正文的供应商可在同一次调用中返回正文；已有正文时按需补充读取。",
		Mode:           CapabilityModeDeferred,
		Risk:           CapabilityRiskLow,
		DataDomain:     "external_web",
		ExternalAccess: true,
		Reusable:       true,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{
					"type":        "string",
					"description": "用于公开搜索的关键词，避免包含凭据、私人对话和账号信息。",
				},
				"include_content": map[string]any{
					"type":        "boolean",
					"description": "供应商支持时同时读取最多三篇正文，默认开启；只需要候选列表时填写 false。",
				},
				"limit": map[string]any{
					"type":        "integer",
					"description": "候选结果数量，默认 5，最大 8。",
					"minimum":     1,
					"maximum":     8,
				},
			},
			"required": []string{"query"},
		},
	})
	registry.Register(Capability{
		Key:            "web.fetch_page",
		Name:           "抓取网页",
		Description:    "按 URL 获取网页响应元数据和受限大小的正文片段。",
		Mode:           CapabilityModeDeferred,
		Risk:           CapabilityRiskLow,
		DataDomain:     "external_web",
		ExternalAccess: true,
		Reusable:       true,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"url": map[string]any{
					"type":        "string",
					"description": "需要抓取的 http 或 https URL。",
				},
			},
			"required": []string{"url"},
		},
	})
	registry.Register(Capability{
		Key:            "web.extract_page",
		Name:           "抽取网页正文",
		Description:    "按 URL 抓取页面并抽取标题、正文摘要、主要链接和来源信息。",
		Mode:           CapabilityModeDeferred,
		Risk:           CapabilityRiskLow,
		DataDomain:     "external_web",
		ExternalAccess: true,
		Reusable:       true,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"url": map[string]any{
					"type":        "string",
					"description": "需要抽取正文的 http 或 https URL。",
				},
			},
			"required": []string{"url"},
		},
	})
	registry.Register(Capability{
		Key:            "keenable.search",
		Name:           "Keenable 搜索",
		Description:    "使用 Keenable 搜索实时或深度网页资料，返回标题、原始链接、发布时间与摘要。",
		Mode:           CapabilityModeDeferred,
		Risk:           CapabilityRiskLow,
		DataDomain:     "external_web",
		ExternalAccess: true,
		Reusable:       true,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{
					"type":        "string",
					"description": "搜索关键词。",
				},
				"mode": map[string]any{
					"type":        "string",
					"enum":        []string{"realtime", "pro"},
					"description": "搜索模式：realtime 实时或 pro 深度，默认 pro。",
				},
				"max_results": map[string]any{
					"type":        "integer",
					"minimum":     1,
					"maximum":     50,
					"description": "返回结果数量，1-50。",
				},
				"published_after": map[string]any{
					"type":        "string",
					"description": "发布时间过滤，例如 24h 或 ISO 时间。",
				},
				"snippet_max_length": map[string]any{
					"type":        "integer",
					"minimum":     180,
					"maximum":     10000,
					"description": "摘要最大长度，180-10000。",
				},
			},
			"required": []string{"query"},
		},
	})
	registry.Register(Capability{
		Key:            "keenable.fetch",
		Name:           "Keenable 正文抓取",
		Description:    "使用 Keenable 抓取一个或多个网页的干净 Markdown 正文，返回每条结果的原始链接、标题、正文、截断状态与额度信息。",
		Mode:           CapabilityModeDeferred,
		Risk:           CapabilityRiskLow,
		DataDomain:     "external_web",
		ExternalAccess: true,
		Reusable:       true,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"urls": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"minItems":    1,
					"maxItems":    20,
					"description": "需要抓取正文的 http/https URL 列表，1-20 个。",
				},
				"max_chars": map[string]any{
					"type":        "integer",
					"description": "正文最大字符数。",
				},
				"prompt": map[string]any{
					"type":        "string",
					"description": "可选抓取提示词。",
				},
			},
			"required": []string{"urls"},
		},
	})
	registry.Register(Capability{
		Key:            "repo.search",
		Name:           "搜索参考仓库",
		Description:    "根据查询词返回远端仓库候选，输出仓库 URL、描述、语言、许可和更新时间。",
		Mode:           CapabilityModeDeferred,
		Risk:           CapabilityRiskLow,
		DataDomain:     "external_repo",
		ExternalAccess: true,
		Reusable:       true,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{
					"type":        "string",
					"description": "仓库搜索关键词。",
				},
				"limit": map[string]any{
					"type":        "integer",
					"description": "候选仓库数量，默认 5，最大 8。",
					"minimum":     1,
					"maximum":     8,
				},
			},
			"required": []string{"query"},
		},
	})
	registry.Register(Capability{
		Key:            "repo.inspect_remote",
		Name:           "检查远端仓库",
		Description:    "只读检查 GitHub 远端仓库 README、license、默认分支和基础元数据，不克隆到本地。",
		Mode:           CapabilityModeDeferred,
		Risk:           CapabilityRiskLow,
		DataDomain:     "external_repo",
		ExternalAccess: true,
		Reusable:       true,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"repo": map[string]any{
					"type":        "string",
					"description": "GitHub 仓库 URL 或 owner/repo。",
				},
			},
			"required": []string{"repo"},
		},
	})
	registry.Register(Capability{
		Key:         "content.summarize_text",
		Name:        "总结文本",
		Description: "对用户输入或条目摘要生成简短总结。",
		Mode:        CapabilityModeCore,
		Risk:        CapabilityRiskLow,
		DataDomain:  "derived_content",
		Reusable:    true,
	})
	registry.Register(Capability{
		Key:         "agent.write_transcript",
		Name:        "写入对话记录",
		Description: "写入本轮 transcript。",
		Mode:        CapabilityModeHidden,
		Risk:        CapabilityRiskLow,
		DataDomain:  "agent_internal",
	})
	registry.Register(Capability{
		Key:         "agent.write_audit",
		Name:        "写入审计记录",
		Description: "写入本轮审计事件。",
		Mode:        CapabilityModeHidden,
		Risk:        CapabilityRiskLow,
		DataDomain:  "agent_internal",
	})
	registry.Register(Capability{
		Key:            "market.get_quote",
		Name:           "查询金融实时报价与代码",
		Description:    "查询美股、港股、A股、全球指数、黄金/原油期货、外汇及加密货币实时或最新收盘报价，也可搜索股票代码。",
		Mode:           CapabilityModeCore,
		Risk:           CapabilityRiskLow,
		DataDomain:     "external_market",
		ExternalAccess: true,
		Reusable:       true,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":  map[string]any{"type": "string", "enum": []string{"quote", "search"}},
				"symbols": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": 30},
				"query":   map[string]any{"type": "string"},
				"limit":   map[string]any{"type": "integer", "minimum": 1, "maximum": 15},
			},
			"required": []string{},
		},
	})
	registry.Register(Capability{
		Key:         "market.manage_alerts",
		Name:        "管理行情告警规则",
		Description: "查看、创建、更新、启停或删除当前用户的确定性行情告警规则（价格或涨跌幅阈值、阶梯档位、冷却与直推或唤醒 Agent 模式）。",
		Mode:        CapabilityModeCore,
		Risk:        CapabilityRiskLow,
		DataDomain:  "market_alerts",
		Mutates:     true,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":           map[string]any{"type": "string", "enum": []string{"list", "create", "update", "delete", "toggle"}},
				"id":               map[string]any{"type": "integer", "minimum": 1},
				"name":             map[string]any{"type": "string"},
				"symbol":           map[string]any{"type": "string"},
				"condition_type":   map[string]any{"type": "string", "enum": []string{"change_pct_abs_gte", "change_pct_gte", "change_pct_lte", "price_gte", "price_lte"}},
				"threshold":        map[string]any{"type": "number"},
				"step_pct":         map[string]any{"type": "number", "minimum": 0},
				"hysteresis":       map[string]any{"type": "number", "minimum": 0},
				"cooldown_minutes": map[string]any{"type": "integer", "minimum": 0},
				"action_mode":      map[string]any{"type": "string", "enum": []string{"direct_push", "wake_agent"}},
				"prompt_template":  map[string]any{"type": "string"},
				"enabled":          map[string]any{"type": "boolean"},
			},
			"required": []string{"action"},
		},
	})
	registry.Register(Capability{
		Key:            "market.get_history",
		Name:           "查询金融历史K线",
		Description:    "查询股票、指数、大宗商品、汇率或加密货币的历史 K 线与区间涨跌幅。",
		Mode:           CapabilityModeCore,
		Risk:           CapabilityRiskLow,
		DataDomain:     "external_market",
		ExternalAccess: true,
		Reusable:       true,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"symbol":   map[string]any{"type": "string"},
				"symbols":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": 15},
				"range":    map[string]any{"type": "string", "enum": []string{"1d", "5d", "10d", "1mo", "3mo", "6mo", "1y", "2y", "5y"}},
				"interval": map[string]any{"type": "string", "enum": []string{"5m", "15m", "1h", "1d", "1wk", "1mo"}},
				"days":     map[string]any{"type": "integer", "minimum": 1, "maximum": 365},
			},
			"required": []string{},
		},
	})
	registry.Register(Capability{
		Key:            "market.get_fundamentals",
		Name:           "查询公司基本面与官方财报",
		Description:    "查询美股公司估值、财报日程、SEC EDGAR 官方 10-K/10-Q 财务报表，以及港股/A股基础估值。",
		Mode:           CapabilityModeCore,
		Risk:           CapabilityRiskLow,
		DataDomain:     "external_market",
		ExternalAccess: true,
		Reusable:       true,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"symbol": map[string]any{"type": "string"},
			},
			"required": []string{"symbol"},
		},
	})
	registry.Register(Capability{
		Key:            "market.get_macro",
		Name:           "查询宏观经济与官方汇率",
		Description:    "通过美联储 FRED 官方接口查询利率、CPI、非农就业、美债收益率、GDP 等宏观指标，或通过 ECB 查询官方汇率。",
		Mode:           CapabilityModeCore,
		Risk:           CapabilityRiskLow,
		DataDomain:     "external_market",
		ExternalAccess: true,
		Reusable:       true,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":    map[string]any{"type": "string", "enum": []string{"series", "search", "fx"}},
				"series_id": map[string]any{"type": "string"},
				"query":     map[string]any{"type": "string"},
				"limit":     map[string]any{"type": "integer", "minimum": 1, "maximum": 30},
				"base":      map[string]any{"type": "string"},
				"targets":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": 10},
			},
			"required": []string{},
		},
	})
	registry.Register(Capability{
		Key:         "chart.render",
		Name:        "生成图表 PNG 图片",
		Description: "纯 Go 服务端渲染柱状图、水平柱状图或折线图 PNG（支持自定义系列颜色、逐柱颜色、A股红涨绿跌配色与 0 值标签），保存到当前用户上传目录并返回 image_id 供 slack_manage(action=upload_image) 直接高清上传。",
		Mode:        CapabilityModeCore,
		Risk:        CapabilityRiskLow,
		DataDomain:  "local_render",
		Mutates:     true,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"chart_type":      map[string]any{"type": "string", "enum": []string{"bar", "horizontal_bar", "line"}},
				"title":           map[string]any{"type": "string"},
				"subtitle":        map[string]any{"type": "string"},
				"footnote":        map[string]any{"type": "string"},
				"unit":            map[string]any{"type": "string"},
				"theme":           map[string]any{"type": "string", "enum": []string{"dark", "light"}},
				"categories":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": 30},
				"series":          map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
				"auto_sign_color": map[string]any{"type": "boolean"},
				"color_scheme":    map[string]any{"type": "string", "enum": []string{"cn", "us"}},
				"show_values":     map[string]any{"type": "boolean"},
				"width":           map[string]any{"type": "integer", "minimum": 480, "maximum": 1600},
				"height":          map[string]any{"type": "integer", "minimum": 320, "maximum": 1200},
			},
			"required": []string{"categories", "series"},
		},
	})
	registry.Register(Capability{
		Key:         "event.research_get",
		Name:        "查询事件研报",
		Description: "只读查询事件边缘引擎的聚类事件与深度核实研报详情。",
		Mode:        CapabilityModeCore,
		Risk:        CapabilityRiskLow,
		DataDomain:  "agent_internal",
		Reusable:    true,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"cluster_id": map[string]any{"type": "integer", "minimum": 1},
				"status":     map[string]any{"type": "string"},
				"limit":      map[string]any{"type": "integer", "minimum": 1, "maximum": 30},
			},
			"required": []string{},
		},
	})
	registry.Register(Capability{
		Key:         "event.watch_manage",
		Name:        "管理事件主动引擎",
		Description: "查看或调整事件边缘驱动主动研究助理的配置、三阶段模型、配额、必盯/屏蔽清单及手动复查。",
		Mode:        CapabilityModeCore,
		Risk:        CapabilityRiskLow,
		DataDomain:  "agent_internal",
		Mutates:     true,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":                      map[string]any{"type": "string", "enum": []string{"status", "list_events", "get_settings", "update_settings", "add_watchlist", "remove_watchlist", "add_blocklist", "remove_blocklist", "recheck"}},
				"enabled":                     map[string]any{"type": "boolean"},
				"mode":                        map[string]any{"type": "string", "enum": []string{"live", "shadow"}},
				"triage_threshold":            map[string]any{"type": "integer", "minimum": 0, "maximum": 100},
				"critical_threshold":          map[string]any{"type": "integer", "minimum": 0, "maximum": 100},
				"daily_research_limit":        map[string]any{"type": "integer", "minimum": 0, "maximum": 200, "description": "每日深度研究上限；非 owner 且使用 owner 共享 Key 时运行时强制不超过 5，仅自有 Key 与 owner 可调至 200。"},
				"daily_push_limit":            map[string]any{"type": "integer", "minimum": 0, "maximum": 100},
				"allow_critical_break_quiet":  map[string]any{"type": "boolean"},
				"allow_unverified_rumor_push": map[string]any{"type": "boolean"},
				"triage_model":                map[string]any{"type": "string"},
				"research_model":              map[string]any{"type": "string"},
				"verifier_model":              map[string]any{"type": "string"},
				"keywords":                    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"source_ids":                  map[string]any{"type": "array", "items": map[string]any{"type": "integer"}},
				"status":                      map[string]any{"type": "string"},
				"limit":                       map[string]any{"type": "integer", "minimum": 1, "maximum": 30},
				"cluster_id":                  map[string]any{"type": "integer", "minimum": 1},
			},
			"required": []string{"action"},
		},
	})
	return registry
}

func feedItemQueryInputSchema(requireSource bool) map[string]any {
	required := []string{}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"source_id": map[string]any{
				"type":        "integer",
				"description": "可选来源 ID；如果已知来源 ID，优先使用该字段。",
				"minimum":     1,
			},
			"source_name": map[string]any{
				"type":        "string",
				"description": "可选来源名称；按指定订阅源读取时必须填写。",
			},
			"query": map[string]any{
				"type":        "string",
				"description": "模型提取的条目过滤查询；为空时不按关键词过滤。",
			},
			"keyword": map[string]any{
				"type":        "string",
				"description": "query 的兼容字段；为空时忽略。",
			},
			"hours": map[string]any{
				"type":        "integer",
				"description": "回溯小时数，例如 24 或 72；与 time_hint 同时给出时取更严格的时间窗口。",
				"minimum":     1,
			},
			"category": map[string]any{
				"type":        "string",
				"description": "按订阅源分类标签过滤。",
			},
			"time_hint": map[string]any{
				"type":        "string",
				"description": "模型提取的时间范围提示，例如昨天、今天上午或本周；为空时不按时间过滤。",
			},
			"is_read": map[string]any{
				"type":        "boolean",
				"description": "可选已读状态过滤；不确定时不要填写。",
			},
			"limit": map[string]any{
				"type":        "integer",
				"description": "返回条目数量，最近资讯概览建议读取 12 至 20 条候选，再根据内容选择重要事件；最大 50。",
				"minimum":     1,
				"maximum":     50,
			},
			"offset": map[string]any{
				"type":        "integer",
				"description": "分页偏移量，默认为 0。",
				"minimum":     0,
			},
		},
		"required": required,
	}
}

func (r *CapabilityRegistry) Register(capability Capability) {
	if r == nil {
		return
	}
	key := strings.TrimSpace(capability.Key)
	if key == "" {
		return
	}
	if r.byKey == nil {
		r.byKey = map[string]Capability{}
	}
	capability.Key = key
	if capability.Version == 0 {
		capability.Version = 1
	}
	r.byKey[key] = capability
}

func (r *CapabilityRegistry) Get(key string) (Capability, bool) {
	if r == nil || r.byKey == nil {
		return Capability{}, false
	}
	capability, ok := r.byKey[strings.TrimSpace(key)]
	return capability, ok
}

func (r *CapabilityRegistry) List() []Capability {
	if r == nil || len(r.byKey) == 0 {
		return nil
	}
	capabilities := make([]Capability, 0, len(r.byKey))
	for _, capability := range r.byKey {
		capabilities = append(capabilities, capability)
	}
	sort.Slice(capabilities, func(i, j int) bool {
		return capabilities[i].Key < capabilities[j].Key
	})
	return capabilities
}

type PolicyEngine struct{}

func NewPolicyEngine() *PolicyEngine {
	return &PolicyEngine{}
}

type PolicyInput struct {
	Capability Capability
	UserID     int64
}

type PolicyResult struct {
	Decision PolicyDecision
	Reason   string
}

func (e *PolicyEngine) Decide(_ context.Context, input PolicyInput) PolicyResult {
	if input.UserID < 1 {
		return PolicyResult{Decision: PolicyDecisionForbidden, Reason: "missing authenticated user"}
	}
	if strings.TrimSpace(input.Capability.Key) == "" {
		return PolicyResult{Decision: PolicyDecisionForbidden, Reason: "capability is not registered"}
	}
	if input.Capability.createsXApproval() {
		return PolicyResult{Decision: PolicyDecisionAllow, Reason: "only creates a user approval request"}
	}
	// 非高风险且带 confirmed 参数的变更能力由工具自身执行二次确认校验；计划层允许先运行到确认检查点。
	// 高风险能力始终保留计划/对话框复核确认，避免后续订阅编辑等敏感操作绕过人工确认。
	if input.Capability.Risk != CapabilityRiskHigh &&
		(input.Capability.Mutates || input.Capability.Schedulable) &&
		capabilityUsesToolConfirmation(input.Capability) {
		return PolicyResult{Decision: PolicyDecisionAllow, Reason: "tool-level confirmation enforced"}
	}
	if input.Capability.Mutates {
		return PolicyResult{Decision: PolicyDecisionPrompt, Reason: "state-changing capability requires approval"}
	}
	if input.Capability.Schedulable {
		return PolicyResult{Decision: PolicyDecisionPrompt, Reason: "scheduled capability requires approval"}
	}
	if input.Capability.Risk == CapabilityRiskHigh {
		return PolicyResult{Decision: PolicyDecisionPrompt, Reason: "high risk capability requires approval"}
	}
	if input.Capability.ExternalAccess {
		return PolicyResult{Decision: PolicyDecisionAllow, Reason: "external read-only capability with bounded fetch policy"}
	}
	return PolicyResult{Decision: PolicyDecisionAllow, Reason: "read-only capability"}
}

// capabilityUsesToolConfirmation 根据 capability schema 判断工具是否自带 confirmed 确认参数。
// 该判断属于能力安全契约校验，不依据用户文本推断是否已经确认。
func capabilityUsesToolConfirmation(capability Capability) bool {
	properties, ok := capability.InputSchema["properties"].(map[string]any)
	if !ok {
		return false
	}
	_, ok = properties["confirmed"]
	return ok
}

func (capability Capability) createsXApproval() bool {
	return capability.Key == "x.follow_user" || capability.Key == "x.unfollow_user"
}
