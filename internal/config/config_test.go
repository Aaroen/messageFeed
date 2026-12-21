package config

import (
	"log/slog"
	"slices"
	"testing"
	"time"
)

func TestDefaults(t *testing.T) {
	cfg := Defaults()

	if cfg.HTTP.BindAddr != DefaultBindAddr {
		t.Fatalf("BindAddr = %q, want %q", cfg.HTTP.BindAddr, DefaultBindAddr)
	}
	if cfg.Runtime.PublicBaseURL != DefaultPublicBaseURL {
		t.Fatalf("PublicBaseURL = %q, want %q", cfg.Runtime.PublicBaseURL, DefaultPublicBaseURL)
	}
	if cfg.Runtime.AppNodeID != DefaultAppNodeID {
		t.Fatalf("AppNodeID = %q, want %q", cfg.Runtime.AppNodeID, DefaultAppNodeID)
	}
	if cfg.Runtime.DeploymentMode != DefaultDeploymentMode {
		t.Fatalf("DeploymentMode = %q, want %q", cfg.Runtime.DeploymentMode, DefaultDeploymentMode)
	}
	if cfg.Runtime.AppRole != DefaultAppRole {
		t.Fatalf("AppRole = %q, want %q", cfg.Runtime.AppRole, DefaultAppRole)
	}
	if cfg.HTTP.WorkerMetricsAddr != DefaultWorkerMetricsAddr {
		t.Fatalf("WorkerMetricsAddr = %q, want %q", cfg.HTTP.WorkerMetricsAddr, DefaultWorkerMetricsAddr)
	}
	if cfg.Migrations.Path != DefaultMigrationsPath {
		t.Fatalf("Migrations.Path = %q, want %q", cfg.Migrations.Path, DefaultMigrationsPath)
	}
	if cfg.Migrations.Phase != DefaultMigrationPhase {
		t.Fatalf("Migrations.Phase = %q, want %q", cfg.Migrations.Phase, DefaultMigrationPhase)
	}
	if cfg.Migrations.LockTimeout != DefaultMigrationLockTimeout {
		t.Fatalf("Migrations.LockTimeout = %s, want %s", cfg.Migrations.LockTimeout, DefaultMigrationLockTimeout)
	}
	if cfg.Log.SlogLevel() != slog.LevelInfo {
		t.Fatalf("SlogLevel = %v, want %v", cfg.Log.SlogLevel(), slog.LevelInfo)
	}
	if cfg.Observability.Environment != DefaultEnvironment {
		t.Fatalf("Environment = %q, want %q", cfg.Observability.Environment, DefaultEnvironment)
	}
	if cfg.Observability.ServiceName != DefaultObservabilityService {
		t.Fatalf("ServiceName = %q, want %q", cfg.Observability.ServiceName, DefaultObservabilityService)
	}
	if cfg.Observability.TraceEnabled {
		t.Fatal("TraceEnabled = true, want false")
	}
	if cfg.Auth.OwnerUsername != DefaultAuthOwnerUsername {
		t.Fatalf("OwnerUsername = %q, want %q", cfg.Auth.OwnerUsername, DefaultAuthOwnerUsername)
	}
	if cfg.Auth.SessionCookie != DefaultAuthSessionCookie {
		t.Fatalf("SessionCookie = %q, want %q", cfg.Auth.SessionCookie, DefaultAuthSessionCookie)
	}
	if cfg.Database.RLSRole != DefaultDatabaseRLSRole {
		t.Fatalf("RLSRole = %q, want %q", cfg.Database.RLSRole, DefaultDatabaseRLSRole)
	}
	if cfg.Database.RLSEnforce {
		t.Fatal("RLSEnforce = true, want false")
	}
}

func TestLoadDatabaseRLSSettings(t *testing.T) {
	t.Setenv("DB_RLS_ROLE", "messagefeed_reader")
	t.Setenv("DB_RLS_ENFORCE", "true")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Database.RLSRole != "messagefeed_reader" {
		t.Fatalf("RLSRole = %q, want messagefeed_reader", cfg.Database.RLSRole)
	}
	if !cfg.Database.RLSEnforce {
		t.Fatal("RLSEnforce = false, want true")
	}
}

func TestLoadRejectsInvalidDatabaseRLSRole(t *testing.T) {
	t.Setenv("DB_RLS_ROLE", "messagefeed_app; DROP TABLE users")

	if _, err := Load(); err == nil {
		t.Fatal("Load() error = nil, want invalid DB_RLS_ROLE error")
	}
}

