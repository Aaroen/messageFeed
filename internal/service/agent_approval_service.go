package service

import (
	"context"
	"errors"
	"fmt"
	"messagefeed/internal/domain"
	"messagefeed/internal/observability"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
)

type AgentApprovalStore interface {
	GetByTokenHash(ctx context.Context, userID int64, tokenHash string) (domain.AgentApproval, error)
	GetByID(ctx context.Context, userID int64, approvalID int64) (domain.AgentApproval, error)
	Decide(ctx context.Context, userID int64, tokenHash string, status domain.AgentApprovalStatus, now time.Time) (domain.AgentApproval, error)
	DecideByID(ctx context.Context, userID int64, approvalID int64, status domain.AgentApprovalStatus, now time.Time) (domain.AgentApproval, error)
	UpdateAgentPlanStatusForApproval(ctx context.Context, userID int64, planID int64, status domain.AgentPlanStatus, now time.Time) error
	SaveXApprovalOutcome(ctx context.Context, approval domain.AgentApproval) error
	CreateAuditLog(ctx context.Context, log domain.AgentAuditLog) (domain.AgentAuditLog, error)
}

type approvalSourceWriter interface {
	CreateSource(ctx context.Context, input CreateSourceInput) (domain.Source, error)
	UpdateSource(ctx context.Context, input UpdateSourceInput) (domain.Source, error)
}

type approvalSourceLister interface {
	ListSources(ctx context.Context, userID int64) ([]domain.Source, error)
}

type approvalItemWriter interface {
	SetFavorite(ctx context.Context, input UpdateItemStateInput) (domain.UserItemState, error)
}

type approvalOutcomeSaver interface {
	SaveApprovalOutcome(ctx context.Context, approval domain.AgentApproval) error
}

type approvalMCPApplier interface {
	ApplyMCPChange(ctx context.Context, input McpApplyInput) (McpApplyResult, error)
}

type AgentApprovalService struct {
	store        AgentApprovalStore
	now          func() time.Time
	xConnector   *XConnector
	sourceWriter approvalSourceWriter
	itemWriter   approvalItemWriter
	mcpApplier   approvalMCPApplier
	ownerChecker func(ctx context.Context, userID int64) (bool, error)
}

type AgentApprovalServiceOption func(*AgentApprovalService)

func WithAgentApprovalXConnector(connector *XConnector) AgentApprovalServiceOption {
	return func(service *AgentApprovalService) { service.xConnector = connector }
}

func WithAgentApprovalSourceWriter(writer approvalSourceWriter) AgentApprovalServiceOption {
	return func(service *AgentApprovalService) { service.sourceWriter = writer }
}

func WithAgentApprovalItemWriter(writer approvalItemWriter) AgentApprovalServiceOption {
	return func(service *AgentApprovalService) { service.itemWriter = writer }
}

func WithAgentApprovalMCPApplier(applier approvalMCPApplier) AgentApprovalServiceOption {
	return func(service *AgentApprovalService) { service.mcpApplier = applier }
}

// WithAgentApprovalOwnerChecker 注入 owner 身份判定，MCP 写入审批仅 owner 可批准。
func WithAgentApprovalOwnerChecker(checker func(ctx context.Context, userID int64) (bool, error)) AgentApprovalServiceOption {
	return func(service *AgentApprovalService) { service.ownerChecker = checker }
}

func WithAgentApprovalNow(now func() time.Time) AgentApprovalServiceOption {
	return func(service *AgentApprovalService) {
		if now != nil {
			service.now = now
		}
	}
}

func NewAgentApprovalService(store AgentApprovalStore, options ...AgentApprovalServiceOption) *AgentApprovalService {
	service := &AgentApprovalService{
		store: store,
		now:   time.Now,
	}
	for _, option := range options {
		option(service)
	}
	return service
}

type AgentApprovalDetail struct {
	ID        int64            `json:"id"`
	PlanID    *int64           `json:"plan_id,omitempty"`
	Status    string           `json:"status"`
	Channel   string           `json:"channel"`
	ExpiresAt string           `json:"expires_at"`
	DecidedAt string           `json:"decided_at,omitempty"`
	Metadata  domain.AgentJSON `json:"metadata"`
}

