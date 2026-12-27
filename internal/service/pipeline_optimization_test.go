package service

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"messagefeed/internal/domain"
)

type splitTrackEventWatchFakeStore struct {
	*fakeEventWatchStore
	expiredCount int64
}

func (s *splitTrackEventWatchFakeStore) ExpireStaleDeferredChannelClusters(_ context.Context, cutoff time.Time, now time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var expired int64
	for id, c := range s.clusters {
		if c.Status != domain.AgentEventClusterStatusDeferredChannel {
			continue
		}
		since := c.CreatedAt
		if c.DeferredSince != nil {
			since = *c.DeferredSince
		}
		if since.Before(cutoff) {
			c.Status = domain.AgentEventClusterStatusExpired
			c.DeferredUntil = nil
			c.WatchReason = ""
			c.DropReason = ""
			c.UpdatedAt = now
			s.clusters[id] = c
			expired++
		}
	}
	s.expiredCount += expired
	return expired, nil
}

func (s *splitTrackEventWatchFakeStore) ListDueCollectingEventClusters(_ context.Context, now time.Time, limit int) ([]domain.AgentEventCluster, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.AgentEventCluster
	for _, c := range s.clusters {
		if c.Status == domain.AgentEventClusterStatusCollecting && !c.DebounceUntil.After(now) {
			out = append(out, c)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (s *splitTrackEventWatchFakeStore) UpdateEventClusterTriageOutcome(_ context.Context, userID int64, clusterID int64, status string, triageScore int, triageReason string, urgency string, dropReason string, watchReason string, now time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.clusters[clusterID]
	if !ok || c.UserID != userID || c.Status != domain.AgentEventClusterStatusCollecting {
		return false, nil
	}
	c.Status = status
	c.TriageScore = triageScore
	c.TriageReason = triageReason
	c.Urgency = urgency
	c.DropReason = dropReason
	c.WatchReason = watchReason
	c.UpdatedAt = now
	s.clusters[clusterID] = c
	return true, nil
}

func (s *splitTrackEventWatchFakeStore) ClaimNextResearchEventCluster(_ context.Context, now time.Time) (domain.AgentEventCluster, bool, string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, c := range s.clusters {
		if c.Status == domain.AgentEventClusterStatusTriaged || c.Status == domain.AgentEventClusterStatusReady {
			prev := c.Status
			c.Status = domain.AgentEventClusterStatusResearching
			c.UpdatedAt = now
			s.clusters[id] = c
			return c, true, prev, false, nil
		}
	}
	return domain.AgentEventCluster{}, false, "", false, nil
}

func TestEventWatchDeliveryExpiresStaleAndRedeliversToSlack(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	oldSince := now.Add(-36 * time.Hour)
	freshSince := now.Add(-2 * time.Hour)
	baseStore := newFakeEventWatchStore()
	store := &splitTrackEventWatchFakeStore{fakeEventWatchStore: baseStore}

	store.clusters[1] = domain.AgentEventCluster{
		ID:            1,
		UserID:        1,
		CanonicalTitle: "旧积压事件",
		PushTitle:     "旧积压事件",
		PushMarkdown:  "旧快报正文",
		Status:        domain.AgentEventClusterStatusDeferredChannel,
		WatchReason:   "达到每日研究上限（25/25），次日待复查",
		DeferredSince: &oldSince,
		CreatedAt:     oldSince,
		UpdatedAt:     now.Add(-5 * time.Minute), // 即便 updated_at 刚被刷新，也必须按 deferred_since 过期！
	}
	store.clusters[2] = domain.AgentEventCluster{
		ID:            2,
		UserID:        1,
		CanonicalTitle: "新突发事件",
		PushTitle:     "新突发事件",
		PushMarkdown:  "**重要更新**：新模型发布",
		Status:        domain.AgentEventClusterStatusDeferredChannel,
		WatchReason:   "旧观望原因不应残留",
		DeferredSince: &freshSince,
		CreatedAt:     freshSince,
		UpdatedAt:     now.Add(-5 * time.Minute),
	}

	slack := &stubRouterSlackSender{userDefaults: map[int64]string{1: "D0CN12BE4QZ"}}
	wechat := &fakeWeChatProactiveSender{}
	router := NewProactiveDeliveryRouter(ProactiveDeliveryRouterOptions{
		PreferenceReader: &stubProactivePrefReader{
			prefs: map[int64]domain.AgentNotificationPreference{
				1: {
					UserID:              1,
					DefaultPushChannel:  domain.AgentPushChannelSlack,
					FallbackPushChannel: domain.AgentPushFallbackNone,
				},
			},
		},
		SlackSender:  slack,
		WeChatSender: wechat,
		OwnerChecker: ownerCheckerFor(1),
	})

	svc := NewAgentEventWatchService(AgentEventWatchServiceOptions{
		Store:          store,
		DeliveryRouter: router,
		OwnerChecker:   ownerCheckerFor(1),
		Now:            func() time.Time { return now },
	})

	res, err := svc.RunDeliveryOnce(context.Background())
	if err != nil {
		t.Fatalf("RunDeliveryOnce failed: %v", err)
	}
	if store.clusters[1].Status != domain.AgentEventClusterStatusExpired {
		t.Fatalf("expected stale cluster 1 expired, got %s", store.clusters[1].Status)
	}
	if store.clusters[1].WatchReason != "" {
		t.Fatalf("expected stale cluster 1 WatchReason cleared, got %q", store.clusters[1].WatchReason)
	}
	if res.RetriedChannel != 1 || store.clusters[2].Status != domain.AgentEventClusterStatusPushed {
		t.Fatalf("expected fresh cluster 2 pushed via Slack, got res=%+v status=%s", res, store.clusters[2].Status)
	}
	if store.clusters[2].DeliveryChannel != domain.AgentPushChannelSlack || store.clusters[2].WatchReason != "" {
		t.Fatalf("expected delivery_channel=slack and empty watch_reason, got %+v", store.clusters[2])
	}
	if len(slack.msgs) != 1 || len(wechat.messages) != 0 {
		t.Fatalf("expected 1 slack msg and 0 wechat msgs, got slack=%d wechat=%d", len(slack.msgs), len(wechat.messages))
	}

	// 验证手动 RedeliverCluster 可以直接把已归档/延迟事件补推到 Slack 而无需重跑研究
	redel, err := svc.RedeliverCluster(context.Background(), CurrentAuth{Authenticated: true, User: domain.User{ID: 1}}, 1)
	if err != nil {
		t.Fatalf("RedeliverCluster failed: %v", err)
	}
	if redel.Status != domain.AgentEventClusterStatusPushed || redel.DeliveryChannel != domain.AgentPushChannelSlack {
		t.Fatalf("expected redelivered cluster pushed on slack, got %+v", redel)
	}
}

type batchAckFakeEventStore struct {
	mu              sync.Mutex
	events          []domain.ItemEvent
	batchAckCalls   int
	batchAckIDs     []int64
	singleAckCalls  int
}

func (f *batchAckFakeEventStore) ClaimPending(_ context.Context, input domain.ItemEventClaimInput) ([]domain.ItemEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := append([]domain.ItemEvent(nil), f.events...)
	f.events = nil
	return out, nil
}

func (f *batchAckFakeEventStore) MarkProcessed(_ context.Context, _ int64, id int64, _ time.Time) (domain.ItemEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.singleAckCalls++
	return domain.ItemEvent{ID: id, Status: domain.ItemEventStatusProcessed}, nil
}

func (f *batchAckFakeEventStore) MarkFailed(_ context.Context, _ int64, id int64, _ string, _ time.Time) (domain.ItemEvent, error) {
	return domain.ItemEvent{ID: id, Status: domain.ItemEventStatusFailed}, nil
}

func (f *batchAckFakeEventStore) MarkProcessedBatchOwned(_ context.Context, ids []int64, _ string, _ time.Time) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.batchAckCalls++
	f.batchAckIDs = append(f.batchAckIDs, ids...)
	return int64(len(ids)), nil
}

type orderCheckEventProcessor struct {
	mu          sync.Mutex
	activeUsers map[int64]int
	userOrder   map[int64][]int64
	raced       atomic.Bool
}

func (p *orderCheckEventProcessor) ProcessItemEvent(_ context.Context, input ProcessItemEventInput) (ProcessItemEventResult, error) {
	p.mu.Lock()
	if p.activeUsers[input.Event.UserID] > 0 {
		p.raced.Store(true)
	}
	p.activeUsers[input.Event.UserID]++
	p.mu.Unlock()

	time.Sleep(10 * time.Millisecond)

	p.mu.Lock()
	p.activeUsers[input.Event.UserID]--
	p.userOrder[input.Event.UserID] = append(p.userOrder[input.Event.UserID], input.Event.ID)
	p.mu.Unlock()
	return ProcessItemEventResult{CandidateCount: 1}, nil
}

func TestItemEventWorkerShardedBatchAckPreservesUserOrder(t *testing.T) {
	store := &batchAckFakeEventStore{
		events: []domain.ItemEvent{
			{ID: 1, UserID: 1}, {ID: 2, UserID: 2},
			{ID: 3, UserID: 1}, {ID: 4, UserID: 2},
			{ID: 5, UserID: 1}, {ID: 6, UserID: 3},
		},
	}
	proc := &orderCheckEventProcessor{
		activeUsers: map[int64]int{},
		userOrder:   map[int64][]int64{},
	}
	worker := NewItemEventWorkerService(store, proc)
	res, err := worker.RunOnce(context.Background(), RunItemEventWorkerOnceInput{
		WorkerID:       "w1",
		Limit:          100,
		Concurrency:    4,
		SkipGlobalLock: true,
	})
	if err != nil {
		t.Fatalf("RunOnce failed: %v", err)
	}
	if res.ProcessedCount != 6 || store.batchAckCalls != 1 || store.singleAckCalls != 0 {
		t.Fatalf("expected 6 processed via 1 batch ACK, got processed=%d batchCalls=%d singleCalls=%d", res.ProcessedCount, store.batchAckCalls, store.singleAckCalls)
	}
	if proc.raced.Load() {
		t.Fatalf("detected concurrent processing for same user_id!")
	}
	u1 := proc.userOrder[1]
	if len(u1) != 3 || u1[0] != 1 || u1[1] != 3 || u1[2] != 5 {
		t.Fatalf("expected per-user order [1 3 5], got %v", u1)
	}
}
