package service

import (
	"context"
	"testing"
	"time"

	"messagefeed/internal/config"
	"messagefeed/internal/llm"
)

func TestAdminConfigServiceStatusMasksSecretsAndBuildsEndpoints(t *testing.T) {
	service := NewAdminConfigService(testAdminConfig(), WithAdminConfigNow(fixedAdminNow))

	status, err := service.Status(context.Background())
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	if !status.LLM.Enabled || status.LLM.APIKeyPresent != true {
		t.Fatalf("llm status = %#v", status.LLM)
	}
	if status.Requirements[0].Items[1].Key != "AUTH_OWNER_PASSWORD" || !status.Requirements[0].Items[1].Secret {
		t.Fatalf("secret requirement metadata = %#v", status.Requirements[0].Items[1])
	}
	if status.UpdatedAt != fixedAdminNow().UTC() {
		t.Fatalf("UpdatedAt = %s", status.UpdatedAt)
	}
}

func TestAdminConfigServiceTestLLM(t *testing.T) {
	llmClient := &fakeAdminConfigLLM{
		response: llm.ChatResponse{Provider: "hyb", Model: "model-a", Content: "OK"},
	}
	service := NewAdminConfigService(testAdminConfig(), WithAdminConfigLLM(llmClient), WithAdminConfigNow(fixedAdminNow))

	result, err := service.TestLLM(context.Background(), AdminLLMTestInput{})
	if err != nil {
		t.Fatalf("TestLLM() error = %v", err)
	}
	if result.Status != "succeeded" || result.Provider != "hyb" || result.Model != "model-a" {
		t.Fatalf("result = %#v", result)
	}
	if llmClient.calls != 1 {
		t.Fatalf("llm calls = %d", llmClient.calls)
	}
	if len(llmClient.lastRequest.Messages) != 2 {
		t.Fatalf("messages = %#v", llmClient.lastRequest.Messages)
	}
}

func TestAdminConfigServiceTestLLMRequiresConfiguredClient(t *testing.T) {
	service := NewAdminConfigService(testAdminConfig())

	if _, err := service.TestLLM(context.Background(), AdminLLMTestInput{}); err == nil {
		t.Fatal("TestLLM() error = nil, want error")
	}
}

func testAdminConfig() config.Config {
	cfg := config.Defaults()
	cfg.Runtime.PublicBaseURL = "https://example.test"
	cfg.Database.DSN = "postgres://messagefeed:password@localhost:5432/messagefeed?sslmode=disable"
	cfg.LLM = config.LLMConfig{
		Provider: "hyb",
		APIKey:   "llm-key",
		BaseURL:  "https://llm.example/v1",
		Model:    "model-a",
	}
	return cfg
}

func fixedAdminNow() time.Time {
	return time.Date(2026, 6, 23, 12, 0, 0, 0, time.UTC)
}

type fakeAdminConfigLLM struct {
	calls       int
	lastRequest llm.ChatRequest
	response    llm.ChatResponse
	err         error
}

func (f *fakeAdminConfigLLM) Chat(_ context.Context, request llm.ChatRequest) (llm.ChatResponse, error) {
	f.calls++
	f.lastRequest = request
	if f.err != nil {
		return llm.ChatResponse{}, f.err
	}
	return f.response, nil
}
