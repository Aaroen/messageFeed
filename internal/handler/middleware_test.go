package handler

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"messagefeed/internal/metrics"

	"github.com/gin-gonic/gin"
	dto "github.com/prometheus/client_model/go"
)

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
