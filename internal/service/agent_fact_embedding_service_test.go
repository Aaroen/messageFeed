package service

import (
	"testing"

	"messagefeed/internal/domain"
)

func TestEmbeddingStatusReadyRequiresMatchingModel(test *testing.T) {
	svc := &agentFactEmbeddingService{model: "nemotron-3.5-embed-8b"}
	fact := domain.AgentFactArchiveIndex{
		ContextualText: "用户 偏好 Slack 纯文本",
		Embedding: domain.AgentJSON{
			"status":       string(domain.AgentFactEmbeddingStatusReady),
			"content_hash": embeddingContentHash(normalizeEmbeddingInput("用户 偏好 Slack 纯文本")),
			"model":        "Qwen/Qwen3-Embedding-8B",
		},
	}
	if svc.embeddingStatusReadyForCurrentHash(fact) {
		test.Fatal("旧模型残留的 ready 状态不允许阻止重算")
	}
	fact.Embedding["model"] = "nemotron-3.5-embed-8b"
	if !svc.embeddingStatusReadyForCurrentHash(fact) {
		test.Fatal("模型与哈希都匹配时应判定为已就绪")
	}
	fact.Embedding["model"] = "nvidia/nemotron-3.5-embed-8b"
	if svc.embeddingStatusReadyForCurrentHash(fact) {
		test.Fatal("上游返回的模型名与配置模型名不一致时应重算")
	}
	fact.Embedding["content_hash"] = embeddingContentHash(normalizeEmbeddingInput("内容已变化"))
	if svc.embeddingStatusReadyForCurrentHash(fact) {
		test.Fatal("正文变化后应重算")
	}
}
