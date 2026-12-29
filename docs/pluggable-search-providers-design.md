# 通用可插拔搜索源框架设计（草稿）

- 文档状态：设计草稿，未进入代码实施
- 适用仓库：`messageFeed`
- 设计基线：`master`（合入 `5f1defa` 402 一小时冷却探活与原子回写、阶段一 `web_search` 清洗/观测/去 Bing HTML 默认链、阶段二迁移 `000069` 分池五态熔断与有界 LRU + `singleflight` 缓存，并预留 `SearchProvider` / `SearchResultMerger` / `SearchOrchestrator` 并行多源扩展口）
- 目标：将当前只支持 Keenable 单搜索源的结构演进为配置驱动、可插拔、多源优先级回退的通用搜索源框架，同时保留现有 Keenable 用户配置、密文、配额、工具名与历史数据的平滑迁移能力。

## 1. 现状盘点

### 1.1 Keenable 写死部分

#### 1.1.1 API 客户端

`internal/keenable/` 当前包含：

- `client.go`：`Client` 结构体包含 `apiKey`、`baseURL`、`httpClient`、`timeout`；常量固定为：
  - `defaultBaseURL = "https://api.keenable.ai"`
  - `defaultTimeout = 30 * time.Second`
  - `maxResponseBytes = 8 * 1024 * 1024`
  - `maxFetchURLCount = 20`
  - `maxFetchURLLength = 8192`
  - `defaultSearchMaxResults = 10`
  - 请求端点固定为 `POST /v1/search` 与 `POST /v1/fetch`
  - 请求头固定为 `X-API-Key`、`User-Agent: messageFeed-keenable/1.0`、`Accept: application/json`
  - 搜索模式固定为 `pro | realtime`，默认 `pro`
  - 额度字段解析固定支持 `credits_remaining`、`credits`、`paid`、`balance`
  - `Usage`、`SearchRequest`、`SearchResponse`、`FetchRequest`、`FetchResponse` 均为 Keenable 协议结构
- `errors.go`：`ErrorKind`、`APIError` 及其 `IsInsufficientCredits`、`IsRateLimited`、`IsUnauthorized`、`IsForbidden`、`IsServerError`、`IsNetworkError` 辅助判定；错误文本固定带 `keenable api error` 前缀。
- `client_test.go`：围绕 Keenable 请求格式、错误映射、SSRF 校验、8MB 限制和密钥脱敏编写的测试。

#### 1.1.2 领域模型与数据表

`internal/domain/keenable.go` 写死以下模型：

- `KeenableCallKind` / `KeenableCallSource` 枚举：`search`、`fetch`、`enrichment`、`discovery`、`agent`
- `KeenableDiscoverySourceName = "Keenable 主动发现"`
- `KeenableDiscoverySourceURL = "keenable://discovery"`
- `KeenableUserSettings` 字段：`UserID`、`Enabled`、`APIKeyCiphertext`、`APIKeyHint`、`DailyCallLimit`、`RPSLimit`、`EnrichmentEnabled`、`EnrichmentDailyLimit`、`DiscoveryEnabled`、`DiscoveryKeywords`、`DiscoveryIntervalMinutes`、`DiscoveryMaxResults`、`LastDiscoveryAt`、`CreditsRemaining`、`CreditsUpdatedAt`、`BackoffUntil`、`ConsecutiveFailures`、`LastError`、`CreatedAt`、`UpdatedAt`
- `KeenableDailyUsage` 字段：`UserID`、`UsageDate`、`TotalCalls`、`SearchCalls`、`FetchCalls`、`EnrichmentCalls`、`DiscoveryCalls`、`AgentCalls`、`CreditsSpent`、`UpdatedAt`

迁移 `migrations/000065_expand_keenable_user_settings.up.sql` 固化表名与列名：

- `keenable_user_settings`：以 `user_id` 为主键，保存加密 Key、掩码、开关、每日/RPS 限额、正文补全与主动发现配置、额度、退避与错误状态。
- `keenable_daily_usage`：主键 `(user_id, usage_date)`，保存总调用、按类型调用次数和额度消耗。
- `items.keenable_enriched_at`：条目正文补全标记列。
- `messagefeed_app` 授权与 `tenant_isolation` RLS 策略使用 `current_setting('app.current_user_id', true)`。
- RLS 策略覆盖表名固定为 `keenable_user_settings`、`keenable_daily_usage`。

`internal/repository/keenable_repository.go` 写死：

- 模型 `keenableUserSettingsModel`、`keenableDailyUsageModel` 及其 `TableName()`
- 方法：`GetKeenableUserSettings`、`SaveKeenableUserSettings`、`GetKeenableDailyUsage`、`ConsumeKeenableDailyCall`、`AddKeenableDailyCredits`、`RecordKeenableSuccess`、`RecordKeenableFailure`、`RecordKeenableInsufficientCredits`、`ListKeenableEnrichmentUsers`、`ListKeenableDiscoveryUsers`、`ListKeenableEnrichmentItems`、`UpdateKeenableItemEnrichment`、`UpdateKeenableLastDiscoveryAt`
- 用量日期转换固定为 `keenableUsageDateParam`；`items` 更新固定写 `keenable_enriched_at`。

#### 1.1.3 服务与后台 Worker

`internal/service/keenable_service.go` 写死：

- 默认值常量 `keenableDefaultDailyCallLimit=100`、`keenableDefaultRPSLimit=2`、`keenableDefaultEnrichmentDailyLimit=30`、`keenableDefaultDiscoveryIntervalMinutes=120`、`keenableDefaultDiscoveryMaxResults=5`
- 退避参数 `keenableBackoffBase=30s`、`keenableBackoffMax=30min`，RPS 上限强制为 5
- 加密编解码器固定使用 `newAgentLLMConfigCodecWithNamespace(AgentLLMConfigSecretFromConfig(cfg), "keenable")`
- `KeenableStore`、`KeenableService`、`WithKeenableBaseURL`、`WithKeenableHTTPClient`、`WithKeenableClientFactory`
- `KeenableSettingsStatus`、`UpdateKeenableSettingsInput`、`KeenableDailyUsageStatus`
- 每用户内存令牌桶 `limiters map[int64]*keenableTokenBucket`，键仅为 `userID`，没有 `provider_id` 维度
- `SearchForUser`、`FetchForUser` 直接构造 `*keenable.Client`
- 错误码固定为 `keenable_disabled`、`keenable_secret_required`、`keenable_daily_limit_exceeded`、`keenable_backoff_active`、`keenable_insufficient_credits`、`keenable_rate_limited` 等。

`keenable_enrichment_service.go` 写死：

- 锁名 `keenable_enrichment`，TTL 85s
- 每用户最多 100 个、每批 5 条、最近 7 天、`max_chars=8000`、摘要上限 8000 rune、短正文阈值 200 rune
- 只调用 `FetchForUser`，只写 `items.content_snippet` 与 `items.keenable_enriched_at`
- 固定由 `bootstrap/workers.go` 以 3 分钟周期、90 秒超时运行。

`keenable_discovery_service.go` 写死：

- 锁名 `keenable_discovery`，TTL 115s，周期 5 分钟、120 秒超时
- 虚拟来源名称 `Keenable 主动发现`、URL `keenable://discovery`、标签 `keenable`/`discovery`
- 只调用 `SearchForUser`；搜索结果写入 `items` 与 `item_events`
- `source_repository.ListDueForFetch` 与 `source_service.FetchActiveSources` 通过 `keenable://` 前缀排除该虚拟来源。

#### 1.1.4 Agent 工具与搜索后端状态

- `internal/agent/runtime.go` 注册能力 `keenable.search` 与 `keenable.fetch`
- `internal/service/agent_pi_tools.go` 定义 `PiToolKeenableSearch = "keenable_search"`、`PiToolKeenableFetch = "keenable_fetch"`，映射到 `keenable.search`/`keenable.fetch`，并硬编码 `configuredToolKeys` 中的 Keenable 能力
- `agent_pi_keenable_tool.go` 的 `AgentKeenableToolService`、参数结构、结果格式化、错误文案与 `keenable_unavailable`/`keenable_disabled` 等错误提示均以 Keenable 命名
- `agent_search_backend.go` 的 `userSearchBackendStatus`、`resolveUserSearchBackendStatus` 只评估单个 Keenable 与内置 `web_search` 回退，状态字段为 `KeenableConfigured`、`KeenableEnabled`、`KeenableRegistered`、`KeenableRestricted`；状态块文本以 Keenable 为唯一可插拔源
- `agent_pi_client.go` 的 `processPiEngineTurn` 只把 `searchBackendStatus.Context` 写入 `AgentPiTurnRequest.SearchBackendContext`
- `agent_conversation_proactive.go` 的 `proactivePiEnabledToolsForStatus` 与 `agent_event_watch_service.go` 的 `eventWatchPiEnabledTools` 只在 Keenable 与 `web_search`/`web_extract` 之间排序
- `agent_turn_pipeline.go` 的 `directReActAllowedToolKeys` 只追加 `keenable.search`/`keenable.fetch` 与 `web.search`/`web.extract_page`
- `agent_runtime_adapters.go` 的 `agentP0CapabilityExecutor` 只通过回调 `keenableTool` 支持两种 Keenable 能力
- `agent-engine/src/tools.ts` 固定列出 `keenable_search`、`keenable_fetch`、`web_search`、`web_extract`
- `agent-engine/src/session.ts` 的 `buildSystemPrompt` 通过 `search_backend_context` 渲染 `<search_backend_status>`，提示词中出现固定的 `keenable_search`/`keenable_fetch` 名称。

#### 1.1.5 HTTP 路由、前端与配置

- `internal/handler/keenable_settings_handler.go` 固定路由组 `/keenable/settings`（最终路径 `/api/v1/keenable/settings`），GET/PUT，`Cache-Control: no-store`，PUT 请求体上限 16KB
- `internal/bootstrap/dependencies.go` 构造 `NewKeenableRepository`、`NewKeenableService`、`NewKeenableEnrichmentService`、`NewKeenableDiscoveryService` 并注入 `AgentConversationService`、`AgentEventWatchService`
- `web/src/api/keenable.ts` 固定导出 `getKeenableSettings`、`updateKeenableSettings`、`KeenableSettingsStatus`、`KeenableSettingsUpdateInput`、`KeenableTodayUsage`
- `web/src/components/settings/SettingsKeenableSection.vue` 固定展示单源 Keenable 配置、掩码、启用开关、RPS/每日限额、正文补全、主动发现、用量卡片；输入 Key 自动开启开关的逻辑也只服务于 Keenable
- `web/src/views/SettingsView.vue` 与 `web/src/router/index.ts` 固定注册 `id: 'keenable'`、`title: 'Keenable 搜索'`、路由 `/settings/keenable`（名称 `settings-keenable`）。

### 1.1.6 已落地基线（`5f1defa` + 阶段一 + 阶段二，可直接复用）

- **阶段一 `web_search` 止血与观测**：默认关闭直连 Bing HTML（`WEB_SEARCH_BING_HTML_ENABLED=false`），默认顺序 `duckduckgo_html → google_news_rss → bing_news_rss`（`WEB_SEARCH_BING_NEWS_RSS_ENABLED=true`）；移除 DDG `a[href]` 兜底；先超额解析（`max(limit*3, 24)`）→ 确定性清洗（黑名单、URL 去重、复用 `normalizeEventTokens` 的浅路径首页过滤/降权）→ 时效过滤 → `min(2, limit)` 与 30% 有效率软封禁回退 → 按 `limit` 截断；按 CJK 动态切换 `kl`/`hl`/`gl`/`ceid` 并复用 `timeintent` 映射 `df`/`when:`；`metrics.go` 已补齐 `messagefeed_search_requests_total`、`messagefeed_search_fallback_total`、`messagefeed_search_valid_results_count`、`messagefeed_search_cache_hits_total`。
- **Helm SearXNG 模板对齐**：`deploy/helm/messagefeed/templates/searxng.yaml` 默认禁用 `bing`、启用 `duckduckgo` 与 `brave`；`newSearXNGSearchProvider` 默认超时放宽至可配置 `SEARXNG_TIMEOUT=12s`。
- **阶段二 Keenable 分池五态熔断与缓存**：新增迁移 `000069_expand_keenable_pool_circuit_breaker`（`keenable_circuit_states` + `keenable_daily_usage.{interactive_calls,background_calls}` + `tenant_isolation` RLS）；交互池预留每日额度 40%（后台池上限 60%）；事务内 `SELECT ... FOR UPDATE` 原子计数与 30s 单探活租约防惊群；保留 `402` 1 小时冷却探活，`401/403` 持久化 `auth_error` 至更换 Key；`KeenableDiscoveryService` 与 `KeenableEnrichmentService` 接入 `HasActiveInteractiveTurn` 活跃对话让路及发现批上限；`internal/service/search_cache.go` 落地 `SearchCacheStore` 接口 + 单机有界 LRU（512 条，私有源按 `user_id` 隔离且不缓存 `CreditsRemaining`）+ `singleflight.DoChan`。
- **并行多源扩展口**：`internal/service/search_provider_pipeline.go` 已定义 `SearchProvider`、`SearchResultMerger`（默认 URL 去重，后续可替换为 RRF + 外部 `/v1/rerank`）与 `SearchOrchestrator`（支持 `sequential` / `parallel` 两种模式，有界并发 + `observability.SafeGo`）。

### 1.2 已存在、可直接复用的通用骨架

