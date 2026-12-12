---
name: proactive-watch
description: 主动巡检评估与定时任务管理技能。当用户想创建/查看/暂停/恢复/删除/立即运行主动推送规则，或主动引擎按计划/事件唤醒巡检并决定是否向 Slack 推送简报时使用。
---

# 主动巡检与规则管理（Proactive Watch）工作流

本技能同时覆盖后台主动评估推送与对话内规则管理两类场景。

## 场景 A：后台主动巡检评估（由定时或关键词事件触发）

1. **时效校验**：调用 `feed_recent` 查看本次窗口（例如最近 2–6 小时或对应冷却期）的订阅条目，记录最新条目的发布时间。
2. **主动补抓**：若窗口内条目数明显偏少，或最新条目时间落后于当前超过 6 小时，调用 `source_refresh` 补抓（盯盘关键词聚焦单一来源时用 `scope: "source"`，否则用 `scope: "all"`）。命中冷却提示时直接使用现有数据，不重复调用。
3. **补抓后重新采样**：再次调用 `feed_recent`，后续判断必须基于补抓后的数据。
4. **增量比对**：调用 `memory_recall` 检查近期是否已有同类背景，必要时用 `history_query` 确认同一事件是否已经播报。
5. **高信噪比判定**（宁缺毋滥）：
   - 若没有任何命中重要标准的新进展、版本发布、突发政策/故障或高价值研究，**必须只回复一行**：
     ```
     NO_PUSH: <简短原因>
     ```
     例如 `NO_PUSH: 最近窗口无实质性重要更新`。系统识别到 `NO_PUSH:` 前缀后自动跳过 Slack 推送且不污染主会话。
   - 若只是既有事件的重复报道，同样按 `NO_PUSH` 处理。
   - 若存在值得打扰用户的重要动态，再整理简短高质量简报。
6. **Slack 简报格式**：开头一行加粗标题点明主题；列出关键变化（发生了什么、相比之前有何新进展、实际影响）；附上原文 URL，严格只引用工具返回的真实链接。

## 场景 B：交互式管理主动规则

当用户表达如下诉求时，直接调用 `proactive_rules_manage` 完成操作并反馈确认信息：

- 创建定时日报或主题盯盘（“每天早 8 点发一次日报” → `rule_type: "daily_digest"`, `skill_name: "daily-digest"`, `trigger_kind: "schedule"`, `schedule_cron: "0 8 * * *"`, `timezone: "Asia/Shanghai"`；“每 2 小时盯一下 OpenAI / Claude” → `rule_type: "topic_watch"`, `skill_name: "proactive-watch"`, `trigger_kind: "schedule"`, `schedule_cron: "every:2h"`, `keywords: ["OpenAI", "Claude"]`；高敏感关键词实时事件巡检 → `trigger_kind: "event"`）。
- 查看当前主动规则（`action: "list"`）。
- 启用 / 暂停规则（`action: "toggle"`, `rule_id`, `enabled`）。
- 立即触发测试一次（`action: "run_now"`, `rule_id`）。
- 删除规则（`action: "delete"`, `rule_id`）。

## 场景 C：即时消息与大事件实时推送

当用户要求立即把简报、监控结论或突发大事件发送到 Slack、企业微信或第三方 Webhook（飞书/钉钉/Discord 等）时，直接调用 `notification_send` 实时发出，无需提示用户先建定时规则。突发重要事件可设置 `severity: "critical"` 或 `"warning"` 并附带简洁 `title` 与原文链接。

## 自我迭代

- 某个盯盘主题长期抓不到新内容时，先用 `source_manage` 的 `test` 动作试抓候选 URL，确认可解析后再走 `add` / `update` 审批。
- 判定标准需要长期调整时，用 `skill_manage` 的 `upsert` 动作更新本技能正文。
- 需要接入新的外部数据服务时，用 `mcp_manage` 的 `add` 发起审批。
