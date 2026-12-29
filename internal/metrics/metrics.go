package metrics

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// Registry 是全局 Prometheus 指标注册表。
// 第一阶段使用默认注册表，后续可扩展为自定义注册表以支持多租户或测试隔离。
var Registry = prometheus.DefaultRegisterer

// Gatherer 是全局 Prometheus 指标采集器。
var Gatherer = prometheus.DefaultGatherer

// ==================== HTTP 请求指标 ====================

// HTTPRequestsTotal 记录 HTTP 请求总数，按方法、路径和状态码分类。
var HTTPRequestsTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_http_requests_total",
		Help: "HTTP 请求总数，按方法、路径和状态码分类",
	},
	[]string{"method", "path", "status"},
)

// HTTPRequestDuration 记录 HTTP 请求耗时分布（秒），按方法和路径分类。
// 使用直方图记录耗时分位数（p50、p90、p99）。
var HTTPRequestDuration = promauto.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "messagefeed_http_request_duration_seconds",
		Help:    "HTTP 请求耗时分布（秒），按方法和路径分类",
		Buckets: []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1.0, 2.5, 5.0, 10.0},
	},
	[]string{"method", "path"},
)

// HTTPRequestSize 记录 HTTP 请求体大小分布（字节），按方法和路径分类。
var HTTPRequestSize = promauto.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "messagefeed_http_request_size_bytes",
		Help:    "HTTP 请求体大小分布（字节），按方法和路径分类",
		Buckets: prometheus.ExponentialBuckets(100, 10, 8), // 100B 到 10MB
	},
	[]string{"method", "path"},
)

// HTTPResponseSize 记录 HTTP 响应体大小分布（字节），按方法和路径分类。
var HTTPResponseSize = promauto.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "messagefeed_http_response_size_bytes",
		Help:    "HTTP 响应体大小分布（字节），按方法和路径分类",
		Buckets: prometheus.ExponentialBuckets(100, 10, 8), // 100B 到 10MB
	},
	[]string{"method", "path"},
)

// ==================== 数据库指标 ====================

// DatabaseConnections 记录数据库连接池状态，按状态分类（open、in_use、idle）。
var DatabaseConnections = promauto.NewGaugeVec(
	prometheus.GaugeOpts{
		Name: "messagefeed_database_connections",
		Help: "数据库连接池状态，按状态分类（open、in_use、idle）",
	},
	[]string{"state"},
)

// DatabaseWaitCount 记录数据库连接池等待连接累计次数。
var DatabaseWaitCount = promauto.NewGauge(
	prometheus.GaugeOpts{
		Name: "messagefeed_database_wait_count",
		Help: "数据库连接池等待连接累计次数",
	},
)

// DatabaseWaitDurationSeconds 记录数据库连接池等待连接累计耗时。
var DatabaseWaitDurationSeconds = promauto.NewGauge(
	prometheus.GaugeOpts{
		Name: "messagefeed_database_wait_duration_seconds",
		Help: "数据库连接池等待连接累计耗时（秒）",
	},
)

// DatabaseQueriesTotal 记录数据库查询总数，按操作类型和表名分类。
var DatabaseQueriesTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_database_queries_total",
		Help: "数据库查询总数，按操作类型和表名分类",
	},
	[]string{"operation", "table"},
)

// DatabaseQueryDuration 记录数据库查询耗时分布（秒），按操作类型和表名分类。
var DatabaseQueryDuration = promauto.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "messagefeed_database_query_duration_seconds",
		Help:    "数据库查询耗时分布（秒），按操作类型和表名分类",
		Buckets: []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1.0, 2.5, 5.0},
	},
	[]string{"operation", "table"},
)

// TaskQueueDepth 记录待处理任务数量。
var TaskQueueDepth = promauto.NewGaugeVec(
	prometheus.GaugeOpts{
		Name: "messagefeed_task_queue_depth",
		Help: "任务队列当前待处理深度，按队列分类",
	},
	[]string{"queue"},
)

