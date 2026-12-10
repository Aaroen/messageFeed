package handler

import (
	"context"
	"net/http"
	"strconv"

	"messagefeed/internal/service"

	"github.com/gin-gonic/gin"
)

type agentProactiveService interface {
	ListRules(ctx context.Context, auth service.CurrentAuth) (service.AgentProactiveListResponse, error)
	CreateRule(ctx context.Context, auth service.CurrentAuth, input service.CreateAgentProactiveRuleInput) (service.AgentProactiveRuleResponse, error)
	UpdateRule(ctx context.Context, auth service.CurrentAuth, ruleID int64, input service.UpdateAgentProactiveRuleInput) (service.AgentProactiveRuleResponse, error)
	DeleteRule(ctx context.Context, auth service.CurrentAuth, ruleID int64) error
	RunRuleNow(ctx context.Context, auth service.CurrentAuth, ruleID int64) (service.AgentProactiveRunResponse, error)
}

type agentProactiveHandler struct {
	service agentProactiveService
}

type updateAgentProactiveRuleRequest struct {
	Name            *string   `json:"name"`
	RuleType        *string   `json:"rule_type"`
	TriggerKind     *string   `json:"trigger_kind"`
	SkillName       *string   `json:"skill_name"`
	ScheduleCron    *string   `json:"schedule_cron"`
	Timezone        *string   `json:"timezone"`
	PromptTemplate  *string   `json:"prompt_template"`
	Keywords        *[]string `json:"keywords"`
	TargetChannel   *string   `json:"target_channel"`
	CooldownMinutes *int      `json:"cooldown_minutes"`
	Enabled         *bool     `json:"enabled"`
}

func registerAgentProactiveRoutes(router *gin.RouterGroup, proactive agentProactiveService) {
	if router == nil {
		return
	}
	handler := agentProactiveHandler{service: proactive}
	agent := router.Group("/agent")
	agent.GET("/proactive-rules", handler.list)
	agent.POST("/proactive-rules", handler.create)
	agent.PATCH("/proactive-rules/:id", handler.update)
	agent.DELETE("/proactive-rules/:id", handler.delete)
	agent.POST("/proactive-rules/:id/run", handler.runNow)
}

func (h agentProactiveHandler) list(c *gin.Context) {
	if h.service == nil {
		Error(c, http.StatusServiceUnavailable, http.StatusServiceUnavailable, "agent proactive service unavailable")
		return
	}
	res, err := h.service.ListRules(c.Request.Context(), currentAuth(c))
	if err != nil {
		RenderError(c, err, "list agent proactive rules failed")
		return
	}
	Success(c, res)
}

func (h agentProactiveHandler) create(c *gin.Context) {
	if h.service == nil {
		Error(c, http.StatusServiceUnavailable, http.StatusServiceUnavailable, "agent proactive service unavailable")
		return
	}
	var req service.CreateAgentProactiveRuleInput
	if err := c.ShouldBindJSON(&req); err != nil {
		Error(c, http.StatusBadRequest, http.StatusBadRequest, "invalid request body")
		return
	}
	res, err := h.service.CreateRule(c.Request.Context(), currentAuth(c), req)
	if err != nil {
		RenderError(c, err, "create agent proactive rule failed")
		return
	}
	Created(c, res)
}

func (h agentProactiveHandler) update(c *gin.Context) {
	if h.service == nil {
		Error(c, http.StatusServiceUnavailable, http.StatusServiceUnavailable, "agent proactive service unavailable")
		return
	}
	ruleID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || ruleID < 1 {
		Error(c, http.StatusBadRequest, http.StatusBadRequest, "invalid rule id")
		return
	}
	var req updateAgentProactiveRuleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		Error(c, http.StatusBadRequest, http.StatusBadRequest, "invalid request body")
		return
	}
	input := service.UpdateAgentProactiveRuleInput{
		Name:            req.Name,
		RuleType:        req.RuleType,
		TriggerKind:     req.TriggerKind,
		SkillName:       req.SkillName,
		ScheduleCron:    req.ScheduleCron,
		Timezone:        req.Timezone,
		PromptTemplate:  req.PromptTemplate,
		TargetChannel:   req.TargetChannel,
		CooldownMinutes: req.CooldownMinutes,
		Enabled:         req.Enabled,
	}
	if req.Keywords != nil {
		input.KeywordsSet = true
		input.Keywords = *req.Keywords
	}
	res, err := h.service.UpdateRule(c.Request.Context(), currentAuth(c), ruleID, input)
	if err != nil {
		RenderError(c, err, "update agent proactive rule failed")
		return
	}
	Success(c, res)
}

func (h agentProactiveHandler) delete(c *gin.Context) {
	if h.service == nil {
		Error(c, http.StatusServiceUnavailable, http.StatusServiceUnavailable, "agent proactive service unavailable")
		return
	}
	ruleID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || ruleID < 1 {
		Error(c, http.StatusBadRequest, http.StatusBadRequest, "invalid rule id")
		return
	}
	if err := h.service.DeleteRule(c.Request.Context(), currentAuth(c), ruleID); err != nil {
		RenderError(c, err, "delete agent proactive rule failed")
		return
	}
	Success(c, gin.H{"deleted_rule_id": ruleID})
}

func (h agentProactiveHandler) runNow(c *gin.Context) {
	if h.service == nil {
		Error(c, http.StatusServiceUnavailable, http.StatusServiceUnavailable, "agent proactive service unavailable")
		return
	}
	ruleID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || ruleID < 1 {
		Error(c, http.StatusBadRequest, http.StatusBadRequest, "invalid rule id")
		return
	}
	res, err := h.service.RunRuleNow(c.Request.Context(), currentAuth(c), ruleID)
	if err != nil {
		RenderError(c, err, "run agent proactive rule failed")
		return
	}
	Success(c, res)
}
