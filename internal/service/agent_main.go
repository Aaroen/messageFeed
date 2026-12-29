package service

import (
	"context"
	"messagefeed/internal/agent"
	"messagefeed/internal/domain"
	"messagefeed/internal/llm"
	"messagefeed/internal/market"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	agentReplyMaxTokens = 0
	// defaultAgentProcessTimeout 是单轮后台执行上限。
	// 真实模型规划、联网搜索和工具收敛可能超过几十秒，因此生产默认给到 10 分钟。
	defaultAgentProcessTimeout = 10 * time.Minute
	// defaultAgentNotificationTimeout 只约束企业微信发送动作。
	// 通知超时必须独立于执行超时，避免主流程超时后连失败消息也发不出去。
	defaultAgentNotificationTimeout = 15 * time.Second
	// defaultAgentProgressNotifyInterval 是异步长任务面向企微用户的低频进度心跳。
	// 间隔保持分钟级，避免把内部 trace 噪声转化为用户侧打扰。
	defaultAgentProgressNotifyInterval = 2 * time.Minute
	// defaultAgentMemoryCaptureTimeout 只约束后台长期记忆候选捕获。
	// 该流程会调用真实模型分类，不能阻塞企业微信回调确认。
	defaultAgentMemoryCaptureTimeout = 2 * time.Minute
	// defaultAgentStopWaitTimeout 是用户主动停止后等待 goroutine 退出的确认窗口。
	// 超过该时间仍未退出时，不把计划标记为已停止，避免掩盖无法取消的后台执行。
	defaultAgentStopWaitTimeout = 5 * time.Second
)

type AgentConversationService struct {
	repository                  AgentConversationRepository
	llmClient                   AgentConversationLLM
	embeddingClient             llm.EmbeddingClient
	embeddingModel              string
	marketService               *market.Service
	sender                      AgentConversationSender
	slackSender                 AgentSlackSender
	wechatILinkSender           AgentWeChatILinkSender
	deliveryRouter              *ProactiveDeliveryRouter
	wechatBurstMu               sync.Mutex
	wechatPending               map[string]*wechatPendingConversation
	wechatSuperseded            map[int64]bool
	slackDefaultChannel         string
	slackChannelResolver        func(ctx context.Context, userID int64) (string, error)
	slackAllowedUsers           map[string]struct{}
	webhookHTTPClient           *http.Client
	resolver                    AgentExternalAccountResolver
	userCtx                     AgentUserContextProvider
	recentItems                 AgentRecentItemsProvider
	sourceProvider              AgentSourceProvider
	sourceManager               AgentSourceManager
	uploadDir                   string
	chartFontPath               string
	sourceRefreshMu             sync.Mutex
	sourceRefreshAt             map[string]time.Time
	notificationJobs            AgentNotificationJobStore
	scheduledTasks              AgentScheduleEvalRepository
	sessionTaskLocker           AgentSessionTaskLocker
	webFetcher                  agentWebFetcher
	keenableService             AgentKeenableToolService
	firecrawl                   *firecrawlMCP
	searXNG                     *searxngSearchProvider
	tavily                      *tavilySearchProvider
	jinaReaderEnabled           bool
	webSearchBingHTMLEnabled    bool
	webSearchBingNewsRSSEnabled bool
	searchCache                 SearchCacheStore
	directReAct                 bool
	agentEngine                 string
	piClient                    *AgentPiClient
	llmRuntime                  *AgentLLMRuntime
	proactiveService            AgentProactiveRuleManager
	eventWatchService           AgentEventWatchToolManager
	marketAlertService          AgentMarketAlertManager
	xConnector                  *XConnector
	contextBuilder              *agent.DefaultContextBuilder
	turnRunner                  *agent.TurnRunner
	runManager                  *agent.RunManager
	planner                     *agent.Planner
	capabilityRegistry          *agent.CapabilityRegistry
	policyEngine                *agent.PolicyEngine
	now                         func() time.Time
	ownerChecker                func(ctx context.Context, userID int64) (bool, error)
	publicBaseURL               string
	processInline               bool
	persistentQueue             bool
	workerID                    string
	processTimeout              time.Duration
	notificationTimeout         time.Duration
	progressNotifyInterval      time.Duration
	proactiveNotifyMu           sync.Mutex
	proactiveNotify             map[int64]proactiveNotificationRecord
	proactiveChannel            map[int64]string
	lockMu                      sync.Mutex
	sessionLocks                map[int64]*sync.Mutex
	activeProcessMu             sync.Mutex
	activeByTurnID              map[int64]*agentActiveProcess
	activeByPlanID              map[int64]*agentActiveProcess
	derivedParentByTurnID       map[int64]domain.AgentPlan
	activeInteractiveTurns      atomic.Int32
	maintenanceMu               sync.Mutex
	lastDailyMaintenanceDate    string
	lastMemoryConsolidate       map[int64]time.Time
}

type AgentConversationServiceOption func(*AgentConversationService)

func WithAgentConversationSearXNG(baseURL string, timeout ...time.Duration) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		if trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/"); trimmed != "" {
			service.searXNG = newSearXNGSearchProvider(trimmed, timeout...)
		}
	}
}