// TaskQueueOldestAgeSeconds 记录队列中最老待处理任务年龄。
var TaskQueueOldestAgeSeconds = promauto.NewGaugeVec(
	prometheus.GaugeOpts{
		Name: "messagefeed_task_queue_oldest_age_seconds",
		Help: "任务队列中最老待处理任务年龄（秒），按队列分类",
	},
	[]string{"queue"},
)

// TaskQueueClaimDuration 记录任务领取事务耗时。
var TaskQueueClaimDuration = promauto.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "messagefeed_task_queue_claim_duration_seconds",
		Help:    "任务队列领取事务耗时分布，按队列分类",
		Buckets: []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1.0, 2.5, 5.0},
	},
	[]string{"queue"},
)

// TaskQueueRetriesTotal 记录任务重新入队次数。
var TaskQueueRetriesTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_task_queue_retries_total",
		Help: "任务重新入队总数，按队列分类",
	},
	[]string{"queue"},
)

// TaskQueueLeaseRecoveriesTotal 记录租约过期回收次数。
var TaskQueueLeaseRecoveriesTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_task_queue_lease_recoveries_total",
		Help: "任务租约过期回收总数，按队列分类",
	},
	[]string{"queue"},
)

// TaskQueueDeadLettersTotal 记录达到最大尝试次数后进入失败终态的任务数。
var TaskQueueDeadLettersTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_task_queue_dead_letters_total",
		Help: "任务进入失败终态总数，按队列分类",
	},
	[]string{"queue"},
)

// ObserveTaskQueueState 写入统一的队列深度与最老任务年龄指标。
func ObserveTaskQueueState(queue string, depth int64, oldest *time.Time, now time.Time) {
	TaskQueueDepth.WithLabelValues(queue).Set(float64(depth))
	oldestAge := 0.0
	if oldest != nil && !oldest.IsZero() {
		oldestAge = now.UTC().Sub(oldest.UTC()).Seconds()
		if oldestAge < 0 {
			oldestAge = 0
		}
	}
	TaskQueueOldestAgeSeconds.WithLabelValues(queue).Set(oldestAge)
}

// ==================== 应用级指标（预留，后续阶段填充）====================

// FeedFetchesTotal 记录 RSS Feed 抓取总数，按来源和状态分类。
var FeedFetchesTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_feed_fetches_total",
		Help: "RSS Feed 抓取总数，按来源和状态分类",
	},
	[]string{"source", "status"},
)

// FeedFetchDuration 记录 RSS Feed 抓取耗时分布（秒）。
var FeedFetchDuration = promauto.NewHistogram(
	prometheus.HistogramOpts{
		Name:    "messagefeed_feed_fetch_duration_seconds",
		Help:    "RSS Feed 抓取耗时分布（秒）",
		Buckets: []float64{0.1, 0.5, 1.0, 2.0, 5.0, 10.0, 30.0, 60.0},
	},
)

// FeedFetchItemsTotal 记录抓取后解析出的条目总数，按来源和写入结果分类。
var FeedFetchItemsTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_feed_fetch_items_total",
		Help: "抓取后解析出的条目总数，按来源和写入结果分类",
	},
	[]string{"source", "result"},
)

// FeedFetchesByOriginTotal 记录按触发来源区分的订阅抓取次数。
var FeedFetchesByOriginTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_feed_fetches_by_origin_total",
		Help: "按触发来源（scheduler、manual、recommendation）与状态分类的订阅抓取次数",
	},
	[]string{"origin", "status"},
)

// SourcesSchedulableTotal 记录处于 active 且具备周期抓取间隔的订阅源数量。
var SourcesSchedulableTotal = promauto.NewGauge(
	prometheus.GaugeOpts{
		Name: "messagefeed_sources_schedulable_total",
		Help: "处于活跃状态且开启周期抓取（fetch_interval_seconds > 0）的订阅源数量",
	},
)

