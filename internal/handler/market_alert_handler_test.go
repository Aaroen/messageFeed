package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"messagefeed/internal/domain"
	"messagefeed/internal/notifier"
	"messagefeed/internal/service"

	"github.com/gin-gonic/gin"
)

type handlerTestAuthService struct {
	fakeAuthEndpointService
	sessions map[string]service.CurrentAuth
}

func (a handlerTestAuthService) AuthenticateSession(_ context.Context, rawToken string) (service.CurrentAuth, error) {
	auth, ok := a.sessions[rawToken]
	if !ok {
		return service.CurrentAuth{}, domain.ErrNotFound
	}
	return auth, nil
}

func (handlerTestAuthService) CookieName() string {
	return "messagefeed_session"
}

type fakeMarketAlertHandlerService struct {
	mu      sync.Mutex
	rules   map[int64]domain.MarketAlertRule
	nextID  int64
	lastUID int64
}

func newFakeMarketAlertHandlerService() *fakeMarketAlertHandlerService {
	return &fakeMarketAlertHandlerService{rules: map[int64]domain.MarketAlertRule{}, nextID: 1}
}

func (f *fakeMarketAlertHandlerService) ListRules(_ context.Context, userID int64, _ int) ([]domain.MarketAlertRule, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastUID = userID
	out := make([]domain.MarketAlertRule, 0, len(f.rules))
	for id := int64(1); id < f.nextID; id++ {
		if rule, ok := f.rules[id]; ok && rule.UserID == userID {
			out = append(out, rule)
		}
	}
	return out, nil
}

func (f *fakeMarketAlertHandlerService) CreateRule(_ context.Context, userID int64, input service.CreateMarketAlertRuleInput) (domain.MarketAlertRule, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastUID = userID
	rule := domain.MarketAlertRule{
		ID:            f.nextID,
		UserID:        userID,
		Name:          input.Name,
		Symbol:        input.Symbol,
		Threshold:     input.Threshold,
		ActionMode:    domain.MarketAlertActionDirectPush,
		Enabled:       true,
		ConditionType: domain.MarketAlertConditionType(input.ConditionType),
	}
	f.nextID++
	f.rules[rule.ID] = rule
	return rule, nil
}

func (f *fakeMarketAlertHandlerService) UpdateRule(_ context.Context, userID int64, ruleID int64, input service.UpdateMarketAlertRuleInput) (domain.MarketAlertRule, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastUID = userID
	rule, ok := f.rules[ruleID]
	if !ok || rule.UserID != userID {
		return domain.MarketAlertRule{}, domain.ErrNotFound
	}
	if input.Enabled != nil {
		rule.Enabled = *input.Enabled
	}
	if input.Threshold != nil {
		rule.Threshold = *input.Threshold
	}
	f.rules[ruleID] = rule
	return rule, nil
}

func (f *fakeMarketAlertHandlerService) DeleteRule(_ context.Context, userID int64, ruleID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastUID = userID
	rule, ok := f.rules[ruleID]
	if !ok || rule.UserID != userID {
		return domain.ErrNotFound
	}
	delete(f.rules, ruleID)
	return nil
}

type fakeInboundWebhookHandlerStore struct {
	mu       sync.Mutex
	triggers map[int64]domain.InboundWebhookTrigger
	nextID   int64
}

func newFakeInboundWebhookHandlerStore() *fakeInboundWebhookHandlerStore {
	return &fakeInboundWebhookHandlerStore{triggers: map[int64]domain.InboundWebhookTrigger{}, nextID: 1}
}

func (f *fakeInboundWebhookHandlerStore) CreateInboundWebhookTrigger(_ context.Context, trigger domain.InboundWebhookTrigger) (domain.InboundWebhookTrigger, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	trigger.ID = f.nextID
	f.nextID++
	f.triggers[trigger.ID] = trigger
	return trigger, nil
}

func (f *fakeInboundWebhookHandlerStore) GetInboundWebhookTrigger(_ context.Context, userID int64, triggerID int64) (domain.InboundWebhookTrigger, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	trigger, ok := f.triggers[triggerID]
	if !ok || trigger.UserID != userID {
		return domain.InboundWebhookTrigger{}, domain.ErrNotFound
	}
	return trigger, nil
}

func (f *fakeInboundWebhookHandlerStore) FindInboundWebhookTriggerByTokenHash(_ context.Context, tokenHash string) (domain.InboundWebhookTrigger, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, trigger := range f.triggers {
		if trigger.TokenHash == tokenHash {
			return trigger, nil
		}
	}
	return domain.InboundWebhookTrigger{}, domain.ErrNotFound
}