func WithAgentConversationWebSearchBingHTML(enabled bool) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.webSearchBingHTMLEnabled = enabled
	}
}

func WithAgentConversationWebSearchBingNewsRSS(enabled bool) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.webSearchBingNewsRSSEnabled = enabled
	}
}

func WithAgentConversationSearchCache(cache SearchCacheStore) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		if cache != nil {
			service.searchCache = cache
		}
	}
}

func WithAgentConversationTavily(apiKey string) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		if trimmed := strings.TrimSpace(apiKey); trimmed != "" {
			service.tavily = newTavilySearchProvider(trimmed)
		}
	}
}

func WithAgentConversationJinaReader(enabled bool) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.jinaReaderEnabled = enabled
	}
}

func WithAgentConversationDirectReAct(enabled bool) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.directReAct = enabled
	}
}

func WithAgentConversationPiEngine(engine string, client *AgentPiClient, llmRuntime *AgentLLMRuntime) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.agentEngine = strings.TrimSpace(engine)
		service.piClient = client
		service.llmRuntime = llmRuntime
	}
}

func WithAgentConversationProactiveService(proactive AgentProactiveRuleManager) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.proactiveService = proactive
	}
}

func WithAgentConversationLLM(client AgentConversationLLM) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.llmClient = client
	}
}

func WithAgentConversationEmbeddingClient(client llm.EmbeddingClient, model string) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.embeddingClient = client
		service.embeddingModel = strings.TrimSpace(model)
	}
}

func WithAgentConversationSender(sender AgentConversationSender) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.sender = sender
	}
}

func WithAgentConversationExternalAccountResolver(resolver AgentExternalAccountResolver) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.resolver = resolver
	}
}

func WithAgentConversationUserContextProvider(provider AgentUserContextProvider) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.userCtx = provider
	}
}

func WithAgentConversationRecentItemsProvider(provider AgentRecentItemsProvider) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.recentItems = provider
	}
}

func WithAgentConversationSourceProvider(provider AgentSourceProvider) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.sourceProvider = provider
	}
}

func WithAgentConversationSourceManager(manager AgentSourceManager) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.sourceManager = manager
	}
}

func WithAgentConversationUploadDir(dir string) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.uploadDir = strings.TrimSpace(dir)
	}
}

func WithAgentConversationWeChatILinkSender(sender AgentWeChatILinkSender) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.wechatILinkSender = sender
	}
}

func WithAgentConversationDeliveryRouter(router *ProactiveDeliveryRouter) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.deliveryRouter = router
	}
}

func WithAgentConversationMarketService(svc *market.Service) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.marketService = svc
	}
}

func WithAgentConversationMarketAlertService(manager AgentMarketAlertManager) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.marketAlertService = manager
	}
}

func WithAgentConversationNotificationJobStore(store AgentNotificationJobStore) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.notificationJobs = store
	}
}

func WithAgentConversationScheduledTaskStore(store AgentScheduleEvalRepository) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.scheduledTasks = store
	}
}

func WithAgentConversationSessionTaskLocker(locker AgentSessionTaskLocker) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.sessionTaskLocker = locker
	}
}

func WithAgentConversationWebFetcher(fetcher func(context.Context, string) ([]byte, string, int, string, error)) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.webFetcher = agentWebFetcher(fetcher)
	}
}

func WithAgentConversationXConnector(connector *XConnector) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.xConnector = connector
	}
}

func WithAgentConversationInlineProcessing(enabled bool) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.processInline = enabled
	}
}

func WithAgentConversationPersistentQueue(enabled bool) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.persistentQueue = enabled
	}
}

func WithAgentConversationWorkerID(workerID string) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.workerID = strings.TrimSpace(workerID)
	}
}

func WithAgentConversationProcessTimeout(timeout time.Duration) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		if timeout > 0 {
			service.processTimeout = timeout
		}
	}
}

func WithAgentConversationNotificationTimeout(timeout time.Duration) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		if timeout > 0 {
			service.notificationTimeout = timeout
		}
	}
}

func WithAgentConversationProgressNotifyInterval(interval time.Duration) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		if interval > 0 {
			service.progressNotifyInterval = interval
		}
	}
}

func WithAgentConversationNow(now func() time.Time) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		if now != nil {
			service.now = now
		}
	}
}

// WithAgentConversationOwnerChecker 注入 owner 身份判定，用于 MCP 配置写入等仅 owner 可用的能力。
func WithAgentConversationOwnerChecker(checker func(ctx context.Context, userID int64) (bool, error)) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.ownerChecker = checker
	}
}

func WithAgentConversationPublicBaseURL(publicBaseURL string) AgentConversationServiceOption {
	return func(service *AgentConversationService) {
		service.publicBaseURL = strings.TrimRight(strings.TrimSpace(publicBaseURL), "/")
	}
}

