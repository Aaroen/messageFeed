package handler

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"messagefeed/internal/domain"
	"messagefeed/internal/observability"
	"messagefeed/internal/service"

	"github.com/gin-gonic/gin"
)

// agentTaskMaxBodyBytes 允许一次上传最多 4 张图片（base64 膨胀后约 20MB）。
const agentTaskMaxBodyBytes = 20 << 20

type agentTaskService interface {
	ReceiveWebAgentTask(ctx context.Context, auth service.CurrentAuth, input service.ReceiveWebAgentTaskInput) (service.ReceiveWebAgentTaskResult, error)
	StopAgentPlan(ctx context.Context, auth service.CurrentAuth, planID int64, input service.StopAgentPlanInput) (service.StopAgentPlanResult, error)
}

type agentTaskHandler struct {
	service agentTaskService
}

type createAgentTaskRequest struct {
	Message         string                         `json:"message"`
	SessionID       int64                          `json:"session_id"`
	Channel         string                         `json:"channel"`
	ModelConfigID   int64                          `json:"model_config_id"`
	Model           string                         `json:"model"`
	ReasoningEffort string                         `json:"reasoning_effort"`
	ContextItem     *service.AgentContextItemInput `json:"context_item,omitempty"`
	WebSearchMode   string                         `json:"web_search_mode,omitempty"`
	Images          []domain.AgentImageInput       `json:"images,omitempty"`
}

type stopAgentPlanRequest struct {
	Reason string `json:"reason"`
}

func registerAgentTaskRoutes(router *gin.RouterGroup, taskService agentTaskService) {
	handler := agentTaskHandler{service: taskService}
	agent := router.Group("/agent")
	agent.POST("/tasks", handler.create)
	agent.POST("/plans/:plan_id/stop", handler.stopPlan)
}

func (h agentTaskHandler) create(c *gin.Context) {
	if h.service == nil {
		Error(c, http.StatusServiceUnavailable, http.StatusServiceUnavailable, "agent task service unavailable")
		return
	}
	var request createAgentTaskRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, agentTaskMaxBodyBytes)
	if err := c.ShouldBindJSON(&request); err != nil {
		Error(c, http.StatusBadRequest, http.StatusBadRequest, "invalid request body")
		return
	}
	if strings.TrimSpace(request.Message) == "" && len(request.Images) == 0 {
		Error(c, http.StatusBadRequest, http.StatusBadRequest, "message or images is required")
		return
	}
	result, err := h.service.ReceiveWebAgentTask(c.Request.Context(), currentAuth(c), service.ReceiveWebAgentTaskInput{
		Message:         request.Message,
		SessionID:       request.SessionID,
		Channel:         request.Channel,
		RequestID:       requestID(c),
		TraceID:         observability.TraceID(c.Request.Context()),
		ModelConfigID:   request.ModelConfigID,
		Model:           request.Model,
		ReasoningEffort: request.ReasoningEffort,
		ContextItem:     request.ContextItem,
		WebSearchMode:   request.WebSearchMode,
		Images:          request.Images,
	})
	if err != nil {
		RenderError(c, err, "create agent task failed")
		return
	}
	if result.ProcessingAsync {
		Accepted(c, result)
		return
	}
	Created(c, result)
}

func (h agentTaskHandler) stopPlan(c *gin.Context) {
	if h.service == nil {
		Error(c, http.StatusServiceUnavailable, http.StatusServiceUnavailable, "agent task service unavailable")
		return
	}
	planID, err := strconv.ParseInt(c.Param("plan_id"), 10, 64)
	if err != nil || planID < 1 {
		Error(c, http.StatusBadRequest, http.StatusBadRequest, "invalid agent plan id")
		return
	}
	var request stopAgentPlanRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		Error(c, http.StatusBadRequest, http.StatusBadRequest, "invalid request body")
		return
	}
	result, err := h.service.StopAgentPlan(c.Request.Context(), currentAuth(c), planID, service.StopAgentPlanInput{
		Reason: request.Reason,
	})
	if err != nil {
		RenderError(c, err, "stop agent plan failed")
		return
	}
	Success(c, result)
}
