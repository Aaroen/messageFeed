# messageFeed 多用户隔离架构设计与实施计划

## 1. 基线与审计范围

审计基线为 `b1d67b8`（`git rev-parse HEAD` 为 `b1d67b87287c7bf55d9dd66b5013eafb14b519c4`）。审计范围覆盖 Go 后端（`internal/`、`cmd/`、`migrations/`）、`agent-engine` 侧车（`agent-engine/src/`）、`web` 前端（`web/src/`）以及部署脚本（`deploy/us/deploy.sh`、`deploy/us/agent-probe.sh`）。

审计时工作区存在 5 个仅权限位变化的文件（`deploy/bin/messageFeed-make`、`deploy/bin/messageFeed-start`、`deploy/bin/messageFeed-status`、`deploy/us/agent-probe.sh`、`deploy/us/deploy.sh`，`100755` 变为 `100644`，无文本差异）。本计划要求恢复其可执行权限位，且该恢复属于独立提交，不混入业务改动。

## 2. 核心设计原则

本次重构采用轻量内聚演进路线，不引入新的服务边界、不引入新的外部依赖、不新增数据库表（Phase 3 除外）。四项原则如下。

1. **Typed Policy（类型化策略）**：租户归属与能力边界在 Go 服务层以显式策略结构表达，并通过 `AgentPiTurnRequest` 的 `capabilities` 字段以协议形式下发到侧车。侧车只执行策略，不自行推断用户身份。
2. **协议级侧车能力契约**：侧车能力（技能写入、MCP 白名单）由 Go 侧按请求下发。侧车在请求缺失 `capabilities` 字段时保持旧行为，使 Go 与侧车的发布顺序解耦；字段存在时严格执行白名单。
3. **后台查询侧 `active` 守卫**：停用用户的隔离通过所有后台查询追加 `users.status = 'active'` 条件实现，不改写业务数据行，从而保持 `RestoreUser` 的语义完整。
4. **前端纯内存与多标签清场**：私有内容缓存从 `localStorage` 收敛到内存；登出通过统一 store 重置、跨标签广播与页面替换完成清场，`Clear-Site-Data` 仅作为补充响应头。

社区对标依据：多租户 SaaS 的通行做法是在数据访问层统一施加租户与状态过滤（查询侧守卫），并把跨进程能力边界以显式契约（请求字段）传递；浏览器侧则把私有内容排除在持久化存储之外，登出清场以应用层状态重置为主、响应头为辅，原因是 `Clear-Site-Data` 作用于整个 origin 且浏览器支持不一致。本方案与上述实践保持一致。

## 3. 十项问题的最终收敛设计

### 3.1 #1 全局 `skill_manage` 写入隔离（P0）

现状核实：`agent-engine/src/session.ts:556-557` 在 `runtimeOpts.skillsWriteDir && !req.proactive && !isResearchTurn` 条件下为所有交互式会话注入 `createSkillManageTool`，写入目录由 `agent-engine/src/server.ts:94` 从 `AGENT_PI_SKILLS_DIR` 解析得到全局路径。`agent-engine/src/tools.ts:547` 把 `skill_manage` 归入可透传工具名，构成第二条注入路径。技能目录通过 `agent-engine/src/session.ts:303-310` 的 `<available_skills>` 注入到所有会话的系统提示中，因此任一普通用户写入的技能会进入所有用户的提示词。

最终方案：

- `AgentPiTurnRequest`（`internal/service/agent_pi_client.go:224-246`）新增 `Capabilities *AgentPiTurnCapabilities`，字段包含 `skills.allowWrite`（布尔）、`skills.readDirs`（字符串数组）。侧车同步新增请求类型字段。
- Go 侧按 `isOwner(ctx, userID)`（`internal/service/agent_pi_tools.go:194-207`）填充：owner 为 `allowWrite: true`，普通用户为 `allowWrite: false`。
- 侧车在 `session.ts:556` 与 `tools.ts:547` 两处同时限制：`allowWrite` 为假时既不注入 `skill_manage` 工具，也不允许该工具名通过透传白名单。
- 本轮不建立 `users/<userId>/` 私有技能目录。仓库当前不存在该目录约定，技能发现路径为固定目录（`agent-engine/src/resources.ts`），引入按用户目录需要新增目录布局与按用户的资源发现逻辑，成本与收益不匹配，列入 Phase 3 评估。
- 兼容约定：请求中 `capabilities` 为 `null` 或缺省时，侧车保持旧行为（注入 `skill_manage`），用于 Go 先发布、侧车后发布的过渡窗口。

### 3.2 #2 全局 `mcp.json` 隔离（P0）

