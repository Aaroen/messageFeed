package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"messagefeed/internal/config"
	"messagefeed/internal/domain"
)

func TestAgentLLMConfigCodecDetectsForeignSecret(t *testing.T) {
	sealed, err := newAgentLLMConfigCodec("owner-password-era").Seal("sk-live-key")
	if err != nil {
		t.Fatalf("Seal() error = %v", err)
	}
	if _, err := newAgentLLMConfigCodec("owner-password-era").Open(sealed); err != nil {
		t.Fatalf("同密钥必须可解密，得到 %v", err)
	}
	for name, secret := range map[string]string{
		"密钥被替换": "rotated-config-secret",
		"密钥为空":  "",
	} {
		if _, err := newAgentLLMConfigCodec(secret).Open(sealed); err == nil {
			t.Fatalf("%s 时不得解密成功", name)
		} else if name == "密钥被替换" && appErrorCode(err) != "agent_llm_ciphertext_invalid" {
			t.Fatalf("密文不匹配错误码 = %q", appErrorCode(err))
		}
	}
	for name, ciphertext := range map[string]string{
		"缺少版本前缀":     "bm90LWEtY2lwaGVydGV4dA",
		"base64 非法":  "v1.!!!",
		"载荷短于 nonce": "v1.AAAA",
	} {
		if _, err := newAgentLLMConfigCodec("owner-password-era").Open(ciphertext); err == nil || appErrorCode(err) != "agent_llm_ciphertext_invalid" {
			t.Fatalf("%s 未被判定为密文非法：%v", name, err)
		}
	}
}

func TestAgentLLMConfigSecretPrefersLLMConfigSecret(t *testing.T) {
	cfg := config.Config{}
	cfg.LLM.ConfigSecret = "llm-config-secret"
	cfg.Auth.OwnerPassword = "owner-password"
	cfg.LLM.APIKey = "llm-api-key"
	if got := AgentLLMConfigSecretFromConfig(cfg); got != "llm-config-secret" {
		t.Fatalf("首选密钥 = %q", got)
	}
	cfg.LLM.ConfigSecret = "   "
	if got := AgentLLMConfigSecretFromConfig(cfg); got != "owner-password" {
		t.Fatalf("回退密钥 = %q", got)
	}
	cfg.Auth.OwnerPassword = ""
	if got := AgentLLMConfigSecretFromConfig(cfg); got != "llm-api-key" {
		t.Fatalf("次级回退密钥 = %q", got)
	}
}

// 回归：密文用回退密钥封装后，一旦 LLM_CONFIG_SECRET 被设置，思考档位读取必须报密文非法而不是 500。
func TestAgentReasoningLevelsReportsCiphertextInvalid(t *testing.T) {
	store := newAgentLLMConfigMemoryStore()
	store.configs[1] = domain.AgentLLMProviderConfig{
		ID:               1,
		UserID:           1,
		Name:             "magpie",
		Provider:         "magpie",
		BaseURL:          "https://llm.example.com/v1",
		Model:            "group/deepseek-flash",
		APIKeyCiphertext: mustSealAgentLLMKey(t, "owner-password", "sk-legacy-key"),
		Enabled:          true,
		IsDefault:        true,
		TimeoutSeconds:   10,
		MaxRetries:       1,
		CreatedAt:        fixedAgentLLMConfigNow(),
		UpdatedAt:        fixedAgentLLMConfigNow(),
	}
	models := &fakeAgentLLMModelStore{agentLLMConfigMemoryStore: store, models: []domain.AgentLLMModel{{ConfigID: 1, Model: "group/deepseek-flash", Enabled: true}}}
	svc := NewAgentLLMConfigService(models, WithAgentLLMConfigSecret("rotated-config-secret"))
	auth := CurrentAuth{Authenticated: true, User: domain.User{ID: 1}}

	if _, err := svc.ReasoningLevels(context.Background(), auth, false, 1, "group/deepseek-flash"); err == nil {
		t.Fatal("密钥不匹配时思考档位必须失败")
	} else if appErrorCode(err) != "agent_llm_ciphertext_invalid" {
		t.Fatalf("错误码 = %q，期望 agent_llm_ciphertext_invalid", appErrorCode(err))
	}
}

