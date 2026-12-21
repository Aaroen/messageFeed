package handler

import (
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"messagefeed/internal/metrics"
	"messagefeed/internal/observability"

	"github.com/gin-gonic/gin"
	"github.com/rs/cors"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

const requestIDHeader = "X-Request-ID"

// RequestID 为每个请求设置稳定的 request id。
// 如果上游已经提供 X-Request-ID，则沿用该值，便于跨代理链路排查。
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		requestID := c.GetHeader(requestIDHeader)
		if requestID == "" {
			requestID = newRequestID()
		}

		c.Set(requestIDKey, requestID)
		c.Request = c.Request.WithContext(observability.WithRequestID(c.Request.Context(), requestID))
		c.Header(requestIDHeader, requestID)
		c.Next()
	}
}

// CORS 允许本地 Vite 开发服务器以及配置的分离式前端 Origin 跨域调用 API。
func CORS(extraAllowedOrigins ...string) gin.HandlerFunc {
	allowedOrigins := map[string]struct{}{
		"http://localhost:5173":  {},
		"http://127.0.0.1:5173":  {},
		"http://[::1]:5173":      {},
		"http://[::1]:5173/":     {},
		"http://localhost:5173/": {},
	}
	for _, rawOrigin := range extraAllowedOrigins {
		if normalized := normalizeCORSOrigin(rawOrigin); normalized != "" {
			allowedOrigins[normalized] = struct{}{}
		}
	}
	handler := cors.New(cors.Options{
		AllowOriginFunc: func(origin string) bool {
			if _, ok := allowedOrigins[origin]; ok {
				return true
			}
			normalized := normalizeCORSOrigin(origin)
			if normalized == "" {
				return false
			}
			_, ok := allowedOrigins[normalized]
			return ok
		},
		AllowedMethods: []string{
			http.MethodGet,
			http.MethodPost,
			http.MethodPut,
			http.MethodPatch,
			http.MethodDelete,
			http.MethodOptions,
		},
		AllowedHeaders: []string{
			"Authorization",
			"Content-Type",
			"Accept",
			"Origin",
			requestIDHeader,
			"X-Requested-With",
			"Cache-Control",
			"Last-Event-ID",
		},
		ExposedHeaders: []string{
			requestIDHeader,
		},
		AllowCredentials: true,
		MaxAge:           int((12 * time.Hour).Seconds()),
	})

	return func(c *gin.Context) {
		// 头字段名大小写不敏感，rs/cors 只接受小写形式，这里统一归一化。
		if raw := c.Request.Header.Get("Access-Control-Request-Headers"); raw != "" {
			c.Request.Header.Set("Access-Control-Request-Headers", strings.ToLower(raw))
		}
		handler.ServeHTTP(c.Writer, c.Request, func(_ http.ResponseWriter, request *http.Request) {
			c.Request = request
			c.Next()
		})
		if c.Request.Method == http.MethodOptions && c.Request.Header.Get("Access-Control-Request-Method") != "" {
			c.Abort()
		}
	}
}

func normalizeCORSOrigin(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return ""
	}
	return strings.ToLower(parsed.Scheme) + "://" + strings.ToLower(parsed.Host)
}

func isAllowedBrowserFetch(c *gin.Context, allowedOrigins []string) bool {
	if c == nil || c.Request == nil {
		return false
	}
	allowedSet := make(map[string]struct{}, len(allowedOrigins))
	for _, rawOrigin := range allowedOrigins {
		if normalized := normalizeCORSOrigin(rawOrigin); normalized != "" {
			allowedSet[normalized] = struct{}{}
		}
	}
	site := strings.TrimSpace(c.GetHeader("Sec-Fetch-Site"))
	origin := strings.TrimSpace(c.GetHeader("Origin"))
	normalizedOrigin := normalizeCORSOrigin(origin)

	originAllowed := func() bool {
		if origin == "" {
			return true
		}
		if normalizedOrigin == "" {
			return false
		}
		parsed, err := url.Parse(origin)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return false
		}
		if c.Request.Host != "" && strings.EqualFold(parsed.Host, c.Request.Host) {
			return true
		}
		_, ok := allowedSet[normalizedOrigin]
		return ok
	}

	switch site {
	case "", "same-origin", "none":
		return originAllowed()
	case "same-site", "cross-site":
		if origin == "" || normalizedOrigin == "" {
			return false
		}
		_, ok := allowedSet[normalizedOrigin]
		return ok
	default:
		return false
	}
}

// requireBrowserFetchOrigin 拒绝非只读方法的跨站请求，弥补 cookie 宽松模式下的 CSRF 缺口。
func requireBrowserFetchOrigin(allowedOrigins []string) gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		default:
			c.Next()
			return
		}
		if !isAllowedBrowserFetch(c, allowedOrigins) {
			Error(c, http.StatusForbidden, http.StatusForbidden, "cross-site request blocked")
			c.Abort()
			return
		}
		c.Next()
	}
}