type AgentApprovalDecisionInput struct {
	Decision string
}

func (s *AgentApprovalService) Get(ctx context.Context, userID int64, token string) (AgentApprovalDetail, error) {
	if s == nil || s.store == nil {
		return AgentApprovalDetail{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_approval_unavailable", "agent approval service is unavailable", "service.agent_approval.get", false, nil)
	}
	if userID < 1 || strings.TrimSpace(token) == "" {
		return AgentApprovalDetail{}, fmt.Errorf("%w: user id and token are required", domain.ErrInvalidInput)
	}
	ctx, span := observability.StartSpan(ctx, "service.agent_approval.get")
	var opErr error
	defer func() { observability.EndSpan(span, opErr) }()

	approval, err := s.store.GetByTokenHash(ctx, userID, hashSecret(token))
	if err != nil {
		opErr = err
		return AgentApprovalDetail{}, err
	}
	span.SetAttributes(attribute.Int64("agent.approval_id", approval.ID))
	return s.detail(approval), nil
}

func (s *AgentApprovalService) DecideByID(ctx context.Context, userID int64, approvalID int64, input AgentApprovalDecisionInput) (AgentApprovalDetail, error) {
	if s == nil || s.store == nil {
		return AgentApprovalDetail{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_approval_unavailable", "agent approval service is unavailable", "service.agent_approval.decide_by_id", false, nil)
	}
	if userID < 1 || approvalID < 1 {
		return AgentApprovalDetail{}, fmt.Errorf("%w: user id and approval id are required", domain.ErrInvalidInput)
	}
	decision := domain.AgentApprovalDecision(strings.TrimSpace(input.Decision))
	if !decision.Valid() {
		return AgentApprovalDetail{}, fmt.Errorf("%w: unsupported approval decision", domain.ErrInvalidInput)
	}
	status := domain.AgentApprovalStatusApproved
	if decision == domain.AgentApprovalDecisionReject {
		status = domain.AgentApprovalStatusRejected
	}
	approval, err := s.store.DecideByID(ctx, userID, approvalID, status, s.now().UTC())
	if err != nil {
		if domain.ClassifyError(err) == domain.ErrorKindNotFound {
			return AgentApprovalDetail{}, domain.NewAppError(domain.ErrorKindConflict, "agent_approval_not_pending", "approval is not pending or has expired", "service.agent_approval.decide_by_id", false, err)
		}
		return AgentApprovalDetail{}, err
	}
	if err := s.applyDecision(ctx, &approval, status); err != nil {
		return AgentApprovalDetail{}, err
	}
	s.recordDecisionAudit(ctx, approval, status)
	return s.detail(approval), nil
}

func (s *AgentApprovalService) Decide(ctx context.Context, userID int64, token string, input AgentApprovalDecisionInput) (AgentApprovalDetail, error) {
	if s == nil || s.store == nil {
		return AgentApprovalDetail{}, domain.NewAppError(domain.ErrorKindUnavailable, "agent_approval_unavailable", "agent approval service is unavailable", "service.agent_approval.decide", false, nil)
	}
	if userID < 1 || strings.TrimSpace(token) == "" {
		return AgentApprovalDetail{}, fmt.Errorf("%w: user id and token are required", domain.ErrInvalidInput)
	}
	decision := domain.AgentApprovalDecision(strings.TrimSpace(input.Decision))
	if !decision.Valid() {
		return AgentApprovalDetail{}, fmt.Errorf("%w: unsupported approval decision", domain.ErrInvalidInput)
	}
	ctx, span := observability.StartSpan(ctx, "service.agent_approval.decide",
		attribute.String("agent.approval_decision", string(decision)),
	)
	var opErr error
	defer func() { observability.EndSpan(span, opErr) }()

	status := domain.AgentApprovalStatusApproved
	if decision == domain.AgentApprovalDecisionReject {
		status = domain.AgentApprovalStatusRejected
	}
	approval, err := s.store.Decide(ctx, userID, hashSecret(token), status, s.now().UTC())
	if err != nil {
		if domain.ClassifyError(err) == domain.ErrorKindNotFound {
			opErr = domain.NewAppError(domain.ErrorKindConflict, "agent_approval_not_pending", "approval is not pending or has expired", "service.agent_approval.decide", false, err)
			return AgentApprovalDetail{}, opErr
		}
		opErr = err
		return AgentApprovalDetail{}, err
	}
	if err := s.applyDecision(ctx, &approval, status); err != nil {
		opErr = err
		return AgentApprovalDetail{}, err
	}
	s.recordDecisionAudit(ctx, approval, status)
	span.SetAttributes(attribute.Int64("agent.approval_id", approval.ID))
	return s.detail(approval), nil
}

func (s *AgentApprovalService) applyDecision(ctx context.Context, approval *domain.AgentApproval, status domain.AgentApprovalStatus) error {
	if status == domain.AgentApprovalStatusApproved && approval.PlanID == nil && approval.Metadata["x_action"] != nil {
		return s.applyXApproval(ctx, approval)
	}
	if status == domain.AgentApprovalStatusApproved && approval.PlanID == nil && approval.Metadata["write_action"] != nil {
		return s.applyWriteApproval(ctx, approval)
	}
	if approval.PlanID == nil || *approval.PlanID < 1 {
		return nil
	}
	planStatus := domain.AgentPlanStatusApproved
	if status == domain.AgentApprovalStatusRejected {
		planStatus = domain.AgentPlanStatusRejected
	}
	return s.store.UpdateAgentPlanStatusForApproval(ctx, approval.UserID, *approval.PlanID, planStatus, s.now().UTC())
}

func (s *AgentApprovalService) applyXApproval(ctx context.Context, approval *domain.AgentApproval) error {
	action, _ := approval.Metadata["x_action"].(string)
	handle, _ := approval.Metadata["handle"].(string)
	target, _ := approval.Metadata["x_target_id"].(string)
	accountID, _ := approval.Metadata["x_account_id"].(string)
	if !s.xConnector.Lightweight(approval.UserID) || !xAccountName.MatchString(handle) || !xListIDPattern.MatchString(target) || !xListIDPattern.MatchString(accountID) {
		return domain.ErrInvalidInput
	}
	var path string
	switch action {
	case "x.follow_user":
		path = "/x/follow"
	case "x.unfollow_user":
		path = "/x/unfollow"
	default:
		return domain.ErrInvalidInput
	}
	audit := domain.AgentAuditLog{UserID: approval.UserID, EventType: action, Status: "started", Message: "已批准 X 操作",
		Metadata:  domain.AgentJSON{"approval_id": approval.ID, "handle": handle, "x_user_id": target},
		RequestID: approval.RequestID, TraceID: approval.TraceID, CreatedAt: s.now().UTC()}
	if _, err := s.store.CreateAuditLog(ctx, audit); err != nil {
		return err
	}
	result, err := s.xConnector.postXWrite(ctx, approval.UserID, path, map[string]string{"handle": handle, "target_id": target, "account_id": accountID})
	audit.Status = "succeeded"
	if err != nil {
		audit.Status, audit.Message = "failed", err.Error()
		switch domain.ClassifyError(err) {
		case domain.ErrorKindConflict, domain.ErrorKindNotFound, domain.ErrorKindInvalidInput, domain.ErrorKindRateLimited:
		default:
			audit.Status = "unconfirmed"
		}
	} else {
		audit.Metadata["daily_remaining"] = result.DailyRemaining
	}
	auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, auditErr := s.store.CreateAuditLog(auditCtx, audit); auditErr != nil {
		return auditErr
	}
	approval.Metadata["x_execution"] = audit.Status
	return s.store.SaveXApprovalOutcome(auditCtx, *approval)
}

func (s *AgentApprovalService) applyWriteApproval(ctx context.Context, approval *domain.AgentApproval) error {
	writeAction, _ := approval.Metadata["write_action"].(string)
	execStatus := "succeeded"
	execMessage := "已执行"

	switch writeAction {
	case "source.manage_subscription":
		if s.sourceWriter == nil {
			execStatus = "failed"
			execMessage = "订阅源写服务不可用"
			break
		}
		action, _ := approval.Metadata["action"].(string)
		switch action {
		case "add":
			rawURL, _ := approval.Metadata["url"].(string)
			name, _ := approval.Metadata["name"].(string)
			cat := strings.TrimSpace(stringMetadata(approval.Metadata, "category"))
			var tags []string
			if cat != "" {
				tags = []string{cat}
			}
			src, err := s.sourceWriter.CreateSource(ctx, CreateSourceInput{
				UserID: approval.UserID,
				Name:   name,
				Type:   domain.SourceTypeRSS,
				URL:    rawURL,
				Tags:   tags,
			})
			if err != nil {
				if errors.Is(err, domain.ErrConflict) {
					resolvedStatus, resolvedMsg, handled := s.resolveExistingSourceAdd(ctx, approval.UserID, rawURL, name, cat)
					if handled {
						execStatus = resolvedStatus
						execMessage = resolvedMsg
						break
					}
				}
				execStatus = "failed"
				execMessage = err.Error()
			} else {
				execMessage = fmt.Sprintf("已新增订阅源 #%d「%s」", src.ID, src.Name)
			}
		case "enable", "disable":
			sourceID := metadataInt64(approval.Metadata, "source_id")
			targetStatus := domain.SourceStatusActive
			if action == "disable" {
				targetStatus = domain.SourceStatusInactive
			}
			src, err := s.sourceWriter.UpdateSource(ctx, UpdateSourceInput{
				UserID: approval.UserID,
				ID:     sourceID,
				Status: &targetStatus,
			})
			if err != nil {
				execStatus = "failed"
				execMessage = err.Error()
			} else {
				execMessage = fmt.Sprintf("已更新订阅源 #%d 状态为 %s", src.ID, src.Status)
			}
		case "update":
			sourceID := metadataInt64(approval.Metadata, "source_id")
			updateInput := UpdateSourceInput{UserID: approval.UserID, ID: sourceID}
			if name := strings.TrimSpace(stringMetadata(approval.Metadata, "name")); name != "" {
				updateInput.Name = &name
			}
			if cat := strings.TrimSpace(stringMetadata(approval.Metadata, "category")); cat != "" {
				tags := []string{cat}
				updateInput.Tags = &tags
			}
			if interval := metadataInt64(approval.Metadata, "fetch_interval_seconds"); interval > 0 {
				seconds := int(interval)
				updateInput.FetchIntervalSeconds = &seconds
			}
			if enabled, ok := approval.Metadata["enabled"].(bool); ok {
				targetStatus := domain.SourceStatusInactive
				if enabled {
					targetStatus = domain.SourceStatusActive
				}
				updateInput.Status = &targetStatus
			}
			src, err := s.sourceWriter.UpdateSource(ctx, updateInput)
			if err != nil {
				execStatus = "failed"
				execMessage = err.Error()
			} else {
				execMessage = fmt.Sprintf("已更新订阅源 #%d「%s」", src.ID, src.Name)
			}
		case "delete":
			sourceID := metadataInt64(approval.Metadata, "source_id")
			inactive := domain.SourceStatusInactive
			src, err := s.sourceWriter.UpdateSource(ctx, UpdateSourceInput{
				UserID: approval.UserID,
				ID:     sourceID,
				Status: &inactive,
			})
			if err != nil {
				execStatus = "failed"
				execMessage = err.Error()
			} else {
				execMessage = fmt.Sprintf("已停用订阅源 #%d「%s」，历史条目保留", src.ID, src.Name)
			}
		default:
			execStatus = "failed"
			execMessage = "不支持的订阅操作"
		}
	case "mcp.manage":
		if s.mcpApplier == nil {
			execStatus = "failed"
			execMessage = "Pi 引擎 MCP 写入通道不可用"
			break
		}
		if !s.approverIsOwner(ctx, approval.UserID) {
			execStatus = "failed"
			execMessage = "MCP 配置仅限 owner 管理"
			break
		}
		action, _ := approval.Metadata["action"].(string)
		name, _ := approval.Metadata["name"].(string)
		input := McpApplyInput{Action: action, Name: name}
		if action == "add" || action == "update" {
			server, err := mcpServerPayloadFromMetadata(approval.Metadata["server"])
			if err != nil {
				execStatus = "failed"
				execMessage = err.Error()
				break
			}
			input.Server = server
		}
		if enabled, ok := approval.Metadata["enabled"].(bool); ok {
			input.Enabled = &enabled
		}
		result, err := s.mcpApplier.ApplyMCPChange(ctx, input)
		if err != nil {
			execStatus = "failed"
			execMessage = err.Error()
		} else {
			execMessage = fmt.Sprintf("已写入 mcp.json 并热加载，当前服务器：%s", strings.Join(result.Servers, ", "))
		}
	case "item.set_favorite":
		if s.itemWriter == nil {
			execStatus = "failed"
			execMessage = "文章状态写服务不可用"
			break
		}
		itemID := metadataInt64(approval.Metadata, "item_id")
		fav, ok := approval.Metadata["favorite"].(bool)
		if !ok {
			fav = true
		}
		if _, err := s.itemWriter.SetFavorite(ctx, UpdateItemStateInput{
			UserID: approval.UserID,
			ItemID: itemID,
			Value:  fav,
		}); err != nil {
			execStatus = "failed"
			execMessage = err.Error()
		} else {
			execMessage = fmt.Sprintf("文章 #%d 收藏状态已更新为 %v", itemID, fav)
		}
	default:
		execStatus = "failed"
		execMessage = "未知写操作类型"
	}

	_, _ = s.store.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    approval.UserID,
		EventType: writeAction,
		Status:    execStatus,
		Message:   execMessage,
		Metadata: domain.AgentJSON{
			"approval_id":  approval.ID,
			"write_action": writeAction,
		},
		RequestID: approval.RequestID,
		TraceID:   approval.TraceID,
		CreatedAt: s.now().UTC(),
	})

	approval.Metadata = cloneApprovalMetadata(approval.Metadata)
	approval.Metadata["write_execution"] = execStatus
	approval.Metadata["write_message"] = execMessage
	if saver, ok := s.store.(approvalOutcomeSaver); ok {
		auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return saver.SaveApprovalOutcome(auditCtx, *approval)
	}
	return nil
}