func (f *fakeInboundWebhookHandlerStore) ClaimInboundWebhookTrigger(_ context.Context, triggerID int64, now time.Time, cooldownSeconds int) (domain.InboundWebhookTrigger, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	trigger, ok := f.triggers[triggerID]
	if !ok || !trigger.Enabled {
		return domain.InboundWebhookTrigger{}, false, nil
	}
	cutoff := now.Add(-time.Duration(cooldownSeconds) * time.Second)
	if trigger.LastTriggeredAt != nil && trigger.LastTriggeredAt.After(cutoff) {
		return domain.InboundWebhookTrigger{}, false, nil
	}
	trigger.LastTriggeredAt = &now
	trigger.TriggerCount++
	trigger.UpdatedAt = now
	f.triggers[triggerID] = trigger
	return trigger, true, nil
}

func (f *fakeInboundWebhookHandlerStore) ListInboundWebhookTriggersByUser(_ context.Context, userID int64, _ int) ([]domain.InboundWebhookTrigger, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]domain.InboundWebhookTrigger, 0, len(f.triggers))
	for id := int64(1); id < f.nextID; id++ {
		if trigger, ok := f.triggers[id]; ok && trigger.UserID == userID {
			out = append(out, trigger)
		}
	}
	return out, nil
}

func (f *fakeInboundWebhookHandlerStore) CountInboundWebhookTriggersByUser(_ context.Context, userID int64) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var count int64
	for _, trigger := range f.triggers {
		if trigger.UserID == userID {
			count++
		}
	}
	return count, nil
}

func (f *fakeInboundWebhookHandlerStore) UpdateInboundWebhookTrigger(_ context.Context, trigger domain.InboundWebhookTrigger) (domain.InboundWebhookTrigger, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.triggers[trigger.ID]; !ok {
		return domain.InboundWebhookTrigger{}, domain.ErrNotFound
	}
	f.triggers[trigger.ID] = trigger
	return trigger, nil
}

func (f *fakeInboundWebhookHandlerStore) DeleteInboundWebhookTrigger(_ context.Context, userID int64, triggerID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	trigger, ok := f.triggers[triggerID]
	if !ok || trigger.UserID != userID {
		return domain.ErrNotFound
	}
	delete(f.triggers, triggerID)
	return nil
}

type handlerPushSender struct {
	mu       sync.Mutex
	messages []string
}

func (f *handlerPushSender) SendProactive(_ context.Context, _ int64, _ string, _ string, text string) (notifier.ChannelSendResult, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.messages = append(f.messages, text)
	return notifier.ChannelSendResult{MessageID: "m1"}, 1, nil
}

func newMarketAlertTestRouter(t *testing.T, options RouterOptions) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	options.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	return NewRouter(options)
}

func testAuthForUsers(ids ...int64) handlerTestAuthService {
	sessions := map[string]service.CurrentAuth{}
	for _, id := range ids {
		sessions["token-"+string(rune('0'+id))] = service.CurrentAuth{
			Authenticated: true,
			User:          domain.User{ID: id, Role: domain.UserRoleUser, Status: domain.UserStatusActive},
		}
	}
	return handlerTestAuthService{sessions: sessions}
}