以下模块与 Keenable 业务无关，可以在新框架中直接复用或小幅泛化：

1. **AES-256-GCM 配置加密编解码器**  
   `internal/service/agent_llm_config_service.go` 中：
   - `newAgentLLMConfigCodecWithNamespace(secret, namespace)` 使用 `sha256(namespace + ":" + secret)` 派生 32 字节 key；
   - `Seal` 生成随机 nonce，返回 `v1.` + `base64.RawURLEncoding(nonce + ciphertext)`，AAD 为空；
   - `Open` 校验 `v1.` 前缀并解密；
   - `AgentLLMConfigSecretFromConfig(cfg)` 依次回退 `LLM_CONFIG_SECRET`、`AUTH_OWNER_PASSWORD`、`LLM_API_KEY`；
   - Keenable 使用命名空间 `"keenable"`，LLM 配置使用 `"agent_llm_config:v1"`。
   新框架需要沿用同一密文格式与密钥派生方式，只增加“命名空间”元数据与多命名空间解密升级能力。

2. **公网地址 SSRF 校验与安全 Transport**  
   `internal/fetcher/feed_network.go`：
   - `ValidatePublicURL(ctx context.Context, rawURL string) (*url.URL, error)` 校验 http/https、无 userinfo、主机名、DNS 解析后的全部 IP 均为公网地址，拒绝 localhost、私网、链路本地、保留地址与非公网网段；
   - `NewSafeTransport()` 基于安全拨号器，拒绝私网/回环地址并禁用环境代理；
   - Keenable 客户端的 fetch 请求已复用该函数与 Transport。

3. **令牌桶限流**  
   `KeenableService.allowKeenableRate(userID, rps, now)` 使用 `keenableTokenBucket{rate, burst, tokens, last}`，对每用户独立限流，RPS 上限为 5；该算法可直接扩展为 `(userID, providerID)` 维度的键。

4. **指数退避与失败状态**  
   `KeenableService.recordKeenableCallError` 已实现：
   - 402/余额不足：`RecordKeenableInsufficientCredits`
   - 429：使用 `Retry-After` 或指数退避
   - 401/403/5xx/网络错误：递增 `ConsecutiveFailures` 并计算 `BackoffUntil`
   - 新 Key 保存或清除时重置退避、错误与额度缓存  
   这些语义与具体提供方无关，可迁移为通用 `ProviderHealth` 字段。

5. **按用户每日配额原子扣减**  
   `KeenableRepository.ConsumeKeenableDailyCall` 在事务中：
   - `INSERT ... ON CONFLICT (user_id, usage_date) DO NOTHING`
   - `SELECT ... FOR UPDATE`
   - 检查总调用与 enrichment 专项上限
   - 按调用类型递增计数并提交  
   新表只需把主键扩展为 `(user_id, provider_id, usage_date)`，重复同一模式。

6. **虚拟来源与条目入库去重**  
   - `ensureDiscoverySource` 使用内部来源 `SourceTypeInternal`、`FetchIntervalSeconds=0`、稳定 URL；
   - `source_repository.ListDueForFetch` 与 `source_service.FetchActiveSources` 排除 `messagefeed://ai/%` 与 `keenable://%`；
   - `ItemRepository.UpsertMany` 以 `(source_id, normalized_url)` 与 `content_hash` 去重；
   - `item_events` 承担告警与事件观察的增量事件写入。  
   新框架继续使用同一虚拟来源与条目管线，只需兼容旧 URL 前缀。

7. **Agent 搜索后端状态注入链路**  
   `AgentPiTurnRequest.SearchBackendContext` → `agent-engine/src/session.ts` 的 `<search_backend_status>` 注入、工具顺序控制、`activeGoal` 前置说明、`direct_react` 的 `AllowedToolKeys` 与 `agentP0CapabilityExecutor` 回调都已经是通用形态，只需把“单 Keenable 状态”替换为“优先级链状态”。

8. **设置页与 API 基础模式**  
   - `Cache-Control: no-store`、JSON 内容类型校验、`MaxBytesReader` 16KB；
   - 掩码规则 `maskKeenableAPIKey`（前 4 + `****` + 后 4，长度 ≤ 8 返回 `****`）；
   - 首次填写 Key 自动开启开关、手动关闭后不再覆盖的前端交互模式；
   - RLS `tenant_isolation` 与 `messagefeed_app` 授权模式。

## 2. 搜索源注册表设计

### 2.1 目标包结构

新增顶层内部包 `internal/searchprovider/`，结构如下：

```text
internal/searchprovider/
├── types.go              # 通用请求、响应、额度与能力类型
├── errors.go             # 通用 ErrorKind / ProviderError
├── spec.go               # ProviderSpec 与声明式配置结构、校验
├── registry.go           # Registry 实现与声明式/适配器注册
├── declarative_http.go   # DeclarativeHTTPProvider 执行器
├── template.go           # 受限模板展开与 JSON Path 取值
├── security.go           # SSRF、响应上限、凭据脱敏、URL 白名单
├── schema/
│   └── provider.schema.json
└── adapters/
    ├── keenable/
    │   ├── provider.go   # 把现有 internal/keenable.Client 适配为 Provider
    │   └── spec.yaml     # Keenable 元数据声明
    └── <special-id>/
        └── provider.go   # OAuth/轮询/GraphQL/SDK 等特殊协议实现
```

声明式配置目录固定为 `config/searchproviders/*.yaml`（可用环境变量 `SEARCH_PROVIDERS_DIR` 覆盖），启动时与代码内建的 `ProviderSpec` 一起注册；生产镜像可以嵌入默认目录，也可以只读挂载配置卷。

### 2.2 通用类型与接口签名

```go
package searchprovider

import (
	"context"
	"errors"
	"time"
)

type ProviderID string

type Capability string

const (
	CapabilitySearch Capability = "search"
	CapabilityFetch  Capability = "fetch"
)

type AuthScheme string

const (
	AuthSchemeHeader AuthScheme = "header" // 例如 X-API-Key
	AuthSchemeQuery  AuthScheme = "query"  // 例如 ?api_key=...
	AuthSchemeBearer AuthScheme = "bearer" // Authorization: Bearer ...
	AuthSchemeOAuth  AuthScheme = "oauth2" // 特殊适配器内部使用
)

type AuthFieldSpec struct {
	Name        string `json:"name" yaml:"name"`               // 配置字段名，例如 api_key
	Label       string `json:"label" yaml:"label"`             // 前端显示名
	Required    bool   `json:"required" yaml:"required"`       // 是否必填
	Secret      bool   `json:"secret" yaml:"secret"`           // 是否密文保存
	Placeholder string `json:"placeholder,omitempty" yaml:"placeholder,omitempty"`
}

type ProviderSpec struct {
	SchemaVersion string        `json:"schema_version" yaml:"schema_version"`
	ID            ProviderID    `json:"id" yaml:"id"`
	Name          string        `json:"name" yaml:"name"`
	Description   string        `json:"description,omitempty" yaml:"description,omitempty"`
	BaseURL       string        `json:"base_url" yaml:"base_url"`
	Capabilities  []Capability  `json:"capabilities" yaml:"capabilities"`
	Auth          AuthSpec      `json:"auth" yaml:"auth"`
	Search        *EndpointSpec `json:"search,omitempty" yaml:"search,omitempty"`
	Fetch         *EndpointSpec `json:"fetch,omitempty" yaml:"fetch,omitempty"`
	Quota         QuotaSpec     `json:"quota,omitempty" yaml:"quota,omitempty"`
	RateLimit     RateLimitSpec `json:"rate_limit,omitempty" yaml:"rate_limit,omitempty"`
	Errors        ErrorSpec     `json:"errors,omitempty" yaml:"errors,omitempty"`
	Limits        LimitsSpec    `json:"limits,omitempty" yaml:"limits,omitempty"`
	Source        string        `json:"-" yaml:"-"` // "declarative" / "adapter" / "builtin"
}

type AuthSpec struct {
	Scheme      AuthScheme    `json:"scheme" yaml:"scheme"`
	HeaderName  string        `json:"header,omitempty" yaml:"header,omitempty"`
	QueryParam  string        `json:"query_param,omitempty" yaml:"query_param,omitempty"`
	Prefix      string        `json:"prefix,omitempty" yaml:"prefix,omitempty"`
	Fields      []AuthFieldSpec `json:"fields" yaml:"fields"`
	// 认证失败后的处理策略；OAuth 适配器可使用自定义实现覆盖
	Interactive bool `json:"interactive,omitempty" yaml:"interactive,omitempty"`
}

type EndpointSpec struct {
	Method          string            `json:"method" yaml:"method"` // GET/POST
	Path            string            `json:"path" yaml:"path"`
	Headers         map[string]string `json:"headers,omitempty" yaml:"headers,omitempty"`
	Query           map[string]string `json:"query,omitempty" yaml:"query,omitempty"`
	Body            map[string]any    `json:"body,omitempty" yaml:"body,omitempty"`
	BodyMode        string            `json:"body_mode,omitempty" yaml:"body_mode,omitempty"` // json/form/raw
	RequestTimeout  time.Duration     `json:"-" yaml:"-"`
	Response        ResponseMap       `json:"response" yaml:"response"`
	Pagination      *PaginationSpec   `json:"pagination,omitempty" yaml:"pagination,omitempty"`
}

type ResponseMap struct {
	ResultsPath      string            `json:"results_path" yaml:"results_path"` // JSON Pointer 或点路径
	TitlePath        string            `json:"title_path,omitempty" yaml:"title_path,omitempty"`
	URLPath          string            `json:"url_path,omitempty" yaml:"url_path,omitempty"`
	SnippetPath      string            `json:"snippet_path,omitempty" yaml:"snippet_path,omitempty"`
	PublishedAtPath  string            `json:"published_at_path,omitempty" yaml:"published_at_path,omitempty"`
	ContentPath      string            `json:"content_path,omitempty" yaml:"content_path,omitempty"`
	StatusPath       string            `json:"status_path,omitempty" yaml:"status_path,omitempty"`
	ErrorPath        string            `json:"error_path,omitempty" yaml:"error_path,omitempty"`
	TruncatedPath    string            `json:"truncated_path,omitempty" yaml:"truncated_path,omitempty"`
	TotalCharsPath   string            `json:"total_chars_path,omitempty" yaml:"total_chars_path,omitempty"`
	UsagePath        string            `json:"usage_path,omitempty" yaml:"usage_path,omitempty"`
	CreditsRemainPath    string        `json:"credits_remaining_path,omitempty" yaml:"credits_remaining_path,omitempty"`
	CreditsUsedPath      string        `json:"credits_used_path,omitempty" yaml:"credits_used_path,omitempty"`
	CreditsLimitPath     string        `json:"credits_limit_path,omitempty" yaml:"credits_limit_path,omitempty"`
	ResetAtPath          string        `json:"reset_at_path,omitempty" yaml:"reset_at_path,omitempty"`
	// 若单条结果数组包含嵌套对象，可通过 field map 映射，禁止执行任意表达式
	FieldMap        map[string]string `json:"field_map,omitempty" yaml:"field_map,omitempty"`
}

type PaginationSpec struct {
	Kind          string `json:"kind" yaml:"kind"` // none/cursor/offset/page
	NextCursorPath string `json:"next_cursor_path,omitempty" yaml:"next_cursor_path,omitempty"`
	NextPagePath   string `json:"next_page_path,omitempty" yaml:"next_page_path,omitempty"`
	MaxPages       int    `json:"max_pages,omitempty" yaml:"max_pages,omitempty"`
}

type QuotaSpec struct {
	// 额度字段默认按 ResponseMap 的 CreditsRemainPath 解析
	Mode             string `json:"mode,omitempty" yaml:"mode,omitempty"` // credits/requests/none
	Unlimited        bool   `json:"unlimited,omitempty" yaml:"unlimited,omitempty"`
	CreditsField     string `json:"credits_field,omitempty" yaml:"credits_field,omitempty"`
	BalanceField     string `json:"balance_field,omitempty" yaml:"balance_field,omitempty"`
}

type RateLimitSpec struct {
	DefaultRPS int `json:"default_rps,omitempty" yaml:"default_rps,omitempty"`
	MaxRPS     int `json:"max_rps,omitempty" yaml:"max_rps,omitempty"`
	Burst      int `json:"burst,omitempty" yaml:"burst,omitempty"`
}

type ErrorSpec struct {
	InsufficientCredits StatusCodeRule `json:"insufficient_credits,omitempty" yaml:"insufficient_credits,omitempty"`
	RateLimited         StatusCodeRule `json:"rate_limited,omitempty" yaml:"rate_limited,omitempty"`
	Unauthorized        StatusCodeRule `json:"unauthorized,omitempty" yaml:"unauthorized,omitempty"`
	Forbidden           StatusCodeRule `json:"forbidden,omitempty" yaml:"forbidden,omitempty"`
	ServerError         StatusCodeRule `json:"server_error,omitempty" yaml:"server_error,omitempty"`
	InvalidRequest      StatusCodeRule `json:"invalid_request,omitempty" yaml:"invalid_request,omitempty"`
	MessagePath         string         `json:"message_path,omitempty" yaml:"message_path,omitempty"`
	CodePath            string         `json:"code_path,omitempty" yaml:"code_path,omitempty"`
	RetryAfterHeader    string         `json:"retry_after_header,omitempty" yaml:"retry_after_header,omitempty"`
}

type StatusCodeRule struct {
	Statuses []int    `json:"statuses,omitempty" yaml:"statuses,omitempty"`
	Codes    []string `json:"codes,omitempty" yaml:"codes,omitempty"`
}

type LimitsSpec struct {
	Timeout           time.Duration `json:"timeout,omitempty" yaml:"timeout,omitempty"`
	MaxResponseBytes  int64         `json:"max_response_bytes,omitempty" yaml:"max_response_bytes,omitempty"`
	MaxFetchURLCount  int           `json:"max_fetch_url_count,omitempty" yaml:"max_fetch_url_count,omitempty"`
	MaxFetchURLLength int           `json:"max_fetch_url_length,omitempty" yaml:"max_fetch_url_length,omitempty"`
	MaxResults        int           `json:"max_results,omitempty" yaml:"max_results,omitempty"`
	DefaultResults    int           `json:"default_results,omitempty" yaml:"default_results,omitempty"`
	MaxContentChars   int           `json:"max_content_chars,omitempty" yaml:"max_content_chars,omitempty"`
	UserAgent         string        `json:"user_agent,omitempty" yaml:"user_agent,omitempty"`
	AllowRedirects    bool          `json:"allow_redirects,omitempty" yaml:"allow_redirects,omitempty"`
	RedirectAllowHosts []string     `json:"redirect_allow_hosts,omitempty" yaml:"redirect_allow_hosts,omitempty"`
}
```