// approverIsOwner 在未注入判定函数或判定出错时返回 false，确保 MCP 写入审批默认拒绝。
func (s *AgentApprovalService) approverIsOwner(ctx context.Context, userID int64) bool {
	if s == nil || s.ownerChecker == nil || userID < 1 {
		return false
	}
	ok, err := s.ownerChecker(ctx, userID)
	if err != nil {
		return false
	}
	return ok
}

func metadataInt64(meta domain.AgentJSON, key string) int64 {
	if meta == nil {
		return 0
	}
	switch v := meta[key].(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case float64:
		return int64(v)
	default:
		return 0
	}
}

func (s *AgentApprovalService) recordDecisionAudit(ctx context.Context, approval domain.AgentApproval, status domain.AgentApprovalStatus) {
	planID := int64(0)
	if approval.PlanID != nil {
		planID = *approval.PlanID
	}
	_, _ = s.store.CreateAuditLog(ctx, domain.AgentAuditLog{
		UserID:    approval.UserID,
		EventType: "agent.approval_decided",
		Status:    string(status),
		Message:   "agent approval decision recorded",
		Metadata: domain.AgentJSON{
			"approval_id": approval.ID,
			"plan_id":     planID,
			"channel":     approval.Channel,
		},
		RequestID: approval.RequestID,
		TraceID:   approval.TraceID,
		CreatedAt: s.now().UTC(),
	})
}

