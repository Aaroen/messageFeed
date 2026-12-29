package config

import (
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type AppRole string

const (
	AppRoleAll                  AppRole = "all"
	AppRoleAPI                  AppRole = "api"
	AppRoleSourceWorker         AppRole = "source-worker"
	AppRoleNotificationWorker   AppRole = "notification-worker"
	AppRoleAgentSchedulerWorker AppRole = "agent-scheduler-worker"
	AppRoleEmbeddingWorker      AppRole = "embedding-worker"
	AppRoleItemEventWorker      AppRole = "item-event-worker"
	AppRoleAgentWorker          AppRole = "agent-worker"
	AppRoleMigrate              AppRole = "migrate"
)

const (
	// DefaultBindAddr 是本地单节点开发时的默认监听地址。
	// 该值只控制 HTTP 服务监听位置，不表达部署拓扑；如需局域网或 Tailscale 访问，
	// 应通过 BIND_ADDR 环境变量显式覆盖。
	DefaultBindAddr = "127.0.0.1:60001"

	// DefaultPublicBaseURL 是默认公开访问基址。
	// 该值用于返回给前端、通知内容或运行时节点信息，不一定等同于实际监听地址。
	DefaultPublicBaseURL = "http://127.0.0.1:60001"

	// DefaultAppNodeID 是本地开发默认节点标识。
	// 后续多节点部署时，每个节点应通过 APP_NODE_ID 设置稳定且唯一的节点 ID。
	DefaultAppNodeID = "local-dev"

	// DefaultDeploymentMode 表示第一阶段默认采用单节点部署拓扑。
	// 该值不应被用于推导监听范围,监听范围始终由 BIND_ADDR 决定。
	DefaultDeploymentMode = "single_node"
	DefaultAppRole        = AppRoleAll

	DefaultWorkerMetricsAddr = "127.0.0.1:9090"
	DefaultAgentEngine       = "legacy"
	DefaultAgentPiBaseURL    = "http://127.0.0.1:60010"
	// defaultAgentUploadDir 是上传图片的默认落盘目录，生产环境应用 AGENT_UPLOAD_DIR 指向持久卷。
	defaultAgentUploadDir                      = "./data/agent-uploads"
	DefaultAgentPiTimeout                      = 480 * time.Second
	DefaultMarketUserAgent                     = "messageFeed/0.3 (https://aroen.eu.cc; contact@aroen.eu.cc)"
	DefaultAgentLLMSharedDailyCallLimit        = 200
	DefaultAgentLLMSharedDailyTokenLimit int64 = 2000000
	DefaultSourcePollInterval                  = 2 * time.Second
	DefaultBackgroundPoll                      = 5 * time.Second
	DefaultAgentPollInterval                   = 2 * time.Second
	DefaultMarketWatcherInterval               = 30 * time.Second
	DefaultMigrationsPath                      = "migrations"
	DefaultMigrationPhase                      = "expand"
	DefaultMigrationLockTimeout                = 60 * time.Second

	// DefaultLogLevel 是默认日志级别。
	// 第一阶段使用 info 级别，便于在本地运行时观察启动、请求和关闭行为。
	DefaultLogLevel = "info"

	// DefaultDatabaseMaxOpenConns 是数据库连接池最大连接数。
	DefaultDatabaseMaxOpenConns = 25

	// DefaultDatabaseMaxIdleConns 是数据库连接池最大空闲连接数。
	DefaultDatabaseMaxIdleConns = 5

	// DefaultDatabaseConnMaxLifetime 是单个数据库连接的最大生命周期（秒）。
	DefaultDatabaseConnMaxLifetime = 3600

	// DefaultDatabaseRLSRole 是启用行级安全时默认切换的数据库角色。
	DefaultDatabaseRLSRole = "messagefeed_app"

	DefaultEnvironment          = "development"
	DefaultObservabilityService = "messagefeed-api"
	DefaultServiceVersion       = "0.3.0"
	DefaultTraceSampleRatio     = 1.0

	DefaultAuthOwnerUsername = "aroen"
	// FormerDefaultAuthOwnerPassword 是历史上作为代码默认值发布过的 owner 密码，仅用于启动校验时拒绝。
	FormerDefaultAuthOwnerPassword = "***REMOVED-FROM-GIT-HISTORY***"
	DefaultAuthSessionCookie       = "messagefeed_session"
	DefaultAuthSessionTTL          = 7 * 24 * time.Hour
	DefaultAuthOAuthStateTTL       = 10 * time.Minute
	DefaultAuthApprovalTokenTTL    = 30 * time.Minute
)

// Config 汇总应用启动所需的基础配置。
// 第一阶段只从环境变量读取配置，后续可以在该结构上扩展配置文件加载与合并逻辑。
type Config struct {
	HTTP                        HTTPConfig
	Worker                      WorkerConfig
	Runtime                     RuntimeConfig
	Migrations                  MigrationConfig
	Log                         LogConfig
	Database                    DatabaseConfig
	Observability               ObservabilityConfig
	Auth                        AuthConfig
	Slack                       SlackConfig
	WeChat                      WeChatConfig
	Market                      MarketConfig
	LLM                         LLMConfig
	Embedding                   EmbeddingConfig
	FirecrawlAPIKey             string
	SearXNGURL                  string
	SearXNGTimeout              time.Duration
	TavilyAPIKey                string
	JinaReaderEnabled           bool
	WebSearchBingHTMLEnabled    bool
	WebSearchBingNewsRSSEnabled bool
	AgentDirectReAct            bool
	AgentEngine                 string
	AgentPiBaseURL              string
	AgentPiTimeout              time.Duration
	AgentPiWakeCmd              string
	AgentInternalToolToken      string
	AgentUploadDir              string
	ChartFontPath               string
	EdgeSnapshotURL             string
	EdgeSnapshotToken           string
	EdgeSnapshotInterval        time.Duration
	EdgeSnapshotLimit           int
	WeChatRSSBindings           string
	XBrowserBindings            string
	XBridgeBindings             string
	XBridgeWriteTokens          string
}

// HTTPConfig 保存 HTTP 服务相关配置。
type HTTPConfig struct {
	// BindAddr 是 HTTP 服务实际监听地址，对应 BIND_ADDR 环境变量。
	// 示例：127.0.0.1:60001、0.0.0.0:60001、100.x.y.z:60001。
	BindAddr string

	// WorkerMetricsAddr 仅承载 worker 的健康检查和 Prometheus 指标，不注册业务路由。
	WorkerMetricsAddr string

	// 可选内置 HTTPS 监听配置（用于 Cloudflare Tunnel 直连 HTTPS 源站而无需额外反代进程）。
	TLSBindAddr string
	TLSCertFile string
	TLSKeyFile  string
}

func (cfg HTTPConfig) TLSEnabled() bool {
	return strings.TrimSpace(cfg.TLSBindAddr) != "" &&
		strings.TrimSpace(cfg.TLSCertFile) != "" &&
		strings.TrimSpace(cfg.TLSKeyFile) != ""
}

// WorkerConfig 保存后台 worker 轮询周期配置。
type WorkerConfig struct {
	SourcePollInterval     time.Duration
	BackgroundPollInterval time.Duration
	AgentPollInterval      time.Duration
	MarketWatcherInterval  time.Duration
}

// RuntimeConfig 保存运行时身份、部署拓扑和公开访问地址。
type RuntimeConfig struct {
	// PublicBaseURL 是用户或外部系统访问服务时使用的基址，对应 PUBLIC_BASE_URL。
	PublicBaseURL string

	// APIPublicBaseURL 是独立前后端分离时后端 API 对外公开基址，对应 API_PUBLIC_BASE_URL。
	// 为空时回退使用 PublicBaseURL。
	APIPublicBaseURL string

	// CORSAllowedOrigins 是允许跨域访问的额外前端 Origin 列表，对应 CORS_ALLOWED_ORIGINS。
	CORSAllowedOrigins []string

	// AppNodeID 是当前进程的节点标识，对应 APP_NODE_ID。
	AppNodeID string

	// DeploymentMode 表示部署拓扑，对应 DEPLOYMENT_MODE。
	// 当前允许 single_node 和 cluster，第一阶段默认 single_node。
	DeploymentMode string

	// AppRole 决定当前进程启动 API、指定 worker 或数据库迁移。
	AppRole AppRole

	// AllowAllRoleInCluster 只用于显式过渡，默认禁止 cluster 使用 all。
	AllowAllRoleInCluster bool

	// TrustedProxyCIDRs 是可信代理网段列表，对应 TRUSTED_PROXY_CIDRS。
	// 多个 CIDR 使用英文逗号分隔；第一阶段可以为空。
	TrustedProxyCIDRs []string
}

type MigrationConfig struct {
	// Path 是 migrate CLI 读取迁移文件的相对路径。
	Path string

	// Phase 决定本次发布只允许 expand 或 contract 类型迁移。
	Phase string

	// LockTimeout 是 golang-migrate 等待 PostgreSQL 迁移锁的最长时间。
	LockTimeout time.Duration
}

func (role AppRole) Valid() bool {
	switch role {
	case AppRoleAll, AppRoleAPI, AppRoleSourceWorker, AppRoleNotificationWorker,
		AppRoleAgentSchedulerWorker, AppRoleEmbeddingWorker, AppRoleItemEventWorker, AppRoleAgentWorker, AppRoleMigrate:
		return true
	default:
		return false
	}
}

func (role AppRole) IsWorker() bool {
	switch role {
	case AppRoleSourceWorker, AppRoleNotificationWorker, AppRoleAgentSchedulerWorker, AppRoleEmbeddingWorker, AppRoleItemEventWorker, AppRoleAgentWorker:
		return true
	default:
		return false
	}
}

// LogConfig 保存日志相关配置。
type LogConfig struct {
	// Level 是日志级别，对应 LOG_LEVEL。
	// 当前允许 debug、info、warn 和 error。
	Level string
}

// DatabaseConfig 保存数据库连接配置。
type DatabaseConfig struct {
	// DSN 是 PostgreSQL 数据源名称，对应 DATABASE_URL。
	// 格式：postgres://用户名:密码@主机:端口/数据库名?参数
	// 示例：postgres://messagefeed:password@localhost:5432/messagefeed?sslmode=disable
	DSN string

	// MaxOpenConns 是连接池最大连接数，对应 DATABASE_MAX_OPEN_CONNS。
	MaxOpenConns int

	// MaxIdleConns 是连接池最大空闲连接数，对应 DATABASE_MAX_IDLE_CONNS。
	MaxIdleConns int

	// ConnMaxLifetime 是单个连接的最大生命周期，对应 DATABASE_CONN_MAX_LIFETIME。
	ConnMaxLifetime time.Duration

	// RLSRole 是请求事务切换到的最小权限数据库角色，对应 DB_RLS_ROLE。
	RLSRole string

	// RLSEnforce 表示请求事务是否强制执行行级安全，对应 DB_RLS_ENFORCE。
	RLSEnforce bool
}

// ObservabilityConfig 保存日志、指标和链路追踪所需的运行时配置。
type ObservabilityConfig struct {
	Environment      string
	ServiceName      string
	ServiceVersion   string
	TraceEnabled     bool
	OTLPEndpoint     string
	OTLPInsecure     bool
	TraceSampleRatio float64
}

// AuthConfig 保存 Web 登录、HttpOnly session、企业微信网页授权 state 和审批 token 配置。
type AuthConfig struct {
	OwnerUsername       string
	OwnerPassword       string
	SessionCookie       string
	SessionCookieDomain string
	SessionTTL          time.Duration
	SessionSecure       bool
	OAuthStateTTL       time.Duration
	ApprovalTokenTTL    time.Duration
}

// EffectiveAPIPublicBaseURL 返回后端 API 实际对外公开基址，未单独配置时回退至 PublicBaseURL。
func (cfg RuntimeConfig) EffectiveAPIPublicBaseURL() string {
	if trimmed := strings.TrimSpace(cfg.APIPublicBaseURL); trimmed != "" {
		return trimmed
	}
	return strings.TrimSpace(cfg.PublicBaseURL)
}

// LocalLoginEnabled 表示是否允许使用本地 owner 用户名和密码登录。
func (cfg AuthConfig) LocalLoginEnabled() bool {
	return strings.TrimSpace(cfg.OwnerUsername) != "" && strings.TrimSpace(cfg.OwnerPassword) != ""
}

// SlackConfig 保存 Slack Socket Mode 与出站消息推送所需配置。
type SlackConfig struct {
	BotToken         string
	AppToken         string
	ConfigSecret     string
	DefaultChannelID string
	AllowedUserIDs   []string
	APIBaseURL       string
}

// Enabled 表示是否启用了 Slack 通道（配置了任意 Slack 参数即视为启用）。
func (cfg SlackConfig) Enabled() bool {
	return strings.TrimSpace(cfg.BotToken) != "" ||
		strings.TrimSpace(cfg.AppToken) != "" ||
		strings.TrimSpace(cfg.DefaultChannelID) != "" ||
		len(cfg.AllowedUserIDs) > 0
}

// SocketModeEnabled 表示是否具备建立 Slack Socket Mode 长连接的全部凭证。
func (cfg SlackConfig) SocketModeEnabled() bool {
	return strings.TrimSpace(cfg.BotToken) != "" && strings.TrimSpace(cfg.AppToken) != ""
}

// WeChatConfig 保存个人微信 iLink 渠道配置。
type WeChatConfig struct {
	ConfigSecret  string
	BaseURL       string
	CDNBaseURL    string
	MediaMaxBytes int64
}

// MarketConfig 保存金融与宏观数据接口配置。
type MarketConfig struct {
	FinnhubAPIKey string
	FREDAPIKey    string
	UserAgent     string
}

// LLMConfig 保存自定义 AI 提供商配置。
type LLMConfig struct {
	Provider     string
	APIKey       string
	BaseURL      string
	Model        string
	ConfigSecret string
	// AllowPrivateBaseURL 为 true 时允许访问内网模型服务，默认关闭。
	AllowPrivateBaseURL bool
	// SharedAllowedModels 为成员共享 owner Provider 时可额外选择的模型名称白名单。
	SharedAllowedModels []string
	// SharedDailyCallLimit 为成员共享 owner Key 的每日调用次数上限，<= 0 表示不限制。
	SharedDailyCallLimit int
	// SharedDailyTokenLimit 为成员共享 owner Key 的每日 token 上限，<= 0 表示不限制。
	SharedDailyTokenLimit int64
}

// Enabled 表示是否启用模型调用。
func (cfg LLMConfig) Enabled() bool {
	return cfg.Provider != "" || cfg.APIKey != "" || cfg.BaseURL != "" || cfg.Model != ""
}

// EmbeddingConfig 保存事实索引语义召回所需的 embedding 配置。
type EmbeddingConfig struct {
	Provider  string
	APIKey    string
	BaseURL   string
	Model     string
	Dimension int
}

func (cfg EmbeddingConfig) Enabled() bool {
	return cfg.Provider != "" || cfg.APIKey != "" || cfg.BaseURL != "" || cfg.Model != ""
}

// Load 从环境变量加载配置，并在返回前执行基础校验。
// 当前不读取 YAML、TOML 或 JSON 配置文件，避免第一阶段引入路径、挂载和敏感信息落盘问题。
// 后续如需配置文件，可在 Defaults 和环境变量覆盖之间增加文件配置合并层。
func Load() (Config, error) {
	cfg := Defaults()

	cfg.HTTP.BindAddr = envString("BIND_ADDR", cfg.HTTP.BindAddr)
	cfg.HTTP.WorkerMetricsAddr = envString("WORKER_METRICS_ADDR", cfg.HTTP.WorkerMetricsAddr)
	cfg.HTTP.TLSBindAddr = envString("TLS_BIND_ADDR", cfg.HTTP.TLSBindAddr)
	cfg.HTTP.TLSCertFile = envString("TLS_CERT_FILE", cfg.HTTP.TLSCertFile)
	cfg.HTTP.TLSKeyFile = envString("TLS_KEY_FILE", cfg.HTTP.TLSKeyFile)
	cfg.Worker.SourcePollInterval = envDuration("SOURCE_WORKER_POLL_INTERVAL", cfg.Worker.SourcePollInterval)
	cfg.Worker.BackgroundPollInterval = envDuration("BACKGROUND_WORKER_POLL_INTERVAL", cfg.Worker.BackgroundPollInterval)
	cfg.Worker.AgentPollInterval = envDuration("AGENT_WORKER_POLL_INTERVAL", cfg.Worker.AgentPollInterval)
	cfg.Worker.MarketWatcherInterval = envDuration("MARKET_WATCHER_INTERVAL", cfg.Worker.MarketWatcherInterval)
	cfg.Runtime.PublicBaseURL = envString("PUBLIC_BASE_URL", cfg.Runtime.PublicBaseURL)
	cfg.Runtime.APIPublicBaseURL = envString("API_PUBLIC_BASE_URL", cfg.Runtime.APIPublicBaseURL)
	cfg.Runtime.CORSAllowedOrigins = envStringList("CORS_ALLOWED_ORIGINS", cfg.Runtime.CORSAllowedOrigins)
	cfg.Runtime.AppNodeID = envString("APP_NODE_ID", cfg.Runtime.AppNodeID)
	cfg.Runtime.DeploymentMode = envString("DEPLOYMENT_MODE", cfg.Runtime.DeploymentMode)
	cfg.Runtime.AppRole = AppRole(strings.ToLower(envString("APP_ROLE", string(cfg.Runtime.AppRole))))
	cfg.Runtime.AllowAllRoleInCluster = envBool("ALLOW_ALL_ROLE_IN_CLUSTER", cfg.Runtime.AllowAllRoleInCluster)
	cfg.Runtime.TrustedProxyCIDRs = envStringList("TRUSTED_PROXY_CIDRS", cfg.Runtime.TrustedProxyCIDRs)
	cfg.Migrations.Path = envString("MIGRATIONS_PATH", cfg.Migrations.Path)
	cfg.Migrations.Phase = strings.ToLower(envString("MIGRATION_PHASE", cfg.Migrations.Phase))
	cfg.Migrations.LockTimeout = envDuration("MIGRATION_LOCK_TIMEOUT", cfg.Migrations.LockTimeout)
	cfg.Log.Level = strings.ToLower(envString("LOG_LEVEL", cfg.Log.Level))

	cfg.Database.DSN = envString("DATABASE_URL", cfg.Database.DSN)
	cfg.Database.MaxOpenConns = envInt("DATABASE_MAX_OPEN_CONNS", cfg.Database.MaxOpenConns)
	cfg.Database.MaxIdleConns = envInt("DATABASE_MAX_IDLE_CONNS", cfg.Database.MaxIdleConns)
	cfg.Database.ConnMaxLifetime = envDuration("DATABASE_CONN_MAX_LIFETIME", cfg.Database.ConnMaxLifetime)
	cfg.Database.RLSRole = envString("DB_RLS_ROLE", cfg.Database.RLSRole)
	cfg.Database.RLSEnforce = envBool("DB_RLS_ENFORCE", cfg.Database.RLSEnforce)

	cfg.Observability.Environment = envString("ENVIRONMENT", cfg.Observability.Environment)
	cfg.Observability.ServiceName = envString("OTEL_SERVICE_NAME", cfg.Observability.ServiceName)
	cfg.Observability.ServiceVersion = envString("OTEL_SERVICE_VERSION", cfg.Observability.ServiceVersion)
	cfg.Observability.TraceEnabled = envBool("OBSERVABILITY_TRACE_ENABLED", cfg.Observability.TraceEnabled)
	cfg.Observability.OTLPEndpoint = envString("OTEL_EXPORTER_OTLP_ENDPOINT", cfg.Observability.OTLPEndpoint)
	cfg.Observability.OTLPInsecure = envBool("OTEL_EXPORTER_OTLP_INSECURE", cfg.Observability.OTLPInsecure)
	cfg.Observability.TraceSampleRatio = envFloat("OTEL_TRACES_SAMPLER_ARG", cfg.Observability.TraceSampleRatio)

	cfg.Auth.OwnerUsername = envString("AUTH_OWNER_USERNAME", cfg.Auth.OwnerUsername)
	cfg.Auth.OwnerPassword = envString("AUTH_OWNER_PASSWORD", cfg.Auth.OwnerPassword)
	cfg.Auth.SessionCookie = envString("AUTH_SESSION_COOKIE_NAME", cfg.Auth.SessionCookie)
	cfg.Auth.SessionCookieDomain = strings.TrimSpace(envString("AUTH_SESSION_COOKIE_DOMAIN", cfg.Auth.SessionCookieDomain))
	cfg.Auth.SessionTTL = envDuration("AUTH_SESSION_TTL", cfg.Auth.SessionTTL)
	cfg.Auth.SessionSecure = envBool("AUTH_SESSION_COOKIE_SECURE", cfg.Auth.SessionSecure)
	cfg.Auth.OAuthStateTTL = envDuration("AUTH_OAUTH_STATE_TTL", cfg.Auth.OAuthStateTTL)
	cfg.Auth.ApprovalTokenTTL = envDuration("AUTH_APPROVAL_TOKEN_TTL", cfg.Auth.ApprovalTokenTTL)

	cfg.Slack.BotToken = envString("SLACK_BOT_TOKEN", cfg.Slack.BotToken)
	cfg.Slack.AppToken = envString("SLACK_APP_TOKEN", cfg.Slack.AppToken)
	cfg.Slack.ConfigSecret = envString("SLACK_CONFIG_SECRET", cfg.Slack.ConfigSecret)
	cfg.Slack.DefaultChannelID = envString("SLACK_DEFAULT_CHANNEL_ID", cfg.Slack.DefaultChannelID)
	cfg.Slack.AllowedUserIDs = envStringList("SLACK_ALLOWED_USER_IDS", cfg.Slack.AllowedUserIDs)
	cfg.Slack.APIBaseURL = envString("SLACK_API_BASE_URL", cfg.Slack.APIBaseURL)

	cfg.WeChat.ConfigSecret = envString("WECHAT_CONFIG_SECRET", cfg.WeChat.ConfigSecret)
	cfg.WeChat.BaseURL = strings.TrimRight(envString("WECHAT_ILINK_BASE_URL", cfg.WeChat.BaseURL), "/")
	cfg.WeChat.CDNBaseURL = strings.TrimRight(envString("WECHAT_ILINK_CDN_BASE_URL", cfg.WeChat.CDNBaseURL), "/")

	cfg.Market.FinnhubAPIKey = envString("FINNHUB_API_KEY", cfg.Market.FinnhubAPIKey)
	cfg.Market.FREDAPIKey = envString("FRED_API_KEY", cfg.Market.FREDAPIKey)
	cfg.Market.UserAgent = envString("MARKET_USER_AGENT", cfg.Market.UserAgent)

	cfg.LLM.Provider = strings.ToLower(envString("LLM_PROVIDER", cfg.LLM.Provider))
	cfg.LLM.APIKey = envString("LLM_API_KEY", cfg.LLM.APIKey)
	cfg.LLM.BaseURL = envString("LLM_BASE_URL", cfg.LLM.BaseURL)
	cfg.LLM.Model = envString("LLM_MODEL", cfg.LLM.Model)
	cfg.LLM.ConfigSecret = envString("LLM_CONFIG_SECRET", cfg.LLM.ConfigSecret)
	cfg.LLM.AllowPrivateBaseURL = envBool("LLM_ALLOW_PRIVATE_BASE_URL", cfg.LLM.AllowPrivateBaseURL)
	cfg.LLM.SharedAllowedModels = envStringListUnique("AGENT_LLM_SHARED_ALLOWED_MODELS", cfg.LLM.SharedAllowedModels)
	cfg.LLM.SharedDailyCallLimit = envInt("AGENT_LLM_SHARED_DAILY_CALL_LIMIT", cfg.LLM.SharedDailyCallLimit)
	cfg.LLM.SharedDailyTokenLimit = envInt64("AGENT_LLM_SHARED_DAILY_TOKEN_LIMIT", cfg.LLM.SharedDailyTokenLimit)
	cfg.FirecrawlAPIKey = envString("FIRECRAWL_API_KEY", "")
	cfg.SearXNGURL = strings.TrimRight(envString("SEARXNG_BASE_URL", ""), "/")
	cfg.SearXNGTimeout = envDuration("SEARXNG_TIMEOUT", 12*time.Second)
	cfg.TavilyAPIKey = envString("TAVILY_API_KEY", "")
	cfg.JinaReaderEnabled = envBool("JINA_READER_ENABLED", true)
	cfg.WebSearchBingHTMLEnabled = envBool("WEB_SEARCH_BING_HTML_ENABLED", false)
	cfg.WebSearchBingNewsRSSEnabled = envBool("WEB_SEARCH_BING_NEWS_RSS_ENABLED", true)
	cfg.AgentDirectReAct = envBool("AGENT_DIRECT_REACT", true)
	cfg.AgentEngine = strings.ToLower(envString("AGENT_ENGINE", cfg.AgentEngine))
	cfg.AgentPiBaseURL = strings.TrimRight(envString("AGENT_PI_BASE_URL", cfg.AgentPiBaseURL), "/")
	cfg.AgentPiTimeout = envDuration("AGENT_PI_TIMEOUT", cfg.AgentPiTimeout)
	cfg.AgentPiWakeCmd = envString("AGENT_PI_WAKE_CMD", cfg.AgentPiWakeCmd)
	cfg.AgentInternalToolToken = envString("AGENT_INTERNAL_TOOL_TOKEN", cfg.AgentInternalToolToken)
	cfg.AgentUploadDir = envString("AGENT_UPLOAD_DIR", defaultAgentUploadDir)
	cfg.ChartFontPath = envString("CHART_FONT_PATH", "")
	cfg.EdgeSnapshotURL = strings.TrimRight(envString("EDGE_SNAPSHOT_URL", ""), "/")
	cfg.EdgeSnapshotToken = envString("EDGE_SNAPSHOT_TOKEN", "")
	cfg.EdgeSnapshotInterval = envDuration("EDGE_SNAPSHOT_INTERVAL", 15*time.Minute)
	cfg.EdgeSnapshotLimit = envInt("EDGE_SNAPSHOT_LIMIT", 30)
	cfg.WeChatRSSBindings = envString("WECHAT_RSS_BINDINGS", "")
	cfg.XBrowserBindings = envString("X_BROWSER_BINDINGS", "")
	cfg.XBridgeBindings = envString("X_BRIDGE_BINDINGS", "")
	cfg.XBridgeWriteTokens = envString("X_BRIDGE_WRITE_TOKENS", "")

	cfg.Embedding.Provider = strings.ToLower(envString("EMBEDDING_PROVIDER", cfg.Embedding.Provider))
	cfg.Embedding.APIKey = envString("EMBEDDING_API_KEY", cfg.Embedding.APIKey)
	cfg.Embedding.BaseURL = envString("EMBEDDING_BASE_URL", cfg.Embedding.BaseURL)
	cfg.Embedding.Model = envString("EMBEDDING_MODEL", cfg.Embedding.Model)
	cfg.Embedding.Dimension = envInt("EMBEDDING_DIMENSION", cfg.Embedding.Dimension)

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Defaults 返回第一阶段的代码默认配置。
// 默认值只覆盖本地单节点可启动所需的非敏感配置；数据库密码、Webhook、模型密钥等
// 后续敏感配置不得在此处硬编码。
func Defaults() Config {
	return Config{
		HTTP: HTTPConfig{
			BindAddr:          DefaultBindAddr,
			WorkerMetricsAddr: DefaultWorkerMetricsAddr,
		},
		Worker: WorkerConfig{
			SourcePollInterval:     DefaultSourcePollInterval,
			BackgroundPollInterval: DefaultBackgroundPoll,
			AgentPollInterval:      DefaultAgentPollInterval,
			MarketWatcherInterval:  DefaultMarketWatcherInterval,
		},
		Runtime: RuntimeConfig{
			PublicBaseURL:  DefaultPublicBaseURL,
			AppNodeID:      DefaultAppNodeID,
			DeploymentMode: DefaultDeploymentMode,
			AppRole:        DefaultAppRole,
		},
		Migrations: MigrationConfig{
			Path:        DefaultMigrationsPath,
			Phase:       DefaultMigrationPhase,
			LockTimeout: DefaultMigrationLockTimeout,
		},
		Log: LogConfig{
			Level: DefaultLogLevel,
		},
		Database: DatabaseConfig{
			DSN:             "", // 数据库 DSN 必须通过环境变量提供
			MaxOpenConns:    DefaultDatabaseMaxOpenConns,
			MaxIdleConns:    DefaultDatabaseMaxIdleConns,
			ConnMaxLifetime: DefaultDatabaseConnMaxLifetime * time.Second,
			RLSRole:         DefaultDatabaseRLSRole,
			RLSEnforce:      false,
		},
		Observability: ObservabilityConfig{
			Environment:      DefaultEnvironment,
			ServiceName:      DefaultObservabilityService,
			ServiceVersion:   DefaultServiceVersion,
			TraceEnabled:     false,
			OTLPEndpoint:     "",
			OTLPInsecure:     true,
			TraceSampleRatio: DefaultTraceSampleRatio,
		},
		Auth: AuthConfig{
			OwnerUsername:    DefaultAuthOwnerUsername,
			OwnerPassword:    "", // 本地登录密码必须通过 AUTH_OWNER_PASSWORD 提供
			SessionCookie:    DefaultAuthSessionCookie,
			SessionTTL:       DefaultAuthSessionTTL,
			SessionSecure:    false,
			OAuthStateTTL:    DefaultAuthOAuthStateTTL,
			ApprovalTokenTTL: DefaultAuthApprovalTokenTTL,
		},
		Slack: SlackConfig{},
		WeChat: WeChatConfig{
			BaseURL:       "https://ilinkai.weixin.qq.com",
			CDNBaseURL:    "https://novac2c.cdn.weixin.qq.com/c2c",
			MediaMaxBytes: 12 << 20,
		},
		Market: MarketConfig{
			UserAgent: DefaultMarketUserAgent,
		},
		LLM: LLMConfig{
			SharedDailyCallLimit:  DefaultAgentLLMSharedDailyCallLimit,
			SharedDailyTokenLimit: DefaultAgentLLMSharedDailyTokenLimit,
		},
		Embedding:      EmbeddingConfig{Dimension: 1536},
		AgentEngine:    DefaultAgentEngine,
		AgentPiBaseURL: DefaultAgentPiBaseURL,
		AgentPiTimeout: DefaultAgentPiTimeout,
	}
}

// Validate 校验配置是否满足当前阶段的最低启动要求。
// 校验逻辑尽量在服务启动前暴露配置错误，避免进入监听阶段后才出现不可诊断的运行失败。
func (cfg Config) Validate() error {
	if err := validateBindAddr(cfg.HTTP.BindAddr); err != nil {
		return fmt.Errorf("invalid BIND_ADDR %q: %w", cfg.HTTP.BindAddr, err)
	}
	if err := validateBindAddr(cfg.HTTP.WorkerMetricsAddr); err != nil {
		return fmt.Errorf("invalid WORKER_METRICS_ADDR %q: %w", cfg.HTTP.WorkerMetricsAddr, err)
	}
	if cfg.HTTP.TLSBindAddr != "" || cfg.HTTP.TLSCertFile != "" || cfg.HTTP.TLSKeyFile != "" {
		if !cfg.HTTP.TLSEnabled() {
			return fmt.Errorf("TLS_BIND_ADDR, TLS_CERT_FILE and TLS_KEY_FILE must all be set when TLS is enabled")
		}
		if err := validateBindAddr(cfg.HTTP.TLSBindAddr); err != nil {
			return fmt.Errorf("invalid TLS_BIND_ADDR %q: %w", cfg.HTTP.TLSBindAddr, err)
		}
	}
	if cfg.Worker.SourcePollInterval <= 0 || cfg.Worker.BackgroundPollInterval <= 0 || cfg.Worker.AgentPollInterval <= 0 || cfg.Worker.MarketWatcherInterval <= 0 {
		return fmt.Errorf("worker poll intervals must be positive")
	}
	switch cfg.AgentEngine {
	case "", "legacy":
		// 默认使用 legacy 引擎
	case "pi":
		parsedPiURL, err := url.Parse(strings.TrimSpace(cfg.AgentPiBaseURL))
		if err != nil || parsedPiURL.Scheme == "" || parsedPiURL.Host == "" {
			return fmt.Errorf("invalid AGENT_PI_BASE_URL %q", cfg.AgentPiBaseURL)
		}
		if cfg.AgentPiTimeout <= 0 {
			return fmt.Errorf("AGENT_PI_TIMEOUT must be positive")
		}
	default:
		return fmt.Errorf("unsupported AGENT_ENGINE %q", cfg.AgentEngine)
	}

	publicBaseURL, err := url.Parse(cfg.Runtime.PublicBaseURL)
	if err != nil {
		return fmt.Errorf("invalid PUBLIC_BASE_URL %q: %w", cfg.Runtime.PublicBaseURL, err)
	}
	if publicBaseURL.Scheme == "" || publicBaseURL.Host == "" {
		return fmt.Errorf("invalid PUBLIC_BASE_URL %q: scheme and host are required", cfg.Runtime.PublicBaseURL)
	}
	if apiBase := strings.TrimSpace(cfg.Runtime.APIPublicBaseURL); apiBase != "" {
		parsedAPIBase, err := url.Parse(apiBase)
		if err != nil {
			return fmt.Errorf("invalid API_PUBLIC_BASE_URL %q: %w", cfg.Runtime.APIPublicBaseURL, err)
		}
		if parsedAPIBase.Scheme == "" || parsedAPIBase.Host == "" {
			return fmt.Errorf("invalid API_PUBLIC_BASE_URL %q: scheme and host are required", cfg.Runtime.APIPublicBaseURL)
		}
	}

	if cfg.Runtime.AppNodeID == "" {
		return fmt.Errorf("APP_NODE_ID must not be empty")
	}

	switch cfg.Runtime.DeploymentMode {
	case "single_node", "cluster":
	default:
		return fmt.Errorf("unsupported DEPLOYMENT_MODE %q", cfg.Runtime.DeploymentMode)
	}
	if !cfg.Runtime.AppRole.Valid() {
		return fmt.Errorf("unsupported APP_ROLE %q", cfg.Runtime.AppRole)
	}
	if cfg.Runtime.DeploymentMode == "cluster" && cfg.Runtime.AppRole == AppRoleAll && !cfg.Runtime.AllowAllRoleInCluster {
		return fmt.Errorf("APP_ROLE=all is forbidden when DEPLOYMENT_MODE=cluster unless ALLOW_ALL_ROLE_IN_CLUSTER=true")
	}
	if (cfg.Runtime.DeploymentMode == "cluster" || cfg.Runtime.AppRole.IsWorker() || cfg.Runtime.AppRole == AppRoleMigrate) && strings.TrimSpace(cfg.Database.DSN) == "" {
		return fmt.Errorf("DATABASE_URL must not be empty for APP_ROLE=%s in %s mode", cfg.Runtime.AppRole, cfg.Runtime.DeploymentMode)
	}
	if strings.TrimSpace(cfg.Migrations.Path) == "" {
		return fmt.Errorf("MIGRATIONS_PATH must not be empty")
	}
	cleanMigrationsPath := filepath.Clean(cfg.Migrations.Path)
	if filepath.IsAbs(cleanMigrationsPath) || cleanMigrationsPath == ".." || strings.HasPrefix(cleanMigrationsPath, ".."+string(os.PathSeparator)) {
		return fmt.Errorf("MIGRATIONS_PATH must stay within the application working directory")
	}
	if cleanMigrationsPath != DefaultMigrationsPath {
		return fmt.Errorf("MIGRATIONS_PATH must be %q", DefaultMigrationsPath)
	}
	switch cfg.Migrations.Phase {
	case "expand", "contract":
	default:
		return fmt.Errorf("unsupported MIGRATION_PHASE %q", cfg.Migrations.Phase)
	}
	if cfg.Migrations.LockTimeout < time.Second || cfg.Migrations.LockTimeout > 10*time.Minute {
		return fmt.Errorf("MIGRATION_LOCK_TIMEOUT must be between 1 and 600 seconds")
	}

	if _, ok := slogLevels[cfg.Log.Level]; !ok {
		return fmt.Errorf("unsupported LOG_LEVEL %q", cfg.Log.Level)
	}

	for _, cidr := range cfg.Runtime.TrustedProxyCIDRs {
		if _, _, err := net.ParseCIDR(cidr); err != nil {
			return fmt.Errorf("invalid TRUSTED_PROXY_CIDRS entry %q: %w", cidr, err)
		}
	}

	// 数据库配置校验：DSN 为空时不报错，允许无数据库模式启动（仅用于测试）
	// 生产环境应始终提供 DATABASE_URL
	if cfg.Database.DSN != "" {
		if cfg.Database.MaxOpenConns < 1 {
			return fmt.Errorf("DATABASE_MAX_OPEN_CONNS must be at least 1")
		}
		if cfg.Database.MaxIdleConns < 0 || cfg.Database.MaxIdleConns > cfg.Database.MaxOpenConns {
			return fmt.Errorf("DATABASE_MAX_IDLE_CONNS must be between 0 and DATABASE_MAX_OPEN_CONNS")
		}
		if cfg.Database.ConnMaxLifetime < 0 {
			return fmt.Errorf("DATABASE_CONN_MAX_LIFETIME must be non-negative")
		}
	}
	if strings.TrimSpace(cfg.Database.RLSRole) == "" {
		return fmt.Errorf("DB_RLS_ROLE must not be empty")
	}
	if !databaseRLSRolePattern.MatchString(cfg.Database.RLSRole) {
		return fmt.Errorf("invalid DB_RLS_ROLE %q", cfg.Database.RLSRole)
	}

	if strings.TrimSpace(cfg.Observability.Environment) == "" {
		return fmt.Errorf("ENVIRONMENT must not be empty")
	}
	if strings.TrimSpace(cfg.Observability.ServiceName) == "" {
		return fmt.Errorf("OTEL_SERVICE_NAME must not be empty")
	}
	if strings.TrimSpace(cfg.Observability.ServiceVersion) == "" {
		return fmt.Errorf("OTEL_SERVICE_VERSION must not be empty")
	}
	if cfg.Observability.TraceSampleRatio < 0 || cfg.Observability.TraceSampleRatio > 1 {
		return fmt.Errorf("OTEL_TRACES_SAMPLER_ARG must be between 0 and 1")
	}
	if cfg.Observability.TraceEnabled && strings.TrimSpace(cfg.Observability.OTLPEndpoint) == "" {
		return fmt.Errorf("OTEL_EXPORTER_OTLP_ENDPOINT must not be empty when tracing is enabled")
	}

	if err := validateAuthConfig(cfg.Auth); err != nil {
		return err
	}
	if err := validateSlackConfig(cfg.Slack); err != nil {
		return err
	}
	if err := validateLLMConfig(cfg.LLM); err != nil {
		return err
	}
	if err := validateEmbeddingConfig(cfg.Embedding); err != nil {
		return err
	}

	return nil
}

func validateAuthConfig(cfg AuthConfig) error {
	if strings.TrimSpace(cfg.OwnerUsername) == "" {
		return fmt.Errorf("AUTH_OWNER_USERNAME must not be empty")
	}
	if password := strings.TrimSpace(cfg.OwnerPassword); password != "" {
		if password == FormerDefaultAuthOwnerPassword {
			return fmt.Errorf("AUTH_OWNER_PASSWORD must not reuse the former built-in default password")
		}
	}
	if strings.TrimSpace(cfg.SessionCookie) == "" {
		return fmt.Errorf("AUTH_SESSION_COOKIE_NAME must not be empty")
	}
	if strings.ContainsAny(cfg.SessionCookie, " \t\r\n;,\000") {
		return fmt.Errorf("AUTH_SESSION_COOKIE_NAME contains invalid characters")
	}
	if cfg.SessionTTL <= 0 {
		return fmt.Errorf("AUTH_SESSION_TTL must be positive")
	}
	if cfg.OAuthStateTTL <= 0 {
		return fmt.Errorf("AUTH_OAUTH_STATE_TTL must be positive")
	}
	if cfg.ApprovalTokenTTL <= 0 {
		return fmt.Errorf("AUTH_APPROVAL_TOKEN_TTL must be positive")
	}
	return nil
}

func validateSlackConfig(cfg SlackConfig) error {
	if !cfg.Enabled() {
		return nil
	}
	if strings.TrimSpace(cfg.BotToken) == "" {
		return fmt.Errorf("SLACK_BOT_TOKEN must not be empty when Slack is configured")
	}
	if !strings.HasPrefix(strings.TrimSpace(cfg.BotToken), "xoxb-") {
		return fmt.Errorf("SLACK_BOT_TOKEN must start with xoxb-")
	}
	if strings.TrimSpace(cfg.AppToken) != "" && !strings.HasPrefix(strings.TrimSpace(cfg.AppToken), "xapp-") {
		return fmt.Errorf("SLACK_APP_TOKEN must start with xapp-")
	}
	if strings.TrimSpace(cfg.APIBaseURL) != "" {
		parsed, err := url.Parse(strings.TrimSpace(cfg.APIBaseURL))
		if err != nil || parsed.Scheme == "" || parsed.Host == "" {
			return fmt.Errorf("invalid SLACK_API_BASE_URL %q", cfg.APIBaseURL)
		}
	}
	return nil
}

func validateLLMConfig(cfg LLMConfig) error {
	if !cfg.Enabled() {
		return nil
	}
	if strings.TrimSpace(cfg.Provider) == "" {
		return fmt.Errorf("LLM_PROVIDER must not be empty when LLM is configured")
	}
	if !isValidLLMProviderName(cfg.Provider) {
		return fmt.Errorf("invalid LLM_PROVIDER %q", cfg.Provider)
	}
	if strings.TrimSpace(cfg.APIKey) == "" {
		return fmt.Errorf("LLM_API_KEY must not be empty when LLM is configured")
	}
	if strings.TrimSpace(cfg.Model) == "" {
		return fmt.Errorf("LLM_MODEL must not be empty when LLM is configured")
	}
	if cfg.Provider != "openai" && strings.TrimSpace(cfg.BaseURL) == "" {
		return fmt.Errorf("LLM_BASE_URL must not be empty when LLM_PROVIDER is not openai")
	}
	if strings.TrimSpace(cfg.BaseURL) != "" {
		parsed, err := url.Parse(cfg.BaseURL)
		if err != nil {
			return fmt.Errorf("invalid LLM_BASE_URL %q: %w", cfg.BaseURL, err)
		}
		if parsed.Scheme != "http" && parsed.Scheme != "https" {
			return fmt.Errorf("invalid LLM_BASE_URL %q: scheme must be http or https", cfg.BaseURL)
		}
		if parsed.Host == "" {
			return fmt.Errorf("invalid LLM_BASE_URL %q: host is required", cfg.BaseURL)
		}
	}
	return nil
}

func validateEmbeddingConfig(cfg EmbeddingConfig) error {
	if !cfg.Enabled() {
		return nil
	}
	if strings.TrimSpace(cfg.Provider) == "" {
		return fmt.Errorf("EMBEDDING_PROVIDER must not be empty when embedding is configured")
	}
	if !isValidLLMProviderName(cfg.Provider) {
		return fmt.Errorf("invalid EMBEDDING_PROVIDER %q", cfg.Provider)
	}
	if strings.TrimSpace(cfg.APIKey) == "" {
		return fmt.Errorf("EMBEDDING_API_KEY must not be empty when embedding is configured")
	}
	if strings.TrimSpace(cfg.Model) == "" {
		return fmt.Errorf("EMBEDDING_MODEL must not be empty when embedding is configured")
	}
	if cfg.Dimension <= 0 {
		return fmt.Errorf("EMBEDDING_DIMENSION must be positive")
	}
	if cfg.Provider != "openai" && strings.TrimSpace(cfg.BaseURL) == "" {
		return fmt.Errorf("EMBEDDING_BASE_URL must not be empty when EMBEDDING_PROVIDER is not openai")
	}
	if strings.TrimSpace(cfg.BaseURL) != "" {
		parsed, err := url.Parse(cfg.BaseURL)
		if err != nil {
			return fmt.Errorf("invalid EMBEDDING_BASE_URL %q: %w", cfg.BaseURL, err)
		}
		if parsed.Scheme == "" || parsed.Host == "" {
			return fmt.Errorf("invalid EMBEDDING_BASE_URL %q: scheme and host are required", cfg.BaseURL)
		}
	}
	return nil
}

func isValidLLMProviderName(provider string) bool {
	for _, r := range provider {
		if r >= 'a' && r <= 'z' {
			continue
		}
		if r >= '0' && r <= '9' {
			continue
		}
		switch r {
		case '-', '_', '.':
			continue
		default:
			return false
		}
	}
	return provider != ""
}

// SlogLevel 将配置中的日志级别转换为 slog 可识别的级别。
// 如果调用方绕过 Validate 直接使用该方法，未知日志级别会退回 info，避免日志完全丢失。
func (cfg LogConfig) SlogLevel() slog.Level {
	level, ok := slogLevels[cfg.Level]
	if !ok {
		return slog.LevelInfo
	}
	return level
}

// envString 读取单个字符串环境变量，并在变量为空时返回默认值。
// strings.TrimSpace 用于避免空白字符被误认为有效配置。
func envString(key, fallback string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	return value
}

// envStringList 读取逗号分隔的字符串列表环境变量。
// 空项会被忽略，返回值会复制默认切片，避免调用方修改默认值底层数组。
func envStringList(key string, fallback []string) []string {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return append([]string(nil), fallback...)
	}

	parts := strings.Split(raw, ",")
	values := make([]string, 0, len(parts))
	for _, part := range parts {
		value := strings.TrimSpace(part)
		if value != "" {
			values = append(values, value)
		}
	}
	return values
}

// envStringListUnique 读取逗号分隔的字符串列表环境变量，并按要求去重。
// 空项会被忽略，返回值会复制默认切片，避免调用方修改默认值底层数组。
func envStringListUnique(key string, fallback []string) []string {
	values := envStringList(key, fallback)
	if len(values) < 2 {
		return values
	}
	seen := make(map[string]struct{}, len(values))
	unique := make([]string, 0, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		unique = append(unique, value)
	}
	return unique
}

// envInt 读取整数环境变量，并在变量为空或解析失败时返回默认值。
func envInt(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}

	value, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return value
}