现状核实：`agent-engine/src/session.ts:513-519` 对每个轮次调用 `loadMcpConfigSummary`，`session.ts:573-574` 依据摘要启用 `createMcpExtension()`。`agent-engine/src/mcp.ts:30-84` 加载 `AGENT_PI_MCP_CONFIG_PATH` 指向的全局配置，且在 `mcp.ts:69-73` 把该文件复制到 `agentDir/mcp.json`（pi-coding-agent 的 MCP 扩展实际读取复制后的文件）。Go 侧仅在 `internal/service/agent_pi_tools.go:205-207` 对 `mcp_manage` 工具名做 owner 限制，未约束侧车加载的服务器集合。

最终方案：

- `mcp.json` 的每个服务器条目支持 `scope: "owner_only" | "shared_readonly"`，缺省按 `owner_only` 处理（fail-closed）。
- Go 侧下发 `capabilities.mcp.allowedServers`：owner 传 `["*"]`，普通用户仅传 `shared_readonly` 条目名列表（当前为空数组）。
- 侧车在 `agent-engine/src/mcp.ts` 中先按 `allowedServers` 过滤，再执行复制到 `agentDir/mcp.json`。过滤结果为空时完全不启用 `createMcpExtension()`，并跳过复制，避免全局共享的 `agentDir/mcp.json` 被并发轮次互相覆盖。
- `agentDir` 当前取自 `AGENT_PI_STATE_DIR` 或 `<sessionsDir>/.agent-state`（`agent-engine/src/server.ts:435`）。同一 `agentDir/mcp.json` 被所有会话共享，因此过滤必须在复制之前完成；若未来需要按会话隔离 MCP 配置，改为在会话目录下生成独立配置文件。
- 兼容约定：请求缺失 `capabilities` 时侧车按旧行为加载全部服务器；字段存在时严格按白名单过滤。
- 核实补充：`internal/service/agent_firecrawl_mcp.go` 仅封装公开网页搜索工具 `firecrawl_search`，不涉及私有租户配置，本轮不纳入隔离范围。

### 3.3 #3 外发通知通道隔离（P0）

现状核实：存在四个外发出口。`internal/service/agent_pi_notification_tool.go` 的目标解析在 148-190 行（含 `s.slackDefaultChannel` 回退与 `slackChannelResolver` 回退），微信到 Slack 的回落判定在 256-270 行。`internal/service/agent_proactive_service.go` 的推送路径在 549-655 行，失败告警路径在 625-655 行。`internal/service/notification_worker_service.go` 的作业处理在 155-221 行，Slack 频道在 158-161 行回退 `slackDefaultChannel`，微信到 Slack 的回落判定在 210 行。`internal/service/agent_schedule_eval_service.go:306-355` 的 `reportScheduledTask` 在 309 行回退 `s.slackDefaultChannel`，企业微信分支直接使用任务中的 `TargetRef`。`shouldFallbackWeChatToSlack` 定义于 `internal/service/wechat_settings.go:42`。

最终方案：在服务层建立统一的租户通知路由校验，覆盖上述四个出口。

- owner（`isOwner(userID)` 为真）保留现有全部行为：允许 `shouldFallbackWeChatToSlack` 回落、允许使用 `s.slackDefaultChannel` 与 `slackChannelResolver`。该保护点是当前线上 owner 通知链路（个人微信令牌失效时回落 Slack）的依赖项，不得移除。
- 普通用户禁止回退到全局 Slack。Slack 外发前校验目标归属：目标来自当前用户已绑定账号或当前用户规则显式配置的 `target_channel`，否则拒绝并返回明确失败原因。
- `wechat_work` 与 `wechat_ilink` 强制校验 `target` 归属当前用户的活跃绑定账号（查询 `external_accounts` 中 `user_id` 匹配且 `binding_status = active` 的记录）。校验不通过时直接失败，不回落到其他通道。
- 投递失败复用现有 `notification_jobs` 与 `notification_deliveries` 表（migration `000011_add_notification_jobs_deliveries.up.sql`）记录状态与错误，不新增表。站内告警复用现有审计与通知历史路径。
- 核实补充：`agent_conversation_wechat_final_report_delivery.go` 与 `agent_conversation_wechat_progress_delivery.go` 的 `toUser` 均来自入站回调校验后的 `ExternalUserID`，在 #7 复合键改造完成后闭环，本轮无需额外改动。

Slack 配置交付说明：