func (s *AgentApprovalService) detail(approval domain.AgentApproval) AgentApprovalDetail {
	status := approval.Status
	if status == domain.AgentApprovalStatusPending && !approval.ExpiresAt.IsZero() && !s.now().UTC().Before(approval.ExpiresAt.UTC()) {
		status = domain.AgentApprovalStatusExpired
	}
	detail := AgentApprovalDetail{
		ID:        approval.ID,
		PlanID:    approval.PlanID,
		Status:    string(status),
		Channel:   approval.Channel,
		ExpiresAt: approval.ExpiresAt.UTC().Format(time.RFC3339),
		Metadata:  cloneApprovalMetadata(approval.Metadata),
	}
	if approval.DecidedAt != nil {
		detail.DecidedAt = approval.DecidedAt.UTC().Format(time.RFC3339)
	}
	return detail
}

func cloneApprovalMetadata(input domain.AgentJSON) domain.AgentJSON {
	if input == nil {
		return domain.AgentJSON{}
	}
	output := make(domain.AgentJSON, len(input))
	for key, value := range input {
		output[key] = value
	}
	return output
}

func (s *AgentApprovalService) resolveExistingSourceAdd(ctx context.Context, userID int64, rawURL, name, category string) (string, string, bool) {
	lister, ok := s.sourceWriter.(approvalSourceLister)
	if !ok {
		return "", "", false
	}
	sources, err := lister.ListSources(ctx, userID)
	if err != nil {
		return "", "", false
	}
	normalizedURL, _, normErr := NormalizeSourceURL(rawURL)
	trimmedURL := strings.TrimSpace(rawURL)
	var existing *domain.Source
	for i := range sources {
		cand := sources[i]
		if (normErr == nil && normalizedURL != "" && cand.NormalizedURL == normalizedURL) ||
			strings.EqualFold(strings.TrimSpace(cand.URL), trimmedURL) {
			existing = &cand
			break
		}
	}
	if existing == nil {
		return "", "", false
	}

	needsReactivate := existing.Status != domain.SourceStatusActive
	mergedTags := append([]string(nil), existing.Tags...)
	categoryAdded := false
	if category != "" {
		found := false
		for _, tag := range mergedTags {
			if strings.EqualFold(strings.TrimSpace(tag), category) {
				found = true
				break
			}
		}
		if !found {
			mergedTags = append(mergedTags, category)
			categoryAdded = true
		}
	}

	displayName := strings.TrimSpace(existing.Name)
	if displayName == "" {
		displayName = strings.TrimSpace(name)
	}

	if needsReactivate || categoryAdded {
		updateInput := UpdateSourceInput{
			UserID: userID,
			ID:     existing.ID,
		}
		if needsReactivate {
			active := domain.SourceStatusActive
			updateInput.Status = &active
		}
		if categoryAdded {
			updateInput.Tags = &mergedTags
		}
		updated, err := s.sourceWriter.UpdateSource(ctx, updateInput)
		if err != nil {
			return "failed", err.Error(), true
		}
		if strings.TrimSpace(updated.Name) != "" {
			displayName = updated.Name
		}
		if needsReactivate && categoryAdded {
			return "succeeded", fmt.Sprintf("订阅源 #%d「%s」已存在，已重新启用并补充分类「%s」", updated.ID, displayName, category), true
		}
		if needsReactivate {
			return "succeeded", fmt.Sprintf("订阅源 #%d「%s」已存在，已重新启用", updated.ID, displayName), true
		}
		return "succeeded", fmt.Sprintf("订阅源 #%d「%s」已存在，已补充分类「%s」", updated.ID, displayName, category), true
	}

	return "succeeded", fmt.Sprintf("订阅源 #%d「%s」已在订阅列表中", existing.ID, displayName), true
}

func stringMetadata(meta domain.AgentJSON, key string) string {
	if meta == nil {
		return ""
	}
	v, _ := meta[key].(string)
	return v
}