func NewAgentConversationService(repository AgentConversationRepository, options ...AgentConversationServiceOption) *AgentConversationService {
	service := &AgentConversationService{
		repository:                  repository,
		capabilityRegistry:          agent.NewP0CapabilityRegistry(),
		policyEngine:                agent.NewPolicyEngine(),
		now:                         time.Now,
		processTimeout:              defaultAgentProcessTimeout,
		notificationTimeout:         defaultAgentNotificationTimeout,
		progressNotifyInterval:      defaultAgentProgressNotifyInterval,
		webSearchBingHTMLEnabled:    false,
		webSearchBingNewsRSSEnabled: true,
		searchCache:                 NewInMemorySearchCache(defaultSearchCacheMaxEntries),
		sessionLocks:                map[int64]*sync.Mutex{},
		activeByTurnID:              map[int64]*agentActiveProcess{},
		activeByPlanID:              map[int64]*agentActiveProcess{},
		derivedParentByTurnID:       map[int64]domain.AgentPlan{},
	}
	for _, option := range options {
		option(service)
	}
	if service.scheduledTasks == nil {
		if store, ok := any(repository).(AgentScheduleEvalRepository); ok {
			service.scheduledTasks = store
		}
	}
	service.runManager = agent.NewRunManager(agent.RunManagerOptions{Store: repository, Now: service.now})
	service.planner = agent.NewPlanner(agent.PlannerOptions{Registry: service.capabilityRegistry, Policy: service.policyEngine, Now: service.now})
	service.rebuildTurnRunner()
	return service
}

func (s *AgentConversationService) SetWorkerID(workerID string) {
	if s == nil {
		return
	}
	s.workerID = strings.TrimSpace(workerID)
	s.rebuildTurnRunner()
}

func (s *AgentConversationService) SetProactiveService(proactive AgentProactiveRuleManager) {
	if s == nil {
		return
	}
	s.proactiveService = proactive
}

func (s *AgentConversationService) SetEventWatchService(watch AgentEventWatchToolManager) {
	if s == nil {
		return
	}
	s.eventWatchService = watch
}

func (s *AgentConversationService) SetMarketAlertService(manager AgentMarketAlertManager) {
	if s == nil {
		return
	}
	s.marketAlertService = manager
}

func (s *AgentConversationService) rebuildTurnRunner() {
	if s == nil {
		return
	}
	s.contextBuilder = agent.NewDefaultContextBuilder(agent.DefaultContextBuilderOptions{
		Registry: s.capabilityRegistry,
		Policy:   s.policyEngine,
		UserContextProvider: agentUserContextBlockProvider{
			provider: s.userCtx,
			now:      s.now,
		},
		ConversationMemory: agentConversationMemoryProvider{
			repository:    s.repository,
			factRetriever: newAgentFactRetriever(s.repository, s.embeddingClient, s.embeddingModel, s.now),
			now:           s.now,
		},
		Executor: s.agentCapabilityExecutor(),
		Now:      s.now,
	})
	s.turnRunner = agent.NewTurnRunner(agent.TurnRunnerOptions{
		Store:          newAgentTurnStoreAdapter(s.repository, s.workerID),
		AuditLogger:    s,
		ContextBuilder: s.contextBuilder,
		ToolExecutor:   s.agentCapabilityExecutor(),
		ToolRegistry:   s.capabilityRegistry,
		ToolKeys:       s.configuredToolKeys(),
		LLMClient:      s.llmClient,
		Now:            s.now,
		SystemPrompt:   llm.MessageFeedAgentSystemPrompt,
		MaxTokens:      agentReplyMaxTokens,
		Temperature:    0.2,
	})
}

func (s *AgentConversationService) agentCapabilityExecutor() agentRunRecordingExecutor {
	return agentRunRecordingExecutor{
		base: agentP0CapabilityExecutor{
			repository:                  s.repository,
			recentItems:                 s.recentItems,
			sourceProvider:              s.sourceProvider,
			notificationJobs:            s.notificationJobs,
			scheduledTasks:              s.scheduledTasks,
			webFetcher:                  s.webFetcher,
			keenableTool:                s.executeKeenableCapability,
			firecrawl:                   s.firecrawl,
			searXNG:                     s.searXNG,
			tavily:                      s.tavily,
			jinaReaderEnabled:           s.jinaReaderEnabled,
			webSearchBingHTMLEnabled:    s.webSearchBingHTMLEnabled,
			webSearchBingNewsRSSEnabled: s.webSearchBingNewsRSSEnabled,
			searchCache:                 s.searchCache,
			xConnector:                  s.xConnector,
			xApprovalURL:                s.agentApprovalURL,
			factRetriever:               newAgentFactRetriever(s.repository, s.embeddingClient, s.embeddingModel, s.now),
			now:                         s.now,
		},
		runManager: s.runManager,
		now:        s.now,
	}
}

func (s *AgentConversationService) configuredToolKeys() []string {
	keys := []string{"feed.query_recent_items", "source.query_latest_items", "conversation.query_history", "memory.fact_recall", "agent.schedule_task", "agent.schedule_message", "keenable.search", "keenable.fetch", "web.search", "web.fetch_page", "web.extract_page", "repo.search", "repo.inspect_remote", "content.summarize_text"}
	if s != nil && s.xConnector.hasBridge() {
		keys = append(keys, "x.follow_user", "x.unfollow_user")
	}
	return keys
}