- 所有登录用户通过 `/api/v1/settings/slack`（GET/PUT/DELETE）与 `/api/v1/settings/slack/test`（POST）自助管理各自的 Bot Token、App Token、默认频道、启用开关、连接测试与删除/重置；凭据使用 `SLACK_CONFIG_SECRET` 加密保存，接口与前端页面只返回掩码，永不返回明文。owner 在未保存个人配置时可回退环境变量配置。
- 设置页 `/settings/notifications/slack` 对所有登录用户展示连接配置与 OAuth Scope 清单；Slack 成员绑定面板（`external_accounts` 与管理员绑定接口）仅对 owner 可见并可操作。
- Slack App OAuth Scope 清单：Bot Token Scopes 为 `files:read`、`files:write`、`chat:write`、`im:history`、`app_mentions:read`、`channels:read`、`channels:history`、`reactions:write`；App-Level Token Scope 为 `connections:write`。修改权限后必须在 Slack App 管理后台点击 Reinstall to Workspace 重新安装到工作区才能生效。

### 3.4 #4 共享 Owner Key 白名单与配额收紧（P1）

现状核实：`internal/service/agent_llm_call_context.go` 的 `ResolveDirectConfigForModel`（255-320 行）存在两个越权分支。中段分支（约 296-308 行）在用户自有配置未命中时遍历 owner 模型目录并返回任意已启用模型；尾部分支（约 311-320 行）在 `ResolveDirectConfig` 之后直接覆盖 `baseCfg.Model = selector`，不做白名单校验。`internal/service/agent_event_watch_service.go:346-348` 将 `daily_research_limit` 限制在 0 至 200，`364-366` 将 `hard_tool_calls` 上限设为 80，默认值见 `internal/domain/agent_event_watch.go:86-92`（25 与 20），JSON schema 上限见 `internal/agent/runtime.go:783`。研究上限的判定点在 `agent_event_watch_service.go:880` 与 `928`。

最终方案：

- 在 `ResolveDirectConfigForModel` 的两个分支统一施加共享白名单校验：非 owner 且最终配置来自 owner 回退时，仅允许白名单内的模型；未配置白名单时仅允许 owner 的默认模型。白名单来源为 owner 侧配置项（本轮读取现有配置结构，不新增表）。
- 同步更新 `internal/service/agent_llm_owner_fallback_test.go` 与 `internal/service/agent_llm_models_test.go` 的断言。
- 事件 watch 配额：在 `agent_event_watch_service.go:880` 与 `928` 的执行处判断当前用户是否走 owner 共享 Key（依据 `ResolveDirectConfig` 返回的配置归属），若是则运行时强限 `daily_research_limit <= 5`、`hard_tool_calls <= 15`；BYOK 用户与 owner 保留原上限。该判定放在执行处而非写入处，因为写入设置时无法得知用户当前走自有 Key 还是共享 Key。
- 同步收紧 `internal/agent/runtime.go:783` 的 schema 描述与上限，避免工具参数校验通过后被静默截断。
- `llm_usage_ledger` 独立表后置到 Phase 3。`agent_runs` 与 turn 记录已保存 usage 摘要与分步 usage，Phase 3 之前可基于现有数据统计每日共享额度。

### 3.5 #5 停用用户后台任务隔离（P1）

现状核实：`internal/repository/auth_repository.go:302-338` 的 `DeactivateUser` 仅更新 `users.status = 'deleted'`、写入 `deleted_at` 并撤销 `user_sessions`，不做业务级联。`RestoreUser`（同文件 340 行起）可将 `status` 恢复为 `active`。后台查询缺少用户状态过滤的入口包括：`internal/repository/source_repository.go:104-126` 的 `ListDueForFetch`、`internal/repository/agent_proactive_repository.go:110,134` 的两个规则查询、`internal/repository/agent_event_watch_repository.go:274-304` 的 `ClaimNextPendingEventCluster`、`internal/repository/agent_repository.go:375-395` 的 `ListPrimaryAgentSessions`，以及 `source_fetch_jobs` 抢占、`agent_turns` 队列抢占（`agent_repository.go:634` 附近）、`notification_jobs` 抢占、scheduled task worker、embedding worker（按 `scope_json->>'user_id'` 过滤）与 maintenance worker。

最终方案：

- 不在 `DeactivateUser` 中改写业务数据行。级联冻结写入数据行后，`RestoreUser` 无法区分“用户主动停用”与“账号被删除冻结”，因此判定统一放在查询侧。
- 上述全部后台查询追加 `JOIN users u ON u.id = <表>.user_id AND u.status = 'active'` 条件。
- 微信相关路径已有 `ensureUserActive` 校验（`internal/service/wechat_settings.go`），本轮保持不变。

### 3.6 #6 前端 SPA 多用户隔离（P1）