通用请求/响应与认证类型：

```go
type SearchRequest struct {
	Query            string            `json:"query"`
	Mode             string            `json:"mode,omitempty"` // auto/realtime/pro；由适配器或声明式映射决定是否发送
	MaxResults       int               `json:"max_results,omitempty"`
	PublishedAfter   string            `json:"published_after,omitempty"`
	SnippetMaxLength int               `json:"snippet_max_length,omitempty"`
	Locale           string            `json:"locale,omitempty"`
	Options          map[string]string `json:"options,omitempty"`
}

type SearchResult struct {
	Title       string         `json:"title"`
	URL         string         `json:"url"`
	Snippet     string         `json:"snippet"`
	PublishedAt string         `json:"published_at,omitempty"`
	AcquiredAt  string         `json:"acquired_at,omitempty"`
	Source      string         `json:"source,omitempty"`
	Score       *float64       `json:"score,omitempty"`
	Raw         map[string]any `json:"raw,omitempty"`
}

type QuotaHint struct {
	CreditsRemaining *float64  `json:"credits_remaining,omitempty"`
	CreditsUsed      *float64  `json:"credits_used,omitempty"`
	CreditsLimit     *float64  `json:"credits_limit,omitempty"`
	ResetAt          *time.Time `json:"reset_at,omitempty"`
	Raw              map[string]any `json:"raw,omitempty"`
}

type SearchResponse struct {
	ProviderID ProviderID      `json:"provider_id"`
	Results    []SearchResult  `json:"results"`
	Usage      QuotaHint       `json:"usage"`
	RequestID  string          `json:"request_id,omitempty"`
	Raw        map[string]any  `json:"raw,omitempty"`
}

type FetchRequest struct {
	URLs    []string          `json:"urls"`
	MaxChars int              `json:"max_chars,omitempty"`
	Prompt  string            `json:"prompt,omitempty"`
	Options map[string]string `json:"options,omitempty"`
}

type FetchResult struct {
	URL        string    `json:"url"`
	Title      string    `json:"title,omitempty"`
	Content    string    `json:"content,omitempty"`
	Status     string    `json:"status,omitempty"`
	Error      string    `json:"error,omitempty"`
	Truncated  bool      `json:"truncated,omitempty"`
	TotalChars int       `json:"total_chars,omitempty"`
	Usage      QuotaHint `json:"usage,omitempty"`
}

type FetchResponse struct {
	ProviderID ProviderID    `json:"provider_id"`
	Results    []FetchResult `json:"results"`
	Usage      QuotaHint     `json:"usage"`
	RequestID  string        `json:"request_id,omitempty"`
}

type AuthCredential struct {
	ProviderID ProviderID            `json:"provider_id"`
	Scheme     AuthScheme            `json:"scheme"`
	Secret     string                `json:"secret"` // 仅驻留内存，严禁写入日志
	HeaderName string                `json:"header_name,omitempty"`
	QueryParam string                `json:"query_param,omitempty"`
	Prefix     string                `json:"prefix,omitempty"`
	ExpiresAt  *time.Time            `json:"expires_at,omitempty"`
	Extra      map[string]string     `json:"extra,omitempty"` // OAuth refresh_token 等，密文存储时整包加密
}

type ProviderCapabilityInfo struct {
	Capability Capability `json:"capability"`
	Modes      []string   `json:"modes,omitempty"`
	MaxResults int        `json:"max_results,omitempty"`
	MaxURLs    int        `json:"max_urls,omitempty"`
}

type Provider interface {
	ID() ProviderID
	Spec() ProviderSpec
	Capabilities() []ProviderCapabilityInfo
	Search(ctx context.Context, credential AuthCredential, request SearchRequest) (SearchResponse, error)
	Fetch(ctx context.Context, credential AuthCredential, request FetchRequest) (FetchResponse, error)
}

type Registry interface {
	Register(spec ProviderSpec, provider Provider) error
	Get(id ProviderID) (Provider, bool)
	Spec(id ProviderID) (ProviderSpec, bool)
	List() []ProviderSpec
	ListByCapability(capability Capability) []ProviderSpec
}
```

协议特殊源（OAuth、多步轮询、GraphQL、SDK、非标准分页）实现 `Provider` 并放在 `internal/searchprovider/adapters/<id>/`，在 `internal/searchprovider/adapters/register.go` 中统一注册；例如：

```go
package register

import (
	"messagefeed/internal/searchprovider"
	"messagefeed/internal/searchprovider/adapters/keenable"
)

func RegisterBuiltins(registry searchprovider.Registry) error {
	if err := registry.Register(keenable.Spec(), keenable.NewProvider()); err != nil {
		return err
	}
	return nil
}
```

特殊适配器只需要在自身目录内实现 `Provider` 的 `Search`/`Fetch`，并返回统一响应结构与通用错误类型；所有 HTTP 请求仍通过统一的 `NewSecureHTTPClient(spec.Limits)` 创建，禁止自定义绕过 SSRF 的客户端。

### 2.3 标准 REST + API Key 源的纯声明式接入

#### 2.3.1 声明式配置 JSON/YAML Schema

配置文件使用 YAML，启动时转换为同一套 `ProviderSpec` JSON 结构；以下为完整 JSON Schema（`internal/searchprovider/schema/provider.schema.json`）：

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "title": "SearchProviderSpec",
  "type": "object",
  "additionalProperties": false,
  "required": ["schema_version", "id", "name", "base_url", "capabilities", "auth"],
  "properties": {
    "schema_version": { "const": "1" },
    "id": { "type": "string", "pattern": "^[a-z0-9][a-z0-9_-]{0,63}$" },
    "name": { "type": "string", "minLength": 1, "maxLength": 80 },
    "description": { "type": "string", "maxLength": 500 },
    "base_url": { "type": "string", "pattern": "^https?://" },
    "capabilities": {
      "type": "array",
      "minItems": 1,
      "uniqueItems": true,
      "items": { "enum": ["search", "fetch"] }
    },
    "languages": {
      "type": "array",
      "items": { "type": "string" },
      "description": "声明支持的语种标签，例如 [\"zh\", \"en\"]；路由仍以唯一 search_provider_order_json 为准，仅在链内做能力筛选或软加权。"
    },
    "preferred_for_cjk": {
      "type": "boolean",
      "default": false,
      "description": "是否在中文查询中具备优先软加权（不新增第二套排序来源）。"
    },
    "auth": {
      "type": "object",
      "additionalProperties": false,
      "required": ["scheme", "fields"],
      "properties": {
        "scheme": { "enum": ["header", "query", "bearer", "oauth2"] },
        "header": { "type": "string" },
        "query_param": { "type": "string" },
        "prefix": { "type": "string" },
        "interactive": { "type": "boolean" },
        "fields": {
          "type": "array",
          "minItems": 1,
          "items": {
            "type": "object",
            "additionalProperties": false,
            "required": ["name", "label"],
            "properties": {
              "name": { "type": "string", "pattern": "^[a-z0-9_]{1,40}$" },
              "label": { "type": "string" },
              "required": { "type": "boolean" },
              "secret": { "type": "boolean" },
              "placeholder": { "type": "string" }
            }
          }
        }
      }
    },
    "search": { "$ref": "#/$defs/endpoint" },
    "fetch": { "$ref": "#/$defs/endpoint" },
    "quota": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "mode": { "enum": ["credits", "requests", "none"] },
        "unlimited": { "type": "boolean" },
        "credits_field": { "type": "string" },
        "balance_field": { "type": "string" }
      }
    },
    "rate_limit": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "default_rps": { "type": "integer", "minimum": 1, "maximum": 50 },
        "max_rps": { "type": "integer", "minimum": 1, "maximum": 50 },
        "burst": { "type": "integer", "minimum": 1, "maximum": 100 }
      }
    },
    "limits": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "timeout": { "type": "string", "pattern": "^[0-9]+(ms|s|m)$" },
        "max_response_bytes": { "type": "integer", "minimum": 1024, "maximum": 16777216 },
        "max_fetch_url_count": { "type": "integer", "minimum": 1, "maximum": 100 },
        "max_fetch_url_length": { "type": "integer", "minimum": 64, "maximum": 16384 },
        "max_results": { "type": "integer", "minimum": 1, "maximum": 100 },
        "default_results": { "type": "integer", "minimum": 1, "maximum": 100 },
        "max_content_chars": { "type": "integer", "minimum": 0, "maximum": 200000 },
        "user_agent": { "type": "string" },
        "allow_redirects": { "type": "boolean" },
        "redirect_allow_hosts": { "type": "array", "items": { "type": "string" } }
      }
    },
    "errors": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "insufficient_credits": { "$ref": "#/$defs/rule" },
        "rate_limited": { "$ref": "#/$defs/rule" },
        "unauthorized": { "$ref": "#/$defs/rule" },
        "forbidden": { "$ref": "#/$defs/rule" },
        "server_error": { "$ref": "#/$defs/rule" },
        "invalid_request": { "$ref": "#/$defs/rule" },
        "message_path": { "type": "string" },
        "code_path": { "type": "string" },
        "retry_after_header": { "type": "string" }
      }
    }
  },
  "allOf": [
    {
      "if": { "properties": { "capabilities": { "contains": { "const": "search" } } } },
      "then": { "required": ["search"] }
    },
    {
      "if": { "properties": { "capabilities": { "contains": { "const": "fetch" } } } },
      "then": { "required": ["fetch"] }
    }
  ],
  "$defs": {
    "rule": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "statuses": { "type": "array", "items": { "type": "integer", "minimum": 100, "maximum": 599 } },
        "codes": { "type": "array", "items": { "type": "string" } }
      }
    },
    "endpoint": {
      "type": "object",
      "additionalProperties": false,
      "required": ["method", "path", "response"],
      "properties": {
        "method": { "enum": ["GET", "POST"] },
        "path": { "type": "string", "pattern": "^/" },
        "headers": { "type": "object", "additionalProperties": { "type": "string" } },
        "query": { "type": "object", "additionalProperties": { "type": "string" } },
        "body": { "type": "object" },
        "body_mode": { "enum": ["json", "form"] },
        "pagination": {
          "type": "object",
          "additionalProperties": false,
          "properties": {
            "kind": { "enum": ["none", "cursor", "offset", "page"] },
            "next_cursor_path": { "type": "string" },
            "next_page_path": { "type": "string" },
            "max_pages": { "type": "integer", "minimum": 1, "maximum": 10 }
          }
        },
        "response": {
          "type": "object",
          "additionalProperties": false,
          "required": ["results_path"],
          "properties": {
            "results_path": { "type": "string" },
            "title_path": { "type": "string" },
            "url_path": { "type": "string" },
            "snippet_path": { "type": "string" },
            "published_at_path": { "type": "string" },
            "content_path": { "type": "string" },
            "status_path": { "type": "string" },
            "error_path": { "type": "string" },
            "truncated_path": { "type": "string" },
            "total_chars_path": { "type": "string" },
            "usage_path": { "type": "string" },
            "credits_remaining_path": { "type": "string" },
            "credits_used_path": { "type": "string" },
            "credits_limit_path": { "type": "string" },
            "reset_at_path": { "type": "string" },
            "field_map": { "type": "object", "additionalProperties": { "type": "string" } }
          }
        }
      }
    }
  }
}
```

#### 2.3.2 模板语法与取值约束

为避免任意代码执行，模板不使用 Go `text/template` 的任何函数调用、变量作用域或控制语句，只支持占位符与受限过滤器：

- 占位符：`{{query}}`、`{{max_results}}`、`{{published_after}}`、`{{snippet_max_length}}`、`{{mode}}`、`{{locale}}`、`{{url}}`、`{{url_index}}`、`{{max_chars}}`、`{{prompt}}`、`{{auth_secret}}`（仅限 auth scheme 注入，不允许写入 body）
- 允许的过滤器：`{{query|urlencode}}`、`{{max_results|default:10}}`、`{{published_after|durations_to_date}}`、`{{max_chars|default:8000}}`
- 禁止递归展开、嵌套模板、环境变量读取、文件读取和任意函数调用。
- 响应取值使用 JSON Pointer（RFC 6901，如 `/data/items`、`/usage/credits_remaining`）或点路径（`data.items`）；字段值仅支持 `string`、`number`、`boolean`、`array` 的只读提取，不做正则计算或脚本类型转换。

#### 2.3.3 `DeclarativeHTTPProvider` 执行流程

`internal/searchprovider/declarative_http.go` 的核心流程：

```go
type DeclarativeHTTPProvider struct {
	spec   ProviderSpec
	client *http.Client
	now    func() time.Time
}