func TestMarketAlertHandlerCRUDAndUserIsolation(t *testing.T) {
	alerts := newFakeMarketAlertHandlerService()
	router := newMarketAlertTestRouter(t, RouterOptions{
		AuthService:        testAuthForUsers(1, 2),
		MarketAlertService: alerts,
	})

	unauthenticated := httptest.NewRecorder()
	router.ServeHTTP(unauthenticated, httptest.NewRequest(http.MethodGet, "/api/v1/market-alerts", nil))
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", unauthenticated.Code)
	}

	createReq := httptest.NewRequest(http.MethodPost, "/api/v1/market-alerts", bytes.NewBufferString(`{"name":"AAPL 涨跌","symbol":"aapl","condition_type":"change_pct_abs_gte","threshold":3,"user_id":999}`))
	createReq.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "token-1"})
	createRec := httptest.NewRecorder()
	router.ServeHTTP(createRec, createReq)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create status = %d body=%s", createRec.Code, createRec.Body.String())
	}
	var createdEnv struct {
		Data marketAlertRuleResponse `json:"data"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &createdEnv); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if createdEnv.Data.ID != 1 || alerts.lastUID != 1 {
		t.Fatalf("created = %#v lastUID=%d, want user 1", createdEnv.Data, alerts.lastUID)
	}

	listUser1 := httptest.NewRequest(http.MethodGet, "/api/v1/market-alerts", nil)
	listUser1.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "token-1"})
	listUser1Rec := httptest.NewRecorder()
	router.ServeHTTP(listUser1Rec, listUser1)
	if listUser1Rec.Code != http.StatusOK || !strings.Contains(listUser1Rec.Body.String(), `"AAPL 涨跌"`) {
		t.Fatalf("user1 list status=%d body=%s", listUser1Rec.Code, listUser1Rec.Body.String())
	}

	listUser2 := httptest.NewRequest(http.MethodGet, "/api/v1/market-alerts", nil)
	listUser2.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "token-2"})
	listUser2Rec := httptest.NewRecorder()
	router.ServeHTTP(listUser2Rec, listUser2)
	if listUser2Rec.Code != http.StatusOK || strings.Contains(listUser2Rec.Body.String(), `"AAPL 涨跌"`) {
		t.Fatalf("user2 list leaked data: status=%d body=%s", listUser2Rec.Code, listUser2Rec.Body.String())
	}

	updateOther := httptest.NewRequest(http.MethodPut, "/api/v1/market-alerts/1", bytes.NewBufferString(`{"enabled":false}`))
	updateOther.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "token-2"})
	updateOtherRec := httptest.NewRecorder()
	router.ServeHTTP(updateOtherRec, updateOther)
	if updateOtherRec.Code != http.StatusNotFound {
		t.Fatalf("other user update status = %d, want 404", updateOtherRec.Code)
	}

	updateReq := httptest.NewRequest(http.MethodPut, "/api/v1/market-alerts/1", bytes.NewBufferString(`{"enabled":false,"threshold":4.5}`))
	updateReq.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "token-1"})
	updateRec := httptest.NewRecorder()
	router.ServeHTTP(updateRec, updateReq)
	if updateRec.Code != http.StatusOK {
		t.Fatalf("update status = %d body=%s", updateRec.Code, updateRec.Body.String())
	}
	var updatedEnv struct {
		Data marketAlertRuleResponse `json:"data"`
	}
	if err := json.Unmarshal(updateRec.Body.Bytes(), &updatedEnv); err != nil {
		t.Fatalf("decode update response: %v", err)
	}
	if updatedEnv.Data.Enabled || updatedEnv.Data.Threshold != 4.5 {
		t.Fatalf("updated = %#v", updatedEnv.Data)
	}

	deleteOther := httptest.NewRequest(http.MethodDelete, "/api/v1/market-alerts/1", nil)
	deleteOther.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "token-2"})
	deleteOtherRec := httptest.NewRecorder()
	router.ServeHTTP(deleteOtherRec, deleteOther)
	if deleteOtherRec.Code != http.StatusNotFound {
		t.Fatalf("other user delete status = %d, want 404", deleteOtherRec.Code)
	}

	deleteReq := httptest.NewRequest(http.MethodDelete, "/api/v1/market-alerts/1", nil)
	deleteReq.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "token-1"})
	deleteRec := httptest.NewRecorder()
	router.ServeHTTP(deleteRec, deleteReq)
	if deleteRec.Code != http.StatusOK {
		t.Fatalf("delete status = %d body=%s", deleteRec.Code, deleteRec.Body.String())
	}
}

func TestInboundWebhookHandlerCreateListAndHideTokenHash(t *testing.T) {
	store := newFakeInboundWebhookHandlerStore()
	sender := &handlerPushSender{}
	webhookSvc := service.NewInboundWebhookService(service.InboundWebhookServiceOptions{Store: store, WeChatSender: sender})
	router := newMarketAlertTestRouter(t, RouterOptions{
		AuthService:           testAuthForUsers(1, 2),
		InboundWebhookService: webhookSvc,
	})

	createReq := httptest.NewRequest(http.MethodPost, "/api/v1/webhook-triggers", bytes.NewBufferString(`{"name":"TV 提醒","source_kind":"tradingview"}`))
	createReq.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "token-1"})
	createRec := httptest.NewRecorder()
	router.ServeHTTP(createRec, createReq)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create status = %d body=%s", createRec.Code, createRec.Body.String())
	}
	var envelope struct {
		Data createdInboundWebhookResponse `json:"data"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	created := envelope.Data
	if len(created.Token) != 64 || created.WebhookPath != "/api/v1/webhooks/triggers/"+created.Token {
		t.Fatalf("created = %#v", created)
	}
	stored := store.triggers[created.Trigger.ID]
	if stored.TokenHash == "" || stored.TokenHash == created.Token {
		t.Fatalf("stored trigger hash = %q, want sha256 hash different from plaintext", stored.TokenHash)
	}
	if strings.Contains(createRec.Body.String(), "token_hash") || strings.Contains(createRec.Body.String(), stored.TokenHash) {
		t.Fatalf("create response leaked token hash: %s", createRec.Body.String())
	}

	listReq := httptest.NewRequest(http.MethodGet, "/api/v1/webhook-triggers", nil)
	listReq.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "token-1"})
	listRec := httptest.NewRecorder()
	router.ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("list status = %d body=%s", listRec.Code, listRec.Body.String())
	}
	body := listRec.Body.String()
	if strings.Contains(body, "token_hash") || strings.Contains(body, stored.TokenHash) || strings.Contains(body, created.Token) {
		t.Fatalf("list response leaked token material: %s", body)
	}
	if !strings.Contains(body, "TV 提醒") {
		t.Fatalf("list response missing trigger name: %s", body)
	}

	listOther := httptest.NewRequest(http.MethodGet, "/api/v1/webhook-triggers", nil)
	listOther.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "token-2"})
	listOtherRec := httptest.NewRecorder()
	router.ServeHTTP(listOtherRec, listOther)
	if listOtherRec.Code != http.StatusOK || strings.Contains(listOtherRec.Body.String(), "TV 提醒") {
		t.Fatalf("webhook list leaked to other user: %s", listOtherRec.Body.String())
	}

	deleteOther := httptest.NewRequest(http.MethodDelete, "/api/v1/webhook-triggers/1", nil)
	deleteOther.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "token-2"})
	deleteOtherRec := httptest.NewRecorder()
	router.ServeHTTP(deleteOtherRec, deleteOther)
	if deleteOtherRec.Code != http.StatusNotFound {
		t.Fatalf("other user delete status = %d, want 404", deleteOtherRec.Code)
	}

	deleteReq := httptest.NewRequest(http.MethodDelete, "/api/v1/webhook-triggers/1", nil)
	deleteReq.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "token-1"})
	deleteRec := httptest.NewRecorder()
	router.ServeHTTP(deleteRec, deleteReq)
	if deleteRec.Code != http.StatusOK {
		t.Fatalf("delete status = %d body=%s", deleteRec.Code, deleteRec.Body.String())
	}
}