现状核实：`web/src/stores/feedListCache.ts:5,48-85` 把截断后的 `content_html`（上限 32768 字符）与 `content_text`（上限 16384 字符）写入无命名空间的 `localStorage['mf-feed-list-cache-v1']`。登出入口为 `web/src/api/auth.ts:170-174` 与 `web/src/components/settings/SettingsAccountProfileSection.vue:82-92`，后者使用 `window.location.assign('/auth/login')`。其他持久化点包括 `sessionStorage['messagefeed-reader-session-v1']`（`web/src/composables/useAppReaderSession.ts:16`、`web/src/composables/useReaderSession.ts:88-122`）以及 `localStorage` 中的 `mf-assistant-selected-model`、`mf-assistant-web-search-mode`（`web/src/stores/assistant.ts:20,41,246,253`）、`feedViewModeStorageKey`（`web/src/router/index.ts:22,27,41,46`）、`sourceTimelinePreloadStorageKey`（`web/src/composables/useReaderSettingsSync.ts:10,14`）、`themeStorageKey`（`web/src/composables/useThemeState.ts:21-39`）。

最终方案：

- `feedListCache.ts` 改为纯内存实现，移除 `readPersistedEntries` 与 `writePersistedEntries`，状态初始化改为空对象。同步更新 `web/src/stores/feedListCache.test.ts:44` 的持久化断言。
- 登出统一调用 `resetAllUserStores()`，清理 `sessionStorage['messagefeed-reader-session-v1']` 与用户级 `localStorage` 键（`mf-assistant-selected-model`、`mf-assistant-web-search-mode`、`feedViewModeStorageKey`、`sourceTimelinePreloadStorageKey`），保留 `themeStorageKey`。
- 通过 `BroadcastChannel('mf:auth:session')` 广播登出事件，其他标签页收到后执行同样的 store 重置并跳转登录页。
- 跳转使用 `window.location.replace('/auth/login')`，并监听 `pageshow` 事件检查 `event.persisted`（bfcache 恢复时重新拉取鉴权状态）。
- 后端 `/api/v1/auth/logout` 附加 `Clear-Site-Data: "cache"`。不使用 `"storage"`，原因是该指令作用于整个 origin，会清除跨标签页的主题偏好，且在 Safari 上支持不完整。
- 多标签与 bfcache 清场承担主要作用，响应头作为补充手段。

### 3.7 #7 微信并发复合键与绑定冲突（P2）

现状核实：`internal/service/agent_conversation_wechat.go` 的 `wechatPending` 与投递状态以裸 `extID` 为键（157、172、266、391、394 行及 464-553 行的辅助函数），map 声明位于 `internal/service/agent_main.go:47-49`。吞掉绑定错误的位置有三处：`internal/service/wechat_settings.go:720`、`896`、`1294`。`internal/repository/auth_repository.go:567-594` 的 `BindExternalAccount` 对非 Slack 路径使用 `ON CONFLICT (provider, corp_id, agent_id, external_user_id) DO UPDATE SET user_id`，同一 `extID` 被第二个用户绑定时会静默改绑；Slack 路径因 `conflict.Where` 限制为同一 `user_id` 才会抛出 `ErrConflict`。

最终方案：

- `wechatPending`、`wechatPendingGeneration`、`wechatSuperseded` 等 map 的键改为 `userID:extID` 复合键，相关辅助函数（464-553 行）同步修改签名。
- `wechat_settings.go:720,896,1294` 三处 `BindWeChatILinkAccount` 调用的错误不再丢弃，向上返回并记录。
- `BindExternalAccount` 对跨用户抢绑返回 `ErrConflict`（HTTP 409）。Slack 与微信两条绑定路径统一该策略，需要单独排查线上已存在的跨用户改绑历史数据。
- 并发竞态测试：同 `extID` 两个用户同时绑定、同用户两个 `extID` 同时入站、绑定失败时 `wechat_settings` 与 `external_accounts` 状态一致性。

### 3.8 #8 路由与回放校验（P2）

现状核实：`internal/handler/router.go:86` 将 `GET /api/runtime/node` 挂载在 `requireAuth` 之下，`runtimeNodeHandler`（`router.go:248-252`）返回 `NodeInfo` 全部字段（`internal/runtime/node.go:8-34`，含 `node_id`、`deployment_mode`、`app_role`、`public_base_url`、`bind_addr`、`trusted_proxy_cidrs`、`started_at`）。管理类路由的 owner 校验分散在 handler 层：`internal/handler/admin_config_handler.go:36,52`、`internal/handler/slack_settings_handler.go:20`、`internal/handler/wechat_settings_handler.go:22`。`internal/service/agent_session_progress.go` 的 `ExecuteCallbackReplay` 在 77 行与 105 行直接信任 `input.Approved`，当前只写审计日志并返回状态文本，未加载 `plan_id` 对应的计划。