// SourcesMissingNextFetch 记录缺失 next_fetch_at 的可调度订阅源数量。
var SourcesMissingNextFetch = promauto.NewGauge(
	prometheus.GaugeOpts{
		Name: "messagefeed_sources_schedulable_missing_next_fetch",
		Help: "处于可调度状态但 next_fetch_at 为空的异常订阅源数量",
	},
)

// SourcesOverdueTotal 记录超过预期调度窗口仍未完成抓取的订阅源数量。
var SourcesOverdueTotal = promauto.NewGauge(
	prometheus.GaugeOpts{
		Name: "messagefeed_sources_overdue_total",
		Help: "超过预期调度窗口（next_fetch_at + grace <= now）的可调度订阅源数量",
	},
)

// SourceSyncLastSuccessTimestamp 记录最近一次订阅同步成功的 Unix 秒级时间戳。
var SourceSyncLastSuccessTimestamp = promauto.NewGauge(
	prometheus.GaugeOpts{
		Name: "messagefeed_source_sync_last_success_timestamp_seconds",
		Help: "最近一次订阅源同步成功的 Unix 时间戳（秒）",
	},
)

// ExternalHTTPRequestsTotal 记录外部 HTTP 调用次数。
var ExternalHTTPRequestsTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_external_http_requests_total",
		Help: "外部 HTTP 调用次数，按操作、主机和状态分类",
	},
	[]string{"operation", "host", "status"},
)

// ExternalHTTPRequestDuration 记录外部 HTTP 调用耗时。
var ExternalHTTPRequestDuration = promauto.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "messagefeed_external_http_request_duration_seconds",
		Help:    "外部 HTTP 调用耗时分布（秒）",
		Buckets: []float64{0.05, 0.1, 0.25, 0.5, 1.0, 2.5, 5.0, 10.0, 30.0},
	},
	[]string{"operation", "host"},
)

// NotificationsTotal 记录通知发送总数，按通道和状态分类。
var NotificationsTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_notifications_total",
		Help: "通知发送总数，按通道和状态分类",
	},
	[]string{"channel", "status"},
)

// NotificationDuration 记录通知发送耗时，按通道和状态分类。
var NotificationDuration = promauto.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "messagefeed_notification_duration_seconds",
		Help:    "通知发送耗时分布（秒），按通道和状态分类",
		Buckets: []float64{0.05, 0.1, 0.25, 0.5, 1.0, 2.5, 5.0, 10.0, 30.0},
	},
	[]string{"channel", "status"},
)

// AgentInboundMessagesTotal 记录 Agent 入站消息数，按 provider、消息类型和处理状态分类。
var AgentInboundMessagesTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_agent_inbound_messages_total",
		Help: "Agent 入站消息总数，按 provider、消息类型和处理状态分类",
	},
	[]string{"provider", "msg_type", "status"},
)

// AgentTurnsTotal 记录 Agent turn 处理结果数，按 provider 和状态分类。
var AgentTurnsTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_agent_turns_total",
		Help: "Agent turn 处理总数，按 provider 和状态分类",
	},
	[]string{"provider", "status"},
)

// AgentTurnDuration 记录 Agent turn 总耗时。
var AgentTurnDuration = promauto.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "messagefeed_agent_turn_duration_seconds",
		Help:    "Agent turn 总耗时分布（秒），按 provider 和状态分类",
		Buckets: []float64{0.1, 0.25, 0.5, 1.0, 2.5, 5.0, 10.0, 20.0, 30.0, 60.0},
	},
	[]string{"provider", "status"},
)

// AgentReplyChunksTotal 记录 Agent 回复发送分片数。
var AgentReplyChunksTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_agent_reply_chunks_total",
		Help: "Agent 回复发送分片总数，按 provider 和状态分类",
	},
	[]string{"provider", "status"},
)

