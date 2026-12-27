package bootstrap

import (
	"context"
	"fmt"
	"log/slog"
	"messagefeed/internal/config"
	"messagefeed/internal/db"
	"messagefeed/internal/domain"
	"messagefeed/internal/metrics"
	"messagefeed/internal/observability"
	"messagefeed/internal/service"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"
	"gorm.io/gorm"
)

type workerSet struct {
	source               *service.SourceSyncService
	keenableEnrichment   *service.KeenableEnrichmentService
	keenableDiscovery    *service.KeenableDiscoveryService
	edgeSnapshot         *service.EdgeSnapshotPublisher
	edgeSnapshotInterval time.Duration
	notification         *service.NotificationWorkerService
	agentScheduler       *service.AgentScheduledTaskWorkerService
	agentProactive       *service.AgentProactiveService
	agentEventWatch      *service.AgentEventWatchService
	marketWatcher        *service.MarketWatcherService
	embedding            *service.AgentEmbeddingWorkerService
	itemEvent            *service.ItemEventWorkerService
	agent                *service.AgentConversationService
	slackSocket          *service.SlackSettingsService
	wechatPoll           *service.WeChatSettingsService
}

func (workers workerSet) validate(role config.AppRole, plan RolePlan) error {
	if plan.SourceWorker && workers.source == nil && role != config.AppRoleAll {
		return fmt.Errorf("source worker dependencies are not configured")
	}
	if plan.NotificationWorker && workers.notification == nil && role != config.AppRoleAll {
		return fmt.Errorf("notification worker dependencies are not configured")
	}
	if plan.AgentSchedulerWorker && workers.agentScheduler == nil && role != config.AppRoleAll {
		return fmt.Errorf("agent scheduler worker dependencies are not configured")
	}
	if plan.EmbeddingWorker && workers.embedding == nil && role != config.AppRoleAll {
		return fmt.Errorf("embedding worker dependencies are not configured")
	}
	if plan.ItemEventWorker && workers.itemEvent == nil && role != config.AppRoleAll {
		return fmt.Errorf("item event worker dependencies are not configured")
	}
	if plan.AgentWorker && workers.agent == nil && role != config.AppRoleAll {
		return fmt.Errorf("agent worker dependencies are not configured")
	}
	if plan.AgentWorker && workers.marketWatcher == nil && role != config.AppRoleAll {
		return fmt.Errorf("market watcher worker dependencies are not configured")
	}
	return nil
}