func TestLoadFromEnv(t *testing.T) {
	t.Setenv("BIND_ADDR", "0.0.0.0:60002")
	t.Setenv("PUBLIC_BASE_URL", "http://messagefeed.test:60002")
	t.Setenv("APP_NODE_ID", "node-a")
	t.Setenv("DEPLOYMENT_MODE", "cluster")
	t.Setenv("APP_ROLE", "api")
	t.Setenv("DATABASE_URL", "postgres://messagefeed:password@localhost:5432/messagefeed?sslmode=disable")
	t.Setenv("TRUSTED_PROXY_CIDRS", "100.64.0.0/10, 192.168.0.0/16")
	t.Setenv("LOG_LEVEL", "debug")
	t.Setenv("ENVIRONMENT", "test")
	t.Setenv("OTEL_SERVICE_NAME", "messagefeed-test")
	t.Setenv("OTEL_SERVICE_VERSION", "0.2.1")
	t.Setenv("OBSERVABILITY_TRACE_ENABLED", "true")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "localhost:4317")
	t.Setenv("OTEL_EXPORTER_OTLP_INSECURE", "true")
	t.Setenv("OTEL_TRACES_SAMPLER_ARG", "0.5")
	t.Setenv("AUTH_OWNER_USERNAME", "owner")
	t.Setenv("AUTH_OWNER_PASSWORD", "owner-secret")
	t.Setenv("AUTH_SESSION_COOKIE_NAME", "mf_session")
	t.Setenv("AUTH_SESSION_TTL", "3600")
	t.Setenv("AUTH_SESSION_COOKIE_SECURE", "true")
	t.Setenv("AUTH_OAUTH_STATE_TTL", "300")
	t.Setenv("AUTH_APPROVAL_TOKEN_TTL", "900")
	t.Setenv("LLM_PROVIDER", "openai_compatible")
	t.Setenv("LLM_API_KEY", "llm-key")
	t.Setenv("LLM_BASE_URL", "https://llm.example/v1")
	t.Setenv("LLM_MODEL", "custom-model")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.HTTP.BindAddr != "0.0.0.0:60002" {
		t.Fatalf("BindAddr = %q", cfg.HTTP.BindAddr)
	}
	if cfg.Runtime.PublicBaseURL != "http://messagefeed.test:60002" {
		t.Fatalf("PublicBaseURL = %q", cfg.Runtime.PublicBaseURL)
	}
	if cfg.Runtime.AppNodeID != "node-a" {
		t.Fatalf("AppNodeID = %q", cfg.Runtime.AppNodeID)
	}
	if cfg.Runtime.DeploymentMode != "cluster" {
		t.Fatalf("DeploymentMode = %q", cfg.Runtime.DeploymentMode)
	}
	if cfg.Runtime.AppRole != AppRoleAPI {
		t.Fatalf("AppRole = %q", cfg.Runtime.AppRole)
	}
	if got, want := len(cfg.Runtime.TrustedProxyCIDRs), 2; got != want {
		t.Fatalf("TrustedProxyCIDRs length = %d, want %d", got, want)
	}
	if cfg.Log.SlogLevel() != slog.LevelDebug {
		t.Fatalf("SlogLevel = %v, want %v", cfg.Log.SlogLevel(), slog.LevelDebug)
	}
	if cfg.Observability.Environment != "test" {
		t.Fatalf("Environment = %q", cfg.Observability.Environment)
	}
	if cfg.Observability.ServiceName != "messagefeed-test" {
		t.Fatalf("ServiceName = %q", cfg.Observability.ServiceName)
	}
	if cfg.Observability.ServiceVersion != "0.2.1" {
		t.Fatalf("ServiceVersion = %q", cfg.Observability.ServiceVersion)
	}
	if !cfg.Observability.TraceEnabled {
		t.Fatal("TraceEnabled = false, want true")
	}
	if cfg.Observability.OTLPEndpoint != "localhost:4317" {
		t.Fatalf("OTLPEndpoint = %q", cfg.Observability.OTLPEndpoint)
	}
	if cfg.Observability.TraceSampleRatio != 0.5 {
		t.Fatalf("TraceSampleRatio = %f, want 0.5", cfg.Observability.TraceSampleRatio)
	}
	if !cfg.Auth.LocalLoginEnabled() {
		t.Fatal("Auth.LocalLoginEnabled() = false, want true")
	}
	if cfg.Auth.SessionCookie != "mf_session" {
		t.Fatalf("SessionCookie = %q", cfg.Auth.SessionCookie)
	}
	if !cfg.Auth.SessionSecure {
		t.Fatal("SessionSecure = false, want true")
	}
	if !cfg.LLM.Enabled() {
		t.Fatal("LLM.Enabled() = false, want true")
	}
	if cfg.LLM.Provider != "openai_compatible" {
		t.Fatalf("LLM.Provider = %q", cfg.LLM.Provider)
	}
	if cfg.LLM.BaseURL != "https://llm.example/v1" {
		t.Fatalf("LLM.BaseURL = %q", cfg.LLM.BaseURL)
	}
}

