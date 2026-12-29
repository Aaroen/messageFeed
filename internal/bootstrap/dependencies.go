package bootstrap

import (
	"context"
	"fmt"
	"log/slog"
	"messagefeed/internal/agent"
	"messagefeed/internal/config"
	"messagefeed/internal/domain"
	"messagefeed/internal/fetcher"
	"messagefeed/internal/handler"
	"messagefeed/internal/llm"
	"messagefeed/internal/market"
	"messagefeed/internal/repository"
	appRuntime "messagefeed/internal/runtime"
	"messagefeed/internal/service"
	"net/http"
	"strings"
	"time"

	"gorm.io/gorm"
)

type dependencies struct {
	router  http.Handler
	workers workerSet
}

func buildDependencies(cfg config.Config, plan RolePlan, database *gorm.DB, logger *slog.Logger) (dependencies, error) {
	var result dependencies

	var llmClient llm.Client
	if (plan.API || plan.AgentWorker) && cfg.LLM.Enabled() {
		baseURL := cfg.LLM.BaseURL
		if cfg.LLM.Provider == "openai" && baseURL == "" {
			baseURL = "https://api.openai.com/v1"
		}
		client, err := llm.NewOpenAICompatibleClient(llm.OpenAICompatibleConfig{Provider: cfg.LLM.Provider, BaseURL: baseURL, APIKey: cfg.LLM.APIKey, Model: cfg.LLM.Model, AllowPrivateBaseURL: cfg.LLM.AllowPrivateBaseURL})
		if err != nil {
			return dependencies{}, fmt.Errorf("initialize llm client: %w", err)
		}
		llmClient = client
	}
	if plan.AgentWorker && llmClient == nil {
		return dependencies{}, fmt.Errorf("agent worker requires LLM configuration")
	}

	var embeddingClient llm.EmbeddingClient
	if (plan.API || plan.EmbeddingWorker || plan.AgentWorker) && cfg.Embedding.Enabled() {
		baseURL := cfg.Embedding.BaseURL
		if cfg.Embedding.Provider == "openai" && baseURL == "" {
			baseURL = "https://api.openai.com/v1"
		}
		client, err := llm.NewOpenAICompatibleEmbeddingClient(llm.OpenAICompatibleEmbeddingConfig{Provider: cfg.Embedding.Provider, BaseURL: baseURL, APIKey: cfg.Embedding.APIKey, Model: cfg.Embedding.Model, AllowPrivateBaseURL: cfg.LLM.AllowPrivateBaseURL})
		if err != nil {
			return dependencies{}, fmt.Errorf("initialize embedding client: %w", err)
		}
		embeddingClient = client
	}
	if plan.EmbeddingWorker && embeddingClient == nil {
		return dependencies{}, fmt.Errorf("embedding worker requires embedding configuration")
	}

	if database == nil {
		if plan.API {
			adminConfigService := service.NewAdminConfigService(cfg, service.WithAdminConfigLLM(llmClient))
			result.router = newRouter(cfg, logger, nil, adminConfigService, apiServices{})
		}
		return result, nil
	}
	slackSettings := service.NewSlackSettingsService(repository.NewSlackSettingsRepository(database), cfg)
	keenableRepository := repository.NewKeenableRepository(database)
	keenableSettings := service.NewKeenableService(keenableRepository, cfg)
	authRepository := repository.NewAuthRepository(database)
	authService := service.NewAuthService(authRepository, cfg)
	agentRepository := repository.NewAgentRepository(database)
	ownerChecker := func(ctx context.Context, userID int64) (bool, error) {
		user, err := authRepository.GetUserByID(ctx, userID)
		if err != nil {
			return false, err
		}
		return user.Role == domain.UserRoleOwner, nil
	}
	taskLockRepository := repository.NewTaskLockRepository(database)
	wechatSettings := service.NewWeChatSettingsService(
		repository.NewWeChatSettingsRepository(database),
		cfg,
		service.WithWeChatSlackAlerter(slackSettings, cfg.Slack.DefaultChannelID),
		service.WithWeChatAccountBinder(authService),
		service.WithWeChatTaskLocker(taskLockRepository),
	)
	weChatRSS, err := service.NewWeChatRSS(cfg.WeChatRSSBindings)
	if err != nil {
		return dependencies{}, err
	}
	xConnector, err := service.NewXConnector(cfg.XBrowserBindings)
	if err != nil {
		return dependencies{}, err
	}
	if err := xConnector.ConfigureBridge(cfg.XBridgeBindings, cfg.XBridgeWriteTokens); err != nil {
		return dependencies{}, err
	}
	feedFetcher := fetcher.NewClient()
	sourceFetcher := service.WithXSourceFetcher(service.WithWeChatSourceFetcher(feedFetcher, weChatRSS), xConnector, repository.NewItemRepository(database).LatestXPostID)

	// 各 worker 角色只构造自己消费的仓储；仓储无状态，多角色进程（APP_ROLE=all）重复构造无害。
	if plan.SourceWorker {
		sourceRepo := repository.NewSourceRepository(database)
		itemRepo := repository.NewItemRepository(database)
		result.workers.source = service.NewSourceSyncService(
			sourceRepo,
			itemRepo,
			sourceFetcher,
			repository.NewSourceFetchJobRepository(database),
			repository.NewItemEventRepository(database),
			service.WithSourceSyncTaskLocker(repository.NewTaskLockRepository(database)),
			service.WithArticlePublicationVerifier(feedFetcher),
		)
		result.workers.keenableEnrichment = service.NewKeenableEnrichmentService(
			keenableRepository,
			keenableSettings,
			service.WithKeenableEnrichmentTaskLocker(taskLockRepository),
		)
		result.workers.keenableDiscovery = service.NewKeenableDiscoveryService(service.KeenableDiscoveryServiceOptions{
			Store:      keenableRepository,
			Sources:    sourceRepo,
			Items:      itemRepo,
			Events:     repository.NewItemEventRepository(database),
			Searcher:   keenableSettings,
			TaskLocker: taskLockRepository,
		})
		if cfg.EdgeSnapshotURL != "" && cfg.EdgeSnapshotToken != "" {
			recService := service.NewRecommendationService(repository.NewSourceCatalogRepository(database), feedFetcher)
			recService.SetLocalHistoryRepositories(sourceRepo, itemRepo)
			recService.SetSnapshotRepository(repository.NewFeedRecommendationRepository(database))
			result.workers.edgeSnapshot = service.NewEdgeSnapshotPublisher(
				recService,
				service.NewTimelineService(itemRepo),
				cfg.EdgeSnapshotURL,
				cfg.EdgeSnapshotToken,
				cfg.EdgeSnapshotLimit,
				fetcher.NewPublicHTTPClient(15*time.Second),
			)
			result.workers.edgeSnapshotInterval = cfg.EdgeSnapshotInterval
		}
	}
	if plan.NotificationWorker {
		result.workers.notification = service.NewNotificationWorkerService(repository.NewNotificationRepository(database), nil,
			service.WithNotificationWorkerSlackSender(slackSettings), service.WithNotificationWorkerSlackDefaultChannel(cfg.Slack.DefaultChannelID),
			service.WithNotificationWorkerWeChatILinkSender(wechatSettings),
			service.WithNotificationWorkerOwnerChecker(ownerChecker),
			service.WithNotificationWorkerAccountDirectory(agentRepository),
			service.WithNotificationWorkerSlackChannelResolver(agentRepository.ResolveUserSlackChannel))
	}
	if plan.AgentSchedulerWorker {
		result.workers.agentScheduler = service.NewAgentScheduledTaskWorkerService(agentRepository)
		result.workers.agentScheduler.SetSlackReportSender(slackSettings, cfg.Slack.DefaultChannelID)
		result.workers.agentScheduler.SetChannelAccessControl(ownerChecker, agentRepository, agentRepository.ResolveUserSlackChannel)
	}
	if plan.EmbeddingWorker && embeddingClient != nil {
		result.workers.embedding = service.NewAgentEmbeddingWorkerService(repository.NewAgentRepository(database), embeddingClient, cfg.Embedding.Model, time.Now)
	}
	if plan.ItemEventWorker {
		alertRuleService := service.NewAlertRuleService(repository.NewAlertRuleRepository(database), repository.NewAlertCandidateRepository(database))
		eventWatchIngest := service.NewAgentEventWatchService(service.AgentEventWatchServiceOptions{
			Store:        repository.NewAgentEventWatchRepository(database),
			OwnerChecker: ownerChecker,
		})
		result.workers.itemEvent = service.NewItemEventWorkerService(
			repository.NewItemEventRepository(database),
			compositeItemEventProcessor{
				alertRules: alertRuleService,
				eventWatch: eventWatchIngest,
				logger:     logger,
			},
		)
	}

	if !plan.API && !plan.AgentWorker {
		return result, nil
	}

	sourceRepository := repository.NewSourceRepository(database)
	sourceCatalogRepository := repository.NewSourceCatalogRepository(database)
	sourceImportJobRepository := repository.NewSourceImportJobRepository(database)
	itemRepository := repository.NewItemRepository(database)
	sourceFetchJobRepository := repository.NewSourceFetchJobRepository(database)
	notificationRepository := repository.NewNotificationRepository(database)

	sourceService := service.NewSourceService(sourceRepository,
		service.WithSourceCatalogRepository(sourceCatalogRepository),
		service.WithSourceImportJobRepository(sourceImportJobRepository),
		service.WithSourceFetchJobRepository(sourceFetchJobRepository),
		service.WithItemRepository(itemRepository),
		service.WithFeedFetcher(sourceFetcher),
		service.WithSourceCatalogCheckHTTPClient(fetcher.NewPublicHTTPClient(5*time.Second)),
	)

	timelineService := service.NewTimelineService(itemRepository)
	recommendationService := service.NewRecommendationService(sourceCatalogRepository, feedFetcher)
	recommendationService.SetLocalHistoryRepositories(sourceRepository, itemRepository)
	recommendationService.SetSnapshotRepository(repository.NewFeedRecommendationRepository(database))
	agentLLMConfigSecret := service.AgentLLMConfigSecretFromConfig(cfg)
	agentLLMConfigService := service.NewAgentLLMConfigService(agentRepository,
		service.WithAgentLLMConfigDefaultConfig(cfg.LLM),
		service.WithAgentLLMConfigSecret(agentLLMConfigSecret),
		service.WithAgentLLMConfigAllowPrivateBaseURL(cfg.LLM.AllowPrivateBaseURL),
		service.WithAgentLLMConfigRecommendations(recommendationService),
		service.WithAgentLLMConfigWebTools(service.GuestWebToolsConfig{
			SearXNGURL:        cfg.SearXNGURL,
			TavilyAPIKey:      cfg.TavilyAPIKey,
			FirecrawlAPIKey:   cfg.FirecrawlAPIKey,
			JinaReaderEnabled: cfg.JinaReaderEnabled,
		}),
	)
	agentLLMRuntime := service.NewAgentLLMRuntime(agentRepository,
		service.WithAgentLLMRuntimeDefaultClient(llmClient),
		service.WithAgentLLMRuntimeDefaultConfig(cfg.LLM),
		service.WithAgentLLMRuntimeSecret(agentLLMConfigSecret),
		service.WithAgentLLMRuntimeAllowPrivateBaseURL(cfg.LLM.AllowPrivateBaseURL),
		service.WithAgentLLMRuntimeSharedAllowedModels(cfg.LLM.SharedAllowedModels),
		service.WithAgentLLMRuntimeUsageLedger(repository.NewLLMUsageLedgerRepository(database)),
		service.WithAgentLLMRuntimeSharedQuota(cfg.LLM.SharedDailyCallLimit, cfg.LLM.SharedDailyTokenLimit),
		service.WithAgentLLMRuntimeModelCatalog(agentLLMConfigService),
		service.WithAgentLLMRuntimeRunManager(agent.NewRunManager(agent.RunManagerOptions{Store: agentRepository})),
	)
	agentPiClient := service.NewAgentPiClient(service.AgentPiClientOptions{
		BaseURL:         cfg.AgentPiBaseURL,
		CallbackBaseURL: service.LoopbackCallbackBaseURL(cfg.HTTP.BindAddr),
		InternalToken:   cfg.AgentInternalToolToken,
		WakeCmd:         cfg.AgentPiWakeCmd,
		Timeout:         cfg.AgentPiTimeout,
	})
	marketService := market.NewService(market.Options{
		FinnhubAPIKey: cfg.Market.FinnhubAPIKey,
		FREDAPIKey:    cfg.Market.FREDAPIKey,
		UserAgent:     cfg.Market.UserAgent,
	})
	conversationOpts := []service.AgentConversationServiceOption{
		service.WithAgentConversationMarketService(marketService),
		service.WithAgentConversationLLM(agentLLMRuntime),
		service.WithAgentConversationOwnerChecker(ownerChecker),
		service.WithAgentConversationFirecrawl(cfg.FirecrawlAPIKey),
		service.WithAgentConversationSearXNG(cfg.SearXNGURL, cfg.SearXNGTimeout),
		service.WithAgentConversationTavily(cfg.TavilyAPIKey),
		service.WithAgentConversationJinaReader(cfg.JinaReaderEnabled),
		service.WithAgentConversationWebSearchBingHTML(cfg.WebSearchBingHTMLEnabled),
		service.WithAgentConversationWebSearchBingNewsRSS(cfg.WebSearchBingNewsRSSEnabled),
		service.WithAgentConversationDirectReAct(cfg.AgentDirectReAct),
		service.WithAgentConversationPiEngine(cfg.AgentEngine, agentPiClient, agentLLMRuntime),
		service.WithAgentConversationXConnector(xConnector),
		service.WithAgentConversationExternalAccountResolver(authService),
		service.WithAgentConversationUserContextProvider(authService),
		service.WithAgentConversationRecentItemsProvider(timelineService),
		service.WithAgentConversationSourceProvider(sourceService),
		service.WithAgentConversationSourceManager(sourceService),
		service.WithAgentConversationUploadDir(cfg.AgentUploadDir),
		service.WithAgentConversationChartFontPath(cfg.ChartFontPath),
		service.WithAgentConversationNotificationJobStore(notificationRepository),
		service.WithAgentConversationSessionTaskLocker(taskLockRepository),
		service.WithAgentConversationPublicBaseURL(cfg.Runtime.PublicBaseURL),
		service.WithAgentConversationEmbeddingClient(embeddingClient, cfg.Embedding.Model),
	}
	proactiveDeliveryRouter := service.NewProactiveDeliveryRouter(service.ProactiveDeliveryRouterOptions{
		PreferenceReader:     agentRepository,
		SlackSender:          slackSettings,
		SlackDefaultChannel:  cfg.Slack.DefaultChannelID,
		SlackChannelResolver: agentRepository.ResolveUserSlackChannel,
		WeChatSender:         wechatSettings,
		OwnerChecker:         ownerChecker,
		AccountDirectory:     agentRepository,
	})
	conversationOpts = append(conversationOpts,
		service.WithAgentConversationSlackSender(slackSettings),
		service.WithAgentConversationKeenableService(keenableSettings),
		service.WithAgentConversationSlackDefaultChannel(cfg.Slack.DefaultChannelID),
		service.WithAgentConversationSlackChannelResolver(agentRepository.ResolveUserSlackChannel),
		service.WithAgentConversationSlackAllowedUsers(cfg.Slack.AllowedUserIDs),
		service.WithAgentConversationWeChatILinkSender(wechatSettings),
		service.WithAgentConversationDeliveryRouter(proactiveDeliveryRouter),
	)
	if plan.API {
		conversationOpts = append(conversationOpts, service.WithAgentConversationPersistentQueue(true))
	}
	agentConversationService := service.NewAgentConversationService(agentRepository, conversationOpts...)
	if result.workers.keenableEnrichment != nil {
		result.workers.keenableEnrichment.SetActiveTurnChecker(agentConversationService.HasActiveInteractiveTurn)
	}
	if result.workers.keenableDiscovery != nil {
		result.workers.keenableDiscovery.SetActiveTurnChecker(agentConversationService.HasActiveInteractiveTurn)
	}
	agentEventWatchRepo := repository.NewAgentEventWatchRepository(database)
	agentEventWatchService := service.NewAgentEventWatchService(service.AgentEventWatchServiceOptions{
		Store:           agentEventWatchRepo,
		MemoryReader:    agentRepository,
		ItemReader:      itemRepository,
		UserCtx:         authService,
		LLMRuntime:      agentLLMRuntime,
		PiClient:        agentPiClient,
		Conversation:    agentConversationService,
		WeChatSender:    wechatSettings,
		DeliveryRouter:  proactiveDeliveryRouter,
		TaskLocker:      taskLockRepository,
		OwnerChecker:    ownerChecker,
		KeenableService: keenableSettings,
		SearchBackend: service.AgentSearchBackendConfiguration{
			SearXNGConfigured:   strings.TrimSpace(cfg.SearXNGURL) != "",
			FirecrawlConfigured: strings.TrimSpace(cfg.FirecrawlAPIKey) != "",
			TavilyConfigured:    strings.TrimSpace(cfg.TavilyAPIKey) != "",
			JinaReaderEnabled:   cfg.JinaReaderEnabled,
			BingHTMLEnabled:     cfg.WebSearchBingHTMLEnabled,
			BingNewsRSSEnabled:  cfg.WebSearchBingNewsRSSEnabled,
		},
	})
	agentConversationService.SetEventWatchService(agentEventWatchService)
	agentProactiveService := service.NewAgentProactiveService(service.AgentProactiveServiceOptions{
		Store:                agentRepository,
		Conversation:         agentConversationService,
		ItemLister:           itemRepository,
		EventWatchContext:    agentEventWatchService,
		SlackSender:          slackSettings,
		SlackDefaultChannel:  cfg.Slack.DefaultChannelID,
		SlackChannelResolver: agentRepository.ResolveUserSlackChannel,
		WeChatSender:         wechatSettings,
		DeliveryRouter:       proactiveDeliveryRouter,
		OwnerChecker:         ownerChecker,
		AccountDirectory:     agentRepository,
	})
	agentConversationService.SetProactiveService(agentProactiveService)
	marketAlertRepository := repository.NewMarketAlertRepository(database)
	marketWatcherService := service.NewMarketWatcherService(service.MarketWatcherServiceOptions{
		Store:          marketAlertRepository,
		Quotes:         marketService,
		WeChatSender:   wechatSettings,
		DeliveryRouter: proactiveDeliveryRouter,
		Conversation:   agentConversationService,
		TaskLocker:     taskLockRepository,
	})
	inboundWebhookService := service.NewInboundWebhookService(service.InboundWebhookServiceOptions{
		Store:          marketAlertRepository,
		WeChatSender:   wechatSettings,
		DeliveryRouter: proactiveDeliveryRouter,
		Conversation:   agentConversationService,
	})
	agentConversationService.SetMarketAlertService(marketWatcherService)
	if plan.AgentWorker {
		result.workers.agent = agentConversationService
		result.workers.agentEventWatch = agentEventWatchService
		result.workers.marketWatcher = marketWatcherService
		result.workers.slackSocket = slackSettings
		result.workers.wechatPoll = wechatSettings
	}
	if plan.AgentSchedulerWorker {
		result.workers.agentProactive = agentProactiveService
	}
	if !plan.API {
		return result, nil
	}
	itemService := service.NewItemService(repository.NewUserItemStateRepository(database))
	services := apiServices{
		slackSettings:    slackSettings,
		wechatSettings:   wechatSettings,
		keenableSettings: keenableSettings,
		auth:             authService, source: sourceService, timeline: timelineService,
		weChatRSS:         weChatRSS,
		xConnector:        xConnector,
		recommendation:    recommendationService,
		item:              itemService,
		feedView:          service.NewFeedViewService(repository.NewFeedViewPreferenceRepository(database)),
		agentConversation: agentConversationService,
		agentApproval: service.NewAgentApprovalService(
			repository.NewAgentApprovalRepository(database),
			service.WithAgentApprovalXConnector(xConnector),
			service.WithAgentApprovalSourceWriter(sourceService),
			service.WithAgentApprovalItemWriter(itemService),
			service.WithAgentApprovalMCPApplier(agentPiClient),
			service.WithAgentApprovalOwnerChecker(ownerChecker),
		),
		agentSession:    service.NewAgentSessionService(agentRepository, service.WithAgentSessionEmbeddingClient(embeddingClient, cfg.Embedding.Model)),
		agentSchedule:   service.NewAgentScheduleEvalService(agentRepository),
		agentProactive:  agentProactiveService,
		agentEventWatch: agentEventWatchService,
		marketWatcher:   marketWatcherService,
		inboundWebhook:  inboundWebhookService,
		agentLLMConfig:  agentLLMConfigService,
	}
	adminConfigService := service.NewAdminConfigService(cfg,
		service.WithAdminConfigDatabase(database), service.WithAdminConfigLLM(llmClient),
	)
	result.router = newRouter(cfg, logger, database, adminConfigService, services)
	return result, nil
}

