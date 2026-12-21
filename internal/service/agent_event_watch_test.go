package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	wechatchannel "messagefeed/internal/channel/wechat"
	"messagefeed/internal/config"
	"messagefeed/internal/domain"
	"messagefeed/internal/notifier"
)

type fakeEventWatchStore struct {
	mu       sync.Mutex
	settings map[int64]domain.AgentEventWatchSettings
	clusters map[int64]domain.AgentEventCluster
	runs     map[int64]domain.AgentEventResearchRun
	nextCID  int64
	nextRID  int64
}

func newFakeEventWatchStore() *fakeEventWatchStore {
	return &fakeEventWatchStore{
		settings: map[int64]domain.AgentEventWatchSettings{},
		clusters: map[int64]domain.AgentEventCluster{},
		runs:     map[int64]domain.AgentEventResearchRun{},
		nextCID:  1,
		nextRID:  1,
	}
}

func (f *fakeEventWatchStore) GetEventWatchSettings(_ context.Context, userID int64) (domain.AgentEventWatchSettings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.settings[userID]
	if !ok {
		return domain.AgentEventWatchSettings{}, domain.ErrNotFound
	}
	return s, nil
}

func (f *fakeEventWatchStore) UpsertEventWatchSettings(_ context.Context, settings domain.AgentEventWatchSettings) (domain.AgentEventWatchSettings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.settings[settings.UserID] = settings
	return settings, nil
}