func TestLoadRejectsInvalidBindAddr(t *testing.T) {
	t.Setenv("BIND_ADDR", "127.0.0.1:90001")

	if _, err := Load(); err == nil {
		t.Fatal("Load() error = nil, want invalid BIND_ADDR error")
	}
}

func TestLoadRejectsInvalidDeploymentMode(t *testing.T) {
	t.Setenv("DEPLOYMENT_MODE", "local")

	if _, err := Load(); err == nil {
		t.Fatal("Load() error = nil, want invalid DEPLOYMENT_MODE error")
	}
}

func TestLoadRejectsAllRoleInCluster(t *testing.T) {
	t.Setenv("DEPLOYMENT_MODE", "cluster")
	t.Setenv("DATABASE_URL", "postgres://messagefeed:password@localhost:5432/messagefeed?sslmode=disable")
	t.Setenv("APP_ROLE", "all")

	if _, err := Load(); err == nil {
		t.Fatal("Load() error = nil, want cluster all-role rejection")
	}
}

func TestLoadAllowsExplicitAllRoleInCluster(t *testing.T) {
	t.Setenv("DEPLOYMENT_MODE", "cluster")
	t.Setenv("DATABASE_URL", "postgres://messagefeed:password@localhost:5432/messagefeed?sslmode=disable")
	t.Setenv("APP_ROLE", "all")
	t.Setenv("ALLOW_ALL_ROLE_IN_CLUSTER", "true")

	if _, err := Load(); err != nil {
		t.Fatalf("Load() error = %v, want explicit compatibility allowance", err)
	}
}

func TestLoadRejectsUnsafeMigrationsPath(t *testing.T) {
	t.Setenv("MIGRATIONS_PATH", "../migrations")

	if _, err := Load(); err == nil {
		t.Fatal("Load() error = nil, want unsafe migrations path rejection")
	}
}

func TestLoadMigrationPolicySettings(t *testing.T) {
	t.Setenv("MIGRATION_PHASE", "contract")
	t.Setenv("MIGRATION_LOCK_TIMEOUT", "120")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Migrations.Phase != "contract" {
		t.Fatalf("Migrations.Phase = %q", cfg.Migrations.Phase)
	}
	if cfg.Migrations.LockTimeout.Seconds() != 120 {
		t.Fatalf("Migrations.LockTimeout = %s", cfg.Migrations.LockTimeout)
	}
}

func TestLoadRejectsInvalidMigrationPolicySettings(t *testing.T) {
	for _, test := range []struct {
		name  string
		key   string
		value string
	}{
		{name: "phase", key: "MIGRATION_PHASE", value: "mixed"},
		{name: "zero lock timeout", key: "MIGRATION_LOCK_TIMEOUT", value: "0"},
		{name: "excessive lock timeout", key: "MIGRATION_LOCK_TIMEOUT", value: "601"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv(test.key, test.value)
			if _, err := Load(); err == nil {
				t.Fatalf("Load() error = nil for %s=%s", test.key, test.value)
			}
		})
	}
}

func TestLoadRejectsInvalidTrustedProxyCIDR(t *testing.T) {
	t.Setenv("TRUSTED_PROXY_CIDRS", "not-a-cidr")

	if _, err := Load(); err == nil {
		t.Fatal("Load() error = nil, want invalid TRUSTED_PROXY_CIDRS error")
	}
}

func TestLoadRejectsEnabledTraceWithoutEndpoint(t *testing.T) {
	t.Setenv("OBSERVABILITY_TRACE_ENABLED", "true")

	if _, err := Load(); err == nil {
		t.Fatal("Load() error = nil, want missing OTLP endpoint error")
	}
}

func TestLoadRejectsInvalidTraceSampleRatio(t *testing.T) {
	t.Setenv("OTEL_TRACES_SAMPLER_ARG", "1.1")

	if _, err := Load(); err == nil {
		t.Fatal("Load() error = nil, want invalid trace sampler error")
	}
}