func TestPublicInboundWebhookRoute(t *testing.T) {
	store := newFakeInboundWebhookHandlerStore()
	sender := &handlerPushSender{}
	now := time.Date(2026, 6, 23, 15, 0, 0, 0, time.UTC)
	webhookSvc := service.NewInboundWebhookService(service.InboundWebhookServiceOptions{
		Store: store, WeChatSender: sender, Now: func() time.Time { return now },
	})
	router := newMarketAlertTestRouter(t, RouterOptions{
		AuthService:           testAuthForUsers(1),
		InboundWebhookService: webhookSvc,
	})

	trigger, token, err := webhookSvc.CreateTrigger(context.Background(), 1, service.CreateInboundWebhookTriggerInput{
		Name: "TV 突破", SourceKind: "generic",
	})
	if err != nil {
		t.Fatalf("CreateTrigger() error = %v", err)
	}
	path := "/api/v1/webhooks/triggers/" + token

	invalidRec := httptest.NewRecorder()
	router.ServeHTTP(invalidRec, httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/triggers/invalid-token", bytes.NewBufferString("hello")))
	if invalidRec.Code != http.StatusNotFound {
		t.Fatalf("invalid token status = %d, want 404", invalidRec.Code)
	}

	oversized := bytes.Repeat([]byte("a"), maxInboundWebhookBodyBytes+1)
	oversizedRec := httptest.NewRecorder()
	router.ServeHTTP(oversizedRec, httptest.NewRequest(http.MethodPost, path, bytes.NewReader(oversized)))
	if oversizedRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized status = %d, want 413", oversizedRec.Code)
	}

	okReq := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(`{"message":"AAPL breakout","symbol":"AAPL"}`))
	okReq.Header.Set("Content-Type", "application/json")
	okRec := httptest.NewRecorder()
	router.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("trigger status = %d body=%s", okRec.Code, okRec.Body.String())
	}
	if !strings.Contains(okRec.Body.String(), `"triggered"`) {
		t.Fatalf("trigger body = %s", okRec.Body.String())
	}
	if len(sender.messages) != 1 || !strings.Contains(sender.messages[0], "AAPL breakout") {
		t.Fatalf("sender messages = %#v", sender.messages)
	}
	if store.triggers[trigger.ID].TriggerCount != 1 {
		t.Fatalf("trigger count = %d, want 1", store.triggers[trigger.ID].TriggerCount)
	}

	cooldownRec := httptest.NewRecorder()
	router.ServeHTTP(cooldownRec, httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString("again")))
	if cooldownRec.Code != http.StatusOK || !strings.Contains(cooldownRec.Body.String(), "cooldown_skipped") {
		t.Fatalf("cooldown status = %d body=%s", cooldownRec.Code, cooldownRec.Body.String())
	}
	if len(sender.messages) != 1 {
		t.Fatalf("cooldown must not send again: %#v", sender.messages)
	}

	disabled := false
	_, disabledToken, err := webhookSvc.CreateTrigger(context.Background(), 1, service.CreateInboundWebhookTriggerInput{
		Name: "禁用触发器", Enabled: &disabled,
	})
	if err != nil {
		t.Fatalf("CreateTrigger(disabled) error = %v", err)
	}
	disabledRec := httptest.NewRecorder()
	router.ServeHTTP(disabledRec, httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/triggers/"+disabledToken, bytes.NewBufferString("hello")))
	if disabledRec.Code != http.StatusNotFound {
		t.Fatalf("disabled token status = %d, want 404", disabledRec.Code)
	}
}

