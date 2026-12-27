package handler

import (
	"context"
	"net/http"
	"strconv"

	"messagefeed/internal/service"

	"github.com/gin-gonic/gin"
)

type agentEventWatchService interface {
	GetSettings(ctx context.Context, auth service.CurrentAuth) (service.AgentEventWatchSettingsResponse, error)
	UpdateSettings(ctx context.Context, auth service.CurrentAuth, input service.UpdateAgentEventWatchSettingsInput) (service.AgentEventWatchSettingsResponse, error)
	ListClusters(ctx context.Context, auth service.CurrentAuth, status string, limit int) ([]service.AgentEventClusterResponse, error)
	GetClusterDetail(ctx context.Context, auth service.CurrentAuth, clusterID int64) (service.AgentEventClusterDetailResponse, error)
	TriggerManualResearch(ctx context.Context, auth service.CurrentAuth, clusterID int64) (service.AgentEventClusterResponse, error)
	RedeliverCluster(ctx context.Context, auth service.CurrentAuth, clusterID int64) (service.AgentEventClusterResponse, error)
}

type agentEventWatchHandler struct {
	service agentEventWatchService
}

func registerAgentEventWatchRoutes(router *gin.RouterGroup, watch agentEventWatchService) {
	if router == nil {
		return
	}
	h := agentEventWatchHandler{service: watch}
	group := router.Group("/agent/event-watch")
	group.GET("/settings", h.getSettings)
	group.PATCH("/settings", h.updateSettings)
	group.GET("/clusters", h.listClusters)
	group.GET("/clusters/:id", h.getCluster)
	group.POST("/clusters/:id/research", h.triggerResearch)
	group.POST("/clusters/:id/redeliver", h.redeliverCluster)
}

func (h agentEventWatchHandler) getSettings(c *gin.Context) {
	if h.service == nil {
		Error(c, http.StatusServiceUnavailable, http.StatusServiceUnavailable, "event watch service unavailable")
		return
	}
	res, err := h.service.GetSettings(c.Request.Context(), currentAuth(c))
	if err != nil {
		RenderError(c, err, "get event watch settings failed")
		return
	}
	Success(c, res)
}

func (h agentEventWatchHandler) updateSettings(c *gin.Context) {
	if h.service == nil {
		Error(c, http.StatusServiceUnavailable, http.StatusServiceUnavailable, "event watch service unavailable")
		return
	}
	var req service.UpdateAgentEventWatchSettingsInput
	if err := c.ShouldBindJSON(&req); err != nil {
		Error(c, http.StatusBadRequest, http.StatusBadRequest, "invalid request body")
		return
	}
	res, err := h.service.UpdateSettings(c.Request.Context(), currentAuth(c), req)
	if err != nil {
		RenderError(c, err, "update event watch settings failed")
		return
	}
	Success(c, res)
}

func (h agentEventWatchHandler) listClusters(c *gin.Context) {
	if h.service == nil {
		Error(c, http.StatusServiceUnavailable, http.StatusServiceUnavailable, "event watch service unavailable")
		return
	}
	status := c.Query("status")
	limit := 30
	if raw := c.Query("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	res, err := h.service.ListClusters(c.Request.Context(), currentAuth(c), status, limit)
	if err != nil {
		RenderError(c, err, "list event clusters failed")
		return
	}
	Success(c, res)
}

func (h agentEventWatchHandler) getCluster(c *gin.Context) {
	if h.service == nil {
		Error(c, http.StatusServiceUnavailable, http.StatusServiceUnavailable, "event watch service unavailable")
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id < 1 {
		Error(c, http.StatusBadRequest, http.StatusBadRequest, "invalid cluster id")
		return
	}
	res, err := h.service.GetClusterDetail(c.Request.Context(), currentAuth(c), id)
	if err != nil {
		RenderError(c, err, "get event cluster detail failed")
		return
	}
	Success(c, res)
}

func (h agentEventWatchHandler) triggerResearch(c *gin.Context) {
	if h.service == nil {
		Error(c, http.StatusServiceUnavailable, http.StatusServiceUnavailable, "event watch service unavailable")
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id < 1 {
		Error(c, http.StatusBadRequest, http.StatusBadRequest, "invalid cluster id")
		return
	}
	res, err := h.service.TriggerManualResearch(c.Request.Context(), currentAuth(c), id)
	if err != nil {
		RenderError(c, err, "trigger event cluster research failed")
		return
	}
	Success(c, res)
}

func (h agentEventWatchHandler) redeliverCluster(c *gin.Context) {
	if h.service == nil {
		Error(c, http.StatusServiceUnavailable, http.StatusServiceUnavailable, "event watch service unavailable")
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id < 1 {
		Error(c, http.StatusBadRequest, http.StatusBadRequest, "invalid cluster id")
		return
	}
	res, err := h.service.RedeliverCluster(c.Request.Context(), currentAuth(c), id)
	if err != nil {
		RenderError(c, err, "redeliver event cluster failed")
		return
	}
	Success(c, res)
}