func TestLoadRejectsInvalidAuthCookieName(t *testing.T) {
	t.Setenv("AUTH_SESSION_COOKIE_NAME", "bad cookie")

	if _, err := Load(); err == nil {
		t.Fatal("Load() error = nil, want invalid auth cookie name error")
	}
}

func TestLoadRejectsInvalidAuthTTL(t *testing.T) {
	t.Setenv("AUTH_SESSION_TTL", "0")

	if _, err := Load(); err == nil {
		t.Fatal("Load() error = nil, want invalid auth ttl error")
	}
}

func TestLoadRejectsPartialLLMConfig(t *testing.T) {
	t.Setenv("LLM_PROVIDER", "openai_compatible")
	t.Setenv("LLM_API_KEY", "llm-key")
	t.Setenv("LLM_MODEL", "custom-model")

	if _, err := Load(); err == nil {
		t.Fatal("Load() error = nil, want partial LLM config error")
	}
}

func TestLoadAcceptsCustomLLMProvider(t *testing.T) {
	t.Setenv("LLM_PROVIDER", "hyb")
	t.Setenv("LLM_API_KEY", "llm-key")
	t.Setenv("LLM_BASE_URL", "https://llm.example/v1")
	t.Setenv("LLM_MODEL", "custom-model")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.LLM.Provider != "hyb" {
		t.Fatalf("LLM.Provider = %q", cfg.LLM.Provider)
	}
}

func TestLoadSharedAllowedModels(t *testing.T) {
	t.Setenv("AGENT_LLM_SHARED_ALLOWED_MODELS", " group/deepseek-flash, group/qwen-plus ,group/deepseek-flash,,")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	want := []string{"group/deepseek-flash", "group/qwen-plus"}
	if !slices.Equal(cfg.LLM.SharedAllowedModels, want) {
		t.Fatalf("SharedAllowedModels = %#v, want %#v", cfg.LLM.SharedAllowedModels, want)
	}
}

func TestLoadSharedAllowedModelsDefaultsEmpty(t *testing.T) {
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if len(cfg.LLM.SharedAllowedModels) != 0 {
		t.Fatalf("SharedAllowedModels = %#v, want empty", cfg.LLM.SharedAllowedModels)
	}
}

