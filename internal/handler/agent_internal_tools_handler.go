package handler

import (
	"context"
	"crypto/subtle"
	"net"
	"net/http"
	"strings"

	"messagefeed/internal/service"

	"github.com/gin-gonic/gin"
)

const internalAgentTokenHeader = "X-Internal-Agent-Token"

type agentInternalToolsService interface {
	ExecuteInternalTool(ctx context.Context, input service.ExecuteInternalToolInput) (service.ExecuteInternalToolResult, error)
}

type agentInternalToolsHandler struct {
	service       agentInternalToolsService
	internalToken string
}

func registerInternalAgentToolRoutes(router *gin.Engine, toolService agentInternalToolsService, internalToken string) {
	if router == nil {
		return
	}
	handler := agentInternalToolsHandler{
		service:       toolService,
		internalToken: strings.TrimSpace(internalToken),
	}
	router.POST("/internal/agent-tools/execute", handler.execute)
}

func (h agentInternalToolsHandler) execute(c *gin.Context) {
	if h.internalToken == "" {
		Error(c, http.StatusNotFound, http.StatusNotFound, "internal agent tools disabled")
		return
	}
	if c.Request.TLS != nil || !isLoopbackRemoteAddr(c.Request.RemoteAddr) || hasForwardedProxyHeaders(c.Request) {
		Error(c, http.StatusForbidden, http.StatusForbidden, "loopback access only")
		return
	}
	providedToken := strings.TrimSpace(c.GetHeader(internalAgentTokenHeader))
	if providedToken == "" || subtle.ConstantTimeCompare([]byte(providedToken), []byte(h.internalToken)) != 1 {
		Error(c, http.StatusUnauthorized, http.StatusUnauthorized, "invalid internal agent token")
		return
	}
	if h.service == nil {
		Error(c, http.StatusServiceUnavailable, http.StatusServiceUnavailable, "agent internal tools service unavailable")
		return
	}
	var input service.ExecuteInternalToolInput
	if err := c.ShouldBindJSON(&input); err != nil {
		Error(c, http.StatusBadRequest, http.StatusBadRequest, "invalid request body")
		return
	}
	result, err := h.service.ExecuteInternalTool(c.Request.Context(), input)
	if err != nil {
		RenderError(c, err, "execute internal agent tool failed")
		return
	}
	Success(c, result)
}

func isLoopbackRemoteAddr(remoteAddr string) bool {
	trimmed := strings.TrimSpace(remoteAddr)
	if trimmed == "" {
		return false
	}
	host, _, err := net.SplitHostPort(trimmed)
	if err != nil {
		host = trimmed
	}
	host = strings.Trim(host, "[]")
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func hasForwardedProxyHeaders(req *http.Request) bool {
	if req == nil {
		return false
	}
	for _, header := range []string{"Cf-Connecting-Ip", "Cf-Ray", "X-Forwarded-For", "Forwarded"} {
		if strings.TrimSpace(req.Header.Get(header)) != "" {
			return true
		}
	}
	return false
}