func startWorkerLoops(ctx context.Context, logger *slog.Logger, nodeID string, plan RolePlan, pollCfg config.WorkerConfig, workers workerSet, waitGroup *sync.WaitGroup) {
	sourceInterval := positiveDurationOrDefault(pollCfg.SourcePollInterval, 2*time.Second)
	backgroundInterval := positiveDurationOrDefault(pollCfg.BackgroundPollInterval, 5*time.Second)
	agentInterval := positiveDurationOrDefault(pollCfg.AgentPollInterval, 2*time.Second)
	marketWatcherInterval := positiveDurationOrDefault(pollCfg.MarketWatcherInterval, 30*time.Second)

	start := func(role config.AppRole, run func()) {
		waitGroup.Add(1)
		observability.SafeGo(logger, "bootstrap.worker_loop."+string(role), func() {
			defer waitGroup.Done()
			logger.Info("worker loop starting", "worker_role", role)
			run()
			logger.Info("worker loop stopped", "worker_role", role)
		})
	}
	if plan.SourceWorker && workers.source != nil {
		start(config.AppRoleSourceWorker, func() {
			runSourceSyncWorker(ctx, logger, workerID(nodeID, config.AppRoleSourceWorker), workers.source, sourceInterval)
		})
		start(config.AppRoleSourceWorker, func() {
			runSourcePublicationVerifyWorker(ctx, logger, workers.source, 60*time.Second)
		})
	}
	if plan.SourceWorker && workers.keenableEnrichment != nil {
		start(config.AppRoleSourceWorker, func() {
			runKeenableEnrichmentWorker(ctx, logger, workers.keenableEnrichment, 3*time.Minute)
		})
	}
	if plan.SourceWorker && workers.keenableDiscovery != nil {
		start(config.AppRoleSourceWorker, func() {
			runKeenableDiscoveryWorker(ctx, logger, workers.keenableDiscovery, 5*time.Minute)
		})
	}
	if plan.SourceWorker && workers.edgeSnapshot != nil && workers.edgeSnapshot.Enabled() {
		start(config.AppRoleSourceWorker, func() {
			runEdgeSnapshotPublisher(ctx, logger, workers.edgeSnapshot, workers.edgeSnapshotInterval)
		})
	}
	if plan.NotificationWorker && workers.notification != nil {
		start(config.AppRoleNotificationWorker, func() {
			runNotificationWorker(ctx, logger, workerID(nodeID, config.AppRoleNotificationWorker), workers.notification, backgroundInterval)
		})
	}
	if plan.AgentSchedulerWorker && workers.agentScheduler != nil {
		start(config.AppRoleAgentSchedulerWorker, func() {
			runAgentScheduledTaskWorker(ctx, logger, workerID(nodeID, config.AppRoleAgentSchedulerWorker), workers.agentScheduler, backgroundInterval)
		})
	}
	if plan.AgentSchedulerWorker && workers.agentProactive != nil {
		start(config.AppRoleAgentSchedulerWorker, func() {
			runAgentProactiveWorker(ctx, logger, workers.agentProactive, 30*time.Second)
		})
	}
	if plan.EmbeddingWorker && workers.embedding != nil {
		start(config.AppRoleEmbeddingWorker, func() {
			runAgentEmbeddingWorker(ctx, logger, workerID(nodeID, config.AppRoleEmbeddingWorker), workers.embedding, backgroundInterval)
		})
	}
	if plan.ItemEventWorker && workers.itemEvent != nil {
		start(config.AppRoleItemEventWorker, func() {
			runItemEventWorker(ctx, logger, workerID(nodeID, config.AppRoleItemEventWorker), workers.itemEvent, backgroundInterval)
		})
	}
	if plan.AgentWorker && workers.agent != nil {
		start(config.AppRoleAgentWorker, func() {
			runAgentWorker(ctx, logger, workerID(nodeID, config.AppRoleAgentWorker), workers.agent, agentInterval)
		})
		for _, operation := range []string{"memory", "delivery"} {
			op := operation
			start(config.AppRoleAgentWorker, func() { runAgentTurnEffects(ctx, logger, workers.agent, op, agentInterval) })
		}
		start(config.AppRoleAgentWorker, func() {
			runAgentMaintenanceWorker(ctx, logger, workers.agent, 10*time.Minute)
		})
		if workers.agentEventWatch != nil {
			start(config.AppRoleAgentWorker, func() {
				runAgentEventWatchDeliveryWorker(ctx, logger, workers.agentEventWatch, 15*time.Second)
			})
			start(config.AppRoleAgentWorker, func() {
				runAgentEventWatchTriageWorker(ctx, logger, workers.agentEventWatch, 15*time.Second)
			})
			start(config.AppRoleAgentWorker, func() {
				runAgentEventWatchResearchWorker(ctx, logger, workers.agentEventWatch, 15*time.Second)
			})
		}
		if workers.marketWatcher != nil {
			start(config.AppRoleAgentWorker, func() {
				runMarketWatcherWorker(ctx, logger, workers.marketWatcher, marketWatcherInterval)
			})
		}
		if workers.slackSocket != nil {
			start(config.AppRoleAgentWorker, func() {
				workers.slackSocket.RunSocket(ctx, workers.agent.ReceiveSlackEvent, logger)
			})
		}
		if workers.wechatPoll != nil {
			start(config.AppRoleAgentWorker, func() {
				workers.wechatPoll.RunPoll(ctx, workers.agent.ReceiveWeChatEvent, logger)
			})
		}
	}
}

func positiveDurationOrDefault(value, fallback time.Duration) time.Duration {
	if value > 0 {
		return value
	}
	return fallback
}