func NewDeclarativeHTTPProvider(spec ProviderSpec) (*DeclarativeHTTPProvider, error) {
	if err := ValidateSpec(spec); err != nil {
		return nil, err
	}
	client, err := NewSecureHTTPClient(spec.Limits)
	if err != nil {
		return nil, err
	}
	return &DeclarativeHTTPProvider{spec: spec, client: client, now: time.Now}, nil
}

func (p *DeclarativeHTTPProvider) Search(ctx context.Context, credential AuthCredential, request SearchRequest) (SearchResponse, error) {
	if p.spec.Search == nil {
		return SearchResponse{}, NewProviderError(ErrorKindInvalidRequest, 0, "provider does not support search", nil)
	}
	request = p.normalizeSearchRequest(request)
	httpReq, err := p.buildRequest(ctx, *p.spec.Search, credential, map[string]string{
		"query":              request.Query,
		"mode":               request.Mode,
		"max_results":        strconv.Itoa(request.MaxResults),
		"published_after":    request.PublishedAfter,
		"snippet_max_length": strconv.Itoa(request.SnippetMaxLength),
		"locale":             request.Locale,
	})
	if err != nil {
		return SearchResponse{}, err
	}
	raw, status, header, err := p.do(httpReq)
	if err != nil {
		return SearchResponse{}, err
	}
	if status < 200 || status >= 300 {
		return SearchResponse{}, p.classifyHTTPError(status, header, raw)
	}
	return decodeSearchResponse(p.spec, raw)
}

func (p *DeclarativeHTTPProvider) Fetch(ctx context.Context, credential AuthCredential, request FetchRequest) (FetchResponse, error) {
	if p.spec.Fetch == nil {
		return FetchResponse{}, NewProviderError(ErrorKindInvalidRequest, 0, "provider does not support fetch", nil)
	}
	if err := ValidateFetchURLs(ctx, request.URLs, p.spec.Limits); err != nil {
		return FetchResponse{}, err
	}
	// 单 URL 源逐条调用；多 URL 源按 body 模板数组展开；每次调用都执行 URL 校验
	results := make([]FetchResult, 0, len(request.URLs))
	var usage QuotaHint
	for index, rawURL := range request.URLs {
		httpReq, err := p.buildRequest(ctx, *p.spec.Fetch, credential, map[string]string{
			"url":       rawURL,
			"url_index": strconv.Itoa(index),
			"max_chars": strconv.Itoa(request.MaxChars),
			"prompt":    request.Prompt,
		})
		if err != nil {
			return FetchResponse{}, err
		}
		raw, status, header, err := p.do(httpReq)
		if err != nil {
			return FetchResponse{}, err
		}
		if status < 200 || status >= 300 {
			return FetchResponse{}, p.classifyHTTPError(status, header, raw)
		}
		single, err := decodeFetchResponse(p.spec, raw, rawURL)
		if err != nil {
			return FetchResponse{}, err
		}
		results = append(results, single.Results...)
		if single.Usage.CreditsRemaining != nil {
			usage = single.Usage
		}
	}
	return FetchResponse{ProviderID: p.spec.ID, Results: results, Usage: usage}, nil
}
```

执行细节与安全约束：

1. **配置加载时校验**：`ValidateSpec` 校验 `base_url` 为 http/https、无 userinfo、无 fragment；`id` 仅允许小写字母数字下划线连字符；`search`/`fetch` 路径必须以 `/` 开头且不得包含 `..` 或协议；`method` 仅允许 GET/POST；不允许声明任意目标 URL。
2. **出站请求约束**：
   - 所有请求 URL 由 `base_url` + 固定 `path` 拼接，禁止模板变量出现在 host 或 path 段；查询参数只经 `url.Values` 编码。
   - 复用 `fetcher.NewSafeTransport()`，禁止环境代理与私网、回环、链路本地、保留地址；对配置的 `base_url` 启动时与调用时都执行 `fetcher.ValidatePublicURL`（公网域名/公网 IP 才允许）。
   - 仅在显式 `limits.allow_redirects=true` 时允许重定向；每次重定向重新执行 `ValidatePublicURL`，且目标 host 必须在 `redirect_allow_hosts` 内，否则返回 `invalid_response`。
   - 请求体大小、响应体读取上限由 `limits.max_response_bytes` 强制（默认 8MB，硬上限 16MB），超过立即中止并返回 `invalid_response`。
   - `timeout` 默认 30s（上限 120s），用 `context.WithTimeout` 传播取消。
   - `User-Agent` 默认 `messageFeed-search/1.0`，可通过 `limits.user_agent` 覆盖，但禁止包含换行或凭据。
3. **认证注入**：
   - `AuthSchemeHeader`：仅把凭据写入声明指定的 `header`（默认 `X-API-Key`），不写 query。
   - `AuthSchemeQuery`：仅写入声明指定的 `query_param`，不写 header。
   - `AuthSchemeBearer`：`Authorization: Bearer <secret>`。
   - 日志、错误消息、`last_error` 必须调用 `sanitize(secret)` 将明文密钥替换为 `***`；`ProviderSpec` 与状态 API 永不返回密钥明文。
   - 模板变量 `{{auth_secret}}` 仅在 `AuthSpec` 支持的注入位置使用，正文模板无法引用。
4. **Fetch URL 安全**：调用前对每个 URL 执行 `fetcher.ValidatePublicURL`，去重规范化 URL，强制 `max_fetch_url_count`、`max_fetch_url_length`；对返回结果校验 URL scheme/长度，忽略响应中的 DNS 重定向到内网地址。
5. **响应解析安全**：JSON 解析限制在已读取字节切片内；不执行表达式、不解析 HTML 中的任意脚本；字段缺失返回空值而不是 panic；结果数量裁剪到 `Limits.MaxResults`；`content` 字段按 `MaxContentChars` 截断并在必要时标记 `truncated=true`。
6. **错误分类**：按 `ErrorSpec` 的 status/code 规则映射到通用 `ProviderError.Kind`；默认规则参照 Keenable：402 或 `insufficient_credits` → `insufficient_credits`，429 → `rate_limited`（解析 `Retry-After`），401 → `unauthorized`，403 → `forbidden`，5xx → `server_error`，网络错误 → `network_error`，响应结构错误 → `invalid_response`，参数错误 → `invalid_request`。未知 4xx 默认 `invalid_request`。

### 2.4 通用错误类型

```go
package searchprovider

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

type ErrorKind string

const (
	ErrorKindInvalidRequest      ErrorKind = "invalid_request"
	ErrorKindInsufficientCredits ErrorKind = "insufficient_credits"
	ErrorKindRateLimited         ErrorKind = "rate_limited"
	ErrorKindUnauthorized        ErrorKind = "unauthorized"
	ErrorKindForbidden           ErrorKind = "forbidden"
	ErrorKindServerError         ErrorKind = "server_error"
	ErrorKindNetworkError        ErrorKind = "network_error"
	ErrorKindInvalidResponse     ErrorKind = "invalid_response"
)

type ProviderError struct {
	ProviderID ProviderID
	Kind       ErrorKind
	StatusCode int
	Code       string
	Message    string
	RetryAfter time.Duration
	Err        error
}

func (e *ProviderError) Error() string {
	if e == nil {
		return ""
	}
	parts := []string{"search provider error", "provider=" + string(e.ProviderID), "kind=" + string(e.Kind)}
	if e.StatusCode > 0 {
		parts = append(parts, fmt.Sprintf("status=%d", e.StatusCode))
	}
	if strings.TrimSpace(e.Code) != "" {
		parts = append(parts, "code="+e.Code)
	}
	if strings.TrimSpace(e.Message) != "" {
		parts = append(parts, e.Message)
	}
	return strings.Join(parts, ": ")
}

func (e *ProviderError) Unwrap() error { return e.Err }

func IsInsufficientCredits(err error) bool {
	var target *ProviderError
	return errors.As(err, &target) && target.Kind == ErrorKindInsufficientCredits
}

func IsRetryableProviderError(err error) bool {
	var target *ProviderError
	if !errors.As(err, &target) {
		return false
	}
	switch target.Kind {
	case ErrorKindInsufficientCredits, ErrorKindRateLimited, ErrorKindUnauthorized,
		ErrorKindForbidden, ErrorKindServerError, ErrorKindNetworkError:
		return true
	default:
		return false
	}
}
```

## 3. 数据模型与平滑迁移

### 3.1 设计目标与命名

新表统一使用 `search_` 前缀：

- `search_user_providers`：每用户每搜索源的配置、密钥密文、额度缓存与健康状态
- `search_user_preferences`：每用户全局搜索偏好、搜索/抓取优先级回退链表、正文补全与主动发现开关
- `search_daily_usage`：每用户每搜索源每日调用与额度消耗
- `items.search_enriched_at`、`items.search_enrichment_provider`：通用正文补全标记，替代 `items.keenable_enriched_at`
- 迁移编号：`000070_expand_search_providers`（expand），`000071_contract_drop_legacy_keenable_tables`（contract，延迟执行）

### 3.2 Expand 迁移完整 DDL

`migrations/000070_expand_search_providers.up.sql`：

```sql
-- Expand 阶段：新增通用搜索源表、偏好表与条目补全列，并把现有 Keenable 数据原样复制过来。
-- 旧表 keenable_user_settings、keenable_daily_usage 与 items.keenable_enriched_at 保留不删除。

CREATE TABLE IF NOT EXISTS search_user_providers (
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider_id TEXT NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    auth_ciphertext TEXT NOT NULL DEFAULT '',
    auth_hint TEXT NOT NULL DEFAULT '',
    crypto_namespace TEXT NOT NULL DEFAULT '',
    config_overrides_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    daily_call_limit INTEGER NOT NULL DEFAULT 100,
    rps_limit INTEGER NOT NULL DEFAULT 2,
    credits_remaining DOUBLE PRECISION,
    credits_updated_at TIMESTAMPTZ,
    backoff_until TIMESTAMPTZ,
    consecutive_failures INTEGER NOT NULL DEFAULT 0,
    last_error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, provider_id),
    CONSTRAINT chk_search_user_providers_provider_id
        CHECK (provider_id ~ '^[a-z0-9][a-z0-9_-]{0,63}$'),
    CONSTRAINT chk_search_user_providers_rps
        CHECK (rps_limit BETWEEN 1 AND 50),
    CONSTRAINT chk_search_user_providers_daily
        CHECK (daily_call_limit BETWEEN 1 AND 1000000)
);

CREATE TABLE IF NOT EXISTS search_user_preferences (
    user_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    search_provider_order_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    fetch_provider_order_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    fallback_to_builtin_web BOOLEAN NOT NULL DEFAULT TRUE,
    enrichment_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    enrichment_daily_limit INTEGER NOT NULL DEFAULT 30,
    discovery_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    discovery_keywords_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    discovery_interval_minutes INTEGER NOT NULL DEFAULT 120,
    discovery_max_results INTEGER NOT NULL DEFAULT 5,
    last_discovery_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT chk_search_preferences_enrichment_limit
        CHECK (enrichment_daily_limit BETWEEN 0 AND 1000000),
    CONSTRAINT chk_search_preferences_discovery_interval
        CHECK (discovery_interval_minutes BETWEEN 1 AND 525600),
    CONSTRAINT chk_search_preferences_discovery_results
        CHECK (discovery_max_results BETWEEN 1 AND 50)
);

CREATE TABLE IF NOT EXISTS search_daily_usage (
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider_id TEXT NOT NULL,
    usage_date DATE NOT NULL,
    total_calls INTEGER NOT NULL DEFAULT 0,
    search_calls INTEGER NOT NULL DEFAULT 0,
    fetch_calls INTEGER NOT NULL DEFAULT 0,
    enrichment_calls INTEGER NOT NULL DEFAULT 0,
    discovery_calls INTEGER NOT NULL DEFAULT 0,
    agent_calls INTEGER NOT NULL DEFAULT 0,
    credits_spent DOUBLE PRECISION NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, provider_id, usage_date)
);

CREATE INDEX IF NOT EXISTS idx_search_daily_usage_usage_date
    ON search_daily_usage (usage_date);

CREATE INDEX IF NOT EXISTS idx_search_user_providers_enabled
    ON search_user_providers (provider_id, user_id)
    WHERE enabled = TRUE;

ALTER TABLE items ADD COLUMN IF NOT EXISTS search_enriched_at TIMESTAMPTZ;
ALTER TABLE items ADD COLUMN IF NOT EXISTS search_enrichment_provider TEXT NOT NULL DEFAULT '';

-- 1) 迁移 Keenable 设置：保留原密文、掩码、配额与健康状态，记录原始命名空间。
INSERT INTO search_user_providers (
    user_id, provider_id, enabled, auth_ciphertext, auth_hint, crypto_namespace,
    config_overrides_json, daily_call_limit, rps_limit,
    credits_remaining, credits_updated_at, backoff_until,
    consecutive_failures, last_error, created_at, updated_at
)
SELECT
    user_id, 'keenable', enabled, api_key_ciphertext, api_key_hint, 'keenable',
    '{}'::jsonb, daily_call_limit, rps_limit,
    credits_remaining, credits_updated_at, backoff_until,
    consecutive_failures, last_error, created_at, updated_at