func (f *fakeEventWatchStore) FindRecentEventClusters(_ context.Context, userID int64, since time.Time, _ int) ([]domain.AgentEventCluster, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.AgentEventCluster
	for _, c := range f.clusters {
		if c.UserID == userID && !c.CreatedAt.Before(since) {
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *fakeEventWatchStore) CreateEventCluster(_ context.Context, cluster domain.AgentEventCluster) (domain.AgentEventCluster, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cluster.ID = f.nextCID
	f.nextCID++
	f.clusters[cluster.ID] = cluster
	return cluster, nil
}

func (f *fakeEventWatchStore) UpdateEventCluster(_ context.Context, cluster domain.AgentEventCluster) (domain.AgentEventCluster, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clusters[cluster.ID] = cluster
	return cluster, nil
}

func (f *fakeEventWatchStore) GetEventCluster(_ context.Context, userID int64, clusterID int64) (domain.AgentEventCluster, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.clusters[clusterID]
	if !ok || c.UserID != userID {
		return domain.AgentEventCluster{}, domain.ErrNotFound
	}
	return c, nil
}

func (f *fakeEventWatchStore) ListEventClusters(_ context.Context, userID int64, status string, _ int) ([]domain.AgentEventCluster, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.AgentEventCluster
	for _, c := range f.clusters {
		if c.UserID == userID && (status == "" || status == "all" || c.Status == status) {
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *fakeEventWatchStore) ReclaimStuckResearchClusters(_ context.Context, _ time.Time) (int64, error) {
	return 0, nil
}

func (f *fakeEventWatchStore) ClaimNextPendingEventCluster(_ context.Context, now time.Time) (domain.AgentEventCluster, bool, string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, c := range f.clusters {
		readyCollecting := (c.Status == domain.AgentEventClusterStatusCollecting || c.Status == domain.AgentEventClusterStatusReady) && !c.DebounceUntil.After(now)
		readyRecheck := (c.Status == domain.AgentEventClusterStatusWatch || c.Status == domain.AgentEventClusterStatusPushed) && c.NextRecheckAt != nil && !c.NextRecheckAt.After(now) && c.RecheckCount < c.MaxRechecks
		if readyCollecting || readyRecheck {
			prev := c.Status
			c.Status = domain.AgentEventClusterStatusResearching
			f.clusters[id] = c
			return c, true, prev, readyRecheck, nil
		}
	}
	return domain.AgentEventCluster{}, false, "", false, nil
}

func (f *fakeEventWatchStore) ListDueDeferredQuietClusters(_ context.Context, now time.Time, _ int) ([]domain.AgentEventCluster, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.AgentEventCluster
	for _, c := range f.clusters {
		if c.Status == domain.AgentEventClusterStatusDeferredQuiet && c.DeferredUntil != nil && !c.DeferredUntil.After(now) {
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *fakeEventWatchStore) ListDueDeferredChannelClusters(_ context.Context, now time.Time, oldest time.Time, _ int) ([]domain.AgentEventCluster, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.AgentEventCluster
	for _, c := range f.clusters {
		if c.Status == domain.AgentEventClusterStatusDeferredChannel && !c.UpdatedAt.Before(oldest) && (c.DeferredUntil == nil || !c.DeferredUntil.After(now)) {
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *fakeEventWatchStore) CreateEventResearchRun(_ context.Context, run domain.AgentEventResearchRun) (domain.AgentEventResearchRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	run.ID = f.nextRID
	f.nextRID++
	f.runs[run.ID] = run
	return run, nil
}

func (f *fakeEventWatchStore) UpdateEventResearchRun(_ context.Context, run domain.AgentEventResearchRun) (domain.AgentEventResearchRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runs[run.ID] = run
	return run, nil
}

func (f *fakeEventWatchStore) ListEventResearchRunsByCluster(_ context.Context, userID int64, clusterID int64, _ int) ([]domain.AgentEventResearchRun, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.AgentEventResearchRun
	for _, r := range f.runs {
		if r.UserID == userID && r.ClusterID == clusterID {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeEventWatchStore) CountEventWatchDailyUsage(_ context.Context, userID int64, sinceUTC time.Time) (int, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rc, pc := 0, 0
	for _, r := range f.runs {
		if r.UserID == userID && !r.CreatedAt.Before(sinceUTC) && r.RunKind != domain.AgentEventRunKindManual && r.ResearchVerdict != "" {
			rc++
		}
	}
	for _, c := range f.clusters {
		if c.UserID == userID && c.LastPushedAt != nil && !c.LastPushedAt.Before(sinceUTC) {
			pc++
		}
	}
	return rc, pc, nil
}

func (f *fakeEventWatchStore) ListRecentPushedEventClusters(_ context.Context, userID int64, sinceUTC time.Time, _ int) ([]domain.AgentEventCluster, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []domain.AgentEventCluster
	for _, c := range f.clusters {
		if c.UserID == userID && c.LastPushedAt != nil && !c.LastPushedAt.Before(sinceUTC) {
			out = append(out, c)
		}
	}
	return out, nil
}

type fakeWeChatProactiveSender struct {
	mu       sync.Mutex
	messages []string
	err      error
}

func (f *fakeWeChatProactiveSender) SendText(_ context.Context, _ int64, _ string, _ string, text string) (notifier.ChannelSendResult, int, error) {
	return f.SendProactive(context.Background(), 1, "", "", text)
}

func (f *fakeWeChatProactiveSender) SendProactive(_ context.Context, _ int64, _ string, _ string, text string) (notifier.ChannelSendResult, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return notifier.ChannelSendResult{}, 0, f.err
	}
	f.messages = append(f.messages, text)
	return notifier.ChannelSendResult{MessageID: "wx-msg-1"}, 1, nil
}

func (f *fakeWeChatProactiveSender) SendTyping(_ context.Context, _ int64, _ string, _ bool) {}

func (f *fakeWeChatProactiveSender) DownloadInboundMedia(_ context.Context, _ int64, _ wechatchannel.RawMessageItem) ([]byte, string, error) {
	return nil, "", nil
}

type fakeEventBridge struct {
	active bool
	mu     sync.Mutex
	briefs []string
}

func (b *fakeEventBridge) HasActiveInteractiveTurn() bool { return b.active }
func (b *fakeEventBridge) AppendPrimaryEventBrief(_ context.Context, _ int64, _ int64, title string, badge string, brief string, _ []string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.briefs = append(b.briefs, badge+" "+title+": "+brief)
	return nil
}

type fakeEventMemoryReader struct {
	pref domain.AgentNotificationPreference
}

func (m fakeEventMemoryReader) ListAgentMemoryBlocks(_ context.Context, _ domain.AgentMemoryBlockQueryOptions) ([]domain.AgentMemoryBlock, error) {
	return []domain.AgentMemoryBlock{
		{MemoryKind: "preference", Importance: 95, Content: "禁提内部ID，优先微信推送"},
	}, nil
}
func (m fakeEventMemoryReader) GetAgentNotificationPreference(_ context.Context, _ int64) (domain.AgentNotificationPreference, error) {
	return m.pref, nil
}
func (m fakeEventMemoryReader) ListAgentProactiveRuns(_ context.Context, _ int64, _ int) ([]domain.AgentProactiveRun, error) {
	return nil, nil
}

func TestEventWatchStage0FilteringAndClustering(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	store := newFakeEventWatchStore()
	svc := NewAgentEventWatchService(AgentEventWatchServiceOptions{
		Store: store,
		Now:   func() time.Time { return now },
	})

	// 1. Initial sync ignored
	err := svc.ProcessItemEvent(context.Background(), domain.ItemEvent{
		UserID: 1, SourceID: 10, ItemID: 100, EventType: domain.ItemEventTypeItemCreated,
		Payload: domain.ItemEventPayload{
			"title":        "OpenAI launches GPT-5 frontier model",
			"initial_sync": true,
			"published_at": now.Add(-10 * time.Minute).Format(time.RFC3339),
			"source_url":   "https://openai.com/news/rss.xml",
		},
	})
	if err != nil {
		t.Fatalf("ProcessItemEvent initial_sync err = %v", err)
	}
	if len(store.clusters) != 0 {
		t.Fatalf("expected 0 clusters on initial_sync, got %d", len(store.clusters))
	}

	// 2. Old item (>24h) ignored
	err = svc.ProcessItemEvent(context.Background(), domain.ItemEvent{
		UserID: 1, SourceID: 10, ItemID: 101, EventType: domain.ItemEventTypeItemCreated,
		Payload: domain.ItemEventPayload{
			"title":        "OpenAI launches GPT-5 frontier model",
			"initial_sync": false,
			"published_at": now.Add(-30 * time.Hour).Format(time.RFC3339),
			"source_url":   "https://openai.com/news/rss.xml",
		},
	})
	if err != nil || len(store.clusters) != 0 {
		t.Fatalf("expected stale item ignored, err=%v clusters=%d", err, len(store.clusters))
	}

	// 3. Secondary rumor creates cluster, then firsthand source merges & upgrades tier
	err = svc.ProcessItemEvent(context.Background(), domain.ItemEvent{
		UserID: 1, SourceID: 20, ItemID: 102, EventType: domain.ItemEventTypeItemCreated,
		Payload: domain.ItemEventPayload{
			"title":        "NVIDIA Blackwell H200 export control ban update",
			"url":          "https://rumor.example.com/nvda-h200",
			"published_at": now.Add(-15 * time.Minute).Format(time.RFC3339),
			"source_name":  "Rumor Blog",
			"source_url":   "https://rumor.example.com/rss",
		},
	})
	if err != nil || len(store.clusters) != 1 {
		t.Fatalf("expected 1 cluster, err=%v clusters=%d", err, len(store.clusters))
	}
	err = svc.ProcessItemEvent(context.Background(), domain.ItemEvent{
		UserID: 1, SourceID: 30, ItemID: 103, EventType: domain.ItemEventTypeItemCreated,
		Payload: domain.ItemEventPayload{
			"title":        "NVIDIA Blackwell H200 export control ban official statement",
			"url":          "https://nvidianews.nvidia.com/nvda-h200",
			"published_at": now.Add(-5 * time.Minute).Format(time.RFC3339),
			"source_name":  "NVIDIA Newsroom",
			"source_url":   "https://nvidianews.nvidia.com/rss",
		},
	})
	if err != nil || len(store.clusters) != 1 {
		t.Fatalf("expected merged into 1 cluster, err=%v clusters=%d", err, len(store.clusters))
	}
	c := store.clusters[1]
	if c.ItemCount != 2 || c.SourceCount != 2 || c.SourceTier != domain.AgentEventSourceTierFirsthand {
		t.Fatalf("unexpected merged cluster: %+v", c)
	}
}

func TestEventWatchFunnelCriticQuietAndRecheck(t *testing.T) {
	// Mock OpenAI-compatible server for triage + critic
	var llmCall int
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/responses") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		llmCall++
		w.Header().Set("Content-Type", "application/json")
		var content string
		if llmCall == 1 {
			content = `{"score":90,"urgency":"normal","should_research":true,"reason":"重大芯片管制"}`
		} else {
			content = `{"decision":"DOWNGRADE_UNVERIFIED","reason":"仅有单一二手源","patched_markdown":"⚠️ 尚未获一手证实\n传闻：芯片出口限制将收紧。参见 https://trusted.example.com/report"}`
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chatcmpl-test",
			"model":   "test-model",
			"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": content}}},
		})
	}))
	defer llmSrv.Close()

	// Mock Pi sidecar for Stage 2 research + /v1/sessions/append
	piSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		if r.URL.Path == "/v1/sessions/append" {
			_, _ = w.Write([]byte(`{"status":"appended","entry_id":"e1"}`))
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		verdictJSON := `{"verdict":"PUSH","urgency":"normal","verification_status":"firsthand_confirmed","confidence":0.9,"title":"芯片限制传闻","wechat_markdown":"✅ 官方确认 #99 <font color=red>快讯</font> https://hallucinated.invalid/fake https://trusted.example.com/report","summary_for_primary":"传闻称芯片出口限制收紧","report_markdown":"完整核实报告","evidence_urls":["https://trusted.example.com/report","https://hallucinated.invalid/fake"]}`
		frame, _ := json.Marshal(map[string]any{
			"type":  "done",
			"reply": verdictJSON,
			"usage_summary": map[string]any{
				"total_input_tokens":  33,
				"total_output_tokens": 11,
				"total_tokens":        44,
				"total_cost":          0.125,
			},
			"research_meta": map[string]any{
				"tool_calls_count":  3,
				"wrap_up_triggered": false,
				"observed_urls":     []string{"https://trusted.example.com/report"},
			},
		})
		_, _ = w.Write(append(frame, '\n'))
	}))
	defer piSrv.Close()

	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	store := newFakeEventWatchStore()
	wx := &fakeWeChatProactiveSender{}
	bridge := &fakeEventBridge{}
	ledger := &fakeLLMUsageLedger{}
	realRuntime := NewAgentLLMRuntime(
		nil,
		WithAgentLLMRuntimeDefaultConfig(config.LLMConfig{
			Provider:            "openai",
			BaseURL:             llmSrv.URL,
			APIKey:              "test-key",
			Model:               "test-model",
			AllowPrivateBaseURL: true,
		}),
		WithAgentLLMRuntimeAllowPrivateBaseURL(true),
		WithAgentLLMRuntimeUsageLedger(ledger),
	)
	piClient := NewAgentPiClient(AgentPiClientOptions{BaseURL: piSrv.URL, InternalToken: "tok", Timeout: 10 * time.Second})

	svc := NewAgentEventWatchService(AgentEventWatchServiceOptions{
		Store:        store,
		MemoryReader: fakeEventMemoryReader{},
		LLMRuntime:   realRuntime,
		PiClient:     piClient,
		Conversation: bridge,
		WeChatSender: wx,
		Now:          func() time.Time { return now },
	})

	// Seed ready cluster
	_, _ = store.CreateEventCluster(context.Background(), domain.AgentEventCluster{
		UserID:             1,
		CanonicalTitle:     "芯片限制传闻",
		PrimaryURL:         "https://trusted.example.com/report",
		SourceTier:         domain.AgentEventSourceTierSecondary,
		ItemIDs:            []int64{10},
		SourceIDs:          []int64{20},
		ItemCount:          1,
		SourceCount:        1,
		HardScore:          80,
		Status:             domain.AgentEventClusterStatusCollecting,
		Urgency:            domain.AgentEventUrgencyNormal,
		VerificationStatus: domain.AgentEventVerificationUnverified,
		MaxRechecks:        2,
		DebounceUntil:      now.Add(-time.Minute),
		CreatedAt:          now.Add(-5 * time.Minute),
	})

	// Active interactive turn yields
	bridge.active = true
	resYield, err := svc.RunOnce(context.Background())
	if err != nil || !resYield.YieldedInteractive {
		t.Fatalf("expected yield on interactive turn, res=%+v err=%v", resYield, err)
	}

	// Execute full funnel
	bridge.active = false
	res, err := svc.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce err = %v", err)
	}
	if res.FinalAction != "pushed" {
		t.Fatalf("expected pushed, got %s (triage_reason=%q drop_reason=%q watch_reason=%q)", res.FinalAction, store.clusters[1].TriageReason, store.clusters[1].DropReason, store.clusters[1].WatchReason)
	}
	if len(wx.messages) != 1 {
		t.Fatalf("expected 1 wechat message, got %d", len(wx.messages))
	}
	if strings.Contains(wx.messages[0], "hallucinated.invalid") {
		t.Fatalf("expected hallucinated URL stripped: %s", wx.messages[0])
	}
	if !strings.Contains(wx.messages[0], "尚未获一手证实") {
		t.Fatalf("expected critic downgrade badge preserved: %s", wx.messages[0])
	}
	c := store.clusters[1]
	if c.VerificationStatus != domain.AgentEventVerificationUnverified || c.NextRecheckAt == nil {
		t.Fatalf("expected unverified pushed cluster scheduled for recheck, got %+v", c)
	}
	if len(bridge.briefs) != 1 {
		t.Fatalf("expected primary session brief synced, got %d", len(bridge.briefs))
	}
	var researchEntry *domain.LLMUsageLedgerEntry
	for i := range ledger.entries {
		if ledger.entries[i].Source == "event_research" {
			researchEntry = &ledger.entries[i]
			break
		}
	}
	if researchEntry == nil {
		t.Fatalf("event_research usage entry missing: %+v", ledger.entries)
	}
	if researchEntry.UserID != 1 || researchEntry.ModelProvider != "openai" || researchEntry.Model != "test-model" ||
		researchEntry.InputTokens != 33 || researchEntry.OutputTokens != 11 || researchEntry.TotalTokens != 44 || researchEntry.CostTotal != 0.125 {
		t.Fatalf("event_research usage entry = %+v", *researchEntry)
	}

	// Check URL hygiene helper explicitly
	sanitized := sanitizeEventCardMarkdown("✅ 官方确认 #12 <font color=red>hi</font> cluster_id=9 wechat_ilink https://bad.example/x https://good.example/y", map[string]struct{}{
		normalizeURLForCompare("https://good.example/y"): {},
	})
	if strings.Contains(sanitized, "#12") || strings.Contains(sanitized, "<font") || strings.Contains(sanitized, "cluster_id") || strings.Contains(sanitized, "bad.example") || strings.Contains(sanitized, "wechat_ilink") {
		t.Fatalf("sanitization failed: %q", sanitized)
	}
}