func runAgentTurnEffects(ctx context.Context, logger *slog.Logger, worker *service.AgentConversationService, operation string, pollInterval time.Duration) {
	ticker := time.NewTicker(positiveDurationOrDefault(pollInterval, 2*time.Second))
	defer ticker.Stop()
	for {
		if err := worker.RunAgentTurnEffectOnce(ctx, operation); err != nil && ctx.Err() == nil {
			logger.Warn("后台 Agent 任务执行失败", "operation", operation, "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func runAgentEventWatchDeliveryWorker(ctx context.Context, logger *slog.Logger, workerService *service.AgentEventWatchService, interval time.Duration) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(10 * time.Second):
	}
	ticker := time.NewTicker(positiveDurationOrDefault(interval, 15*time.Second))
	defer ticker.Stop()
	for {
		runCtx, cancel := context.WithTimeout(ctx, 50*time.Second)
		res, err := workerService.RunDeliveryOnce(runCtx)
		cancel()
		if err != nil && ctx.Err() == nil {
			logger.Warn("agent event watch delivery run failed", "error", err)
		} else if res.FlushedQuiet > 0 || res.RetriedChannel > 0 {
			logger.Info("agent event watch delivery run completed",
				"flushed_quiet", res.FlushedQuiet,
				"retried_channel", res.RetriedChannel,
			)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func runAgentEventWatchTriageWorker(ctx context.Context, logger *slog.Logger, workerService *service.AgentEventWatchService, interval time.Duration) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(15 * time.Second):
	}
	ticker := time.NewTicker(positiveDurationOrDefault(interval, 15*time.Second))
	defer ticker.Stop()
	for {
		runCtx, cancel := context.WithTimeout(ctx, 75*time.Second)
		res, err := workerService.RunTriageOnce(runCtx)
		cancel()
		if err != nil && ctx.Err() == nil {
			logger.Warn("agent event watch triage run failed", "error", err)
		} else if res.ScannedCount > 0 {
			logger.Info("agent event watch triage run completed",
				"scanned", res.ScannedCount,
				"triaged", res.TriagedCount,
				"dropped", res.DroppedCount,
				"failed", res.FailedCount,
			)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func runAgentEventWatchResearchWorker(ctx context.Context, logger *slog.Logger, workerService *service.AgentEventWatchService, interval time.Duration) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(20 * time.Second):
	}
	ticker := time.NewTicker(positiveDurationOrDefault(interval, 15*time.Second))
	defer ticker.Stop()
	for {
		runCtx, cancel := context.WithTimeout(ctx, 7*time.Minute)
		res, err := workerService.RunResearchOnce(runCtx)
		cancel()
		if err != nil && ctx.Err() == nil {
			logger.Warn("agent event watch research run failed", "error", err)
		} else if res.ProcessedClusterID > 0 {
			logger.Info("agent event watch research run completed",
				"cluster_id", res.ProcessedClusterID,
				"action", res.FinalAction,
			)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func runMarketWatcherWorker(ctx context.Context, logger *slog.Logger, workerService *service.MarketWatcherService, interval time.Duration) {
	ticker := time.NewTicker(positiveDurationOrDefault(interval, 30*time.Second))
	defer ticker.Stop()
	for {
		runCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		result, err := workerService.PollOnce(runCtx)
		cancel()
		if err != nil && ctx.Err() == nil {
			logger.Warn("market watcher worker run failed", "error", err)
		} else if result.TriggeredCount > 0 || result.FailedCount > 0 {
			logger.Info("market watcher worker run completed",
				"checked", result.CheckedCount,
				"quotes", result.QuoteCount,
				"triggered", result.TriggeredCount,
				"pushed", result.PushedCount,
				"woken", result.WokenCount,
				"failed", result.FailedCount,
			)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func runAgentMaintenanceWorker(ctx context.Context, logger *slog.Logger, worker *service.AgentConversationService, interval time.Duration) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(60 * time.Second):
	}
	ticker := time.NewTicker(positiveDurationOrDefault(interval, 10*time.Minute))
	defer ticker.Stop()
	for {
		runCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		res, err := worker.RunAgentMaintenanceOnce(runCtx, service.AgentMaintenanceInput{})
		cancel()
		if err != nil && ctx.Err() == nil {
			logger.Warn("agent maintenance run failed", "error", err)
		} else if res.CompactedSessions > 0 || res.PromotedCandidates > 0 || res.ExpiredCandidates > 0 || res.RevokedBlocks > 0 || res.FailedSessions > 0 {
			logger.Info("agent maintenance run completed",
				"mode", res.Mode,
				"checked_sessions", res.CheckedSessions,
				"compacted_sessions", res.CompactedSessions,
				"skipped_sessions", res.SkippedSessions,
				"failed_sessions", res.FailedSessions,
				"promoted_candidates", res.PromotedCandidates,
				"expired_candidates", res.ExpiredCandidates,
				"revoked_blocks", res.RevokedBlocks,
			)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func workerID(nodeID string, role config.AppRole) string {
	if nodeID == "" {
		nodeID = "unknown-node"
	}
	return nodeID + ":" + string(role)
}

func runSourceSyncWorker(ctx context.Context, logger *slog.Logger, workerID string, sourceSyncService *service.SourceSyncService, pollInterval time.Duration) {
	var lastMetricsAt time.Time
	var lastHeartbeatAt time.Time

	sourceSyncService.RunWorkerPool(ctx, service.RunSourceSyncWorkerPoolInput{
		WorkerID:           workerID,
		LockName:           "source-sync",
		LockTTL:            30 * time.Second,
		EnqueueLimit:       50,
		MaxConcurrency:     10,
		DefaultMaxAttempts: 3,
		PollInterval:       positiveDurationOrDefault(pollInterval, 2*time.Second),
		EnqueueInterval:    10 * time.Second,
		JobTimeout:         45 * time.Second,
		OnBatchLog: func(enqueued, claimed int) {
			logger.Info("source sync worker dispatched", "enqueued", enqueued, "claimed", claimed)
		},
		OnEnqueueError: func(err error) {
			logger.Warn("source sync enqueue failed", "error", err)
		},
		OnClaimError: func(err error) {
			logger.Warn("source sync claim failed", "error", err)
		},
		OnJobError: func(job domain.SourceFetchJob, err error) {
			logger.Debug("source sync job finished with error", "job_id", job.ID, "source_id", job.SourceID, "error", err)
		},
		OnPeriodicTick: func(now time.Time) {
			if lastMetricsAt.IsZero() || now.Sub(lastMetricsAt) >= 30*time.Second {
				statsCtx, statsCancel := context.WithTimeout(ctx, 10*time.Second)
				stats, supported, statsErr := sourceSyncService.CollectSchedulingStats(statsCtx, 15*time.Minute)
				statsCancel()
				if statsErr != nil && ctx.Err() == nil {
					logger.Warn("collect source scheduling stats failed", "error", statsErr)
				} else if supported {
					lastMetricsAt = now
					if lastHeartbeatAt.IsZero() || now.Sub(lastHeartbeatAt) >= 10*time.Minute {
						lastHeartbeatAt = now
						logger.Info(
							"source sync worker heartbeat",
							"schedulable_sources", stats.ActiveSchedulableCount,
							"missing_next_fetch", stats.MissingNextFetchCount,
							"overdue_sources", stats.OverdueCount,
							"earliest_next_fetch_at", stats.EarliestNextFetchAt,
							"latest_last_fetched_at", stats.LatestLastFetchedAt,
						)
					}
				}
			}
		},
	})
}

func runSourcePublicationVerifyWorker(ctx context.Context, logger *slog.Logger, sourceSyncService *service.SourceSyncService, interval time.Duration) {
	ticker := time.NewTicker(positiveDurationOrDefault(interval, 60*time.Second))
	defer ticker.Stop()
	for {
		verifyCtx, verifyCancel := context.WithTimeout(ctx, 20*time.Second)
		checked, updated, verifyErr := sourceSyncService.VerifyPendingItemPublications(verifyCtx, 10)
		verifyCancel()
		if verifyErr != nil && ctx.Err() == nil {
			logger.Warn("verify pending item publications failed", "error", verifyErr)
		} else if updated > 0 {
			logger.Info("verified pending item publications", "checked", checked, "updated", updated)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func runKeenableEnrichmentWorker(ctx context.Context, logger *slog.Logger, workerService *service.KeenableEnrichmentService, interval time.Duration) {
	ticker := time.NewTicker(positiveDurationOrDefault(interval, 3*time.Minute))
	defer ticker.Stop()
	for {
		runCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
		result, err := workerService.RunOnce(runCtx, service.RunKeenableEnrichmentOnceInput{})
		cancel()
		if err != nil && ctx.Err() == nil {
			logger.Warn("keenable enrichment worker run failed", "error", err)
		} else if result.ItemsEnriched > 0 || result.ItemsFailed > 0 || result.ItemsSkipped > 0 {
			logger.Info("keenable enrichment worker run completed",
				"users_checked", result.UsersChecked,
				"users_stopped", result.UsersStopped,
				"items_scanned", result.ItemsScanned,
				"items_enriched", result.ItemsEnriched,
				"items_failed", result.ItemsFailed,
				"items_skipped", result.ItemsSkipped,
			)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func runKeenableDiscoveryWorker(ctx context.Context, logger *slog.Logger, workerService *service.KeenableDiscoveryService, interval time.Duration) {
	ticker := time.NewTicker(positiveDurationOrDefault(interval, 5*time.Minute))
	defer ticker.Stop()
	for {
		runCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
		result, err := workerService.RunOnce(runCtx, service.RunKeenableDiscoveryOnceInput{})
		cancel()
		if err != nil && ctx.Err() == nil {
			logger.Warn("keenable discovery worker run failed", "error", err)
		} else if result.Searches > 0 || result.ItemsCreated > 0 || result.ItemsUpdated > 0 {
			logger.Info("keenable discovery worker run completed",
				"users_checked", result.UsersChecked,
				"users_stopped", result.UsersStopped,
				"searches", result.Searches,
				"items_created", result.ItemsCreated,
				"items_updated", result.ItemsUpdated,
			)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func runNotificationWorker(ctx context.Context, logger *slog.Logger, workerID string, workerService *service.NotificationWorkerService, pollInterval time.Duration) {
	ticker := time.NewTicker(positiveDurationOrDefault(pollInterval, 5*time.Second))
	defer ticker.Stop()
	for {
		runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		result, err := workerService.RunOnce(runCtx, service.RunNotificationWorkerOnceInput{WorkerID: workerID, Limit: 20})
		cancel()
		if err != nil && ctx.Err() == nil {
			logger.Warn("notification worker run failed", "error", err)
		} else if result.ClaimedCount > 0 {
			logger.Info("notification worker run completed", "claimed", result.ClaimedCount, "success", result.SucceededCount, "failed", result.FailedCount, "retry", result.RetryCount)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func runAgentScheduledTaskWorker(ctx context.Context, logger *slog.Logger, workerID string, workerService *service.AgentScheduledTaskWorkerService, pollInterval time.Duration) {
	ticker := time.NewTicker(positiveDurationOrDefault(pollInterval, 5*time.Second))
	defer ticker.Stop()
	for {
		runCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		result, err := workerService.RunDueOnce(runCtx, service.RunDueAgentScheduledTasksInput{WorkerID: workerID, Limit: 20})
		cancel()
		if err != nil && ctx.Err() == nil {
			logger.Warn("agent scheduled task worker run failed", "error", err)
		} else if result.Claimed > 0 {
			logger.Info("agent scheduled task worker run completed", "claimed", result.Claimed, "succeeded", result.Succeeded, "failed", result.Failed, "report_sent", result.ReportSent, "report_failed", result.ReportFailed, "report_skipped", result.ReportSkipped)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func runAgentProactiveWorker(ctx context.Context, logger *slog.Logger, workerService *service.AgentProactiveService, pollInterval time.Duration) {
	ticker := time.NewTicker(positiveDurationOrDefault(pollInterval, 30*time.Second))
	defer ticker.Stop()
	for {
		runCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		result, err := workerService.RunDueOnce(runCtx, 10)
		cancel()
		if err != nil && ctx.Err() == nil {
			logger.Warn("agent proactive worker run failed", "error", err)
		} else if result.TriggeredCount > 0 {
			logger.Info("agent proactive worker run completed",
				"checked", result.CheckedCount,
				"triggered", result.TriggeredCount,
				"pushed", result.PushedCount,
				"no_push", result.NoPushCount,
				"deferred", result.DeferredCount,
				"failed", result.FailedCount,
			)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func runAgentEmbeddingWorker(ctx context.Context, logger *slog.Logger, workerID string, workerService *service.AgentEmbeddingWorkerService, pollInterval time.Duration) {
	ticker := time.NewTicker(positiveDurationOrDefault(pollInterval, 5*time.Second))
	defer ticker.Stop()
	for {
		runCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
		result, err := workerService.RunOnce(runCtx, service.RunAgentEmbeddingWorkerOnceInput{WorkerID: workerID, Limit: 10})
		cancel()
		if err != nil && ctx.Err() == nil {
			logger.Warn("agent embedding worker run failed", "error", err)
		} else if result.ClaimedCount > 0 {
			logger.Info("agent embedding worker run completed", "claimed", result.ClaimedCount, "succeeded", result.SucceededCount, "failed", result.FailedCount, "skipped", result.SkippedCount)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func runItemEventWorker(ctx context.Context, logger *slog.Logger, workerID string, workerService *service.ItemEventWorkerService, pollInterval time.Duration) {
	const (
		batchLimit     = 100
		maxDrainRounds = 20
	)
	interval := positiveDurationOrDefault(pollInterval, 2*time.Second)
	if interval > 2*time.Second {
		interval = 2 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		for round := 0; round < maxDrainRounds; round++ {
			if ctx.Err() != nil {
				return
			}
			runCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
			result, err := workerService.RunOnce(runCtx, service.RunItemEventWorkerOnceInput{
				WorkerID:       workerID,
				Limit:          batchLimit,
				Concurrency:    4,
				SkipGlobalLock: true,
			})
			cancel()
			if err != nil && ctx.Err() == nil {
				logger.Warn("item event worker run failed", "error", err)
				break
			}
			if result.ClaimedCount > 0 {
				logger.Info("item event worker run completed", "claimed", result.ClaimedCount, "processed", result.ProcessedCount, "failed", result.FailureCount, "candidates", result.CandidateCount)
			}
			if result.ClaimedCount < batchLimit {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func runAgentWorker(ctx context.Context, logger *slog.Logger, workerID string, workerService *service.AgentConversationService, pollInterval time.Duration) {
	ticker := time.NewTicker(positiveDurationOrDefault(pollInterval, 2*time.Second))
	defer ticker.Stop()
	for {
		runCtx, cancel := context.WithTimeout(ctx, 12*time.Minute)
		result, err := workerService.RunAgentWorkerOnce(runCtx, service.RunAgentWorkerOnceInput{WorkerID: workerID, Limit: 4, LeaseDuration: 2 * time.Minute})
		cancel()
		if err != nil && ctx.Err() == nil {
			logger.Warn("agent worker run failed", "error", err)
		} else if result.ClaimedCount > 0 {
			logger.Info("agent worker run completed", "claimed", result.ClaimedCount, "succeeded", result.Succeeded, "failed", result.Failed, "canceled", result.Canceled, "skipped", result.Skipped)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func collectDatabaseMetrics(ctx context.Context, database *gorm.DB, logger *slog.Logger) {
	update := func() {
		stats, err := db.GetStats(database)
		if err != nil {
			logger.Warn("failed to collect database metrics", "error", err)
			return
		}
		metrics.DatabaseConnections.WithLabelValues("open").Set(float64(stats.OpenConns))
		metrics.DatabaseConnections.WithLabelValues("in_use").Set(float64(stats.InUse))
		metrics.DatabaseConnections.WithLabelValues("idle").Set(float64(stats.Idle))
		metrics.DatabaseWaitCount.Set(float64(stats.WaitCount))
		metrics.DatabaseWaitDurationSeconds.Set(stats.WaitDuration.Seconds())
	}
	update()
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			update()
		}
	}
}

func runEdgeSnapshotPublisher(ctx context.Context, logger *slog.Logger, publisher *service.EdgeSnapshotPublisher, interval time.Duration) {
	if publisher == nil || !publisher.Enabled() {
		return
	}
	if interval <= 0 {
		interval = 15 * time.Minute
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(15 * time.Second):
	}
	publish := func() {
		pubCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		summary, err := publisher.PublishDetailed(pubCtx)
		if err != nil && ctx.Err() == nil {
			logger.Warn("publish edge snapshot failed", "error", err)
		} else if err == nil {
			logger.Info(
				"edge feed snapshot published",
				"recommendations_count", summary.RecommendationsCount,
				"subscriptions_count", summary.SubscriptionsCount,
			)
		}
	}
	publish()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			publish()
		}
	}
}

func newWorkerOperationsHandler(role config.AppRole, ready *atomic.Bool, checkDatabase func(context.Context) error) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(writer, `{"status":"ok","role":%q}`, role)
	})
	mux.HandleFunc("/readyz", func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		if !ready.Load() {
			writer.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprintf(writer, `{"status":"not_ready","role":%q}`, role)
			return
		}
		if checkDatabase != nil {
			checkCtx, cancel := context.WithTimeout(request.Context(), 2*time.Second)
			err := checkDatabase(checkCtx)
			cancel()
			if err != nil {
				writer.WriteHeader(http.StatusServiceUnavailable)
				fmt.Fprintf(writer, `{"status":"not_ready","role":%q,"reason":"database"}`, role)
				return
			}
		}
		fmt.Fprintf(writer, `{"status":"ready","role":%q}`, role)
	})
	mux.Handle("/metrics", promhttp.HandlerFor(metrics.Gatherer, promhttp.HandlerOpts{}))
	return mux
}