func TestPublicInboundWebhookHeaderAndBearerTokenPriority(t *testing.T) {
	store := newFakeInboundWebhookHandlerStore()
	sender := &handlerPushSender{}
	now := time.Date(2026, 6, 23, 15, 0, 0, 0, time.UTC)
	webhookSvc := service.NewInboundWebhookService(service.InboundWebhookServiceOptions{
		Store: store, WeChatSender: sender, Now: func() time.Time { return now },
	})
	router := newMarketAlertTestRouter(t, RouterOptions{
		AuthService:           testAuthForUsers(1),
		InboundWebhookService: webhookSvc,
	})
	zero := 0
	trigger1, token1, err := webhookSvc.CreateTrigger(context.Background(), 1, service.CreateInboundWebhookTriggerInput{
		Name: "Header 触发", CooldownSeconds: &zero,
	})
	if err != nil {
		t.Fatalf("CreateTrigger(1) error = %v", err)
	}
	trigger2, token2, err := webhookSvc.CreateTrigger(context.Background(), 1, service.CreateInboundWebhookTriggerInput{
		Name: "Bearer 触发", CooldownSeconds: &zero,
	})
	if err != nil {
		t.Fatalf("CreateTrigger(2) error = %v", err)
	}

	headerReq := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/triggers/"+token1, bytes.NewBufferString(`{"message":"via header"}`))
	headerReq.Header.Set("X-Webhook-Token", token2)
	headerRec := httptest.NewRecorder()
	router.ServeHTTP(headerRec, headerReq)
	if headerRec.Code != http.StatusOK || !strings.Contains(headerRec.Body.String(), `"triggered"`) {
		t.Fatalf("header auth status=%d body=%s", headerRec.Code, headerRec.Body.String())
	}
	if store.triggers[trigger2.ID].TriggerCount != 1 || store.triggers[trigger1.ID].TriggerCount != 0 {
		t.Fatalf("header token must take priority over path token: t1=%+v t2=%+v", store.triggers[trigger1.ID], store.triggers[trigger2.ID])
	}

	bearerReq := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/triggers", bytes.NewBufferString(`{"message":"via bearer"}`))
	bearerReq.Header.Set("Authorization", "Bearer "+token1)
	bearerRec := httptest.NewRecorder()
	router.ServeHTTP(bearerRec, bearerReq)
	if bearerRec.Code != http.StatusOK || !strings.Contains(bearerRec.Body.String(), `"triggered"`) {
		t.Fatalf("bearer auth status=%d body=%s", bearerRec.Code, bearerRec.Body.String())
	}
	if store.triggers[trigger1.ID].TriggerCount != 1 {
		t.Fatalf("bearer token count = %d, want 1", store.triggers[trigger1.ID].TriggerCount)
	}

	pathReq := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/triggers/"+token1, bytes.NewBufferString(`{"message":"via path"}`))
	pathRec := httptest.NewRecorder()
	router.ServeHTTP(pathRec, pathReq)
	if pathRec.Code != http.StatusOK || !strings.Contains(pathRec.Body.String(), `"triggered"`) {
		t.Fatalf("path auth status=%d body=%s", pathRec.Code, pathRec.Body.String())
	}
	if store.triggers[trigger1.ID].TriggerCount != 2 {
		t.Fatalf("path token count = %d, want 2", store.triggers[trigger1.ID].TriggerCount)
	}
	if len(sender.messages) != 3 {
		t.Fatalf("sender messages = %d, want 3", len(sender.messages))
	}
}