func TestLoadSharedDailyQuotaDefaults(t *testing.T) {
	t.Setenv("AGENT_LLM_SHARED_DAILY_CALL_LIMIT", "")
	t.Setenv("AGENT_LLM_SHARED_DAILY_TOKEN_LIMIT", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.LLM.SharedDailyCallLimit != 200 {
		t.Fatalf("SharedDailyCallLimit = %d, want 200", cfg.LLM.SharedDailyCallLimit)
	}
	if cfg.LLM.SharedDailyTokenLimit != 2000000 {
		t.Fatalf("SharedDailyTokenLimit = %d, want 2000000", cfg.LLM.SharedDailyTokenLimit)
	}
}

func TestLoadSharedDailyQuotaParsesOverrides(t *testing.T) {
	t.Setenv("AGENT_LLM_SHARED_DAILY_CALL_LIMIT", "75")
	t.Setenv("AGENT_LLM_SHARED_DAILY_TOKEN_LIMIT", "900000")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.LLM.SharedDailyCallLimit != 75 {
		t.Fatalf("SharedDailyCallLimit = %d, want 75", cfg.LLM.SharedDailyCallLimit)
	}
	if cfg.LLM.SharedDailyTokenLimit != 900000 {
		t.Fatalf("SharedDailyTokenLimit = %d, want 900000", cfg.LLM.SharedDailyTokenLimit)
	}
}

func TestLoadRejectsInvalidLLMProviderName(t *testing.T) {
	t.Setenv("LLM_PROVIDER", "unknown/provider")
	t.Setenv("LLM_API_KEY", "llm-key")
	t.Setenv("LLM_BASE_URL", "https://llm.example/v1")
	t.Setenv("LLM_MODEL", "custom-model")

	if _, err := Load(); err == nil {
		t.Fatal("Load() error = nil, want invalid LLM provider error")
	}
}

func TestLoadSplitFrontendBackendConfig(t *testing.T) {
	t.Setenv("PUBLIC_BASE_URL", "https://aroen.eu.cc")
	t.Setenv("API_PUBLIC_BASE_URL", "https://api.aroen.eu.cc")
	t.Setenv("CORS_ALLOWED_ORIGINS", "https://aroen.eu.cc, https://preview.pages.dev")
	t.Setenv("AUTH_SESSION_COOKIE_DOMAIN", ".aroen.eu.cc")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Runtime.EffectiveAPIPublicBaseURL() != "https://api.aroen.eu.cc" {
		t.Fatalf("EffectiveAPIPublicBaseURL = %q", cfg.Runtime.EffectiveAPIPublicBaseURL())
	}
	if len(cfg.Runtime.CORSAllowedOrigins) != 2 || cfg.Runtime.CORSAllowedOrigins[0] != "https://aroen.eu.cc" {
		t.Fatalf("CORSAllowedOrigins = %#v", cfg.Runtime.CORSAllowedOrigins)
	}
	if cfg.Auth.SessionCookieDomain != ".aroen.eu.cc" {
		t.Fatalf("SessionCookieDomain = %q", cfg.Auth.SessionCookieDomain)
	}
}

func TestLoadWorkerIntervalsAndTLSConfig(t *testing.T) {
	t.Setenv("SOURCE_WORKER_POLL_INTERVAL", "15s")
	t.Setenv("BACKGROUND_WORKER_POLL_INTERVAL", "20s")
	t.Setenv("AGENT_WORKER_POLL_INTERVAL", "3")
	t.Setenv("EDGE_SNAPSHOT_INTERVAL", "15m")
	t.Setenv("TLS_BIND_ADDR", "127.0.0.1:8443")
	t.Setenv("TLS_CERT_FILE", "/tmp/cert.pem")
	t.Setenv("TLS_KEY_FILE", "/tmp/key.pem")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Worker.SourcePollInterval.Seconds() != 15 {
		t.Fatalf("SourcePollInterval = %s, want 15s", cfg.Worker.SourcePollInterval)
	}
	if cfg.Worker.BackgroundPollInterval.Seconds() != 20 {
		t.Fatalf("BackgroundPollInterval = %s, want 20s", cfg.Worker.BackgroundPollInterval)
	}
	if cfg.Worker.AgentPollInterval.Seconds() != 3 {
		t.Fatalf("AgentPollInterval = %s, want 3s", cfg.Worker.AgentPollInterval)
	}
	if cfg.EdgeSnapshotInterval.Minutes() != 15 {
		t.Fatalf("EdgeSnapshotInterval = %s, want 15m", cfg.EdgeSnapshotInterval)
	}
	if !cfg.HTTP.TLSEnabled() {
		t.Fatal("HTTP.TLSEnabled() = false, want true")
	}
}

func TestLoadRejectsPartialTLSConfig(t *testing.T) {
	t.Setenv("TLS_BIND_ADDR", "127.0.0.1:8443")
	if _, err := Load(); err == nil {
		t.Fatal("Load() error = nil, want incomplete TLS config error")
	}
}

func TestLoadRejectsFormerDefaultOwnerPassword(t *testing.T) {
	if Defaults().Auth.OwnerPassword != "" {
		t.Fatal("默认 owner 密码必须为空")
	}
	t.Setenv("AUTH_OWNER_PASSWORD", FormerDefaultAuthOwnerPassword)

	if _, err := Load(); err == nil {
		t.Fatal("Load() error = nil, want former default owner password error")
	}
}

func TestLoadRejectsLLMBaseURLWithoutHTTPScheme(t *testing.T) {
	t.Setenv("LLM_PROVIDER", "openai_compatible")
	t.Setenv("LLM_API_KEY", "llm-key")
	t.Setenv("LLM_BASE_URL", "127.0.0.1:15721/v1")
	t.Setenv("LLM_MODEL", "custom-model")

	if _, err := Load(); err == nil {
		t.Fatal("Load() error = nil, want invalid LLM base url error")
	}
}

func TestLoadMarketWatcherInterval(t *testing.T) {
	if got := Defaults().Worker.MarketWatcherInterval; got != 30*time.Second {
		t.Fatalf("Default MarketWatcherInterval = %s, want 30s", got)
	}

	t.Setenv("MARKET_WATCHER_INTERVAL", "45s")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Worker.MarketWatcherInterval != 45*time.Second {
		t.Fatalf("MarketWatcherInterval = %s, want 45s", cfg.Worker.MarketWatcherInterval)
	}
}

func TestLoadRejectsNonPositiveMarketWatcherInterval(t *testing.T) {
	t.Setenv("MARKET_WATCHER_INTERVAL", "0s")
	if _, err := Load(); err == nil {
		t.Fatal("Load() error = nil, want non-positive interval error")
	}
}