最终方案：

- `/api/runtime/node` 增加 `requireOwnerRole` 校验。
- `ExecuteCallbackReplay` 校验 `plan_id` 归属当前用户，并依据服务端记录的审批状态决定执行门状态，拒绝未校验的跨用户回放请求。审批状态机的完整改造（关联审批表、幂等校验）在 Phase 2 内实现最小版本。
- `ownerGroup` 路由分组重构列为 Phase 3 的一致性改造；Phase 2 保持 handler 层校验，避免两套判定并存产生漂移。

### 3.9 #9 会话维护公平分页与 RSS 缓存键收敛（P2）

现状核实：`internal/repository/agent_repository.go:375-395` 的 `ListPrimaryAgentSessions` 无 `user_id` 过滤、按 `last_active_at DESC` 排序、默认 `limit = 20`（`internal/service/agent_maintenance.go:270-275`），由单个 worker 每 10 分钟执行（`internal/bootstrap/workers.go:116`），多节点无分布式锁。`internal/fetcher/feed_fetcher.go` 已具备 `singleflight`（25 行、120-155 行）、内存结果缓存、`ETag` / `Last-Modified` 条件请求（173-201 行）与包含 ETag 的缓存键（271 行）。`internal/domain/source.go` 的 `Source` 结构没有自定义 Header 或鉴权字段，不存在需要跳过的带鉴权源。

最终方案：

- `ListPrimaryAgentSessions` 与 `agent_maintenance.go` 改为分页遍历，移除固定 `Limit(20)` 造成的饥饿，按活跃时间对活跃用户全量遍历，每批处理完成后再进入下一批。
- `feed_fetcher.go` 的缓存键收敛到 `normalizedURL` 维度，同一 URL 的多个用户 source 共享 `singleflight` 结果与条件缓存；各 source 的 ETag 与 Last-Modified 在写回时分别更新。`cloneFeedFetchResultForSource`（271 行之后）已按 `sourceID` 重写条目归属，保持该行为。

### 3.10 #10 残留清理与部署防护（P3 及运维项）

现状核实：`internal/service/agent_main.go:17` 定义 `defaultAgentOwnerUserID = 1`，仅被写入 `ownerID` 字段（`agent_main.go:324`），该字段在仓库中没有读取点。`internal/handler/user_context.go:26-46` 与 `76-91` 在 `authService == nil` 时回退 `defaultSingleUserID`。旧表 `wechat_settings` 与 `wechat_contacts` 仍被 `internal/service/wechat_settings.go` 通过 `GetWeChatContact`、`UpsertWeChatContact`、`DeleteWeChatContact`、`SaveWeChatUserSettings` 读写。

最终方案：

- 移除未读取的 `defaultAgentOwnerUserID` 与 `ownerID` 字段（Phase 2）。
- `authService == nil` 的静默回退改为显式 fail-closed（Phase 3），需要先确认本地与测试环境是否存在无 auth 的运行方式。
- 旧表清理列入 Phase 3，前置条件是完成 `wechat_settings` 与 `wechat_contacts` 的读写路径迁移。

### 3.11 Keenable 多用户独立配置与调用隔离

Keenable 集成按用户隔离配置、密钥、限流、配额、后台任务和 Agent 工具，迁移 `000065_expand_keenable_user_settings` 新增 `keenable_user_settings`、`keenable_daily_usage` 与 `items.keenable_enriched_at`，并在两张新表上启用与既有租户表一致的 `tenant_isolation` 行级安全策略。

