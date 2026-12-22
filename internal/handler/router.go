package handler

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"messagefeed/internal/db"
	"messagefeed/internal/metrics"
	"messagefeed/internal/observability"
	appRuntime "messagefeed/internal/runtime"
	"messagefeed/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	otelgin "go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
	"gorm.io/gorm"
)

const serviceName = "messageFeed"

// RouterOptions 汇总路由层需要的只读依赖。
// 业务 service 接入后应继续通过该结构注入，不在 handler 内部直接构建依赖。
type RouterOptions struct {
	Logger                    *slog.Logger
	Database                  *gorm.DB
	NodeInfo                  appRuntime.NodeInfo
	Now                       func() time.Time
	AuthService               authEndpointService
	SourceService             sourceService
	WeChatRSS                 *service.WeChatRSS
	WeChatSources             *service.SourceService
	XConnector                *service.XConnector
	TimelineService           timelineService
	RecommendationService     recommendationService
	ItemService               itemStateService
	FeedViewService           feedViewService
	AdminConfigService        adminConfigService
	SlackSettingsService      *service.SlackSettingsService
	WeChatSettingsService     *service.WeChatSettingsService
	KeenableSettingsService   *service.KeenableService
	AgentApprovalService      agentApprovalService
	AgentSessionService       agentSessionService
	AgentTaskService          agentTaskService
	AgentUploadService        agentUploadService
	AgentEvalService          agentEvalService
	AgentLLMConfigService     agentLLMConfigService
	AgentProactiveService     agentProactiveService
	AgentEventWatchService    agentEventWatchService
	MarketAlertService        marketAlertService
	InboundWebhookService     inboundWebhookService
	AgentInternalToolsService agentInternalToolsService
	AgentInternalToolToken    string
	ServiceName               string
	CORSAllowedOrigins        []string
}

// NewRouter 创建 Gin 路由树。
// 基础端点保持阶段一响应语义，业务端点统一预留在 /api/v1 路由组下。
func NewRouter(options RouterOptions) *gin.Engine {
	if gin.Mode() == gin.DebugMode {
		gin.SetMode(gin.ReleaseMode)
	}
	if options.Logger == nil {
		options.Logger = slog.Default()
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	if options.ServiceName == "" {
		options.ServiceName = serviceName
	}

	router := gin.New()
	if err := router.SetTrustedProxies(options.NodeInfo.TrustedProxyCIDRs); err != nil {
		panic(fmt.Errorf("invalid trusted proxy configuration: %w", err))
	}
	corsOrigins := append([]string(nil), options.CORSAllowedOrigins...)
	if options.NodeInfo.PublicBaseURL != "" {
		corsOrigins = append(corsOrigins, options.NodeInfo.PublicBaseURL)
	}
	router.Use(RequestID(), otelgin.Middleware(options.ServiceName), UserContext(options.AuthService), CORS(corsOrigins...), Recovery(options.Logger), AccessLog(options.Logger))

	router.GET("/", rootHandler)
	router.GET("/healthz", healthzHandler)
	router.GET("/readyz", readyzHandler(options.Database, options.Logger, options.Now))
	router.GET("/api/runtime/node", requireAuth(options.AuthService), requireOwnerMiddleware(), runtimeNodeHandler(options.NodeInfo))
	router.GET("/metrics", requireLoopbackDirect(), gin.WrapH(promhttp.HandlerFor(metrics.Gatherer, promhttp.HandlerOpts{})))
	registerInternalAgentToolRoutes(router, options.AgentInternalToolsService, options.AgentInternalToolToken)

	apiV1 := router.Group("/api/v1")
	registerAuthRoutes(apiV1, options.AuthService)
	registerPublicSourceRoutes(apiV1, options.SourceService)
	registerPublicItemRoutes(apiV1, options.TimelineService, options.RecommendationService)
	registerPublicInboundWebhookRoutes(apiV1, options.InboundWebhookService)
	protectedAPI := apiV1.Group("")
	protectedAPI.Use(requireAuth(options.AuthService), requireBrowserFetchOrigin(corsOrigins))
	registerProtectedSourceRoutes(protectedAPI, options.SourceService)
	if options.AuthService != nil && options.WeChatSources != nil {
		registerWeChatRSSRoutes(protectedAPI, options.WeChatRSS, options.WeChatSources, corsOrigins...)
	}
	if options.AuthService != nil && options.WeChatSources != nil && options.XConnector != nil {
		registerXBrowserRoutes(protectedAPI, options.XConnector, options.WeChatSources, corsOrigins...)
	}
	registerProtectedItemRoutes(protectedAPI, options.ItemService)
	registerFeedViewRoutes(protectedAPI, options.FeedViewService)
	registerAdminConfigRoutes(protectedAPI, options.AdminConfigService)
	registerSlackSettingsRoutes(protectedAPI, options.SlackSettingsService)
	registerWeChatSettingsRoutes(protectedAPI, options.WeChatSettingsService)
	registerKeenableSettingsRoutes(protectedAPI, options.KeenableSettingsService)
	registerAgentApprovalRoutes(protectedAPI, options.AgentApprovalService, corsOrigins...)
	registerAgentSessionRoutes(protectedAPI, options.AgentSessionService, options.AuthService)
	registerAgentTaskRoutes(protectedAPI, options.AgentTaskService)
	registerAgentUploadRoutes(protectedAPI, options.AgentUploadService)
	registerAgentEvalRoutes(protectedAPI, options.AgentEvalService)
	registerAgentProactiveRoutes(protectedAPI, options.AgentProactiveService)
	registerAgentEventWatchRoutes(protectedAPI, options.AgentEventWatchService)
	registerMarketAlertRoutes(protectedAPI, options.MarketAlertService)
	registerInboundWebhookRoutes(protectedAPI, options.InboundWebhookService)
	registerAgentLLMConfigRoutes(protectedAPI, options.AgentLLMConfigService)
	registerAgentModelsRoutes(protectedAPI, apiV1, options.AgentLLMConfigService)

	router.NoRoute(func(c *gin.Context) {
		Error(c, http.StatusNotFound, http.StatusNotFound, "request path not found")
	})

	return router
}

func rootHandler(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"service": serviceName,
		"status":  "ok",
	})
}

