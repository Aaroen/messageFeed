package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"testing"
	"time"

	"messagefeed/internal/domain"
)

type ownerFallbackTestStore struct {
	*agentLLMConfigMemoryStore
	ownerUserID    int64
	modelsByConfig map[int64][]domain.AgentLLMModel
}

func newOwnerFallbackTestStore() *ownerFallbackTestStore {
	return &ownerFallbackTestStore{
		agentLLMConfigMemoryStore: newAgentLLMConfigMemoryStore(),
		ownerUserID:               1,
		modelsByConfig:            map[int64][]domain.AgentLLMModel{},
	}
}

func (s *ownerFallbackTestStore) ListAgentLLMModels(_ context.Context, userID, configID int64) ([]domain.AgentLLMModel, error) {
	out := make([]domain.AgentLLMModel, 0)
	for id, models := range s.modelsByConfig {
		cfg, ok := s.configs[id]
		if !ok || cfg.UserID != userID {
			continue
		}
		if configID > 0 && id != configID {
			continue
		}
		if configID == 0 && (!cfg.Enabled || !cfg.IsDefault) {
			// 与非默认供应商模型目录测试保持一致：非默认供应商也返回，但由调用方遍历判断。
		}
		out = append(out, models...)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ConfigID != out[j].ConfigID {
			return out[i].ConfigID < out[j].ConfigID
		}
		if out[i].Model == s.configs[out[i].ConfigID].Model && out[j].Model != s.configs[out[j].ConfigID].Model {
			return true
		}
		if out[j].Model == s.configs[out[j].ConfigID].Model && out[i].Model != s.configs[out[i].ConfigID].Model {
			return false
		}
		return out[i].Model < out[j].Model
	})
	return out, nil
}

func (s *ownerFallbackTestStore) SetAgentLLMModels(_ context.Context, _ int64, configID int64, models []domain.AgentLLMModel) error {
	s.modelsByConfig[configID] = append([]domain.AgentLLMModel(nil), models...)
	return nil
}

func (s *ownerFallbackTestStore) ListGuestAgentModels(context.Context) ([]domain.AgentLLMModel, error) {
	return nil, nil
}

func (s *ownerFallbackTestStore) GetGuestAgentModelConfig(context.Context, int64, string) (domain.AgentLLMProviderConfig, error) {
	return domain.AgentLLMProviderConfig{}, domain.ErrNotFound
}

func (s *ownerFallbackTestStore) ReserveGuestAgentRequest(context.Context, string, domain.AgentGuestTurn) (domain.AgentGuestTurn, error) {
	return domain.AgentGuestTurn{}, nil
}

func (s *ownerFallbackTestStore) CompleteGuestAgentRequest(context.Context, string, domain.AgentGuestTurn) error {
	return nil
}

func (s *ownerFallbackTestStore) ListGuestAgentHistory(context.Context, string) ([]domain.AgentGuestTurn, error) {
	return nil, nil
}

func (s *ownerFallbackTestStore) ListOwnerAgentLLMModels(context.Context) ([]domain.AgentLLMModel, error) {
	out := make([]domain.AgentLLMModel, 0)
	for id, models := range s.modelsByConfig {
		cfg, ok := s.configs[id]
		if !ok || cfg.UserID != s.ownerUserID || !cfg.Enabled {
			continue
		}
		for _, model := range models {
			if !model.Enabled {
				continue
			}
			model.ProviderName = cfg.Name
			out = append(out, model)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		ci, cj := s.configs[out[i].ConfigID], s.configs[out[j].ConfigID]
		if ci.IsDefault != cj.IsDefault {
			return ci.IsDefault
		}
		if ci.ID != cj.ID {
			return ci.ID < cj.ID
		}
		iDefault := out[i].Model == ci.Model
		jDefault := out[j].Model == cj.Model
		if iDefault != jDefault {
			return iDefault
		}
		return out[i].Model < out[j].Model
	})
	return out, nil
}

func (s *ownerFallbackTestStore) GetOwnerAgentLLMProviderConfig(_ context.Context, id int64) (domain.AgentLLMProviderConfig, error) {
	cfg, ok := s.configs[id]
	if !ok || cfg.UserID != s.ownerUserID || !cfg.Enabled {
		return domain.AgentLLMProviderConfig{}, domain.ErrNotFound
	}
	return cfg, nil
}