// envInt64 读取 64 位整数环境变量，并在变量为空或解析失败时返回默认值。
func envInt64(key string, fallback int64) int64 {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}

	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return fallback
	}
	return value
}

func envBool(key string, fallback bool) bool {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}

	value, err := strconv.ParseBool(raw)
	if err != nil {
		return fallback
	}
	return value
}

func envFloat(key string, fallback float64) float64 {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}

	value, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return fallback
	}
	return value
}

// envDuration 读取时长环境变量（支持整数秒或 Go duration 字符串，如 "15s"、"15m"），并在变量为空或解析失败时返回默认值。
func envDuration(key string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}

	if seconds, err := strconv.Atoi(raw); err == nil {
		return time.Duration(seconds) * time.Second
	}
	if parsed, err := time.ParseDuration(raw); err == nil {
		return parsed
	}
	return fallback
}

// validateBindAddr 校验监听地址必须符合 host:port 形式，并显式限制端口范围。
// net.SplitHostPort 不会校验端口是否超过 65535，因此这里需要额外解析端口数值。
func validateBindAddr(bindAddr string) error {
	_, port, err := net.SplitHostPort(bindAddr)
	if err != nil {
		return err
	}

	portNumber, err := strconv.Atoi(port)
	if err != nil {
		return fmt.Errorf("port must be numeric: %w", err)
	}
	if portNumber < 1 || portNumber > 65535 {
		return fmt.Errorf("port must be between 1 and 65535")
	}

	return nil
}

// databaseRLSRolePattern 限定 DB_RLS_ROLE 必须是合法的 PostgreSQL 标识符。
var databaseRLSRolePattern = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// slogLevels 定义配置文本与 slog 日志级别之间的映射。
// 该映射同时被 Validate 和 SlogLevel 使用，以保证校验与转换规则一致。
var slogLevels = map[string]slog.Level{
	"debug": slog.LevelDebug,
	"info":  slog.LevelInfo,
	"warn":  slog.LevelWarn,
	"error": slog.LevelError,
}
