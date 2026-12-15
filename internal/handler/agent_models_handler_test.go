package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"messagefeed/internal/domain"
	"messagefeed/internal/llm"
	"messagefeed/internal/service"

	"github.com/gin-gonic/gin"
)

type fakeAgentModelsService struct {
	levels      []string
	levelsErr   error
	selectErr   error
	lastConfig  int64
	lastModel   string
	lastAuthSet bool
}

func (f *fakeAgentModelsService) DiscoverModels(context.Context, service.CurrentAuth, int64) (service.AgentProviderModels, error) {
	return service.AgentProviderModels{}, nil
}

func (f *fakeAgentModelsService) ListConfigs(context.Context, service.CurrentAuth) (service.AgentLLMProviderConfigListResult, error) {
	return service.AgentLLMProviderConfigListResult{}, nil
}

func (f *fakeAgentModelsService) CreateConfig(context.Context, service.CurrentAuth, service.CreateAgentLLMProviderConfigInput) (service.AgentLLMProviderConfigResponse, error) {
	return service.AgentLLMProviderConfigResponse{}, nil
}

func (f *fakeAgentModelsService) UpdateConfig(context.Context, service.CurrentAuth, int64, service.UpdateAgentLLMProviderConfigInput) (service.AgentLLMProviderConfigResponse, error) {
	return service.AgentLLMProviderConfigResponse{}, nil
}

func (f *fakeAgentModelsService) SetDefaultConfig(context.Context, service.CurrentAuth, int64) (service.AgentLLMProviderConfigResponse, error) {
	return service.AgentLLMProviderConfigResponse{}, nil
}

func (f *fakeAgentModelsService) TestConfig(context.Context, service.CurrentAuth, int64, service.TestAgentLLMProviderConfigInput) (service.TestAgentLLMProviderConfigResult, error) {
	return service.TestAgentLLMProviderConfigResult{}, nil
}

func (f *fakeAgentModelsService) SavedModels(context.Context, service.CurrentAuth, int64) ([]domain.AgentLLMModel, error) {
	return nil, nil
}

func (f *fakeAgentModelsService) SaveModels(context.Context, service.CurrentAuth, int64, service.AgentProviderModelsInput) error {
	return nil
}

func (f *fakeAgentModelsService) SelectableModels(context.Context, service.CurrentAuth) ([]domain.AgentLLMModel, error) {
	if f.selectErr != nil {
		return nil, f.selectErr
	}
	return []domain.AgentLLMModel{{ConfigID: 1, Model: "group/deepseek-flash", Enabled: true}}, nil
}

func (f *fakeAgentModelsService) GuestModels(context.Context) ([]domain.AgentLLMModel, error) {
	return nil, nil
}

func (f *fakeAgentModelsService) GuestChat(context.Context, string, service.AgentGuestChatInput, func(llm.StreamEvent) error) (service.AgentGuestChatResult, error) {
	return service.AgentGuestChatResult{}, nil
}

func (f *fakeAgentModelsService) GuestHistory(context.Context, string) (service.AgentGuestHistory, error) {
	return service.AgentGuestHistory{}, nil
}

func (f *fakeAgentModelsService) ReasoningLevels(_ context.Context, auth service.CurrentAuth, _ bool, configID int64, model string) ([]string, error) {
	f.lastConfig = configID
	f.lastModel = model
	f.lastAuthSet = auth.Authenticated
	if f.levelsErr != nil {
		return nil, f.levelsErr
	}
	return f.levels, nil
}

func newAgentModelsRouter(service agentLLMConfigService) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	registerAgentModelsRoutes(router.Group("/api/v1"), router.Group("/api/v1/public"), service)
	return router
}

func TestAgentReasoningLevelsRouteReturnsLevels(t *testing.T) {
	fake := &fakeAgentModelsService{levels: []string{"low", "high", "max"}}
	router := newAgentModelsRouter(fake)

	request := httptest.NewRequest(http.MethodGet, "/api/v1/agent/models/reasoning-levels?config_id=1&model=group/deepseek-flash", nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status code = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if fake.lastConfig != 1 || fake.lastModel != "group/deepseek-flash" {
		t.Fatalf("透传参数 = config %d / model %q", fake.lastConfig, fake.lastModel)
	}
	if !containsAll(recorder.Body.String(), `"low"`, `"high"`, `"max"`) {
		t.Fatalf("响应体 = %s", recorder.Body.String())
	}
}

// 回归：密钥不匹配时思考档位必须返回 400 密文非法，避免前端把失败当成仍在加载。
func TestAgentReasoningLevelsRouteSurfacesCiphertextInvalid(t *testing.T) {
	fake := &fakeAgentModelsService{levelsErr: domain.NewAppError(
		domain.ErrorKindInvalidInput,
		"agent_llm_ciphertext_invalid",
		"agent llm config ciphertext is invalid",
		"service.agent_llm_config.open",
		false,
		nil,
	)}
	router := newAgentModelsRouter(fake)

	request := httptest.NewRequest(http.MethodGet, "/api/v1/agent/models/reasoning-levels?config_id=1&model=group/deepseek-flash", nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status code = %d，期望 400", recorder.Code)
	}
	if !containsAll(recorder.Body.String(), "ciphertext is invalid") {
		t.Fatalf("响应体 = %s", recorder.Body.String())
	}
}

func TestAgentReasoningLevelsRouteRejectsInvalidSelection(t *testing.T) {
	router := newAgentModelsRouter(&fakeAgentModelsService{levels: []string{"low"}})
	for _, target := range []string{
		"/api/v1/agent/models/reasoning-levels",
		"/api/v1/agent/models/reasoning-levels?config_id=0&model=x",
		"/api/v1/agent/models/reasoning-levels?config_id=1",
	} {
		request := httptest.NewRequest(http.MethodGet, target, nil)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s 状态码 = %d，期望 400", target, recorder.Code)
		}
	}
}

func TestAgentReasoningLevelsRoutePropagatesNotFound(t *testing.T) {
	fake := &fakeAgentModelsService{levelsErr: errors.Join(domain.ErrNotFound)}
	router := newAgentModelsRouter(fake)

	request := httptest.NewRequest(http.MethodGet, "/api/v1/agent/models/reasoning-levels?config_id=9&model=unknown", nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status code = %d，期望 404", recorder.Code)
	}
}

func containsAll(body string, needles ...string) bool {
	for _, needle := range needles {
		found := false
		for i := 0; i+len(needle) <= len(body); i++ {
			if body[i:i+len(needle)] == needle {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