func (s *ownerFallbackTestStore) GetOwnerDefaultAgentLLMProviderConfig(context.Context) (domain.AgentLLMProviderConfig, error) {
	ids := make([]int64, 0)
	for id, cfg := range s.configs {
		if cfg.UserID == s.ownerUserID && cfg.Enabled && cfg.IsDefault {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	if len(ids) == 0 {
		return domain.AgentLLMProviderConfig{}, domain.ErrNotFound
	}
	return s.configs[ids[0]], nil
}

func newOwnerFallbackModelServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer sk-owner-key" && r.Header.Get("Authorization") != "Bearer sk-member-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{
					"id":                         "group/deepseek-flash",
					"context_length":             128000,
					"supported_reasoning_levels": []map[string]string{{"effort": "low"}, {"effort": "high"}},
				},
				{
					"id":                         "member-model",
					"context_length":             64000,
					"supported_reasoning_levels": []map[string]string{{"effort": "low"}},
				},
			},
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func seedOwnerAndMemberConfigs(t *testing.T, srv *httptest.Server) (*ownerFallbackTestStore, string) {
	t.Helper()
	secret := "owner-fallback-test-secret"
	codec := newAgentLLMConfigCodec(secret)
	ownerCipher, err := codec.Seal("sk-owner-key")
	if err != nil {
		t.Fatalf("seal owner key: %v", err)
	}
	memberCipher, err := codec.Seal("sk-member-key")
	if err != nil {
		t.Fatalf("seal member key: %v", err)
	}
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	store := newOwnerFallbackTestStore()
	store.configs[10] = domain.AgentLLMProviderConfig{
		ID: 10, UserID: 1, Name: "magpie", Provider: "magpie", BaseURL: srv.URL,
		Model: "group/deepseek-flash", APIKeyCiphertext: ownerCipher, ProtocolMode: domain.AgentLLMProtocolModeResponses,
		Enabled: true, IsDefault: true, TimeoutSeconds: 10, MaxRetries: 1, CreatedAt: now, UpdatedAt: now,
	}
	store.modelsByConfig[10] = []domain.AgentLLMModel{
		{ConfigID: 10, Model: "other-model", Enabled: true},
		{ConfigID: 10, Model: "group/deepseek-flash", Enabled: true},
	}
	store.configs[20] = domain.AgentLLMProviderConfig{
		ID: 20, UserID: 2, Name: "member-own", Provider: "openai_compatible", BaseURL: srv.URL,
		Model: "member-model", APIKeyCiphertext: memberCipher, ProtocolMode: domain.AgentLLMProtocolModeResponses,
		Enabled: true, IsDefault: true, TimeoutSeconds: 10, MaxRetries: 1, CreatedAt: now, UpdatedAt: now,
	}
	store.modelsByConfig[20] = []domain.AgentLLMModel{{ConfigID: 20, Model: "member-model", Enabled: true}}
	return store, secret
}

func TestMemberFallsBackToOwnerModelsWhenNoPersonalConfig(t *testing.T) {
	srv := newOwnerFallbackModelServer(t)
	store, secret := seedOwnerAndMemberConfigs(t, srv)
	// 仅保留 Owner 配置，模拟新注册 member 没有个人供应商。
	delete(store.configs, 20)
	delete(store.modelsByConfig, 20)
	modelsService := NewAgentLLMConfigService(store,
		WithAgentLLMConfigSecret(secret),
		WithAgentLLMConfigAllowPrivateBaseURL(true),
	)
	member := CurrentAuth{Authenticated: true, User: domain.User{ID: 2, Role: domain.UserRoleUser, Status: domain.UserStatusActive}}
	ctx := context.Background()

	selectable, err := modelsService.SelectableModels(ctx, member)
	if err != nil {
		t.Fatalf("SelectableModels(member) error: %v", err)
	}
	if len(selectable) != 2 || selectable[0].ConfigID != 10 || selectable[0].Model != "group/deepseek-flash" || selectable[0].ProviderName != "magpie" {
		t.Fatalf("owner fallback models = %+v", selectable)
	}

	levels, err := modelsService.ReasoningLevels(ctx, member, false, 10, "group/deepseek-flash")
	if err != nil || len(levels) != 2 || levels[0] != "low" || levels[1] != "high" {
		t.Fatalf("ReasoningLevels(member) = %+v err=%v", levels, err)
	}

	runtime := NewAgentLLMRuntime(store,
		WithAgentLLMRuntimeSecret(secret),
		WithAgentLLMRuntimeAllowPrivateBaseURL(true),
		WithAgentLLMRuntimeModelCatalog(modelsService),
	)
	selection, err := runtime.ValidateModelSelection(ctx, 2, 10, "group/deepseek-flash", "")
	if err != nil || selection.ConfigID != 10 || selection.Model != "group/deepseek-flash" || selection.ContextWindow != 128000 {
		t.Fatalf("ValidateModelSelection(member) = %+v err=%v", selection, err)
	}
	if _, err := runtime.ValidateModelSelection(ctx, 2, 10, "unavailable-model", ""); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("unavailable owner model must be rejected, got %v", err)
	}

	resolved, err := runtime.clientForUser(ctx, 2)
	if err != nil || resolved.configID != 10 || resolved.configUserID != 1 || resolved.modelKey != "magpie/group/deepseek-flash" {
		t.Fatalf("clientForUser(member default) = %+v err=%v", resolved, err)
	}
	selectedCtx := withAgentModelSelection(ctx, selection)
	resolvedSelected, err := runtime.clientForUser(selectedCtx, 2)
	if err != nil || resolvedSelected.configID != 10 || resolvedSelected.configUserID != 1 || resolvedSelected.modelKey != "magpie/group/deepseek-flash" {
		t.Fatalf("clientForUser(member selected) = %+v err=%v", resolvedSelected, err)
	}

	direct, err := runtime.ResolveDirectConfig(ctx, 2)
	if err != nil || direct.ConfigID != 10 || direct.Model != "group/deepseek-flash" || direct.APIKey != "sk-owner-key" || direct.BaseURL != srv.URL {
		t.Fatalf("ResolveDirectConfig(member default) = %+v err=%v", direct, err)
	}
	directSelected, err := runtime.ResolveDirectConfig(selectedCtx, 2)
	if err != nil || directSelected.ConfigID != 10 || directSelected.Model != "group/deepseek-flash" || directSelected.APIKey != "sk-owner-key" {
		t.Fatalf("ResolveDirectConfig(member selected) = %+v err=%v", directSelected, err)
	}
	directForModel, err := runtime.ResolveDirectConfigForModel(ctx, 2, "group/deepseek-flash", "low")
	if err != nil || directForModel.ConfigID != 10 || directForModel.Model != "group/deepseek-flash" || directForModel.ReasoningEffort != "low" {
		t.Fatalf("ResolveDirectConfigForModel(member) = %+v err=%v", directForModel, err)
	}
}

