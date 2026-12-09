package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"messagefeed/internal/domain"
	"messagefeed/internal/service"
)

func TestAgentSessionRenameAndPasswordlessDelete(t *testing.T) {
	fakeSvc := &fakeAgentProgressService{}
	router := newTestRouter(t, RouterOptions{
		AuthService: fakeAuthEndpointService{
			auth: service.CurrentAuth{Authenticated: true, User: domain.User{ID: 7}},
		},
		AgentSessionService: fakeSvc,
	})

	renameReq := httptest.NewRequest(http.MethodPatch, "/api/v1/agent/sessions/12", bytes.NewBufferString(`{"title":"每周订阅整理"}`))
	renameReq.Header.Set("Content-Type", "application/json")
	renameReq.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "token"})
	renameRec := httptest.NewRecorder()
	router.ServeHTTP(renameRec, renameReq)
	if renameRec.Code != http.StatusOK {
		t.Fatalf("rename status = %d, want 200, body = %s", renameRec.Code, renameRec.Body.String())
	}
	var renameResp struct {
		Data service.AgentSessionResponse `json:"data"`
	}
	if err := json.Unmarshal(renameRec.Body.Bytes(), &renameResp); err != nil {
		t.Fatalf("decode rename: %v", err)
	}
	if renameResp.Data.ID != 12 || renameResp.Data.Title != "每周订阅整理" {
		t.Fatalf("rename response = %#v", renameResp.Data)
	}

	delReq := httptest.NewRequest(http.MethodDelete, "/api/v1/agent/sessions/12", nil)
	delReq.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "token"})
	delRec := httptest.NewRecorder()
	router.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusOK {
		t.Fatalf("passwordless delete status = %d, want 200, body = %s", delRec.Code, delRec.Body.String())
	}
}