FROM keenable_user_settings
ON CONFLICT (user_id, provider_id) DO NOTHING;

-- 2) 迁移 Keenable 全局偏好（正文补全与主动发现配置迁移到用户偏好表）。
INSERT INTO search_user_preferences (
    user_id, search_provider_order_json, fetch_provider_order_json,
    fallback_to_builtin_web, enrichment_enabled, enrichment_daily_limit,
    discovery_enabled, discovery_keywords_json, discovery_interval_minutes,
    discovery_max_results, last_discovery_at, created_at, updated_at
)
SELECT
    user_id, '["keenable"]'::jsonb, '["keenable"]'::jsonb,
    TRUE, enrichment_enabled, enrichment_daily_limit,
    discovery_enabled, discovery_keywords_json, discovery_interval_minutes,
    discovery_max_results, last_discovery_at, created_at, updated_at
FROM keenable_user_settings
ON CONFLICT (user_id) DO NOTHING;

-- 3) 迁移每日用量；旧表没有 provider 维度，统一归属 provider_id='keenable'。
INSERT INTO search_daily_usage (
    user_id, provider_id, usage_date, total_calls, search_calls, fetch_calls,
    enrichment_calls, discovery_calls, agent_calls, credits_spent, updated_at
)
SELECT
    user_id, 'keenable', usage_date, total_calls, search_calls, fetch_calls,
    enrichment_calls, discovery_calls, agent_calls, credits_spent, updated_at
FROM keenable_daily_usage
ON CONFLICT (user_id, provider_id, usage_date) DO NOTHING;

-- 4) 迁移条目补全标记；保留旧列直到 contract 阶段。
UPDATE items
SET search_enriched_at = keenable_enriched_at,
    search_enrichment_provider = CASE WHEN keenable_enriched_at IS NOT NULL THEN 'keenable' ELSE '' END
WHERE keenable_enriched_at IS NOT NULL
  AND search_enriched_at IS NULL;

-- 5) 授权与 RLS，与 000065 的 tenant_isolation 模式保持一致。
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'messagefeed_app') THEN
        EXECUTE 'GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE public.search_user_providers, public.search_user_preferences, public.search_daily_usage TO messagefeed_app';
        EXECUTE 'GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO messagefeed_app';
    END IF;
END $$;

DO $$
DECLARE
    tenant_tables TEXT[] := ARRAY['search_user_providers', 'search_user_preferences', 'search_daily_usage'];
    table_name TEXT;
BEGIN
    FOREACH table_name IN ARRAY tenant_tables LOOP
        EXECUTE format('ALTER TABLE public.%I ENABLE ROW LEVEL SECURITY', table_name);
        IF NOT EXISTS (
            SELECT 1 FROM pg_policies
            WHERE schemaname = 'public' AND tablename = table_name AND policyname = 'tenant_isolation'
        ) THEN
            EXECUTE format(
                $fmt$CREATE POLICY tenant_isolation ON public.%I USING (user_id = NULLIF(current_setting('app.current_user_id', true), '')::BIGINT) WITH CHECK (user_id = NULLIF(current_setting('app.current_user_id', true), '')::BIGINT)$fmt$,
                table_name
            );
        END IF;
    END LOOP;
END $$;
```

`migrations/000070_expand_search_providers.down.sql` 只删除新表/新列与索引，不删除旧 `keenable_*` 表；在回滚场景下旧表仍完整保留：

```sql
DROP INDEX IF EXISTS idx_search_daily_usage_usage_date;
DROP INDEX IF EXISTS idx_search_user_providers_enabled;
ALTER TABLE items DROP COLUMN IF EXISTS search_enrichment_provider;
ALTER TABLE items DROP COLUMN IF EXISTS search_enriched_at;
DROP TABLE IF EXISTS search_daily_usage;
DROP TABLE IF EXISTS search_user_preferences;
DROP TABLE IF EXISTS search_user_providers;
```

### 3.3 加密命名空间兼容与写时升级

现有 Keenable 密文由 `agentLLMConfigCodec` 生成：

- key = `sha256("keenable:" + secret)`
- 密文格式 = `v1.` + `base64.RawURLEncoding(nonce || AES-256-GCM(plaintext))`
- AAD = 空

迁移后的 `search_user_providers.crypto_namespace` 对 Keenable 行填 `'keenable'`，新写入的其他源默认使用 `'search_provider:v1'`。解密与升级流程如下：

```go
type SearchCredentialCodec struct {
	secret     string
	configured bool
	codecs     map[string]agentLLMConfigCodec // namespace -> codec
}

func NewSearchCredentialCodec(secret string) SearchCredentialCodec {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return SearchCredentialCodec{}
	}
	return SearchCredentialCodec{
		secret:     secret,
		configured: true,
		codecs: map[string]agentLLMConfigCodec{
			"keenable":           newAgentLLMConfigCodecWithNamespace(secret, "keenable"),
			"search_provider:v1": newAgentLLMConfigCodecWithNamespace(secret, "search_provider:v1"),
		},
	}
}

// Open 优先按存储的命名空间解密；空命名空间依次尝试新命名空间与旧 Keenable 命名空间。
// 返回实际解密的命名空间用于写时升级判断。
func (c SearchCredentialCodec) Open(ciphertext, storedNamespace string) (plaintext string, usedNamespace string, err error) {
	namespaces := []string{}
	if strings.TrimSpace(storedNamespace) != "" {
		namespaces = append(namespaces, strings.TrimSpace(storedNamespace))
	} else {
		namespaces = append(namespaces, "search_provider:v1", "keenable")
	}
	for _, namespace := range namespaces {
		codec, ok := c.codecs[namespace]
		if !ok {
			continue
		}
		value, openErr := codec.Open(ciphertext)
		if openErr == nil {
			return value, namespace, nil
		}
	}
	return "", "", domain.NewAppError(domain.ErrorKindInvalidInput, "search_provider_ciphertext_invalid", "provider credential ciphertext is invalid", "service.search_provider.decode", false, nil)
}

// Seal 新写入统一使用 search_provider:v1。
func (c SearchCredentialCodec) Seal(plaintext string) (ciphertext, namespace string, err error) {
	if !c.configured {
		return "", "", domain.NewAppError(domain.ErrorKindUnavailable, "search_provider_secret_required", "server encryption secret is required", "service.search_provider.seal", false, nil)
	}
	sealed, err := c.codecs["search_provider:v1"].Seal(plaintext)
	return sealed, "search_provider:v1", err
}
```

行为约定：

1. 读取 Keenable 遗留行（`crypto_namespace='keenable'` 或空）时，先用 `keenable` 解密成功；不要求用户重新填写 Key。
2. 对成功用旧命名空间解密的行，在安全的持久化时机（下一次配置更新、调用成功后或后台惰性修复任务）重新 `Seal` 为 `search_provider:v1` 并更新 `auth_ciphertext`、`auth_hint` 与 `crypto_namespace`；单条更新使用 `WHERE user_id=? AND provider_id=? AND auth_ciphertext=?` 防止并发覆盖。
3. 新旧命名空间共用 `AgentLLMConfigSecretFromConfig`：优先 `LLM_CONFIG_SECRET`，其次 `AUTH_OWNER_PASSWORD`，最后 `LLM_API_KEY`，不新增强制全局环境变量。缺少密钥时 `can_save=false`，服务启动，读取旧密文失败时返回明确错误，不删除密文。
4. 保存新 Key 时同时重置 `backoff_until`、`consecutive_failures`、`last_error`、`credits_remaining`、`credits_updated_at`，语义与现有 `UpdateSettings` 一致；首次保存非空 Key 且未显式传 `enabled` 时自动置 `enabled=true`。

### 3.4 零停机迁移与双读写顺序

1. **阶段 A（expand）**：执行 `000070_expand_search_providers`。DDL 只新增表、列、索引、触发器/RLS，不删除旧表；回填使用 `ON CONFLICT DO NOTHING`，可重复执行；不锁业务热表长时间写入。
2. **阶段 B（双读兼容版本发布）**：
   - 新服务先读 `search_*` 表；当 `provider_id='keenable'` 行不存在时，回退读取旧 `keenable_user_settings` 并立即按原密文、原掩码、`crypto_namespace='keenable'` 插入新表（惰性回填），再按旧命名空间解密，不丢 Key。
   - 写操作同时写新表与旧 `keenable_*` 表（兼容旧实例或回滚窗口）；新表使用通用命名空间，旧表保持旧命名空间；旧表写入失败只告警不回滚新表部署，后续由校验任务修复。
3. **阶段 C（切换 Worker 与工具）**：Worker 只从 `search_*` 表读取用户；Agent 工具统一读 `SearchProviderRouter`；旧 HTTP 路由 `/api/v1/keenable/settings` 保留适配层，内部转调通用 service，继续读写 provider `keenable` 对应行。
4. **阶段 D（contract，延迟至少一个发布周期）**：确认新表与旧表行数、密文可解密率、用量差异、工具调用无旧表读取后，执行 `migrations/000071_contract_drop_legacy_keenable_tables.{up,down}.sql`：
   - `up`：备份校验后 `DROP TABLE keenable_daily_usage`、`DROP TABLE keenable_user_settings`、`ALTER TABLE items DROP COLUMN keenable_enriched_at`
   - `down`：重建旧表或从备份恢复（只作为应急资产，常规回滚优先恢复备份）
   - 迁移前检查清单：`search_user_providers` 行数 ≥ `keenable_user_settings`；`search_user_preferences` 行数 ≥ `keenable_user_settings`；`search_daily_usage` 按 `provider_id='keenable'` 汇总的调用数 ≥ 旧表历史汇总；所有旧密文在 `keenable` 命名空间可解密或已被惰性升级。

## 4. 设置页通用化

### 4.1 通用后端 API 契约

#### 4.1.1 路由

| 方法 | 路径 | 用途 |
| --- | --- | --- | --- |
| `GET` | `/api/v1/search/providers` | 返回注册表中全部可用搜索源目录与配置字段描述 |
| `GET` | `/api/v1/search/settings` | 返回当前用户的全部搜索源状态、偏好与优先级链 |
| `PUT` | `/api/v1/search/settings/providers/{provider_id}` | 更新指定源开关、Key、限额、配置覆盖项 |
| `DELETE` | `/api/v1/search/settings/providers/{provider_id}/key` | 清除指定源 Key 并自动禁用该源 |
| `PUT` | `/api/v1/search/settings/preferences` | 保存搜索/抓取优先级链、内置回退开关、正文补全与主动发现配置 |
| `GET/PUT` | `/api/v1/keenable/settings` | 过渡期兼容适配，内部映射到 `provider_id=keenable` 与通用偏好字段 |

所有路由沿用现有 `Cache-Control: no-store`、仅允许已登录用户访问自己的 `user_id` 数据、PUT JSON 内容类型校验与 16KB 请求体上限。

#### 4.1.2 Go DTO 与服务接口

```go
package service

type SearchProviderCatalogEntry struct {
	ID           string                        `json:"id"`
	Name         string                        `json:"name"`
	Description  string                        `json:"description,omitempty"`
	Capabilities []string                      `json:"capabilities"`
	AuthFields   []searchprovider.AuthFieldSpec `json:"auth_fields"`
	Defaults     SearchProviderDefaults        `json:"defaults"`
	Builtin      bool                          `json:"builtin"`
}

type SearchProviderDefaults struct {
	DailyCallLimit       int `json:"daily_call_limit"`
	RPSLimit             int `json:"rps_limit"`
	EnrichmentDailyLimit int `json:"enrichment_daily_limit"`
}

type SearchProviderStatus struct {
	ProviderID               string     `json:"provider_id"`
	Name                     string     `json:"name"`
	Capabilities             []string   `json:"capabilities"`
	CanSave                  bool       `json:"can_save"`
	Configured               bool       `json:"configured"`
	HasCredential            bool       `json:"has_credential"`
	Enabled                  bool       `json:"enabled"`
	CredentialHint           string     `json:"credential_hint"`
	DailyCallLimit           int        `json:"daily_call_limit"`
	RPSLimit                 int        `json:"rps_limit"`
	CreditsRemaining         *float64   `json:"credits_remaining"`
	CreditsUpdatedAt         *time.Time `json:"credits_updated_at"`
	BackoffUntil             *time.Time `json:"backoff_until"`
	ConsecutiveFailures      int        `json:"consecutive_failures"`
	LastError                string     `json:"last_error"`
	TodayUsage               SearchDailyUsageStatus `json:"today_usage"`
	Restricted               bool       `json:"restricted"`
	RestrictionReason        string     `json:"restriction_reason,omitempty"`
}

type SearchDailyUsageStatus struct {
	UsageDate       string  `json:"usage_date"`
	TotalCalls      int     `json:"total_calls"`
	SearchCalls     int     `json:"search_calls"`
	FetchCalls      int     `json:"fetch_calls"`
	EnrichmentCalls int     `json:"enrichment_calls"`
	DiscoveryCalls  int     `json:"discovery_calls"`
	AgentCalls      int     `json:"agent_calls"`
	CreditsSpent    float64 `json:"credits_spent"`
}

