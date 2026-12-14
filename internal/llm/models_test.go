package llm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestDecodeModelCatalogReasoningLevels(test *testing.T) {
	models, err := decodeModelCatalog(strings.NewReader(`{"data":[{"id":"flat","reasoning_levels":["minimal","low","medium","high"]},{"id":"objects","supported_reasoning_levels":[{"effort":"high"},{"effort":"max"}]},{"id":"plain","reasoning":true}]}`))
	if err != nil || len(models) != 3 {
		test.Fatalf("读取模型目录失败：%v", err)
	}
	if !slices.Equal(models[0].ReasoningLevels, []string{"minimal", "low", "medium", "high"}) || !slices.Equal(models[1].ReasoningLevels, []string{"high", "max"}) || len(models[2].ReasoningLevels) != 0 {
		test.Fatalf("模型目录档位与供应商声明不一致：%v", models)
	}
}

func TestDecodeModelCatalog(test *testing.T) {
	models, err := decodeModelCatalog(strings.NewReader(`{"object":"list","data":[{"id":"group/deepseek-flash","owned_by":"group","reasoning":true}],"has_more":false}`))
	if err != nil || len(models) != 1 || models[0].ID != "group/deepseek-flash" || models[0].OwnedBy != "group" {
		test.Fatalf("通用模型目录解析失败：%v", err)
	}
	for _, input := range []string{`{}`, `{"data":null}`, `{"data":[{"id":""}]}`, `{"data":[{"id":" model"}]}`, `{"data":[{"id":"same"},{"id":"same"}]}`, `{"data":[]}invalid`, strings.Repeat(" ", (4<<20)+1)} {
		if _, err := decodeModelCatalog(strings.NewReader(input)); err == nil {
			test.Fatal("无效模型目录没有被拒绝")
		}
	}
	if models, err := decodeModelCatalog(strings.NewReader(`{"data":[]}`)); err != nil || len(models) != 0 {
		test.Fatal("有效空目录解析失败")
	}
}

func TestLLMUserAgentHeaders(t *testing.T) {
	var agents []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		agents = append(agents, r.Method+" "+r.URL.Path+"="+r.Header.Get("User-Agent"))
		switch r.URL.Path {
		case "/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"test-model"}]}`))
		case "/embeddings":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[0.1,0.2]}],"model":"test-embed"}`))
		case "/chat/completions":
			body := make([]byte, r.ContentLength)
			if r.ContentLength > 0 {
				_, _ = r.Body.Read(body)
			}
			if strings.Contains(string(body), `"stream":true`) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = w.Write([]byte("data: {\"id\":\"chat_1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\n"))
				_, _ = w.Write([]byte("data: [DONE]\n\n"))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"chat_1","model":"test-model","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	if _, err := FetchModels(context.Background(), server.URL, "k", true); err != nil {
		t.Fatalf("FetchModels() error = %v", err)
	}

	client, err := NewOpenAICompatibleClient(OpenAICompatibleConfig{
		Provider:     "magpie",
		BaseURL:      server.URL,
		APIKey:       "k",
		Model:        "test-model",
		ProtocolMode: "chat_completions",
		HTTPClient:   server.Client(),
	})
	if err != nil {
		t.Fatalf("NewOpenAICompatibleClient() error = %v", err)
	}
	if _, err := client.Chat(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "hi"}}}); err != nil {
		t.Fatalf("non-stream Chat() error = %v", err)
	}
	if _, err := client.Chat(context.Background(), ChatRequest{
		Messages:  []ChatMessage{{Role: "user", Content: "hi"}},
		UserAgent: GuestUserAgent,
		OnEvent:   func(StreamEvent) error { return nil },
	}); err != nil {
		t.Fatalf("stream Chat() error = %v", err)
	}

	embedClient, err := NewOpenAICompatibleEmbeddingClient(OpenAICompatibleEmbeddingConfig{
		Provider:   "magpie",
		BaseURL:    server.URL,
		APIKey:     "k",
		Model:      "test-embed",
		HTTPClient: server.Client(),
	})
	if err != nil {
		t.Fatalf("NewOpenAICompatibleEmbeddingClient() error = %v", err)
	}
	if _, err := embedClient.Embed(context.Background(), EmbeddingRequest{Input: []string{"hi"}}); err != nil {
		t.Fatalf("Embed() error = %v", err)
	}

	want := []string{
		"GET /models=MF/1.0",
		"POST /chat/completions=MF/1.0",
		"POST /chat/completions=MFtmp/1.0",
		"POST /embeddings=MF/1.0",
	}
	if !slices.Equal(agents, want) {
		t.Fatalf("User-Agent headers = %v, want %v", agents, want)
	}
}