// AgentReplyBytes 记录 Agent 回复内容大小。
var AgentReplyBytes = promauto.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "messagefeed_agent_reply_bytes",
		Help:    "Agent 回复内容字节数分布，按 provider 和状态分类",
		Buckets: []float64{100, 250, 500, 1000, 1500, 2048, 4096, 8192, 16384},
	},
	[]string{"provider", "status"},
)

var AgentStreamWriteFailuresTotal = promauto.NewCounter(prometheus.CounterOpts{
	Name: "messagefeed_agent_stream_write_failures_total",
	Help: "Agent stream batch persistence failures.",
})

var AgentLLMTraceWriteFailuresTotal = promauto.NewCounterVec(prometheus.CounterOpts{
	Name: "messagefeed_agent_llm_trace_write_failures_total",
	Help: "Agent model telemetry write failures by operation.",
}, []string{"operation"})

// AgentTraceEventsTotal 记录 Agent 内部 waterfall 事件数。
var AgentTraceEventsTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_agent_trace_events_total",
		Help: "Agent 内部 waterfall 事件总数，按事件类型和状态分类",
	},
	[]string{"event_kind", "status"},
)

// AgentTraceEventDuration 记录 Agent 内部 waterfall 事件耗时。
var AgentTraceEventDuration = promauto.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "messagefeed_agent_trace_event_duration_seconds",
		Help:    "Agent 内部 waterfall 事件耗时分布（秒），按事件类型和状态分类",
		Buckets: []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1.0, 2.5, 5.0, 10.0, 30.0, 60.0, 120.0},
	},
	[]string{"event_kind", "status"},
)

// AgentPlannerRequestsTotal 记录主 Agent planner 结果。
var AgentPlannerRequestsTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_agent_planner_requests_total",
		Help: "主 Agent planner 请求总数，按状态、历史召回需求和审批需求分类",
	},
	[]string{"status", "needs_history_recall", "needs_approval"},
)

// AgentTaskRoutesTotal 记录主 Agent 任务分级结果。
var AgentTaskRoutesTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_agent_task_routes_total",
		Help: "主 Agent 任务分级总数，按任务类型、状态和预估延迟分类",
	},
	[]string{"task_type", "status", "latency_class"},
)

// AgentTaskRouteDuration 记录主 Agent 任务分级耗时。
var AgentTaskRouteDuration = promauto.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "messagefeed_agent_task_route_duration_seconds",
		Help:    "主 Agent 任务分级耗时分布（秒），按任务类型、状态和预估延迟分类",
		Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1.0, 2.5, 5.0, 10.0},
	},
	[]string{"task_type", "status", "latency_class"},
)

// AgentSubagentDispatchesTotal 记录子 Agent 下发结果。
var AgentSubagentDispatchesTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_agent_subagent_dispatches_total",
		Help: "子 Agent 下发总数，按 capability 和状态分类",
	},
	[]string{"capability", "status"},
)

// AgentToolExecutionsTotal 记录 Agent 工具执行结果。
var AgentToolExecutionsTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_agent_tool_executions_total",
		Help: "Agent 工具执行总数，按 capability、工具和状态分类",
	},
	[]string{"capability", "tool", "status"},
)

// AgentToolExecutionDuration 记录 Agent 工具执行耗时。
var AgentToolExecutionDuration = promauto.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "messagefeed_agent_tool_execution_duration_seconds",
		Help:    "Agent 工具执行耗时分布（秒），按 capability、工具和状态分类",
		Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1.0, 2.5, 5.0, 10.0, 30.0, 60.0},
	},
	[]string{"capability", "tool", "status"},
)

// AgentApprovalsTotal 记录审批与治理决策结果。
var AgentApprovalsTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_agent_approvals_total",
		Help: "Agent 审批与治理决策总数，按决策和风险级别分类",
	},
	[]string{"decision", "risk_level"},
)