type SearchPreferencesStatus struct {
	SearchProviderOrder      []string   `json:"search_provider_order"`
	FetchProviderOrder       []string   `json:"fetch_provider_order"`
	FallbackToBuiltinWeb     bool       `json:"fallback_to_builtin_web"`
	EnrichmentEnabled        bool       `json:"enrichment_enabled"`
	EnrichmentDailyLimit     int        `json:"enrichment_daily_limit"`
	DiscoveryEnabled         bool       `json:"discovery_enabled"`
	DiscoveryKeywords        []string   `json:"discovery_keywords"`
	DiscoveryIntervalMinutes int        `json:"discovery_interval_minutes"`
	DiscoveryMaxResults      int        `json:"discovery_max_results"`
	LastDiscoveryAt          *time.Time `json:"last_discovery_at"`
}

type SearchSettingsResponse struct {
	Catalog      []SearchProviderCatalogEntry `json:"catalog"`
	Providers    []SearchProviderStatus       `json:"providers"`
	Preferences  SearchPreferencesStatus      `json:"preferences"`
	BuiltinWeb   SearchBuiltinWebStatus        `json:"builtin_web"`
}

type SearchBuiltinWebStatus struct {
	SearchBackend    string `json:"search_backend"`
	ExtractBackend   string `json:"extract_backend"`
	Available        bool   `json:"available"`
}

type UpdateSearchProviderInput struct {
	Enabled          *bool             `json:"enabled"`
	APIKey           *string           `json:"api_key"`
	ClearAPIKey      bool              `json:"clear_api_key"`
	DailyCallLimit   *int              `json:"daily_call_limit"`
	RPSLimit         *int              `json:"rps_limit"`
	ConfigOverrides  map[string]string `json:"config_overrides"`
}

type UpdateSearchPreferencesInput struct {
	SearchProviderOrder      *[]string `json:"search_provider_order"`
	FetchProviderOrder       *[]string `json:"fetch_provider_order"`
	FallbackToBuiltinWeb     *bool     `json:"fallback_to_builtin_web"`
	EnrichmentEnabled        *bool     `json:"enrichment_enabled"`
	EnrichmentDailyLimit     *int      `json:"enrichment_daily_limit"`
	DiscoveryEnabled         *bool     `json:"discovery_enabled"`
	DiscoveryKeywords        *[]string `json:"discovery_keywords"`
	DiscoveryIntervalMinutes *int      `json:"discovery_interval_minutes"`
	DiscoveryMaxResults      *int      `json:"discovery_max_results"`
}

type SearchProviderSettingsService interface {
	ListCatalog(ctx context.Context) ([]SearchProviderCatalogEntry, error)
	GetSettings(ctx context.Context, userID int64) (SearchSettingsResponse, error)
	UpdateProvider(ctx context.Context, userID int64, providerID searchprovider.ProviderID, input UpdateSearchProviderInput) (SearchProviderStatus, error)
	ClearProviderKey(ctx context.Context, userID int64, providerID searchprovider.ProviderID) (SearchProviderStatus, error)
	UpdatePreferences(ctx context.Context, userID int64, input UpdateSearchPreferencesInput) (SearchPreferencesStatus, error)
}
```

`GET /api/v1/search/settings` 响应示例：

```json
{
  "code": 0,
  "data": {
    "catalog": [
      {
        "id": "keenable",
        "name": "Keenable",
        "capabilities": ["search", "fetch"],
        "auth_fields": [{"name": "api_key", "label": "API Key", "required": true, "secret": true}],
        "defaults": {"daily_call_limit": 100, "rps_limit": 2, "enrichment_daily_limit": 30},
        "builtin": true
      },
      {
        "id": "free_search",
        "name": "FreeSearch",
        "capabilities": ["search", "fetch"],
        "auth_fields": [{"name": "api_key", "label": "API Key", "required": true, "secret": true}],
        "defaults": {"daily_call_limit": 100, "rps_limit": 2, "enrichment_daily_limit": 30},
        "builtin": false
      }
    ],
    "providers": [
      {
        "provider_id": "keenable",
        "name": "Keenable",
        "capabilities": ["search", "fetch"],
        "can_save": true,
        "configured": true,
        "has_credential": true,
        "enabled": true,
        "credential_hint": "abcd****wxyz",
        "daily_call_limit": 100,
        "rps_limit": 2,
        "credits_remaining": 12.5,
        "credits_updated_at": "2026-12-23T12:00:00Z",
        "backoff_until": null,
        "consecutive_failures": 0,
        "last_error": "",
        "today_usage": {
          "usage_date": "2026-12-23",
          "total_calls": 2,
          "search_calls": 1,
          "fetch_calls": 1,
          "enrichment_calls": 0,
          "discovery_calls": 0,
          "agent_calls": 0,
          "credits_spent": 0.5
        },
        "restricted": false
      }
    ],
    "preferences": {
      "search_provider_order": ["keenable", "free_search"],
      "fetch_provider_order": ["keenable"],
      "fallback_to_builtin_web": true,
      "enrichment_enabled": false,
      "enrichment_daily_limit": 30,
      "discovery_enabled": false,
      "discovery_keywords": [],
      "discovery_interval_minutes": 120,
      "discovery_max_results": 5,
      "last_discovery_at": null
    },
    "builtin_web": {
      "search_backend": "web_search（DuckDuckGo / Bing HTML）",
      "extract_backend": "web_extract（直接抓取 + Jina Reader）",
      "available": true
    }
  }
}
```

接口行为约定：

- `PUT /providers/{provider_id}`：单源 Key 非空且未显式传 `enabled` 时自动置 `enabled=true`；显式 `enabled=false` 保持关闭；`clear_api_key=true` 或 `DELETE .../key` 清空密文并强制关闭，同时从搜索/抓取优先级链移除该源。`api_key` 明文只进入内存和加密写库，响应永不回显。
- `PUT /preferences`：校验 `search_provider_order`/`fetch_provider_order` 中每个 ID 都存在于注册表且拥有对应能力；去重并保留用户顺序；未知 ID 返回 `400 search_provider_unknown`，能力不匹配返回 `400 search_provider_capability_mismatch`。
- 任何 `provider_id` 都只允许注册表内 ID，防止通过路径参数访问任意来源；服务层按 `auth.User.ID` 过滤，数据库层由 `tenant_isolation` RLS 保底。
- 过渡期 `/api/v1/keenable/settings` 的 GET/PUT 通过适配层读写 `provider_id='keenable'` 与通用偏好，返回旧的 `KeenableSettingsStatus` 字段形状，供旧前端版本使用。

### 4.2 前端设置页信息架构与交互

#### 4.2.1 文件组织

```text
web/src/api/searchProviders.ts
web/src/components/settings/SettingsSearchProvidersSection.vue
web/src/components/settings/SettingsSearchProviderCard.vue
web/src/components/settings/SettingsSearchPriorityChain.vue
web/src/components/settings/SettingsSearchProviderUsage.vue
```

旧的 `SettingsKeenableSection.vue` 与 `web/src/api/keenable.ts` 在过渡期保留，内部改为调用通用 API 或保持旧 API 适配；当通用设置页覆盖 Keenable 全部能力后删除旧组件（删除属于后续阶段，不在设计阶段执行）。

#### 4.2.2 TypeScript 接口签名

```ts
export interface SearchProviderAuthField {
  name: string
  label: string
  required: boolean
  secret: boolean
  placeholder?: string
}

export interface SearchProviderCatalogEntry {
  id: string
  name: string
  description?: string
  capabilities: Array<'search' | 'fetch'>
  auth_fields: SearchProviderAuthField[]
  defaults: {
    daily_call_limit: number
    rps_limit: number
    enrichment_daily_limit: number
  }
  builtin: boolean
}

export interface SearchDailyUsageStatus {
  usage_date: string
  total_calls: number
  search_calls: number
  fetch_calls: number
  enrichment_calls: number
  discovery_calls: number
  agent_calls: number
  credits_spent: number
}

export interface SearchProviderStatus {
  provider_id: string
  name: string
  capabilities: Array<'search' | 'fetch'>
  can_save: boolean
  configured: boolean
  has_credential: boolean
  enabled: boolean
  credential_hint: string
  daily_call_limit: number
  rps_limit: number
  credits_remaining?: number | null
  credits_updated_at?: string | null
  backoff_until?: string | null
  consecutive_failures: number
  last_error: string
  today_usage: SearchDailyUsageStatus
  restricted: boolean
  restriction_reason?: string
}

export interface SearchPreferencesStatus {
  search_provider_order: string[]
  fetch_provider_order: string[]
  fallback_to_builtin_web: boolean
  enrichment_enabled: boolean
  enrichment_daily_limit: number
  discovery_enabled: boolean
  discovery_keywords: string[]
  discovery_interval_minutes: number
  discovery_max_results: number
  last_discovery_at?: string | null
}

export interface SearchSettingsResponse {
  catalog: SearchProviderCatalogEntry[]
  providers: SearchProviderStatus[]
  preferences: SearchPreferencesStatus
  builtin_web: {
    search_backend: string
    extract_backend: string
    available: boolean
  }
}

export interface UpdateSearchProviderInput {
  enabled?: boolean
  api_key?: string
  clear_api_key?: boolean
  daily_call_limit?: number
  rps_limit?: number
  config_overrides?: Record<string, string>
}

export interface UpdateSearchPreferencesInput {
  search_provider_order?: string[]
  fetch_provider_order?: string[]
  fallback_to_builtin_web?: boolean
  enrichment_enabled?: boolean
  enrichment_daily_limit?: number
  discovery_enabled?: boolean
  discovery_keywords?: string[]
  discovery_interval_minutes?: number
  discovery_max_results?: number
}

export async function listSearchProviders(): Promise<SearchProviderCatalogEntry[]>
export async function getSearchSettings(): Promise<SearchSettingsResponse>
export async function updateSearchProvider(providerId: string, input: UpdateSearchProviderInput): Promise<SearchProviderStatus>
export async function clearSearchProviderKey(providerId: string): Promise<SearchProviderStatus>
export async function updateSearchPreferences(input: UpdateSearchPreferencesInput): Promise<SearchPreferencesStatus>
```

#### 4.2.3 页面交互设计

1. **左侧/顶部源列表**：由 catalog 动态渲染，无需为每个新源写前端代码。每个源显示：名称、能力标签（搜索/正文提取）、配置状态（未配置/已配置未启用/运行中/退避中/额度已用完）、掩码 credential_hint、是否内置。
2. **单源配置卡片**：
   - 根据 `auth_fields` 渲染输入项；`secret=true` 的输入使用 `type="password"` 且 `autocomplete="off"`，保存后清空输入框；
   - 沿用 `SettingsKeenableSection.vue` 已验证的自动启用逻辑：当前源未配置或未启用时，输入非空 Key 自动打开该源开关；用户手动关闭后记录 `enabledTouched`，直到重新加载或清除 Key 才重置；
   - 展示 `daily_call_limit`、`rps_limit`、`config_overrides` 可编辑项；保存成功文案区分“已保存并启用”与“已保存（当前未启用）”；
   - 清除 Key 按钮调用 `clearSearchProviderKey(providerId)`，成功后将开关置为关闭并从优先级链中移除。
3. **优先级与回退链面板**：
   - 分别展示“搜索优先级链”和“正文提取优先级链”；每行显示已启用且具备对应能力的源，支持拖拽或上下移动排序；
   - 未启用、无能力、未配置的源不可加入链，或以灰色“未就绪”显示；
   - 末尾固定显示“内置 web_search / web_extract 回退”，提供 `fallback_to_builtin_web` 开关；
   - 保存失败时保留用户当前排序并显示字段级错误，不回滚用户输入。
4. **按源状态与用量卡片**：
   - 每个源显示 `today_usage.total_calls / daily_call_limit`、`credits_remaining`、`backoff_until`、`consecutive_failures`、`last_error`；
   - `restricted=true` 时显示 `restriction_reason` 与“自动跳过并回退下一源”的说明；
   - 正文补全与主动发现保持全局设置区，说明其会按对应用户优先级链自动选择源。
5. **路由与设置页替换策略**：
   - `SettingsView.vue` 新增标签 `{ id: 'search', title: '搜索源', path: '/settings/search' }`；
   - 路由保留旧 `/settings/keenable` 重定向到 `/settings/search`（或保留同一组件别名），避免已有书签失效；
   - `SettingsKeenableSection.vue` 的能力由新组件覆盖后，移除旧标签和旧路由，API 适配层继续保留一个发布周期。

## 5. 工具层演进

### 5.1 统一工具层目标

工具层对模型只暴露与搜索源无关的统一语义工具，底层通过 `SearchProviderRouter` 按用户优先级链选择具体搜索源；现有 `keenable_search`/`keenable_fetch` 作为兼容别名保留一个过渡版本。

统一能力与工具名：

| 统一能力 Key | 统一工具名 | 兼容旧工具名 | 作用 |
| --- | --- | --- | --- |
| `search.web` | `web_search` | `keenable_search`、旧 `web_search` | 按用户搜索优先级链检索网页 |
| `search.web_extract` | `web_extract` | `keenable_fetch`、旧 `web_extract` | 按用户正文提取优先级链抓取网页正文 |

旧的 `web.search`、`web.extract_page`、`keenable.search`、`keenable.fetch` 在 `internal/agent/runtime.go` 中继续注册为别名能力，映射到统一的 `search.web`/`search.web_extract` 执行器，避免已有技能和测试立即失效。

### 5.2 统一 Go 接口签名

```go
type SearchCallKind string