type apiServices struct {
	slackSettings     *service.SlackSettingsService
	wechatSettings    *service.WeChatSettingsService
	keenableSettings  *service.KeenableService
	auth              *service.AuthService
	weChatRSS         *service.WeChatRSS
	xConnector        *service.XConnector
	source            *service.SourceService
	timeline          *service.TimelineService
	recommendation    *service.RecommendationService
	item              *service.ItemService
	feedView          *service.FeedViewService
	agentConversation *service.AgentConversationService
	agentApproval     *service.AgentApprovalService
	agentSession      *service.AgentSessionService
	agentSchedule     *service.AgentScheduleEvalService
	agentProactive    *service.AgentProactiveService
	agentEventWatch   *service.AgentEventWatchService
	marketWatcher     *service.MarketWatcherService
	inboundWebhook    *service.InboundWebhookService
	agentLLMConfig    *service.AgentLLMConfigService
}

type compositeItemEventProcessor struct {
	alertRules *service.AlertRuleService
	eventWatch *service.AgentEventWatchService
	logger     *slog.Logger
}

func (p compositeItemEventProcessor) ProcessItemEvent(ctx context.Context, input service.ProcessItemEventInput) (service.ProcessItemEventResult, error) {
	res, err := p.alertRules.ProcessItemEvent(ctx, input)
	if p.eventWatch != nil {
		if ewErr := p.eventWatch.ProcessItemEvent(ctx, input.Event); ewErr != nil {
			if p.logger != nil {
				p.logger.Warn("event watch ingest failed", "event_id", input.Event.ID, "item_id", input.Event.ItemID, "error", ewErr)
			}
		}
	}
	return res, err
}

