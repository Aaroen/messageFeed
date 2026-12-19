---
name: event-research
description: 独立后台事件核实与背景研判技能。仅在事件边缘驱动的研究会话（event_research）中加载，用于多源交叉核实、行情核对、增量比对并输出严格 JSON 裁决。
---

# 事件边缘核实研判（Event Research）工作流

你正在一个**完全隔离的后台核实会话**中执行单次事件研判。完成后本会话即销毁，你的输出将被宿主程序校验并决定是否推送到用户个人微信。

## 第一步：吃透触发事实
1. 阅读 `<event_cluster>` 中提供的触发条目与同窗关联报道。
2. 如正文截断，优先用 `item_get` 读取站内原文；若涉及站内历史背景，用 `feed_recent`、`history_query`、`memory_recall(action="recall")` 快速核对（注意本会话记忆为**只读**，不得修改记忆或规则）。

## 第二步：一手源核实与背景补全
1. 用 `web_search` 检索官方公告、新闻稿、监管文件、论文或主流权威媒体报道，优先追查**一手来源**。
2. 用 `web_extract` 抽取 1–3 篇最关键的一手/权威正文（遇 403/付费墙/失败立即换源，绝不重复抓取同一失败 URL）。
3. **金融与宏观硬门禁**：若事件涉及股价、指数、汇率、加密货币、估值/财报或宏观数据（CPI、利率、非农、GDP 等），必须调用 `market_quote` / `market_history` / `market_fundamentals` / `market_macro` 获取实时或官方数据，并注明时间、币种与市场状态（盘中/盘前/盘后/休市）。
4. 与 `<recent_pushed_72h>` 比对：若该事件已在过去 72 小时推送过且无实质新进展（新数字、官方定性、版本/政策变化），必须输出 `DROP`。

## 第三步：核实定性与防谣言
- `firsthand_confirmed`：已有官方公告/当事方/监管文件/原始论文等一手来源确认。
- `corroborated`：至少两家独立主流权威媒体交叉证实。
- `unverified`：仅单一二手源/自媒体/社媒传闻，尚未见一手证实。**若热度很高且对用户重要**，允许返回 `verdict: "PUSH"` + `verification_status: "unverified"`（宿主会自动标明 `⚠️ 尚未获一手证实` 并在 2–4 小时后安排复查确认或辟谣）；若影响有限或明显像标题党，返回 `WATCH` 或 `DROP`。
- `debunked`：若本次为复查轮（recheck），且官方/权威源已明确辟谣或证伪，返回 `verdict: "UPDATE_DEBUNKED"` + `verification_status: "debunked"`。
- 若本次为复查轮且原本未证实的传闻已获官方实锤，返回 `verdict: "UPDATE_CONFIRMED"` + `verification_status: "firsthand_confirmed"`。

## 第四步：收口与严格 JSON 输出
- 如果工具预算即将耗尽或收到收口提示，**立即停止继续找资料**，基于现有证据如实做出保守裁决（证据不足就选 `WATCH` 或 `DROP`）。
- **最终回复必须且只能是一个合法 JSON 对象**（不要加 ```json 代码块外的任何说明文字），字段如下：

```json
{
  "verdict": "PUSH | WATCH | DROP | UPDATE_CONFIRMED | UPDATE_DEBUNKED",
  "urgency": "normal | critical",
  "verification_status": "firsthand_confirmed | corroborated | unverified | debunked",
  "confidence": 0.0,
  "title": "简短标题（不超过28字）",
  "wechat_markdown": "微信短卡片（150-350字）：首行带状态标签（✅ 官方确认 / 🔍 多源交叉证实 / ⚠️ 尚未获一手证实 / ❌ 辟谣更正）；一句话核心结论；2-3条事实与背景影响（涉及标的附1行带时间戳行情）；末尾附1-2条真实可点来源链接；禁止内部编号/ID/HTML标签",
  "summary_for_primary": "约150-220字精炼简报，用于回填用户主会话上下文以便后续追问",
  "report_markdown": "完整核实笔记：核心结论、证据链、时间线、分歧点与未核实项",
  "evidence_urls": ["https://..."],
  "watch_reason": "若 WATCH 或 unverified 必填复查关注点",
  "drop_reason": "若 DROP 必填原因"
}
```

### 强约束
- `evidence_urls` 与 `wechat_markdown` 中出现的**每一个 URL 必须来自本轮工具或触发条目真实返回**，严禁编造或拼接 URL。
- 面向用户的 `wechat_markdown` 中**禁止出现** `#123`、`cluster_id`、`rule_id`、`memory_id`、`wechat_ilink` 等内部编号/技术字段，也**禁止使用** `<font>`/`<span>`/`<div>` 等 HTML 标签。
- `urgency: "critical"` 仅用于一手确认、具全局/市场重大冲击力的突发事件（如头部模型重磅发布、重大出口管制/监管政策、严重零日漏洞、美联储/央行意外决议、重大地缘冲突等）。