func TestEventWatchQuietHoursAndReadOnlyMemory(t *testing.T) {
	// 01:00 Asia/Shanghai == 17:00 UTC (inside 23:00-08:00 quiet hours)
	now := time.Date(2026, 12, 19, 17, 0, 0, 0, time.UTC)
	pref := domain.AgentNotificationPreference{
		UserID:             1,
		QuietHoursEnabled:  true,
		QuietHoursStart:    "23:00",
		QuietHoursEnd:      "08:00",
		QuietHoursTimezone: "Asia/Shanghai",
	}
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/responses") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "c1",
			"model":   "test-model",
			"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": `{"decision":"APPROVE","reason":"ok"}`}}},
		})
	}))
	defer llmSrv.Close()

	makePi := func(verdictJSON string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/x-ndjson")
			frame, _ := json.Marshal(map[string]any{
				"type":  "done",
				"reply": verdictJSON,
				"research_meta": map[string]any{
					"tool_calls_count": 2,
					"observed_urls":    []string{"https://official.example.com/a"},
				},
			})
			_, _ = w.Write(append(frame, '\n'))
		}))
	}

	normalPi := makePi(`{"verdict":"PUSH","urgency":"normal","verification_status":"corroborated","confidence":0.8,"title":"常规更新","wechat_markdown":"🔍 多源交叉证实\n常规新闻 https://official.example.com/a","summary_for_primary":"常规新闻","evidence_urls":["https://official.example.com/a"]}`)
	defer normalPi.Close()
	critPi := makePi(`{"verdict":"PUSH","urgency":"critical","verification_status":"firsthand_confirmed","confidence":0.98,"title":"极端一手突发","wechat_markdown":"✅ 官方确认\n极端突发 https://official.example.com/a","summary_for_primary":"极端突发","evidence_urls":["https://official.example.com/a"]}`)
	defer critPi.Close()

	rt := NewAgentLLMRuntime(
		nil,
		WithAgentLLMRuntimeDefaultConfig(config.LLMConfig{
			Provider: "openai", BaseURL: llmSrv.URL, APIKey: "k", Model: "default-m", AllowPrivateBaseURL: true,
		}),
		WithAgentLLMRuntimeAllowPrivateBaseURL(true),
	)
	store := newFakeEventWatchStore()
	wx := &fakeWeChatProactiveSender{}
	svc := NewAgentEventWatchService(AgentEventWatchServiceOptions{
		Store:        store,
		MemoryReader: fakeEventMemoryReader{pref: pref},
		LLMRuntime:   rt,
		PiClient:     NewAgentPiClient(AgentPiClientOptions{BaseURL: normalPi.URL, InternalToken: "tok", Timeout: 10 * time.Second}),
		WeChatSender: wx,
		Now:          func() time.Time { return now },
	})
	_, _ = store.CreateEventCluster(context.Background(), domain.AgentEventCluster{
		UserID: 1, CanonicalTitle: "常规更新", PrimaryURL: "https://official.example.com/a",
		SourceTier: domain.AgentEventSourceTierMainstream, ItemIDs: []int64{1}, SourceIDs: []int64{1},
		HardScore: 80, Status: domain.AgentEventClusterStatusReady, MaxRechecks: 2, DebounceUntil: now.Add(-time.Minute),
	})
	resNormal, err := svc.RunOnce(context.Background())
	if err != nil || resNormal.FinalAction != "deferred_quiet" || len(wx.messages) != 0 {
		t.Fatalf("expected normal deferred during quiet hours, res=%+v err=%v sent=%d", resNormal, err, len(wx.messages))
	}

	// Critical firsthand-confirmed breaks quiet hours
	svc.piClient = NewAgentPiClient(AgentPiClientOptions{BaseURL: critPi.URL, InternalToken: "tok", Timeout: 10 * time.Second})
	_, _ = store.CreateEventCluster(context.Background(), domain.AgentEventCluster{
		UserID: 1, CanonicalTitle: "极端一手突发", PrimaryURL: "https://official.example.com/a",
		SourceTier: domain.AgentEventSourceTierFirsthand, ItemIDs: []int64{2}, SourceIDs: []int64{2},
		HardScore: 95, Status: domain.AgentEventClusterStatusReady, MaxRechecks: 2, DebounceUntil: now.Add(-time.Minute),
	})
	resCrit, err := svc.RunOnce(context.Background())
	if err != nil || resCrit.FinalAction != "pushed" || len(wx.messages) != 1 {
		t.Fatalf("expected critical push breaking quiet hours, res=%+v err=%v sent=%d", resCrit, err, len(wx.messages))
	}

	// Verify model override selector
	customCfg, err := rt.ResolveDirectConfigForModel(context.Background(), 1, "fast-triage-model", "low")
	if err != nil || customCfg.Model != "fast-triage-model" || customCfg.ReasoningEffort != "low" {
		t.Fatalf("unexpected custom model cfg: %+v err=%v", customCfg, err)
	}

	// Verify read-only memory_recall guard in ExecuteInternalTool
	convSvc := &AgentConversationService{}
	toolRes, err := convSvc.ExecuteInternalTool(context.Background(), ExecuteInternalToolInput{
		UserID:    1,
		Tool:      PiToolMemoryRecall,
		Provider:  "event_research",
		Arguments: json.RawMessage(`{"action":"save","content":"mutate attempt"}`),
	})
	if err != nil || toolRes.OK || toolRes.Error != "read_only_memory" {
		t.Fatalf("expected read_only_memory rejection, got res=%+v err=%v", toolRes, err)
	}
}