- **每用户独立加密配置**：`keenable_user_settings` 以 `user_id` 为主键；API Key 复用现有 AES-256-GCM 配置加密实现并采用 `keenable` 命名空间，密钥来源与 LLM 配置一致（`LLM_CONFIG_SECRET`、`AUTH_OWNER_PASSWORD`、`LLM_API_KEY`），不新增强制全局环境变量。缺少加密密钥时 `can_save=false`，服务正常启动且功能自动禁用。接口只返回 `api_key_hint`、`configured` / `has_api_key`，永不返回明文；设置路由只使用当前登录 `user_id`，所有用户均可见并可管理自己的配置。
- **每用户独立限流与每日配额**：应用层为每个用户维护独立令牌桶（`rps_limit` 限制在 1-5 RPS），`keenable_daily_usage` 以 `(user_id, usage_date)` 为主键在事务中原子检查并递增总调用、搜索、抓取、正文补全、主动发现与 Agent 调用计数；正文补全同时受 `enrichment_daily_limit` 约束。单用户超限、退避或 402/余额为 0 时仅停止该用户，不阻塞其他用户。
- **退避与失败隔离**：`credits_remaining <= 0` 或 402 立即拒绝该用户后续调用；429 解析 `Retry-After`，5xx、网络、401/403 记录脱敏 `last_error` 并写入指数退避 `backoff_until` 与 `consecutive_failures`；用户更新新 API Key 时重置退避和错误状态；错误信息与工具结果不泄漏 API Key。
- **后台 Worker 隔离**：`SourceWorker` 下注册正文补全 Worker（每 3 分钟、90 秒超时、任务锁 `keenable_enrichment`）与主动发现 Worker（每 5 分钟、120 秒超时、任务锁 `keenable_discovery`）。用户查询均要求 `users.status = 'active'` 且按 `user_id` 过滤；正文补全仅处理该用户自有 `sources` 下的近期短正文条目并回写 `content_snippet` 与 `keenable_enriched_at`，非法或命中 SSRF 的 URL 直接标记跳过；主动发现默认关闭，按用户懒创建内部虚拟来源 `keenable://discovery`（不进入 RSS 抓取），搜索结果经 `UpsertMany` 去重后写入该用户条目与 `item_events`。
- **Agent 工具隔离**：`keenable.search` / `keenable.fetch` 能力与 `keenable_search` / `keenable_fetch` Pi 工具严格使用当前会话 `user_id` 和 `KeenableCallSourceAgent` 调用 Keenable 服务，返回内容与结构化数据保留原始 URL、`truncated` 与 `credits_remaining`；在允许联网搜索的交互式、主动规则与只读研究会话中暴露，未配置、超限或不可用时返回友好提示并回退 `web_search` / `web_extract`。
- **SSRF 与出站约束**：Keenable 客户端的 `/v1/fetch` 在发送前对每个 URL 复用 `fetcher.ValidatePublicURL` 校验 scheme、主机及 DNS 解析出的全部地址，拦截私网、回环、链路本地和保留地址；默认 Transport 使用安全拨号器，响应体读取上限 8MB，外部请求不携带任何用户私有上下文。

## 4. 远端侧车路径核查结论

只读 SSH 检查 `gcp-us`（仅读取路径变量与目录结构，未读取任何密钥或连接串）：

服务配置来源：`/etc/systemd/system/messagefeed-agent-pi.service` 的 `EnvironmentFile=/etc/messagefeed/agent-pi.env`，`WorkingDirectory=/opt/messagefeed-agent-pi`，`ReadWritePaths` 包含 `/data/messagefeed/pi-sessions`、`/data/messagefeed/pi-extensions`、`/data/messagefeed/pi-skills`、`/data/messagefeed/pi-mcp`。

`/etc/messagefeed/agent-pi.env` 中的路径类变量：

| 变量名 | 值 |
| --- | --- |
| `AGENT_PI_PORT` | `60010` |
| `AGENT_PI_SESSIONS_DIR` | `/data/messagefeed/pi-sessions` |
| `AGENT_PI_SKILLS_DIR` | `/data/messagefeed/pi-skills` |
| `AGENT_PI_EXTENSIONS_DIR` | `/data/messagefeed/pi-extensions` |
| `AGENT_PI_MCP_CONFIG_PATH` | `/data/messagefeed/pi-mcp/mcp.json` |
| `AGENT_PI_IDLE_EXIT_MS` | `0` |
| `AGENT_PI_EXTENSIONS_ENABLED` | `true` |
| `AGENT_PI_MCP_ENABLED` | `true` |

`AGENT_PI_STATE_DIR` 未设置，按 `agent-engine/src/server.ts:435` 的逻辑默认取 `<AGENT_PI_SESSIONS_DIR>/.agent-state`，即 `/data/messagefeed/pi-sessions/.agent-state`，该目录当前仅包含 `auth.json`。

目录现状：

- `/opt/messagefeed-agent-pi` 为仓库镜像目录，包含 `src`、`skills`（4 个随仓库发布的技能目录：`daily-digest`、`event-research`、`intel-triage`、`proactive-watch`）、`extensions`、`node_modules`、`bun.lock`、`package.json`、`mcp.example.json`。
- `/data/messagefeed/pi-skills` 为运行期可写目录，当前包含 `.history` 与 `daily-digest`，即 owner 通过 `skill_manage` 创建的技能落在该目录。
- `/data/messagefeed/pi-mcp` 当前为空，线上尚未配置 MCP 服务器。
- `/data/messagefeed/pi-extensions` 当前为空。
- `/data/messagefeed/pi-sessions` 当前包含 7 个会话条目。

