package handler

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"messagefeed/internal/domain"
	"messagefeed/internal/service"

	"github.com/gin-gonic/gin"
)

const maxInboundWebhookBodyBytes = 64 * 1024

type marketAlertService interface {
	ListRules(ctx context.Context, userID int64, limit int) ([]domain.MarketAlertRule, error)
	CreateRule(ctx context.Context, userID int64, input service.CreateMarketAlertRuleInput) (domain.MarketAlertRule, error)
	UpdateRule(ctx context.Context, userID int64, ruleID int64, input service.UpdateMarketAlertRuleInput) (domain.MarketAlertRule, error)
	DeleteRule(ctx context.Context, userID int64, ruleID int64) error
}

type inboundWebhookService interface {
	ListTriggers(ctx context.Context, userID int64, limit int) ([]domain.InboundWebhookTrigger, error)
	CreateTrigger(ctx context.Context, userID int64, input service.CreateInboundWebhookTriggerInput) (domain.InboundWebhookTrigger, string, error)
	DeleteTrigger(ctx context.Context, userID int64, triggerID int64) error
	HandleInbound(ctx context.Context, token string, body []byte, contentType string) (service.InboundWebhookHandleResult, error)
}

type marketAlertRuleResponse struct {
	ID              int64                       `json:"id"`
	Name            string                      `json:"name"`
	Symbol          string                      `json:"symbol"`
	ConditionType   string                      `json:"condition_type"`
	Threshold       float64                     `json:"threshold"`
	StepPct         float64                     `json:"step_pct"`
	Hysteresis      float64                     `json:"hysteresis"`
	CooldownMinutes int                         `json:"cooldown_minutes"`
	ActionMode      string                      `json:"action_mode"`
	PromptTemplate  string                      `json:"prompt_template"`
	Enabled         bool                        `json:"enabled"`
	LastState       domain.MarketAlertRuleState `json:"last_state"`
	LastTriggeredAt *time.Time                  `json:"last_triggered_at,omitempty"`
	TriggerCount    int                         `json:"trigger_count"`
	CreatedAt       time.Time                   `json:"created_at"`
	UpdatedAt       time.Time                   `json:"updated_at"`
}