func TestMemberPersonalConfigTakesPriorityAndOwnerConfigIsolation(t *testing.T) {
	srv := newOwnerFallbackModelServer(t)
	store, secret := seedOwnerAndMemberConfigs(t, srv)
	modelsService := NewAgentLLMConfigService(store,
		WithAgentLLMConfigSecret(secret),
		WithAgentLLMConfigAllowPrivateBaseURL(true),
	)
	member := CurrentAuth{Authenticated: true, User: domain.User{ID: 2, Role: domain.UserRoleUser, Status: domain.UserStatusActive}}
	ctx := context.Background()

	selectable, err := modelsService.SelectableModels(ctx, member)
	if err != nil || len(selectable) != 1 || selectable[0].ConfigID != 20 || selectable[0].Model != "member-model" {
		t.Fatalf("member personal models should take priority: %+v err=%v", selectable, err)
	}
	runtime := NewAgentLLMRuntime(store,
		WithAgentLLMRuntimeSecret(secret),
		WithAgentLLMRuntimeAllowPrivateBaseURL(true),
		WithAgentLLMRuntimeModelCatalog(modelsService),
	)
	resolved, err := runtime.clientForUser(ctx, 2)
	if err != nil || resolved.configID != 20 || resolved.configUserID != 2 || resolved.modelKey != "openai_compatible/member-model" {
		t.Fatalf("clientForUser(member own) = %+v err=%v", resolved, err)
	}
	levels, err := modelsService.ReasoningLevels(ctx, member, false, 20, "member-model")
	if err != nil || len(levels) != 1 || levels[0] != "low" {
		t.Fatalf("ReasoningLevels(member own) = %+v err=%v", levels, err)
	}
	selection, err := runtime.ValidateModelSelection(ctx, 2, 20, "member-model", "low")
	if err != nil || selection.ConfigID != 20 {
		t.Fatalf("ValidateModelSelection(member own) = %+v err=%v", selection, err)
	}

	list, err := modelsService.ListConfigs(ctx, member)
	if err != nil || len(list.Configs) != 1 || list.Configs[0].Name != "member-own" {
		t.Fatalf("ListConfigs(member) leaked owner config: %+v err=%v", list, err)
	}
	newName := "hijacked"
	if _, err := modelsService.UpdateConfig(ctx, member, 10, UpdateAgentLLMProviderConfigInput{Name: &newName}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("member must not update owner config, got %v", err)
	}
	if store.configs[10].Name != "magpie" {
		t.Fatalf("owner config was modified: %+v", store.configs[10])
	}
}