const (
	SearchCallKindSearch     SearchCallKind = "search"
	SearchCallKindFetch      SearchCallKind = "fetch"
	SearchCallKindEnrichment SearchCallKind = "enrichment"
	SearchCallKindDiscovery  SearchCallKind = "discovery"
	SearchCallKindAgent      SearchCallKind = "agent"
)

type SearchRouter interface {
	Search(ctx context.Context, userID int64, source SearchCallKind, request searchprovider.SearchRequest) (searchprovider.SearchResponse, error)
	Fetch(ctx context.Context, userID int64, source SearchCallKind, request searchprovider.FetchRequest) (searchprovider.FetchResponse, error)
	Status(ctx context.Context, userID int64, webSearchMode string) (UserSearchStatus, error)
}

type UserSearchStatus struct {
	WebSearchMode        string
	EffectiveSearchID    string
	EffectiveFetchID     string
	SearchChain          []SearchChainEntry
	FetchChain           []SearchChainEntry
	BuiltinSearchBackend string
	BuiltinFetchBackend  string
	Context              string // <search_backend_status> 文本
}

type SearchChainEntry struct {
	ProviderID      string
	Name            string
	Capabilities    []string
	Configured      bool
	Enabled         bool
	Restricted      bool
	RestrictionText string
	CreditsRemaining *float64
	DailyUsed       int
	DailyLimit      int
	BackoffUntil    *time.Time
	WillTry         bool
}
```

### 5.3 Agent 工具签名与路由算法

无条件注册的统一工具定义（`internal/agent/runtime.go`、`internal/service/agent_pi_tools.go`、`agent-engine/src/tools.ts`）：

```text
web_search(
  query: string,
  max_results?: integer (1..50),
  published_after?: string,
  mode?: "auto" | "realtime" | "pro",
  provider?: string              // 可选，仅显式指定单个源；默认按优先级链
) -> {
  results: Array<{ title, url, snippet, published_at, acquired_at, provider_id }>,
  usage: { credits_remaining?: number },
  provider_id: string,
  fallback_used: boolean,
  attempts: Array<{ provider_id, error_kind?, status? }>
}