// 回归：密钥正确时思考档位必须返回供应商上报的档位，而不是空数组。
func TestAgentReasoningLevelsReturnsProviderLevels(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer sk-live-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{{
				"id":                         "group/deepseek-flash",
				"supported_reasoning_levels": []map[string]string{{"effort": "low"}, {"effort": "high"}, {"effort": "max"}},
			}},
		})
	}))
	defer server.Close()

	store := newAgentLLMConfigMemoryStore()
	store.configs[1] = domain.AgentLLMProviderConfig{
		ID:               1,
		UserID:           1,
		Name:             "magpie",
		Provider:         "magpie",
		BaseURL:          server.URL,
		Model:            "group/deepseek-flash",
		APIKeyCiphertext: mustSealAgentLLMKey(t, "current-config-secret", "sk-live-key"),
		Enabled:          true,
		IsDefault:        true,
		TimeoutSeconds:   10,
		MaxRetries:       1,
		CreatedAt:        fixedAgentLLMConfigNow(),
		UpdatedAt:        fixedAgentLLMConfigNow(),
	}
	models := &fakeAgentLLMModelStore{agentLLMConfigMemoryStore: store, models: []domain.AgentLLMModel{{ConfigID: 1, Model: "group/deepseek-flash", Enabled: true}}}
	svc := NewAgentLLMConfigService(models, WithAgentLLMConfigSecret("current-config-secret"), WithAgentLLMConfigAllowPrivateBaseURL(true))
	auth := CurrentAuth{Authenticated: true, User: domain.User{ID: 1}}

	levels, err := svc.ReasoningLevels(context.Background(), auth, false, 1, "group/deepseek-flash")
	if err != nil {
		t.Fatalf("ReasoningLevels() error = %v", err)
	}
	if len(levels) != 3 || levels[0] != "low" || levels[2] != "max" {
		t.Fatalf("思考档位 = %#v", levels)
	}
}

func mustSealAgentLLMKey(t *testing.T, secret, plaintext string) string {
	t.Helper()
	sealed, err := newAgentLLMConfigCodec(secret).Seal(plaintext)
	if err != nil {
		t.Fatalf("Seal() error = %v", err)
	}
	return sealed
}

type fakeAgentLLMModelStore struct {
	*agentLLMConfigMemoryStore
	models []domain.AgentLLMModel
}

func (s *fakeAgentLLMModelStore) ListAgentLLMModels(context.Context, int64, int64) ([]domain.AgentLLMModel, error) {
	return s.models, nil
}

func (s *fakeAgentLLMModelStore) SetAgentLLMModels(context.Context, int64, int64, []domain.AgentLLMModel) error {
	return nil
}

func (s *fakeAgentLLMModelStore) ListGuestAgentModels(context.Context) ([]domain.AgentLLMModel, error) {
	return nil, nil
}

func (s *fakeAgentLLMModelStore) GetGuestAgentModelConfig(context.Context, int64, string) (domain.AgentLLMProviderConfig, error) {
	return domain.AgentLLMProviderConfig{}, domain.ErrNotFound
}

func (s *fakeAgentLLMModelStore) ReserveGuestAgentRequest(context.Context, string, domain.AgentGuestTurn) (domain.AgentGuestTurn, error) {
	return domain.AgentGuestTurn{}, nil
}

func (s *fakeAgentLLMModelStore) CompleteGuestAgentRequest(context.Context, string, domain.AgentGuestTurn) error {
	return nil
}

func (s *fakeAgentLLMModelStore) ListGuestAgentHistory(context.Context, string) ([]domain.AgentGuestTurn, error) {
	return nil, nil
}
