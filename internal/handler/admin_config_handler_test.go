package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"messagefeed/internal/domain"
	"messagefeed/internal/service"
)

func TestAdminConfigStatusRoute(t *testing.T) {
	fakeService := &fakeAdminConfigService{
		status: service.AdminConfigStatus{
			UpdatedAt: time.Date(2026, 6, 23, 12, 0, 0, 0, time.UTC),
			LLM: service.AdminLLMConfigStatus{
				Enabled:     true,
				ClientReady: true,
				Provider:    "hyb",
				Model:       "model-a",
			},
		},
	}
	router := newTestRouter(t, RouterOptions{AdminConfigService: fakeService})

	request := httptest.NewRequest(http.MethodGet, "/api/v1/admin/config", nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status code = %d, want %d", recorder.Code, http.StatusOK)
	}
	var response struct {
		Code int                       `json:"code"`
		Data service.AdminConfigStatus `json:"data"`
	}
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.Data.LLM.Provider != "hyb" {
		t.Fatalf("llm provider = %q", response.Data.LLM.Provider)
	}
}

func TestAdminConfigTestRoutes(t *testing.T) {
	fakeService := &fakeAdminConfigService{
		llmResult: service.AdminLLMTestResult{
			Status:       "succeeded",
			Provider:     "hyb",
			Model:        "model-a",
			ResponseText: "OK",
		},
	}
	router := newTestRouter(t, RouterOptions{AdminConfigService: fakeService})

	llmRequest := httptest.NewRequest(http.MethodPost, "/api/v1/admin/config/tests/llm", strings.NewReader(`{"message":"ping"}`))
	llmRequest.Header.Set("Content-Type", "application/json")
	llmRecorder := httptest.NewRecorder()
	router.ServeHTTP(llmRecorder, llmRequest)

	if llmRecorder.Code != http.StatusOK {
		t.Fatalf("llm status code = %d, want %d", llmRecorder.Code, http.StatusOK)
	}
	if fakeService.llmInput.Message != "ping" {
		t.Fatalf("llm input message = %q", fakeService.llmInput.Message)
	}

}

func TestAdminConfigRoutesRequireConfiguredService(t *testing.T) {
	router := newTestRouter(t, RouterOptions{})

	request := httptest.NewRequest(http.MethodGet, "/api/v1/admin/config", nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status code = %d, want %d", recorder.Code, http.StatusServiceUnavailable)
	}
}

func TestAdminConfigRoutesRequireOwner(t *testing.T) {
	router := newTestRouter(t, RouterOptions{
		AdminConfigService: &fakeAdminConfigService{},
		AuthService: fakeAuthEndpointService{auth: service.CurrentAuth{
			Authenticated: true,
			User: domain.User{
				ID:     2,
				Role:   domain.UserRoleUser,
				Status: domain.UserStatusActive,
			},
		}},
	})

	request := httptest.NewRequest(http.MethodGet, "/api/v1/admin/config", nil)
	request.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "session-token"})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status code = %d, want %d", recorder.Code, http.StatusForbidden)
	}
}

type fakeAdminConfigService struct {
	status    service.AdminConfigStatus
	statusErr error
	llmInput  service.AdminLLMTestInput
	llmResult service.AdminLLMTestResult
	llmErr    error
}

func (f *fakeAdminConfigService) Status(_ context.Context) (service.AdminConfigStatus, error) {
	if f.statusErr != nil {
		return service.AdminConfigStatus{}, f.statusErr
	}
	return f.status, nil
}

func (f *fakeAdminConfigService) TestLLM(_ context.Context, input service.AdminLLMTestInput) (service.AdminLLMTestResult, error) {
	f.llmInput = input
	if f.llmErr != nil {
		return service.AdminLLMTestResult{}, f.llmErr
	}
	return f.llmResult, nil
}
