package handler

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"messagefeed/internal/metrics"

	"github.com/gin-gonic/gin"
	dto "github.com/prometheus/client_model/go"
)

func TestSanitizeAccessLogPathRedactsWebhookToken(t *testing.T) {
	if got := sanitizeAccessLogPath("/api/v1/webhooks/triggers/secret-token-123"); got != "/api/v1/webhooks/triggers/[REDACTED]" {
		t.Fatalf("sanitizeAccessLogPath() = %q", got)
	}
	if got := sanitizeAccessLogPath("/api/v1/feeds"); got != "/api/v1/feeds" {
		t.Fatalf("sanitizeAccessLogPath() normal path = %q", got)
	}
}

func TestAccessLogDoesNotLogWebhookPlaintextToken(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	router := gin.New()
	router.Use(AccessLog(logger))
	router.POST("/api/v1/webhooks/triggers/:token", func(c *gin.Context) { c.Status(http.StatusOK) })

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/triggers/super-secret-token", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status code = %d, want 200", recorder.Code)
	}
	logged := buf.String()
	if strings.Contains(logged, "super-secret-token") {
		t.Fatalf("access log leaked token: %s", logged)
	}
	if !strings.Contains(logged, "/api/v1/webhooks/triggers/[REDACTED]") {
		t.Fatalf("access log missing redacted path: %s", logged)
	}
}

func TestAccessLogUsesUnmatchedMetricPath(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	router := gin.New()
	router.Use(AccessLog(logger))
	router.GET("/healthz", func(c *gin.Context) { c.Status(http.StatusOK) })

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/does-not-exist", nil))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status code = %d, want 404", recorder.Code)
	}

	counter, err := metrics.HTTPRequestsTotal.GetMetricWithLabelValues(http.MethodGet, "unmatched", http.StatusText(http.StatusNotFound))
	if err != nil {
		t.Fatalf("counter lookup error = %v", err)
	}
	metric := &dto.Metric{}
	if err := counter.Write(metric); err != nil {
		t.Fatalf("write metric error = %v", err)
	}
	if value := metric.GetCounter().GetValue(); value < 1 {
		t.Fatalf("unmatched 指标计数 = %v，期望至少 1", value)
	}
}