// AgentRecallRequestsTotal 记录 Agent 历史召回请求结果。
var AgentRecallRequestsTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_agent_recall_requests_total",
		Help: "Agent 历史召回请求总数，按模式、状态和降级原因分类",
	},
	[]string{"mode", "status", "fallback_reason"},
)

// AgentRecallDuration 记录 Agent 历史召回分段耗时。
var AgentRecallDuration = promauto.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "messagefeed_agent_recall_duration_seconds",
		Help:    "Agent 历史召回分段耗时分布（秒），按模式、阶段和状态分类",
		Buckets: []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1.0, 2.5, 5.0, 10.0, 30.0},
	},
	[]string{"mode", "stage", "status"},
)

// AgentRecallHits 记录 Agent 历史召回命中数。
var AgentRecallHits = promauto.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "messagefeed_agent_recall_hits",
		Help:    "Agent 历史召回命中数分布，按模式和来源分类",
		Buckets: []float64{0, 1, 2, 3, 5, 8, 13, 21, 34},
	},
	[]string{"mode", "source"},
)

// AgentMemoryTopicsTotal 记录 Agent memory topic 创建与关闭。
var AgentMemoryTopicsTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_agent_memory_topics_total",
		Help: "Agent memory topic 事件总数，按状态和原因分类",
	},
	[]string{"status", "reason"},
)

// AgentMemoryChunksTotal 记录 Agent memory chunk 形成结果。
var AgentMemoryChunksTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_agent_memory_chunks_total",
		Help: "Agent memory chunk 事件总数，按记忆类型、原因和状态分类",
	},
	[]string{"memory_kind", "reason", "status"},
)

// AgentEmbeddingRequestsTotal 记录 Agent embedding 请求结果。
var AgentEmbeddingRequestsTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_agent_embedding_requests_total",
		Help: "Agent embedding 请求总数，按 provider、模型、操作和状态分类",
	},
	[]string{"provider", "model", "operation", "status"},
)

// AgentEmbeddingDuration 记录 Agent embedding 请求耗时。
var AgentEmbeddingDuration = promauto.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "messagefeed_agent_embedding_duration_seconds",
		Help:    "Agent embedding 请求耗时分布（秒），按 provider、模型、操作和状态分类",
		Buckets: []float64{0.05, 0.1, 0.25, 0.5, 1.0, 2.5, 5.0, 10.0, 30.0, 60.0},
	},
	[]string{"provider", "model", "operation", "status"},
)

// AgentEmbeddingBatchSize 记录 Agent embedding 批大小。
var AgentEmbeddingBatchSize = promauto.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "messagefeed_agent_embedding_batch_size",
		Help:    "Agent embedding 批大小分布，按 provider、模型和操作分类",
		Buckets: []float64{1, 2, 4, 8, 16, 32, 64, 128},
	},
	[]string{"provider", "model", "operation"},
)

// AgentEmbeddingInputChars 记录 Agent embedding 输入字符数。
var AgentEmbeddingInputChars = promauto.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "messagefeed_agent_embedding_input_chars",
		Help:    "Agent embedding 输入字符数分布，按 provider、模型和操作分类",
		Buckets: []float64{32, 128, 512, 1024, 2048, 4096, 8192, 16384, 32768},
	},
	[]string{"provider", "model", "operation"},
)

// AgentEmbeddingJobsTotal 记录 embedding job 处理结果。
var AgentEmbeddingJobsTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_agent_embedding_jobs_total",
		Help: "Agent embedding job 处理总数，按状态和原因分类",
	},
	[]string{"status", "reason"},
)

// AgentEmbeddingJobDuration 记录 embedding job 处理耗时。
var AgentEmbeddingJobDuration = promauto.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "messagefeed_agent_embedding_job_duration_seconds",
		Help:    "Agent embedding job 处理耗时分布（秒），按状态分类",
		Buckets: []float64{0.05, 0.1, 0.25, 0.5, 1.0, 2.5, 5.0, 10.0, 30.0, 60.0, 180.0},
	},
	[]string{"status"},
)

