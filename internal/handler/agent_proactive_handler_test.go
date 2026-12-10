package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"messagefeed/internal/service"

	"github.com/gin-gonic/gin"
)

type fakeAgentProactiveHandlerService struct {
	listRes   service.AgentProactiveListResponse
	createRes service.AgentProactiveRuleResponse
	updateRes service.AgentProactiveRuleResponse
	runRes    service.AgentProactiveRunResponse
	deletedID int64
}

func (f *fakeAgentProactiveHandlerService) ListRules(context.Context, service.CurrentAuth) (service.AgentProactiveListResponse, error) {
	return f.listRes, nil
}

func (f *fakeAgentProactiveHandlerService) CreateRule(_ context.Context, _ service.CurrentAuth, input service.CreateAgentProactiveRuleInput) (service.AgentProactiveRuleResponse, error) {
	f.createRes.Name = input.Name
	return f.createRes, nil
}

func (f *fakeAgentProactiveHandlerService) UpdateRule(_ context.Context, _ service.CurrentAuth, ruleID int64, input service.UpdateAgentProactiveRuleInput) (service.AgentProactiveRuleResponse, error) {
	f.updateRes.ID = ruleID
	if input.Enabled != nil {
		f.updateRes.Enabled = *input.Enabled
	}
	return f.updateRes, nil
}

func (f *fakeAgentProactiveHandlerService) DeleteRule(_ context.Context, _ service.CurrentAuth, ruleID int64) error {
	f.deletedID = ruleID
	return nil
}

func (f *fakeAgentProactiveHandlerService) RunRuleNow(_ context.Context, _ service.CurrentAuth, ruleID int64) (service.AgentProactiveRunResponse, error) {
	f.runRes.RuleID = ruleID
	return f.runRes, nil
}

func newTestProactiveRouter(svc agentProactiveService) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	api := r.Group("/api/v1")
	registerAgentProactiveRoutes(api, svc)
	return r
}

func TestAgentProactiveHandlerRoutes(t *testing.T) {
	svc := &fakeAgentProactiveHandlerService{
		listRes: service.AgentProactiveListResponse{
			Rules: []service.AgentProactiveRuleResponse{{ID: 1, Name: "每日日报", Enabled: true}},
		},
		createRes: service.AgentProactiveRuleResponse{ID: 2, Enabled: true},
		updateRes: service.AgentProactiveRuleResponse{ID: 2},
		runRes:    service.AgentProactiveRunResponse{ID: 9, Status: "pushed"},
	}
	r := newTestProactiveRouter(svc)

	t.Run("GET list", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/agent/proactive-rules", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET status=%d body=%s", rec.Code, rec.Body.String())
		}
	})

	t.Run("POST create", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/agent/proactive-rules", bytes.NewBufferString(`{"name":"AI 日报","rule_type":"daily_digest","schedule_cron":"0 8 * * *"}`))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST status=%d body=%s", rec.Code, rec.Body.String())
		}
		var env struct {
			Data service.AgentProactiveRuleResponse `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || env.Data.Name != "AI 日报" {
			t.Fatalf("unexpected create resp: %s err=%v", rec.Body.String(), err)
		}
	})

	t.Run("PATCH update, POST run, DELETE", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/agent/proactive-rules/2", bytes.NewBufferString(`{"enabled":false}`))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("PATCH status=%d", rec.Code)
		}

		reqRun := httptest.NewRequest(http.MethodPost, "/api/v1/agent/proactive-rules/2/run", nil)
		recRun := httptest.NewRecorder()
		r.ServeHTTP(recRun, reqRun)
		if recRun.Code != http.StatusOK {
			t.Fatalf("RUN status=%d", recRun.Code)
		}

		reqDel := httptest.NewRequest(http.MethodDelete, "/api/v1/agent/proactive-rules/2", nil)
		recDel := httptest.NewRecorder()
		r.ServeHTTP(recDel, reqDel)
		if recDel.Code != http.StatusOK || svc.deletedID != 2 {
			t.Fatalf("DELETE status=%d deletedID=%d", recDel.Code, svc.deletedID)
		}
	})
}