func newRouter(cfg config.Config, logger *slog.Logger, database *gorm.DB, adminConfigService *service.AdminConfigService, services apiServices) http.Handler {
	nodeInfo := appRuntime.NewNodeInfo(appRuntime.NodeOptions{
		NodeID: cfg.Runtime.AppNodeID, DeploymentMode: cfg.Runtime.DeploymentMode,
		AppRole: string(cfg.Runtime.AppRole), PublicBaseURL: cfg.Runtime.PublicBaseURL,
		BindAddr: cfg.HTTP.BindAddr, TrustedProxyCIDRs: cfg.Runtime.TrustedProxyCIDRs, StartedAt: time.Now().UTC(),
	})
	return handler.NewRouter(handler.RouterOptions{
		Logger: logger, Database: database, NodeInfo: nodeInfo, Now: time.Now,
		AuthService: services.auth, SourceService: services.source, TimelineService: services.timeline,
		WeChatRSS:             services.weChatRSS,
		WeChatSources:         services.source,
		XConnector:            services.xConnector,
		RecommendationService: services.recommendation, ItemService: services.item, FeedViewService: services.feedView,
		AdminConfigService: adminConfigService, AgentApprovalService: services.agentApproval,
		SlackSettingsService:    services.slackSettings,
		WeChatSettingsService:   services.wechatSettings,
		KeenableSettingsService: services.keenableSettings,
		AgentSessionService:     services.agentSession, AgentTaskService: services.agentConversation,
		AgentUploadService: services.agentConversation,
		AgentEvalService:   services.agentSchedule, AgentLLMConfigService: services.agentLLMConfig,
		AgentProactiveService:     services.agentProactive,
		AgentEventWatchService:    services.agentEventWatch,
		MarketAlertService:        services.marketWatcher,
		InboundWebhookService:     services.inboundWebhook,
		AgentInternalToolsService: services.agentConversation,
		AgentInternalToolToken:    cfg.AgentInternalToolToken,
		ServiceName:               cfg.Observability.ServiceName,
		CORSAllowedOrigins:        cfg.Runtime.CORSAllowedOrigins,
	})
}