func healthzHandler(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"status": "ok",
	})
}

func readyzHandler(database *gorm.DB, logger *slog.Logger, now func() time.Time) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, span := observability.StartSpan(c.Request.Context(), "handler.readyz")
		defer observability.EndSpan(span, nil)
		c.Request = c.Request.WithContext(ctx)

		checks := []appRuntime.ReadinessCheck{
			{
				Name:    "process",
				Status:  appRuntime.ReadinessReady,
				Message: "api process is running",
			},
		}

		if database != nil {
			ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
			defer cancel()

			if err := db.CheckHealth(ctx, database, logger); err != nil {
				checks = append(checks, appRuntime.ReadinessCheck{
					Name:    "database",
					Status:  appRuntime.ReadinessNotReady,
					Message: "database connection failed",
				})
			} else {
				checks = append(checks, appRuntime.ReadinessCheck{
					Name:    "database",
					Status:  appRuntime.ReadinessReady,
					Message: "database connection ok",
				})
				migrationStatus, err := db.CheckMigrationStatus(ctx, database)
				if err != nil {
					checks = append(checks, appRuntime.ReadinessCheck{
						Name:    "migrations",
						Status:  appRuntime.ReadinessNotReady,
						Message: "database migrations not ready",
					})
				} else {
					checks = append(checks, appRuntime.ReadinessCheck{
						Name:    "migrations",
						Status:  appRuntime.ReadinessReady,
						Message: fmt.Sprintf("database migrations at version %d", migrationStatus.Version),
					})
					if pgvectorStatus, err := db.CheckPgvectorStatus(ctx, database); err != nil {
						checks = append(checks, appRuntime.ReadinessCheck{
							Name:    "pgvector",
							Status:  appRuntime.ReadinessNotReady,
							Message: "pgvector extension is not ready",
						})
					} else {
						checks = append(checks, appRuntime.ReadinessCheck{
							Name:    "pgvector",
							Status:  appRuntime.ReadinessReady,
							Message: fmt.Sprintf("pgvector extension version %s", pgvectorStatus.Version),
						})
					}
					if factIndexStatus, err := db.CheckAgentFactIndexStatus(ctx, database); err != nil {
						checks = append(checks, appRuntime.ReadinessCheck{
							Name:    "agent_fact_index",
							Status:  appRuntime.ReadinessNotReady,
							Message: "agent fact index tables are not ready",
						})
					} else {
						checks = append(checks, appRuntime.ReadinessCheck{
							Name:   "agent_fact_index",
							Status: appRuntime.ReadinessReady,
							Message: fmt.Sprintf(
								"agent fact index rows=%d embeddings=%d",
								factIndexStatus.ArchiveRows,
								factIndexStatus.EmbeddingRows,
							),
						})
					}
					if agentObservabilityStatus, err := db.CheckAgentObservabilityStatus(ctx, database); err != nil {
						checks = append(checks, appRuntime.ReadinessCheck{
							Name:    "agent_observability",
							Status:  appRuntime.ReadinessNotReady,
							Message: "agent observability tables are not ready",
						})
					} else {
						checks = append(checks, appRuntime.ReadinessCheck{
							Name:   "agent_observability",
							Status: appRuntime.ReadinessReady,
							Message: fmt.Sprintf(
								"trace_events=%d recall_traces=%d embedding_traces=%d memory_topics=%d memory_chunks=%d embedding_jobs pending=%d running=%d failed=%d chunk_coverage=%.2f",
								agentObservabilityStatus.TraceEventRows,
								agentObservabilityStatus.RecallTraceRows,
								agentObservabilityStatus.EmbeddingTraceRows,
								agentObservabilityStatus.MemoryTopicRows,
								agentObservabilityStatus.MemoryChunkRows,
								agentObservabilityStatus.PendingEmbeddingJobs,
								agentObservabilityStatus.RunningEmbeddingJobs,
								agentObservabilityStatus.FailedEmbeddingJobs,
								agentObservabilityStatus.MemoryChunkEmbeddingCoverageRate,
							),
						})
					}
				}
			}
		}

		report := appRuntime.NewReadinessReport(checks, now().UTC())
		statusCode := http.StatusOK
		if !report.Ready() {
			statusCode = http.StatusServiceUnavailable
		}
		c.JSON(statusCode, report)
	}
}

func runtimeNodeHandler(nodeInfo appRuntime.NodeInfo) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.JSON(http.StatusOK, nodeInfo)
	}
}

// requireOwnerMiddleware 限制路由仅 owner 角色可访问。
func requireOwnerMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !requireOwnerRole(c) {
			c.Abort()
			return
		}
		c.Next()
	}
}