// AgentEmbeddingQueueDepth 记录 embedding job 队列深度。
var AgentEmbeddingQueueDepth = promauto.NewGaugeVec(
	prometheus.GaugeOpts{
		Name: "messagefeed_agent_embedding_queue_depth",
		Help: "Agent embedding job 队列深度，按状态分类",
	},
	[]string{"status"},
)

// AgentEmbeddingCoverageRatio 记录 fact/chunk embedding 覆盖率。
var AgentEmbeddingCoverageRatio = promauto.NewGaugeVec(
	prometheus.GaugeOpts{
		Name: "messagefeed_agent_embedding_coverage_ratio",
		Help: "Agent fact/chunk embedding 覆盖率，按 fact_type 和模型分类",
	},
	[]string{"fact_type", "embedding_model"},
)

// AgentMemoryStaleEmbeddings 记录 content hash 已变化的 stale embedding 数量。
var AgentMemoryStaleEmbeddings = promauto.NewGaugeVec(
	prometheus.GaugeOpts{
		Name: "messagefeed_agent_memory_stale_embeddings",
		Help: "Agent stale embedding 数量，按 fact_type 和模型分类",
	},
	[]string{"fact_type", "embedding_model"},
)

// LLMRequestsTotal 记录大模型请求总数，按模型、操作和状态分类。
var LLMRequestsTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_llm_requests_total",
		Help: "大模型请求总数，按模型、操作和状态分类",
	},
	[]string{"provider", "model", "operation", "status"},
)

// LLMRequestDuration 记录大模型请求耗时分布（秒），按模型、操作和状态分类。
var LLMRequestDuration = promauto.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "messagefeed_llm_request_duration_seconds",
		Help:    "大模型请求耗时分布（秒），按模型、操作和状态分类",
		Buckets: []float64{0.5, 1.0, 2.0, 5.0, 10.0, 20.0, 30.0, 60.0, 120.0},
	},
	[]string{"provider", "model", "operation", "status"},
)

// LLMTokensTotal 记录大模型 token 消耗总数，按模型和类型（input、output）分类。
var LLMTokensTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_llm_tokens_total",
		Help: "大模型 token 消耗总数，按模型和类型（input、output）分类",
	},
	[]string{"provider", "model", "token_type"},
)

// SearchRequestsTotal 记录联网搜索请求次数，按引擎与状态（ok、soft_block、http_error、empty）分类。
var SearchRequestsTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_search_requests_total",
		Help: "联网搜索请求总数，按引擎和状态分类",
	},
	[]string{"engine", "status"},
)

// SearchFallbackTotal 记录搜索引擎回退次数，按来源引擎、目标引擎与原因分类。
var SearchFallbackTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_search_fallback_total",
		Help: "搜索引擎回退总数，按来源、目标与原因分类",
	},
	[]string{"from", "to", "reason"},
)

// SearchValidResultsCount 记录各引擎经清洗和时效过滤后的有效结果条数分布。
var SearchValidResultsCount = promauto.NewHistogramVec(
	prometheus.HistogramOpts{
		Name:    "messagefeed_search_valid_results_count",
		Help:    "各搜索引擎清洗与时效过滤后的有效结果数量分布",
		Buckets: []float64{0, 1, 2, 3, 5, 8, 12, 20},
	},
	[]string{"engine"},
)

// SearchCacheHitsTotal 记录搜索结果缓存命中与未命中次数，按提供方与层级（fresh、stale、miss）分类。
var SearchCacheHitsTotal = promauto.NewCounterVec(
	prometheus.CounterOpts{
		Name: "messagefeed_search_cache_hits_total",
		Help: "搜索结果缓存访问总数，按提供方和层级分类",
	},
	[]string{"provider", "layer"},
)
