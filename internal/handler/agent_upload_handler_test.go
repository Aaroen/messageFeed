package handler

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	"messagefeed/internal/domain"
	"messagefeed/internal/service"
)

const handlerTestTinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8AAAwAB/AF/1wH0WQAAAABJRU5ErkJggg=="

type fakeAgentUploadService struct {
	payload  []byte
	mimeType string
	err      error
	filename string
	auth     service.CurrentAuth
}

func (f *fakeAgentUploadService) OpenAgentUpload(_ context.Context, auth service.CurrentAuth, filename string) ([]byte, string, error) {
	f.auth = auth
	f.filename = filename
	return f.payload, f.mimeType, f.err
}

func TestAgentTaskRouteAcceptsImagesWithoutText(t *testing.T) {
	fakeService := &fakeAgentTaskService{
		result: service.ReceiveWebAgentTaskResult{
			Session: service.AgentSessionResponse{ID: 3},
			Turn:    service.AgentTurnResponse{ID: 4, Status: string(domain.AgentTurnStatusQueued)},
		},
	}
	router := newTestRouter(t, RouterOptions{
		AuthService:      fakeAuthEndpointService{auth: service.CurrentAuth{Authenticated: true, User: domain.User{ID: 9}}},
		AgentTaskService: fakeService,
	})

	body := bytes.NewBufferString(`{"session_id":3,"channel":"web","images":[{"data":"` + handlerTestTinyPNG + `","mime_type":"image/png","name":"shot.png"}]}`)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/agent/tasks", body)
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "token"})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status code = %d, want %d, body = %s", recorder.Code, http.StatusCreated, recorder.Body.String())
	}
	if len(fakeService.input.Images) != 1 || fakeService.input.Images[0].MimeType != "image/png" {
		t.Fatalf("images not propagated: %#v", fakeService.input.Images)
	}
	if fakeService.input.Message != "" {
		t.Fatalf("message should stay empty for images-only turn, got %q", fakeService.input.Message)
	}
}

func TestAgentTaskRouteRequiresImagesOrMessage(t *testing.T) {
	router := newTestRouter(t, RouterOptions{
		AuthService:      fakeAuthEndpointService{auth: service.CurrentAuth{Authenticated: true, User: domain.User{ID: 1}}},
		AgentTaskService: &fakeAgentTaskService{},
	})
	request := httptest.NewRequest(http.MethodPost, "/api/v1/agent/tasks", bytes.NewBufferString(`{"message":"  "}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "token"})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status code = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
}

func TestAgentUploadRouteServesOwnedImage(t *testing.T) {
	payload, err := base64.StdEncoding.DecodeString(handlerTestTinyPNG)
	if err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	upload := &fakeAgentUploadService{payload: payload, mimeType: "image/png"}
	router := newTestRouter(t, RouterOptions{
		AuthService:        fakeAuthEndpointService{auth: service.CurrentAuth{Authenticated: true, User: domain.User{ID: 11}}},
		AgentUploadService: upload,
	})

	request := httptest.NewRequest(http.MethodGet, "/api/v1/agent/uploads/2b1f0e3c-1111-4222-8333-444455556666.png", nil)
	request.AddCookie(&http.Cookie{Name: "messagefeed_session", Value: "token"})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status code = %d, want 200, body = %s", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Content-Type"); got != "image/png" {
		t.Fatalf("content type = %q", got)
	}
	if got := recorder.Header().Get("Cache-Control"); got != "private, max-age=86400" {
		t.Fatalf("cache control = %q", got)
	}
	if upload.auth.User.ID != 11 || upload.filename != "2b1f0e3c-1111-4222-8333-444455556666.png" {
		t.Fatalf("unexpected auth/filename: %+v %q", upload.auth, upload.filename)
	}
}

func TestAgentUploadRouteRequiresLogin(t *testing.T) {
	router := newTestRouter(t, RouterOptions{
		AuthService:        fakeAuthEndpointService{auth: service.CurrentAuth{Authenticated: false}},
		AgentUploadService: &fakeAgentUploadService{payload: []byte("x"), mimeType: "image/png"},
	})
	request := httptest.NewRequest(http.MethodGet, "/api/v1/agent/uploads/2b1f0e3c-1111-4222-8333-444455556666.png", nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status code = %d, want 401", recorder.Code)
	}
}