func TestEventWatchDebunkRecheckBypassesCap(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/responses") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "c-debunk",
			"model":   "test-model",
			"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": `{"decision":"APPROVE","reason":"官方已辟谣"}`}}},
		})
	}))
	defer llmSrv.Close()

	piSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		frame, _ := json.Marshal(map[string]any{
			"type":  "done",
			"reply": `{"verdict":"UPDATE_DEBUNKED","urgency":"normal","verification_status":"debunked","confidence":0.95,"title":"传闻辟谣","wechat_markdown":"❌ 辟谣更正\n官方否认出口限制传闻。https://official.example.com/deny","summary_for_primary":"官方正式辟谣","evidence_urls":["https://official.example.com/deny"]}`,
			"research_meta": map[string]any{
				"tool_calls_count": 2,
				"observed_urls":    []string{"https://official.example.com/deny"},
			},
		})
		_, _ = w.Write(append(frame, '\n'))
	}))
	defer piSrv.Close()

	store := newFakeEventWatchStore()
	defaults := domain.DefaultAgentEventWatchSettings(1)
	defaults.DailyPushLimit = 1
	store.settings[1] = defaults
	recheckAt := now.Add(-time.Minute)
	pushedAt := now.Add(-30 * time.Minute)
	_, _ = store.CreateEventCluster(context.Background(), domain.AgentEventCluster{
		UserID:             1,
		CanonicalTitle:     "芯片限制传闻",
		PrimaryURL:         "https://official.example.com/deny",
		SourceTier:         domain.AgentEventSourceTierSecondary,
		ItemIDs:            []int64{1},
		SourceIDs:          []int64{1},
		Status:             domain.AgentEventClusterStatusPushed,
		VerificationStatus: domain.AgentEventVerificationUnverified,
		PushedCount:        1,
		LastPushedAt:       &pushedAt,
		NextRecheckAt:      &recheckAt,
		RecheckCount:       0,
		MaxRechecks:        2,
		DebounceUntil:      now.Add(-2 * time.Hour),
		CreatedAt:          now.Add(-2 * time.Hour),
	})

	wx := &fakeWeChatProactiveSender{}
	rt := NewAgentLLMRuntime(
		nil,
		WithAgentLLMRuntimeDefaultConfig(config.LLMConfig{
			Provider: "openai", BaseURL: llmSrv.URL, APIKey: "k", Model: "m", AllowPrivateBaseURL: true,
		}),
		WithAgentLLMRuntimeAllowPrivateBaseURL(true),
	)
	svc := NewAgentEventWatchService(AgentEventWatchServiceOptions{
		Store:        store,
		MemoryReader: fakeEventMemoryReader{},
		LLMRuntime:   rt,
		PiClient:     NewAgentPiClient(AgentPiClientOptions{BaseURL: piSrv.URL, InternalToken: "tok", Timeout: 10 * time.Second}),
		WeChatSender: wx,
		Now:          func() time.Time { return now },
	})

	res, err := svc.RunOnce(context.Background())
	if err != nil || res.FinalAction != "pushed" || len(wx.messages) != 1 {
		t.Fatalf("expected debunk to bypass daily push cap, res=%+v err=%v sent=%d", res, err, len(wx.messages))
	}
	if !strings.Contains(wx.messages[0], "辟谣更正") {
		t.Fatalf("expected debunk badge, got %q", wx.messages[0])
	}
	updated := store.clusters[1]
	if updated.NextRecheckAt != nil || updated.PushedCount != 2 || updated.VerificationStatus != domain.AgentEventVerificationDebunked {
		t.Fatalf("expected recheck cleared and pushed_count=2, got %+v", updated)
	}
}