// requireLoopbackDirect 仅放行本机直连请求，避免 /metrics 经反向代理暴露到公网。
func requireLoopbackDirect() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !isLoopbackDirectRequest(c.Request) {
			Error(c, http.StatusForbidden, http.StatusForbidden, "metrics endpoint is restricted to local loopback access")
			c.Abort()
			return
		}
		c.Next()
	}
}

// isLoopbackDirectRequest 要求来源地址为回环且不携带任何代理转发头。
func isLoopbackDirectRequest(request *http.Request) bool {
	if request == nil {
		return false
	}
	for _, header := range []string{"CF-Connecting-IP", "X-Forwarded-For", "Forwarded", "X-Real-IP"} {
		if strings.TrimSpace(request.Header.Get(header)) != "" {
			return false
		}
	}
	host := strings.TrimSpace(request.RemoteAddr)
	if parsedHost, _, err := net.SplitHostPort(host); err == nil {
		host = parsedHost
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

const inboundWebhookPathPrefix = "/api/v1/webhooks/triggers/"

// sanitizeAccessLogPath 隐藏入站 Webhook 路径里的明文 token。
func sanitizeAccessLogPath(path string) string {
	if strings.HasPrefix(path, inboundWebhookPathPrefix) && len(path) > len(inboundWebhookPathPrefix) {
		return inboundWebhookPathPrefix + "[REDACTED]"
	}
	return path
}

// AccessLog 记录基础访问日志，并同步更新 HTTP Prometheus 指标。
func AccessLog(logger *slog.Logger) gin.HandlerFunc {
	if logger == nil {
		logger = slog.Default()
	}

	return func(c *gin.Context) {
		start := time.Now()
		c.Next()

		duration := time.Since(start)
		method := c.Request.Method
		logPath := sanitizeAccessLogPath(c.Request.URL.Path)
		metricPath := c.FullPath()
		if metricPath == "" {
			metricPath = "unmatched"
		}
		status := c.Writer.Status()
		ctx := c.Request.Context()
		traceID := observability.TraceID(ctx)
		spanID := observability.SpanID(ctx)
		if span := trace.SpanFromContext(ctx); span.SpanContext().IsValid() {
			span.SetAttributes(
				attribute.String("http.request_id", requestID(c)),
				attribute.Int("http.response.status_code", status),
			)
		}

		attrs := []any{
			"request_id", requestID(c),
			"trace_id", traceID,
			"span_id", spanID,
			"method", method,
			"path", logPath,
			"status", status,
			"duration_ms", duration.Milliseconds(),
		}
		if status >= http.StatusBadRequest {
			if errorCode, ok := c.Get(errorCodeKey); ok {
				attrs = append(attrs, "error_code", errorCode)
			}
			if errorMessage, ok := c.Get(errorMessageKey); ok {
				attrs = append(attrs, "error_message", errorMessage)
			}
		}

		if status < http.StatusBadRequest && isRoutineObservationPath(logPath) {
			logger.Debug("http request", attrs...)
		} else {
			logger.Info("http request", attrs...)
		}

		metrics.HTTPRequestsTotal.WithLabelValues(method, metricPath, http.StatusText(status)).Inc()
		metrics.HTTPRequestDuration.WithLabelValues(method, metricPath).Observe(duration.Seconds())
		if c.Request.ContentLength > 0 {
			metrics.HTTPRequestSize.WithLabelValues(method, metricPath).Observe(float64(c.Request.ContentLength))
		}
		if responseSize := c.Writer.Size(); responseSize > 0 {
			metrics.HTTPResponseSize.WithLabelValues(method, metricPath).Observe(float64(responseSize))
		}
	}
}

func isRoutineObservationPath(path string) bool {
	return path == "/healthz" || path == "/metrics"
}

// Recovery 将 panic 转换为统一错误响应，同时保留结构化日志。
func Recovery(logger *slog.Logger) gin.HandlerFunc {
	if logger == nil {
		logger = slog.Default()
	}

	return gin.CustomRecovery(func(c *gin.Context, recovered any) {
		logger.Error(
			"http handler panic",
			"request_id", requestID(c),
			"trace_id", observability.TraceID(c.Request.Context()),
			"span_id", observability.SpanID(c.Request.Context()),
			"method", c.Request.Method,
			"path", c.Request.URL.Path,
			"panic", recovered,
		)
		Error(c, http.StatusInternalServerError, http.StatusInternalServerError, "internal server error")
	})
}

func newRequestID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return time.Now().UTC().Format("20060102150405.000000000")
	}
	return hex.EncodeToString(b[:])
}