核查结论：当前配置下运行期可变数据（技能、MCP 配置、会话、状态文件）全部位于 `/data/messagefeed/*`，不在 `deploy/us/deploy.sh` 第 5 步 `rsync --delete` 的目标目录 `/opt/messagefeed-agent-pi` 之内，因此当前发布流程不会删除 owner 的运行期技能与 `mcp.json`。风险存在于环境变量缺失时的默认行为：若 `AGENT_PI_SKILLS_DIR` 或 `AGENT_PI_MCP_CONFIG_PATH` 被清空，`agent-engine/src/server.ts:94` 与 `agent-engine/src/mcp.ts:45` 会回退到 `/opt/messagefeed-agent-pi/skills` 与 `/opt/messagefeed-agent-pi/skills/mcp.json` 或 `agentDir/mcp.json`，这些路径在 `rsync --delete` 范围内。

`deploy/us/deploy.sh` 防护要点：

- 第 5 步 `rsync -az --delete --exclude node_modules` 增加显式排除项：`skills/.history`、`mcp.json`、`.agent-state`、`sessions`、`auth.json`、`*.prev`，防止环境变量回退时误删运行期数据。
- 恢复 `deploy/bin/messageFeed-make`、`deploy/bin/messageFeed-start`、`deploy/bin/messageFeed-status`、`deploy/us/agent-probe.sh`、`deploy/us/deploy.sh` 五个文件的 `100755` 权限位，该恢复单独提交。
- 第 5 步 `bun install` 与 `systemctl restart` 之间增加侧车健康检查，失败时不视为部署成功。

## 5. 分阶段实施计划

### Phase 1 安全止血

目标：消除 P0 与 P1 的跨租户越权与数据残留，改动集中在判定点与查询条件，不改变数据模型。

- #1 技能写入隔离（Go 侧下发 `capabilities.skills`，侧车两处限制，缺省兼容）。
- #2 MCP 白名单隔离（`mcp.json` 的 `scope` 字段、`capabilities.mcp.allowedServers`、过滤先于复制、空列表跳过扩展）。
- #3 四个通知出口的租户校验与 owner 回落保留。
- #4 共享 Key 白名单覆盖两个分支，研究上限在执行处收紧，schema 同步收紧。
- #5 全部后台查询追加 `active` 守卫。
- #6 前端 `feedListCache` 纯内存化、登出清场、跨标签广播、`pageshow` 检查、`Clear-Site-Data: "cache"`。
- #7 复合键与三处绑定错误上报，`BindExternalAccount` 冲突返回 409。
- #8 `/api/runtime/node` 增加 owner 校验。
- #10 `deploy.sh` 排除项与权限位恢复。

### Phase 2 架构收口与自动化回归测试矩阵

目标：补齐一致性改造与可回归的安全测试。

- #8 的 `ExecuteCallbackReplay` 归属校验与最小审批状态机。
- #9 的 `ListPrimaryAgentSessions` 分页遍历与 `feed_fetcher.go` 缓存键收敛。
- #10 的 `defaultAgentOwnerUserID` 与 `ownerID` 清理。
- 回归测试矩阵（Go 单测 + 侧车 bun 测试 + 前端 vitest）：

| 编号 | 场景 | 验证点 |
| --- | --- | --- |
| T1 | 普通用户会话调用 `skill_manage` | 工具不在工具列表；直接请求工具名被拒绝；`AGENT_PI_SKILLS_DIR` 无新增文件 |
| T2 | owner 会话调用 `skill_manage` | 行为与现状一致，写入 `/data/messagefeed/pi-skills` |
| T3 | 请求缺失 `capabilities` | 侧车按旧行为注入工具与加载 MCP |
| T4 | 普通用户轮次与 owner 轮次并发 | `agentDir/mcp.json` 不被互相覆盖；普通用户不加载任何 owner_only 服务器 |
| T5 | 普通用户规则目标为 Slack 默认频道 | 拒绝外发，`notification_deliveries` 记录失败 |
| T6 | owner 微信失效触发回落 | owner 仍回落到 Slack，行为与现状一致 |
| T7 | 普通用户 `notification_send` 目标为他人微信 `extID` | 校验失败，不投递 |
| T8 | 非 owner 通过 `ResolveDirectConfigForModel` 选择白名单外模型 | 返回 `ErrInvalidInput`；owner 默认模型可选 |
| T9 | 非 owner 走共享 Key 设置 `daily_research_limit = 200` | 执行处强限为 5；BYOK 用户保留原上限 |
| T10 | 停用用户触发后台 worker | `ListDueForFetch`、规则查询、`ClaimNextPendingEventCluster`、`ListPrimaryAgentSessions`、队列抢占均不返回该用户数据 |
| T11 | 用户登出后另一标签页 | store 重置、跳转登录页、`localStorage` 无私有内容、`sessionStorage` 已清理 |
| T12 | 同 `extID` 两用户并发绑定 | 一方成功，另一方返回 `ErrConflict`（409），不出现静默改绑 |
| T13 | 同 `extID` 并发入站 | 复合键隔离，pending 状态互不覆盖 |
| T14 | 非 owner 访问 `/api/runtime/node` | 403 |
| T15 | 同 URL 多用户 source 并发抓取 | 仅一次外网请求，各 source 条目归属正确 |
| T16 | 维护任务在 25 个活跃会话下运行 | 全部会话被遍历，无固定 20 条截断 |