type inboundWebhookTriggerResponse struct {
	ID              int64      `json:"id"`
	Name            string     `json:"name"`
	SourceKind      string     `json:"source_kind"`
	ActionMode      string     `json:"action_mode"`
	PromptTemplate  string     `json:"prompt_template"`
	CooldownSeconds int        `json:"cooldown_seconds"`
	Enabled         bool       `json:"enabled"`
	LastTriggeredAt *time.Time `json:"last_triggered_at,omitempty"`
	TriggerCount    int        `json:"trigger_count"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type createdInboundWebhookResponse struct {
	Trigger     inboundWebhookTriggerResponse `json:"trigger"`
	Token       string                        `json:"token"`
	WebhookPath string                        `json:"webhook_path"`
}

func marketAlertRuleResponseFromDomain(rule domain.MarketAlertRule) marketAlertRuleResponse {
	return marketAlertRuleResponse{
		ID:              rule.ID,
		Name:            rule.Name,
		Symbol:          rule.Symbol,
		ConditionType:   string(rule.ConditionType),
		Threshold:       rule.Threshold,
		StepPct:         rule.StepPct,
		Hysteresis:      rule.Hysteresis,
		CooldownMinutes: rule.CooldownMinutes,
		ActionMode:      string(rule.ActionMode),
		PromptTemplate:  rule.PromptTemplate,
		Enabled:         rule.Enabled,
		LastState:       rule.LastState,
		LastTriggeredAt: rule.LastTriggeredAt,
		TriggerCount:    rule.TriggerCount,
		CreatedAt:       rule.CreatedAt,
		UpdatedAt:       rule.UpdatedAt,
	}
}

func inboundWebhookTriggerResponseFromDomain(trigger domain.InboundWebhookTrigger) inboundWebhookTriggerResponse {
	return inboundWebhookTriggerResponse{
		ID:              trigger.ID,
		Name:            trigger.Name,
		SourceKind:      string(trigger.SourceKind),
		ActionMode:      string(trigger.ActionMode),
		PromptTemplate:  trigger.PromptTemplate,
		CooldownSeconds: trigger.CooldownSeconds,
		Enabled:         trigger.Enabled,
		LastTriggeredAt: trigger.LastTriggeredAt,
		TriggerCount:    trigger.TriggerCount,
		CreatedAt:       trigger.CreatedAt,
		UpdatedAt:       trigger.UpdatedAt,
	}
}

func requireAuthUserID(c *gin.Context) (int64, bool) {
	auth := currentAuth(c)
	if !auth.Authenticated || auth.User.ID < 1 {
		Error(c, http.StatusUnauthorized, http.StatusUnauthorized, "authentication required")
		return 0, false
	}
	return auth.User.ID, true
}

func parsePathID(c *gin.Context, name string) (int64, bool) {
	id, err := strconv.ParseInt(c.Param(name), 10, 64)
	if err != nil || id < 1 {
		Error(c, http.StatusBadRequest, http.StatusBadRequest, "invalid "+name)
		return 0, false
	}
	return id, true
}

func registerMarketAlertRoutes(router *gin.RouterGroup, svc marketAlertService) {
	if router == nil {
		return
	}
	h := marketAlertHandler{alerts: svc}
	group := router.Group("/market-alerts")
	group.GET("", h.listRules)
	group.POST("", h.createRule)
	group.PUT("/:id", h.updateRule)
	group.DELETE("/:id", h.deleteRule)
}

func registerInboundWebhookRoutes(router *gin.RouterGroup, svc inboundWebhookService) {
	if router == nil {
		return
	}
	h := marketAlertHandler{webhooks: svc}
	group := router.Group("/webhook-triggers")
	group.GET("", h.listWebhooks)
	group.POST("", h.createWebhook)
	group.DELETE("/:id", h.deleteWebhook)
}

func registerPublicInboundWebhookRoutes(router *gin.RouterGroup, svc inboundWebhookService) {
	if router == nil {
		return
	}
	h := marketAlertHandler{webhooks: svc}
	router.POST("/webhooks/triggers", h.handlePublicWebhook)
	router.POST("/webhooks/triggers/:token", h.handlePublicWebhook)
}

type marketAlertHandler struct {
	alerts   marketAlertService
	webhooks inboundWebhookService
}

func (h marketAlertHandler) listRules(c *gin.Context) {
	if h.alerts == nil {
		Error(c, http.StatusServiceUnavailable, http.StatusServiceUnavailable, "market alert service unavailable")
		return
	}
	userID, ok := requireAuthUserID(c)
	if !ok {
		return
	}
	limit := 100
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	rules, err := h.alerts.ListRules(c.Request.Context(), userID, limit)
	if err != nil {
		RenderError(c, err, "list market alert rules failed")
		return
	}
	items := make([]marketAlertRuleResponse, 0, len(rules))
	for _, rule := range rules {
		items = append(items, marketAlertRuleResponseFromDomain(rule))
	}
	Success(c, gin.H{"rules": items})
}

func (h marketAlertHandler) createRule(c *gin.Context) {
	if h.alerts == nil {
		Error(c, http.StatusServiceUnavailable, http.StatusServiceUnavailable, "market alert service unavailable")
		return
	}
	userID, ok := requireAuthUserID(c)
	if !ok {
		return
	}
	var req service.CreateMarketAlertRuleInput
	if err := c.ShouldBindJSON(&req); err != nil {
		Error(c, http.StatusBadRequest, http.StatusBadRequest, "invalid request body")
		return
	}
	rule, err := h.alerts.CreateRule(c.Request.Context(), userID, req)
	if err != nil {
		RenderError(c, err, "create market alert rule failed")
		return
	}
	Created(c, marketAlertRuleResponseFromDomain(rule))
}

func (h marketAlertHandler) updateRule(c *gin.Context) {
	if h.alerts == nil {
		Error(c, http.StatusServiceUnavailable, http.StatusServiceUnavailable, "market alert service unavailable")
		return
	}
	userID, ok := requireAuthUserID(c)
	if !ok {
		return
	}
	ruleID, ok := parsePathID(c, "id")
	if !ok {
		return
	}
	var req service.UpdateMarketAlertRuleInput
	if err := c.ShouldBindJSON(&req); err != nil {
		Error(c, http.StatusBadRequest, http.StatusBadRequest, "invalid request body")
		return
	}
	rule, err := h.alerts.UpdateRule(c.Request.Context(), userID, ruleID, req)
	if err != nil {
		RenderError(c, err, "update market alert rule failed")
		return
	}
	Success(c, marketAlertRuleResponseFromDomain(rule))
}

func (h marketAlertHandler) deleteRule(c *gin.Context) {
	if h.alerts == nil {
		Error(c, http.StatusServiceUnavailable, http.StatusServiceUnavailable, "market alert service unavailable")
		return
	}
	userID, ok := requireAuthUserID(c)
	if !ok {
		return
	}
	ruleID, ok := parsePathID(c, "id")
	if !ok {
		return
	}
	if err := h.alerts.DeleteRule(c.Request.Context(), userID, ruleID); err != nil {
		RenderError(c, err, "delete market alert rule failed")
		return
	}
	Success(c, gin.H{"deleted_rule_id": ruleID})
}

func (h marketAlertHandler) listWebhooks(c *gin.Context) {
	if h.webhooks == nil {
		Error(c, http.StatusServiceUnavailable, http.StatusServiceUnavailable, "inbound webhook service unavailable")
		return
	}
	userID, ok := requireAuthUserID(c)
	if !ok {
		return
	}
	limit := 100
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	triggers, err := h.webhooks.ListTriggers(c.Request.Context(), userID, limit)
	if err != nil {
		RenderError(c, err, "list inbound webhook triggers failed")
		return
	}
	items := make([]inboundWebhookTriggerResponse, 0, len(triggers))
	for _, trigger := range triggers {
		items = append(items, inboundWebhookTriggerResponseFromDomain(trigger))
	}
	Success(c, gin.H{"triggers": items})
}

func (h marketAlertHandler) createWebhook(c *gin.Context) {
	if h.webhooks == nil {
		Error(c, http.StatusServiceUnavailable, http.StatusServiceUnavailable, "inbound webhook service unavailable")
		return
	}
	userID, ok := requireAuthUserID(c)
	if !ok {
		return
	}
	var req service.CreateInboundWebhookTriggerInput
	if err := c.ShouldBindJSON(&req); err != nil {
		Error(c, http.StatusBadRequest, http.StatusBadRequest, "invalid request body")
		return
	}
	trigger, token, err := h.webhooks.CreateTrigger(c.Request.Context(), userID, req)
	if err != nil {
		RenderError(c, err, "create inbound webhook trigger failed")
		return
	}
	Created(c, createdInboundWebhookResponse{
		Trigger:     inboundWebhookTriggerResponseFromDomain(trigger),
		Token:       token,
		WebhookPath: "/api/v1/webhooks/triggers/" + token,
	})
}

func (h marketAlertHandler) deleteWebhook(c *gin.Context) {
	if h.webhooks == nil {
		Error(c, http.StatusServiceUnavailable, http.StatusServiceUnavailable, "inbound webhook service unavailable")
		return
	}
	userID, ok := requireAuthUserID(c)
	if !ok {
		return
	}
	triggerID, ok := parsePathID(c, "id")
	if !ok {
		return
	}
	if err := h.webhooks.DeleteTrigger(c.Request.Context(), userID, triggerID); err != nil {
		RenderError(c, err, "delete inbound webhook trigger failed")
		return
	}
	Success(c, gin.H{"deleted_trigger_id": triggerID})
}

func publicWebhookToken(c *gin.Context) string {
	if token := strings.TrimSpace(c.GetHeader("X-Webhook-Token")); token != "" {
		return token
	}
	if authorization := strings.TrimSpace(c.GetHeader("Authorization")); authorization != "" {
		parts := strings.SplitN(authorization, " ", 2)
		if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
			if token := strings.TrimSpace(parts[1]); token != "" {
				return token
			}
		}
	}
	return strings.TrimSpace(c.Param("token"))
}

func (h marketAlertHandler) handlePublicWebhook(c *gin.Context) {
	if h.webhooks == nil {
		Error(c, http.StatusServiceUnavailable, http.StatusServiceUnavailable, "inbound webhook service unavailable")
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxInboundWebhookBodyBytes)
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			Error(c, http.StatusRequestEntityTooLarge, http.StatusRequestEntityTooLarge, "payload too large")
			return
		}
		Error(c, http.StatusBadRequest, http.StatusBadRequest, "invalid request body")
		return
	}
	result, err := h.webhooks.HandleInbound(c.Request.Context(), publicWebhookToken(c), body, c.GetHeader("Content-Type"))
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) || domain.ClassifyError(err) == domain.ErrorKindNotFound {
			Error(c, http.StatusNotFound, http.StatusNotFound, "webhook not found")
			return
		}
		if errors.Is(err, domain.ErrInvalidInput) || domain.ClassifyError(err) == domain.ErrorKindInvalidInput {
			Error(c, http.StatusBadRequest, http.StatusBadRequest, "invalid webhook request")
			return
		}
		RenderError(c, err, "handle inbound webhook failed")
		return
	}
	if result.Skipped && result.SkipReason == "disabled" {
		Error(c, http.StatusNotFound, http.StatusNotFound, "webhook not found")
		return
	}
	status := "triggered"
	if result.Skipped {
		status = "cooldown_skipped"
	}
	Success(c, gin.H{
		"status":      status,
		"trigger_id":  result.TriggerID,
		"action_mode": string(result.ActionMode),
	})
}