web_extract(
  urls?: string[], max_chars?: integer, prompt?: string, provider?: string
) -> {
  results: Array<{
    url, title, content, status, error, truncated, total_chars, provider_id
  }>,
  usage: { credits_remaining?: number },
  provider_id: string,
  fallback_used: boolean,
  attempts: Array<{provider_id, error_kind?}>
}
```

具体 JSON Schema 在 `agent-engine/src/tools.ts` 中以 TypeBox 定义，`keenable_search`/`keenable_fetch` 的旧参数通过同一个解析器转换为统一请求：`keenable_search` 的 `mode=pro|realtime` 透传给支持模式的源，不支持模式的源忽略该字段；`keenable_fetch` 的 `urls` 数组按支持批量与逐 URL 的源分别适配。

路由执行步骤（`internal/service/search_router.go`）：

1. 读取用户 `search_user_preferences` 或 `fetch_provider_order`；若无偏好，默认使用内置 `web_search`/`web_extract`，或以 `keenable` 为兼容默认。
2. 按顺序筛选具备目标能力、`enabled=true`、存在可用凭据、未处于 `backoff_until`、`credits_remaining > 0` 且当日配额未满的源。
3. 对候选源逐一调用；调用前后记录用量与额度，失败时按 `ProviderError.Kind` 归类：
   - `insufficient_credits`、`rate_limited`、`unauthorized`、`forbidden`、`server_error`、`network_error`：记录该源退避/错误并尝试下一源；
   - `invalid_request`、`invalid_response`：记录错误；参数类错误直接返回给模型，不重试其他源（除非用户显式 `provider` 为空且失败源自身体积/能力不匹配，可尝试下一源）。
4. 所有用户源不可用时，如果 `fallback_to_builtin_web=true`，执行现有内置链：`web_search` 按 SearXNG → Firecrawl → Tavily → DuckDuckGo HTML → Google News RSS → Bing News RSS（若开启）；直连 Bing HTML 已默认禁用，仅在 `WEB_SEARCH_BING_HTML_ENABLED=true` 时启用。`web_extract` 统一按 **静态抓取（`extractAgentWebPage`，稀疏阈值 180 rune） → 用户已配置 Fetch Provider（如 `keenable_fetch`） → Jina Reader（启用时）** 自动降级。多语种路由严格遵循用户唯一 `search_provider_order_json`，仅在链内结合 `languages` / `preferred_for_cjk` 做筛选或软加权。
5. 返回结果时附带 `provider_id`、`fallback_used` 与 `attempts`；文本结果开头写“搜索提供方：<name>（<id>）”或“回退到内置搜索后端”，并保留每条结果的原始 URL，不伪造来源。
6. 只有显式传 `provider` 参数时限制到该源；若该源不可用则直接返回明确错误，不越过用户指定源静默切换。

### 5.4 过渡期兼容

- **工具名称兼容**：`keenable_search`/`keenable_fetch` 继续存在于 `PHASE_TOOL_ALLOWLIST` 与系统提示词中，调用分发到统一 `web_search`/`web_extract` 执行器，并在返回结果中保留旧工具名与 capability 字段，直到所有技能与测试迁移完成。
- **参数兼容**：旧参数 `mode`、`max_results`、`published_after`、`snippet_max_length`、`urls`、`max_chars`、`prompt` 全部被统一解析器接受；新增字段保持可选。
- **返回兼容**：原有 `keenable_search` 的 `StructuredContent.results`、`credits_remaining` 与 `keenable_fetch` 的 `results[].content/truncated/total_chars` 字段继续保留，同时新增 `provider_id`、`fallback_used`、`attempts`。
- **技能兼容**：`agent-engine/skills/*` 中引用 `web_search`、`web_extract`、`keenable_search`、`keenable_fetch` 的技能文本无需立即改写；系统提示词统一说明“按 `<search_backend_status>` 的生效链使用工具即可”。
- **测试兼容**：`internal/agent/runtime_test.go`、`internal/service/agent_pi_keenable_tool_test.go`、`agent_pi_keenable_tool_test.go`、`agent_direct_react_test.go`、`agent-engine/src/server.test.ts` 中旧断言逐步迁移到统一工具结果结构。

### 5.5 `<search_backend_status>` 多源适配

`AgentPiTurnRequest.SearchBackendContext` 继续使用字符串透传，`agent-engine/src/session.ts` 无需改协议，只由 `SearchRouter.Status` 生成多源状态块：

```text
当前联网模式：auto（自动联网）
当前生效层级：Keenable 用户源（interactive 池）
用户搜索优先级链：1. Keenable (keenable) [可用；熔断 closed；今日 2/100；剩余额度 12.50] → 2. FreeSearch (free_search) [受限：auth_error / 熔断 open，预计恢复 2026-12-29T08:30:00Z，自动跳过] → 3. 内置 web_search（SearXNG → DuckDuckGo / Google News RSS）
用户正文提取优先级链：1. 静态抓取（extractAgentWebPage，稀疏阈值 180 rune） → 2. Keenable (keenable_fetch) → 3. Jina Reader（启用时）
调用池状态：交互池可用 98/100，后台池剩余 60/60；熔断 closed
当前生效搜索后端：Keenable (keenable)
当前生效正文提取后端：Keenable (keenable)
说明：以上为独立的内置搜索源与可插拔搜索源状态，与 MCP 配置无关；MCP 配置为空不影响上述搜索后端。
```

当某源退避或额度耗尽时，链内显示该源原因并标记“自动跳过”，当前生效后端显示下一个健康源；当无用户源健康且关闭内置回退时，状态块明确写“当前无可用联网搜索后端，请提示用户检查搜索源设置或启用内置回退”。`agent_search_backend.go` 中 `userSearchBackendStatus` 的 `KeenablePreferred` 等字段演进为通用 `SearchChainEntry` 列表，前端、工具与 Worker 共享同一份状态计算逻辑。

## 6. Worker（正文补全 / 主动发现）按用户配置选源

### 6.1 正文补全 Worker 的候选源筛选与回退

正文补全 Worker 从 `search_user_preferences.enrichment_enabled=true` 且存在至少一个健康 `fetch` 源的用户开始，每用户批量处理最近 7 天内、`search_enriched_at IS NULL` 且正文长度小于 200 rune 的条目。

候选源解析接口：

```go
type SearchProviderCandidate struct {
	Provider   searchprovider.Provider
	Spec       searchprovider.ProviderSpec
	Settings   domain.SearchUserProvider
	Credential searchprovider.AuthCredential
}

type SearchProviderCandidateResolver interface {
	ListCandidates(ctx context.Context, userID int64, capability searchprovider.Capability, now time.Time) ([]SearchProviderCandidate, error)
}

type SearchProviderExecutionService interface {
	FetchWithCandidates(ctx context.Context, userID int64, kind SearchCallKind, request searchprovider.FetchRequest, candidates []SearchProviderCandidate) (searchprovider.FetchResponse, error)
	SearchWithCandidates(ctx context.Context, userID int64, kind SearchCallKind, request searchprovider.SearchRequest, candidates []SearchProviderCandidate) (searchprovider.SearchResponse, error)
}
```

筛选顺序严格依照用户 `search_user_preferences.fetch_provider_order_json`：

1. 源在注册表中存在且 `Capabilities` 包含 `fetch`；
2. `search_user_providers.enabled = true` 且 `auth_ciphertext` 非空且可以解密；
3. `backoff_until` 为空或早于当前时间；
4. `credits_remaining` 为空（不限额）或大于 0；
5. 该源当日 `usage.total_calls < daily_call_limit`；
6. 用户全局 `enrichment_daily_limit` 尚未用满（聚合当日所有源的 `enrichment_calls` 判断）。

回退策略：

- 正常情况只调用链中第一个健康源完成整批 URLs 抓取。
- 源返回 `insufficient_credits`、`rate_limited`、`unauthorized`、`forbidden`、`server_error`、`network_error` 时，记录该源健康状态（401/403/5xx/网络错误按通用退避算法写 `backoff_until`、`consecutive_failures`、`last_error`；402/额度不足写 `credits_remaining=0`），然后把同一批尚未处理的 URLs 交给下一个候选源。
- 单个 URL 在 200 响应中返回 `status=error/paywall/not_found/blocked` 时，记录该条目失败；如果还有下一健康源，可以只对失败 URL 再尝试一次，避免把临时的单 URL 失败误判为整源失败。
- 所有候选源都失败后，把条目 `search_enriched_at` 标记为当前时间并保持 `content_snippet` 原值，防止 Worker 每轮重复抓取同一失败条目；同时记录 `search_enrichment_provider` 为空字符串。
- URL 必须通过 `fetcher.ValidatePublicURL`；非法或命中内网/保留地址的 URL 直接跳过并写入 `search_enriched_at`，不触发外部请求。

条目回写接口：

```go
type SearchEnrichmentStore interface {
	ListEnrichmentUsers(ctx context.Context, limit int) ([]domain.SearchUserPreferences, error)
	ListEnrichmentItems(ctx context.Context, userID int64, since time.Time, limit int) ([]domain.Item, error)
	UpdateItemEnrichment(ctx context.Context, userID int64, itemID int64, providerID string, contentSnippet string, enrichedAt time.Time) (bool, error)
}

func (r *SearchProviderRepository) UpdateItemEnrichment(
	ctx context.Context,
	userID int64,
	itemID int64,
	providerID string,
	contentSnippet string,
	enrichedAt time.Time,
) (bool, error)
```

SQL 写入同时维护新旧列，保证过渡期可回滚：

```sql
UPDATE items
SET content_snippet = CASE WHEN ? <> '' THEN ? ELSE content_snippet END,
    search_enriched_at = ?,
    search_enrichment_provider = ?,
    keenable_enriched_at = CASE WHEN ? = 'keenable' THEN ? ELSE keenable_enriched_at END,
    updated_at = ?
WHERE id = ?
  AND EXISTS (SELECT 1 FROM sources WHERE id = items.source_id AND user_id = ?)
```

Worker 调度沿用 `bootstrap/workers.go` 的 3 分钟周期、90 秒超时；任务锁名使用 `search_enrichment`（TTL 85s），过渡期可同时接受旧锁名 `keenable_enrichment` 作为别名。锁忙时返回空结果并静默跳过，避免多节点重复执行。

### 6.2 主动发现 Worker 的候选源筛选与虚拟源兼容

主动发现 Worker 从 `search_user_preferences.discovery_enabled=true`、关键词非空、到达 `last_discovery_at + discovery_interval_minutes` 的用户开始。

候选源筛选顺序依照 `search_provider_order_json`：

1. 注册表存在且 `Capabilities` 包含 `search`；
2. 源已启用、凭据存在且可解密；
3. 未处于 `backoff_until`、`credits_remaining > 0`、当日总调用未达到 `daily_call_limit`；
4. 对每个关键词选择链中第一个健康源执行 `SearchWithCandidates`；该源失败时按通用错误规则记录退避，并对同一关键词自动切换到下一个候选源；
5. 若所有源均不可用，则记 `UsersStopped++`，不创建条目、不更新 `last_discovery_at`，等待下一轮；
6. 搜索请求固定使用 `Mode=realtime`、`PublishedAfter` 为上次发现时间（RFC3339）或 `24h`、`MaxResults=discovery_max_results`，来源标记记录在生成条目的 `content_hash` 与事件元数据中。

虚拟来源与去重兼容：

- 为避免历史条目按 `(source_id, normalized_url)` 重复，所有用户继续使用单一稳定 URL `keenable://discovery`（域常量改名为 `domain.SearchDiscoverySourceURL`，值保持不变），`SourceType=internal`、`FetchIntervalSeconds=0`、`Name` 可迁移为“搜索源主动发现”，标签为 `keenable`、`discovery`、`search_discovery`。
- `ensureDiscoverySource` 按 `NormalizedURL` 查找已有来源，因此升级前创建的 `Keenable 主动发现` 来源会被复用，历史条目不会因升级新增来源而重复。
- `source_repository.ListDueForFetch` 与 `source_service.FetchActiveSources` 的排除条件扩展为 `messagefeed://ai/%`、`keenable://%`、`search://%`，防止未来通用前缀误入 RSS 抓取队列。
- 搜索结果构造为 `domain.Item` 后走现有 `ItemRepository.UpsertMany` 与 `item_events`；`itemCreatedEventDedupeKey` 继续按来源与 URL 去重，命中既有条目时更新内容摘要而不重复触发提醒。
- 用户偏好表 `search_user_preferences.last_discovery_at` 作为全局发现游标；若未来需要按源独立发现周期，可在 `search_user_providers.config_overrides_json` 中增加 `discovery_interval_minutes`，但默认保持全局统一，减少调用次数。

任务锁与并发隔离：

- Worker 级锁名为 `search_discovery`（TTL 115s），防止多个 `SourceWorker` 节点同时扫描；过渡期兼容旧锁名 `keenable_discovery`。
- 对单用户可选增加用户级锁 `search_discovery:user:<userID>`（TTL 120s），避免某个慢源拖住整批用户；用户级锁只包裹该用户的发现循环，锁忙时跳过该用户并留待下轮。

- 调度保持 5 分钟周期、120 秒超时；`last_discovery_at` 只在整轮成功（至少一个关键词完成）后通过 `UpdateSearchLastDiscoveryAt` 更新。

## 7. 分阶段实施计划

### 7.1 阶段划分（对齐已完成基线与并行多源演进）

| 阶段 | 状态与目标 | 主要涉及文件 / 变更 | 迁移阶段 | 风险与回滚 |
| --- | --- | --- | --- | --- |
| 阶段一 & 阶段二 | **已落地**：`web_search` 清洗/软封禁/观测/去 Bing HTML 默认链、`000069` 分池五态熔断、交互 40% / 后台 60% 隔离、活跃对话让路、有界 LRU + `singleflight` 缓存与 `SearchOrchestrator` 并行扩展口 | `internal/service/search_cache.go`、`search_provider_pipeline.go`、`keenable_service.go`、`agent_search_backend.go`、`agent_runtime_adapters.go`、`internal/repository/keenable_repository.go`、`migrations/000069_expand_keenable_pool_circuit_breaker.{up,down}.sql` | `000069`（expand，已上线） | 通过 `WEB_SEARCH_BING_HTML_ENABLED` 可控开关与 `000069.down.sql` 平滑回滚 |
| 阶段 3A | 注册表与声明式 YAML 接入并行多源（中文优先博查 Bocha、英文优先 Brave Search API / DeepSeek Search+Fetch / Serper），复用 `SearchOrchestrator` `parallel` / `sequential` 模式与五态熔断/缓存 | `internal/searchprovider/`、`config/searchproviders/*.yaml`（含 `languages`/`preferred_for_cjk`）、`internal/service/search_router.go` | 无 | 功能开关控制回退至阶段一/二内置链；自建 SearXNG 默认 `SEARXNG_TIMEOUT=12s` |
| 阶段 3B | 通用多租户数据表、设置页通用化、Worker 多源化与旧表清理 | `migrations/000070_expand_search_providers.{up,down}.sql`、`migrations/000071_contract_drop_legacy_keenable_tables.{up,down}.sql` 及 Helm 副本；通用前台设置页与 Worker | `000070`（expand）→ `000071`（contract） | `000070` 保留旧表双读写；确认线上稳定后再执行 `000071` |
| 阶段四（按观测指标触发） | 深度研究路径 RRF + 外部轻量 `/v1/rerank` API（仅 `AgentEventWatchService` Research 循环，多源 Top-20 候选零本地模型开销） | 实现自定义 `SearchResultMerger` 注入 `SearchOrchestrator` | 无 | 按开关启停，回退默认 URL 去重合并器 |

### 7.2 每阶段验收与发布门禁

1. **阶段 1**：`go test ./internal/searchprovider/...` 覆盖模板展开、SSRF 拒绝、错误分类、声明式 search/fetch、特殊适配器接口；旧 `go test ./internal/...` 保持全绿；新增 `ProviderSpec` schema 校验测试。
2. **阶段 2**：迁移在空库与含 000065 数据集的 PostgreSQL 实例上执行两次验证可重复；internal/bootstrap/migrate_test.go 的 Helm 迁移副本校验通过；旧 GET/PUT /api/v1/keenable/settings 测试全绿；密文命名空间兼容测试覆盖 keenable、search_provider:v1 与空命名空间双尝试。
3. **阶段 3**：统一工具路由测试覆盖优先级链、单源失败回退、内置回退、无可用源提示、`<search_backend_status>` 多源文本、`web_search_mode=on/auto/off`；`agent-engine` 的 `bun test` 覆盖工具 schema 与系统提示词。
4. **阶段 4**：前端 Vitest 覆盖多源卡片、优先级拖拽/排序保存、单源清除 Key、首次输入 Key 自动启用、按源用量与退避展示；Go 测试覆盖多源 Worker 回退、配额与锁隔离；构建 `npm run build` 与 `go vet` 通过。
5. **阶段 5**：contract 迁移前执行数据核对 SQL 与备份；更新架构文档与 OpenAPI；确认生产日志无旧表读写后执行删除；保留回滚镜像与数据库备份。

## 8. 假想新源端到端接入走查

以假想源 `FreeSearch` 为例，它提供标准 REST + API Key，同时支持 `search` 与 `fetch`，用于证明“只需新增声明式配置文件，0 行 Go/TS/Vue/SQL 代码改动”即可全链路接入。

### 8.1 声明式配置文件

新增文件 `config/searchproviders/free_search.yaml`：

```yaml
schema_version: "1"
id: free_search
name: FreeSearch
description: 假想免费 REST 搜索与正文抓取源，支持搜索与 Markdown 正文提取
base_url: https://api.freesearch.example/v1
capabilities:
  - search
  - fetch
auth:
  scheme: header
  header: X-API-Key
  fields:
    - name: api_key
      label: API Key
      required: true
      secret: true
      placeholder: 请输入 FreeSearch API Key
rate_limit:
  default_rps: 2
  max_rps: 5
  burst: 2
limits:
  timeout: 20s
  max_response_bytes: 4194304
  max_fetch_url_count: 10
  max_fetch_url_length: 4096
  max_results: 50
  default_results: 10
  max_content_chars: 20000
  user_agent: messageFeed-search/1.0
  allow_redirects: false
quota:
  mode: credits
  credits_field: credits_remaining
search:
  method: POST
  path: /search
  headers:
    Accept: application/json
  body:
    q: "{{query}}"
    limit: "{{max_results}}"
    freshness: "{{published_after}}"
  response:
    results_path: /data/items
    title_path: /title
    url_path: /link
    snippet_path: /snippet
    published_at_path: /published_at
    usage_path: /data
    credits_remaining_path: /data/credits_remaining
    credits_used_path: /data/credits_used
    credits_limit_path: /data/credits_limit
fetch:
  method: POST
  path: /fetch
  headers:
    Accept: application/json
  body:
    url: "{{url}}"
    max_chars: "{{max_chars}}"
  response:
    results_path: /data
    url_path: /url
    title_path: /title
    content_path: /markdown
    status_path: /status
    error_path: /error
    truncated_path: /truncated
    total_chars_path: /total_chars
    credits_remaining_path: /data/credits_remaining
errors:
  insufficient_credits:
    statuses: [402]
    codes: [insufficient_credits]
  rate_limited:
    statuses: [429]
  unauthorized:
    statuses: [401]
  forbidden:
    statuses: [403]
  server_error:
    statuses: [500, 502, 503, 504]
  invalid_request:
    statuses: [400, 422]
  message_path: /error/message
  code_path: /error/code
  retry_after_header: Retry-After
```

如果该源只支持搜索，只需从 `capabilities` 删除 `fetch` 并删除整个 `fetch` 段；注册表会把它仅列入搜索优先级链，正文提取链自动跳过它并回退到下一个支持 `fetch` 的源或内置 `web_extract`。

### 8.2 0 行代码接入步骤

1. **放置配置**：把 `free_search.yaml` 放入 `config/searchproviders/`（或挂载到 `SEARCH_PROVIDERS_DIR` 指向的只读卷）；无需修改 Go、TypeScript、Vue 或 SQL 文件。
2. **加载注册表**：重启或触发现有配置重载（设计中的 `Registry.Reload()`）后，`SearchProviderRegistry` 按 `id: free_search` 执行 `ValidateSpec`，创建 `DeclarativeHTTPProvider` 并加入目录；若 `id` 重复或 base URL 不是公网 http/https，启动时直接失败并报告配置错误。
3. **设置页自动出现**：`GET /api/v1/search/settings` 的 `catalog` 自动包含 `free_search` 及其 `auth_fields`、`capabilities`、默认限额；`SettingsSearchProvidersSection.vue` 根据目录动态渲染“FreeSearch”卡片，无需前端发版。
4. **用户配置**：用户在 FreeSearch 卡片输入 API Key，前端沿用首次输入自动开启开关逻辑；保存调用 `PUT /api/v1/search/settings/providers/free_search`，服务端用通用 `SearchCredentialCodec` 加密写入 `search_user_providers(user_id, provider_id='free_search', crypto_namespace='search_provider:v1')`。
5. **加入优先级链**：用户在优先级面板把 FreeSearch 拖到搜索链/正文提取链目标位置并保存；`PUT /api/v1/search/settings/preferences` 写入 `search_user_preferences` 的 JSONB 顺序数组，无需为 FreeSearch 新增表或列。
6. **Agent 工具生效**：Agent 的 `web_search`/`web_extract`（以及兼容别名 `keenable_search`/`keenable_fetch`）经 `SearchRouter` 读取优先级链，调用 `free_search` 的声明式 `/search` 与 `/fetch`；`<search_backend_status>` 自动显示 `FreeSearch (free_search)` 在链中的位置、额度与退避状态。
7. **搜索结果与工具结果一致**：搜索请求由 SearchProviderRouter 选择 FreeSearch 并调用声明式 /search；工具结果保留原始 URL，并在文本与结构化结果中写入 provider_id=free_search、credits_remaining 与 fallback_used。
8. **用量与退避生效**：每次调用由 `SearchProviderService` 在 `search_daily_usage(user_id, provider_id='free_search', usage_date)` 原子扣减计数并写入 `credits_remaining`；402/429/401/403/5xx/网络错误按 `ErrorSpec` 与通用退避写入 `search_user_providers.backoff_until`；设置页按源展示用量、余额与退避状态。
9. **正文补全全链路生效**：用户开启全局正文补全且 `free_search` 在 `fetch_provider_order` 中且健康时，`SearchEnrichmentWorker` 自动将其作为候选源；`free_search` 的 `/fetch` 返回 Markdown 写入 `items.search_enriched_at` 与 `items.search_enrichment_provider='free_search'`，失败时按候选链切换到下一个支持 fetch 的源。
10. **主动发现全链路生效**：用户开启全局主动发现并配置关键词后，`SearchDiscoveryWorker` 按 `search_provider_order` 选择 `free_search` 的 `/search`；结果写入虚拟来源 `keenable://discovery` 对应的用户条目与 `item_events`，不产生新的数据库表或代码分支。
11. **验证清单**：
    - 设置页目录出现 FreeSearch，Key 保存后只显示掩码且不回显明文；
    - 将该源放在搜索链首位后，`<search_backend_status>` 显示当前生效搜索后端为 FreeSearch；
    - 调用搜索返回结果包含 `provider_id=free_search` 与原始链接；
    - 模拟 402/429 后该源状态变为退避，链内标记自动跳过并落到下一个源或内置 web_search；
    - 开启正文补全后，条目 `search_enrichment_provider` 为 `free_search` 且 `content_snippet` 更新；
    - 开启主动发现后，用户虚拟来源产生条目且不出现重复 URL。

### 8.3 仅搜索源变体

若接入的是只有搜索能力的源（例如仅提供搜索 API 的 `Bocha`/`Brave` 风格服务），配置与上述一致，只需：

```yaml
schema_version: "1"
id: free_search_only
name: FreeSearch Only
base_url: https://api.freesearch-only.example/v1
capabilities: [search]
auth:
  scheme: header
  header: X-API-Key
  fields:
    - name: api_key
      label: API Key
      required: true
      secret: true
search:
  method: POST
  path: /search
  body:
    q: "{{query}}"
    limit: "{{max_results}}"
  response:
    results_path: /data/items
    title_path: /title
    url_path: /link
    snippet_path: /snippet
    published_at_path: /published_at
    credits_remaining_path: /data/credits_remaining
errors:
  insufficient_credits:
    statuses: [402]
  rate_limited:
    statuses: [429]
  unauthorized:
    statuses: [401]
  message_path: /error/message
  code_path: /error/code
```

该变体被 `SearchDiscoveryWorker` 与统一 `web_search` 路由自动识别，不会进入 `fetch` 候选链；UI 自动只显示“搜索”能力标签且不允许在 `fetch_provider_order` 中选中，符合能力声明自动生效的设计目标。