### Phase 3 演进路线

- PostgreSQL `migration` 与 `app` 双角色配合行级安全策略。
- 独立 `llm_usage_ledger` 表与每日共享额度上限。
- 旧 `wechat_settings` 与 `wechat_contacts` 表迁移与清理（前置：完成读写路径迁移）。
- `ownerGroup` 路由分组重构（前置：移除 handler 层重复 owner 校验）。
- `authService == nil` 静默回退改为 fail-closed（前置：确认本地与测试环境运行方式）。
- 普通用户私有技能目录方案评估。
- Keenable 多用户独立加密配置、独立限流与每日配额、正文补全/主动发现 Worker（已随 `000065_expand_keenable_user_settings` 与 `SourceWorker` 接入交付，后续按需接入 `DB_RLS_ENFORCE` 运行时开关）。

## 6. 零中断发布顺序

1. 本地执行 `go build ./cmd/api`、Go 单测、`agent-engine` 的 bun 测试与 `web` 的 vitest，确认全部通过。
2. 以默认参数执行 `bash deploy/us/deploy.sh` 发布 Go 后端（`DEPLOY_AGENT_ENGINE=0`）。Go 侧新增 `capabilities` 字段，旧侧车忽略未知字段，行为与现状一致；第 4 步 `/readyz` 校验失败时自动回滚到 `messagefeed.prev`。
3. 确认 `/readyz` 通过后，以 `DEPLOY_AGENT_ENGINE=1 bash deploy/us/deploy.sh` 同步侧车并重启 `messagefeed-agent-pi.service`。侧车在请求缺失 `capabilities` 时保持旧行为，在收到字段后执行白名单过滤。
4. 第 6 步探针仅在远端 `/etc/messagefeed/env` 中 `AGENT_ENGINE=pi` 时执行（`deploy/us/deploy.sh:86-94`），需确认该配置值，避免探针被跳过。
5. 发布后验证：owner 会话工具列表包含 `skill_manage` 与既有 MCP 服务器；普通用户会话工具列表不包含 `skill_manage`；owner 规则触发一次外发；`journalctl -u messagefeed-agent-pi` 无过滤相关报错。
6. 侧车同步使用 `rsync --delete`，发布前核对排除项生效，确认 `/opt/messagefeed-agent-pi/skills` 下无运行期产物。

顺序约束：先 Go 后侧车的顺序不可颠倒。新侧车在旧 Go 下会因请求缺失 `capabilities` 走兼容分支，但若兼容分支被误设为 fail-closed，owner 的 MCP 与技能写入会被立即拦截。发布前须核对侧车兼容分支的单测通过。

## 7. 兼容性保护清单

| 保护点 | 位置 | 说明 |
| --- | --- | --- |
| owner 微信回落 Slack | `agent_pi_notification_tool.go:256`、`agent_proactive_service.go:562,631`、`notification_worker_service.go:210` | 按 `isOwner` 保留，不得移除 |
| owner Slack 默认频道 | `agent_pi_notification_tool.go:154`、`agent_proactive_service.go:570,642`、`notification_worker_service.go:160`、`agent_schedule_eval_service.go:309` | 仅 owner 可用 |
| `capabilities` 缺省兼容 | `session.ts:556`、`tools.ts:547`、`mcp.ts:30-84` | 字段缺失时按旧行为 |
| `mcp.json` 过滤先于复制 | `mcp.ts:69-73` | 过滤在复制到 `agentDir/mcp.json` 之前 |
| 空 MCP 列表跳过扩展 | `session.ts:519,573-574` | 不创建 `createMcpExtension()`，不写 `agentDir/mcp.json` |
| `RestoreUser` 语义 | `auth_repository.go:340` 起 | 停用隔离只加查询条件，不改写数据行 |
| 既有通知记录表 | migration 000011 | 失败记录复用，不新增表 |
| 运行期数据目录 | `/data/messagefeed/*` | 位于 `rsync --delete` 目标之外 |
| 主题偏好 | `web/src/composables/useThemeState.ts` | 登出清场保留该键，`Clear-Site-Data` 不使用 `"storage"` |
