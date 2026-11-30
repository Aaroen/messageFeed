package bootstrap

import (
	"fmt"
	"log/slog"
	"messagefeed/internal/agent"
	slackchannel "messagefeed/internal/channel/slack"
	"messagefeed/internal/channel/wechatwork"
	"messagefeed/internal/config"
	"messagefeed/internal/fetcher"
	"messagefeed/internal/handler"
	"messagefeed/internal/llm"
	"messagefeed/internal/notifier"
	"messagefeed/internal/repository"
	appRuntime "messagefeed/internal/runtime"
	"messagefeed/internal/service"
	"net/http"
	"time"

	"gorm.io/gorm"
)

type dependencies struct {
	router  http.Handler
	workers workerSet
}

func buildDependencies(cfg config.Config, plan RolePlan, database *gorm.DB, logger *slog.Logger) (dependencies, error) {
	var result dependencies

	var callback *wechatwork.AppCallbackCodec
	var sender *notifier.WeChatWorkAppClient
	if (plan.API || plan.NotificationWorker || plan.AgentSchedulerWorker || plan.AgentWorker) && cfg.WeChatWork.Enabled() {
		var err error
		sender, err = notifier.NewWeChatWorkAppClient(notifier.WeChatWorkAppConfig{CorpID: cfg.WeChatWork.CorpID, AgentID: cfg.WeChatWork.AgentID, Secret: cfg.WeChatWork.Secret})
		if err != nil {
			return dependencies{}, fmt.Errorf("initialize wechat work sender: %w", err)
		}
		if plan.API {
			callback, err = wechatwork.NewAppCallbackCodec(wechatwork.AppCallbackConfig{CorpID: cfg.WeChatWork.CorpID, AgentID: cfg.WeChatWork.AgentID, CallbackToken: cfg.WeChatWork.CallbackToken, EncodingAESKey: cfg.WeChatWork.EncodingAESKey})
			if err != nil {
				return dependencies{}, fmt.Errorf("initialize wechat work callback: %w", err)
			}
		}
	}
	var slackClient *notifier.SlackClient
	if (plan.API || plan.NotificationWorker || plan.AgentSchedulerWorker || plan.AgentWorker) && cfg.Slack.Enabled() {
		var err error
		slackClient, err = notifier.NewSlackClient(notifier.SlackConfig{
			BotToken:   cfg.Slack.BotToken,
			AppToken:   cfg.Slack.AppToken,
			APIBaseURL: cfg.Slack.APIBaseURL,
		})
		if err != nil {
			return dependencies{}, fmt.Errorf("initialize slack client: %w", err)
		}
	}
	if plan.NotificationWorker && sender == nil && slackClient == nil {
		return dependencies{}, fmt.Errorf("notification worker requires WeChat Work or Slack sender configuration")
	}
	if plan.AgentWorker && sender == nil && cfg.WeChatWork.Enabled() {
		return dependencies{}, fmt.Errorf("agent worker requires WeChat Work sender configuration when WeChat Work is enabled")
	}

	var llmClient llm.Client
	if (plan.API || plan.AgentWorker) && cfg.LLM.Enabled() {
		baseURL := cfg.LLM.BaseURL
		if cfg.LLM.Provider == "openai" && baseURL == "" {
			baseURL = "https://api.openai.com/v1"
		}
		client, err := llm.NewOpenAICompatibleClient(llm.OpenAICompatibleConfig{Provider: cfg.LLM.Provider, BaseURL: baseURL, APIKey: cfg.LLM.APIKey, Model: cfg.LLM.Model})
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
		client, err := llm.NewOpenAICompatibleEmbeddingClient(llm.OpenAICompatibleEmbeddingConfig{Provider: cfg.Embedding.Provider, BaseURL: baseURL, APIKey: cfg.Embedding.APIKey, Model: cfg.Embedding.Model})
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
			adminConfigService := service.NewAdminConfigService(cfg, service.WithAdminConfigLLM(llmClient), service.WithAdminConfigWeChatWorkSender(sender), service.WithAdminConfigWeChatWorkCallbackConfigured(callback != nil))
			result.router = newRouter(cfg, logger, nil, callback, adminConfigService, apiServices{})
		}
		return result, nil
	}
	weChatRSS, err := service.NewWeChatRSS(cfg.WeChatRSSBindings)
	if err != nil {
		return dependencies{}, err
	}
	xConnector, err := service.NewXConnector(cfg.XBrowserBindings)
	if err != nil {
		return dependencies{}, err
	}
	feedFetcher := fetcher.NewClient()
	sourceFetcher := service.WithXSourceFetcher(service.WithWeChatSourceFetcher(feedFetcher, weChatRSS), xConnector)

	// 各 worker 角色只构造自己消费的仓储；仓储无状态，多角色进程（APP_ROLE=all）重复构造无害。
	if plan.SourceWorker {
		result.workers.source = service.NewSourceSyncService(
			repository.NewSourceRepository(database),
			repository.NewItemRepository(database),
			sourceFetcher,
			repository.NewSourceFetchJobRepository(database),
			repository.NewItemEventRepository(database),
			service.WithSourceSyncTaskLocker(repository.NewTaskLockRepository(database)),
		)
	}
	if plan.NotificationWorker && (sender != nil || slackClient != nil) {
		var notifOpts []service.NotificationWorkerServiceOption
		if slackClient != nil {
			notifOpts = append(notifOpts,
				service.WithNotificationWorkerSlackSender(slackClient),
				service.WithNotificationWorkerSlackDefaultChannel(cfg.Slack.DefaultChannelID),
			)
		}
		result.workers.notification = service.NewNotificationWorkerService(repository.NewNotificationRepository(database), sender, notifOpts...)
	}
	if plan.AgentSchedulerWorker {
		result.workers.agentScheduler = service.NewAgentScheduledTaskWorkerService(repository.NewAgentRepository(database))
		result.workers.agentScheduler.SetReportSender(sender)
		if slackClient != nil {
			result.workers.agentScheduler.SetSlackReportSender(slackClient, cfg.Slack.DefaultChannelID)
		}
	}
	if plan.EmbeddingWorker && embeddingClient != nil {
		result.workers.embedding = service.NewAgentEmbeddingWorkerService(repository.NewAgentRepository(database), embeddingClient, cfg.Embedding.Model, time.Now)
	}
	if plan.ItemEventWorker {
		alertRuleService := service.NewAlertRuleService(repository.NewAlertRuleRepository(database), repository.NewAlertCandidateRepository(database))
		result.workers.itemEvent = service.NewItemEventWorkerService(repository.NewItemEventRepository(database), alertRuleService)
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
	taskLockRepository := repository.NewTaskLockRepository(database)
	agentRepository := repository.NewAgentRepository(database)
	authRepository := repository.NewAuthRepository(database)

	sourceService := service.NewSourceService(sourceRepository,
		service.WithSourceCatalogRepository(sourceCatalogRepository),
		service.WithSourceImportJobRepository(sourceImportJobRepository),
		service.WithSourceFetchJobRepository(sourceFetchJobRepository),
		service.WithItemRepository(itemRepository),
		service.WithFeedFetcher(sourceFetcher),
		service.WithSourceCatalogCheckHTTPClient(fetcher.NewPublicHTTPClient(5*time.Second)),
	)

	var weChatWorkOAuth *service.WeChatWorkOAuthClient
	if cfg.WeChatWork.Enabled() {
		var err error
		weChatWorkOAuth, err = service.NewWeChatWorkOAuthClient(service.WeChatWorkOAuthConfig{CorpID: cfg.WeChatWork.CorpID, Secret: cfg.WeChatWork.Secret})
		if err != nil {
			return dependencies{}, fmt.Errorf("initialize wechat work oauth: %w", err)
		}
	}
	authService := service.NewAuthService(authRepository, cfg, service.WithAuthWeChatWorkOAuth(weChatWorkOAuth))
	timelineService := service.NewTimelineService(itemRepository)
	recommendationService := service.NewRecommendationService(sourceCatalogRepository, feedFetcher)
	recommendationService.SetLocalHistoryRepositories(sourceRepository, itemRepository)
	recommendationService.SetSnapshotRepository(repository.NewFeedRecommendationRepository(database))
	agentLLMConfigSecret := service.AgentLLMConfigSecretFromConfig(cfg)
	agentLLMConfigService := service.NewAgentLLMConfigService(agentRepository, service.WithAgentLLMConfigDefaultConfig(cfg.LLM), service.WithAgentLLMConfigSecret(agentLLMConfigSecret))
	agentLLMRuntime := service.NewAgentLLMRuntime(agentRepository,
		service.WithAgentLLMRuntimeDefaultClient(llmClient),
		service.WithAgentLLMRuntimeDefaultConfig(cfg.LLM),
		service.WithAgentLLMRuntimeSecret(agentLLMConfigSecret),
		service.WithAgentLLMRuntimeModelCatalog(agentLLMConfigService),
		service.WithAgentLLMRuntimeRunManager(agent.NewRunManager(agent.RunManagerOptions{Store: agentRepository})),
	)
	conversationOpts := []service.AgentConversationServiceOption{
		service.WithAgentConversationLLM(agentLLMRuntime),
		service.WithAgentConversationFirecrawl(cfg.FirecrawlAPIKey),
		service.WithAgentConversationSender(sender),
		service.WithAgentConversationExternalAccountResolver(authService),
		service.WithAgentConversationUserContextProvider(authService),
		service.WithAgentConversationRecentItemsProvider(timelineService),
		service.WithAgentConversationSourceProvider(sourceService),
		service.WithAgentConversationNotificationJobStore(notificationRepository),
		service.WithAgentConversationSessionTaskLocker(taskLockRepository),
		service.WithAgentConversationPublicBaseURL(cfg.Runtime.PublicBaseURL),
		service.WithAgentConversationEmbeddingClient(embeddingClient, cfg.Embedding.Model),
	}
	if slackClient != nil {
		conversationOpts = append(conversationOpts,
			service.WithAgentConversationSlackSender(slackClient),
			service.WithAgentConversationSlackAllowedUsers(cfg.Slack.AllowedUserIDs),
		)
	}
	if plan.API {
		conversationOpts = append(conversationOpts, service.WithAgentConversationPersistentQueue(true))
	}
	agentConversationService := service.NewAgentConversationService(agentRepository, conversationOpts...)
	if plan.AgentWorker {
		result.workers.agent = agentConversationService
		if slackClient != nil && cfg.Slack.SocketModeEnabled() {
			result.workers.slackSocket = slackchannel.NewSocketModeRunner(
				slackClient,
				agentConversationService.ReceiveSlackEvent,
				slackchannel.WithSocketModeLogger(logger),
			)
		}
	}
	if !plan.API {
		return result, nil
	}
	services := apiServices{
		auth: authService, source: sourceService, timeline: timelineService,
		weChatRSS:         weChatRSS,
		xConnector:        xConnector,
		recommendation:    recommendationService,
		item:              service.NewItemService(repository.NewUserItemStateRepository(database)),
		feedView:          service.NewFeedViewService(repository.NewFeedViewPreferenceRepository(database)),
		agentConversation: agentConversationService,
		agentApproval:     service.NewAgentApprovalService(repository.NewAgentApprovalRepository(database)),
		agentSession:      service.NewAgentSessionService(agentRepository, service.WithAgentSessionEmbeddingClient(embeddingClient, cfg.Embedding.Model)),
		agentSchedule:     service.NewAgentScheduleEvalService(agentRepository),
		agentLLMConfig:    agentLLMConfigService,
	}
	adminConfigService := service.NewAdminConfigService(cfg,
		service.WithAdminConfigDatabase(database), service.WithAdminConfigLLM(llmClient),
		service.WithAdminConfigWeChatWorkSender(sender), service.WithAdminConfigWeChatWorkCallbackConfigured(callback != nil),
	)
	result.router = newRouter(cfg, logger, database, callback, adminConfigService, services)
	return result, nil
}

type apiServices struct {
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
	agentLLMConfig    *service.AgentLLMConfigService
}

func newRouter(cfg config.Config, logger *slog.Logger, database *gorm.DB, callback *wechatwork.AppCallbackCodec, adminConfigService *service.AdminConfigService, services apiServices) http.Handler {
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
		WeChatWorkAppCallback: callback, WeChatWorkReceiver: services.agentConversation,
		AdminConfigService: adminConfigService, AgentApprovalService: services.agentApproval,
		AgentSessionService: services.agentSession, AgentTaskService: services.agentConversation,
		AgentEvalService: services.agentSchedule, AgentLLMConfigService: services.agentLLMConfig,
		ServiceName: cfg.Observability.ServiceName,
	})
}
