package repository

import (
	"context"
	"strings"
	"time"

	"messagefeed/internal/domain"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type wechatUserSettingsModel struct {
	UserID                 int64      `gorm:"column:user_id;primaryKey"`
	Enabled                bool       `gorm:"column:enabled"`
	BotTokenCiphertext     string     `gorm:"column:bot_token_ciphertext"`
	BaseURL                string     `gorm:"column:base_url"`
	BotID                  string     `gorm:"column:bot_id"`
	Status                 string     `gorm:"column:status"`
	ExternalUserID         string     `gorm:"column:external_user_id"`
	ContextTokenCiphertext string     `gorm:"column:context_token_ciphertext"`
	PollCursor             string     `gorm:"column:poll_cursor"`
	LoginAt                *time.Time `gorm:"column:login_at"`
	TokenExpiresAt         *time.Time `gorm:"column:token_expires_at"`
	LastPollAt              *time.Time `gorm:"column:last_poll_at"`
	LastPollError           string     `gorm:"column:last_poll_error"`
	LastSendError           string     `gorm:"column:last_send_error"`
	LastSendErrorAt         *time.Time `gorm:"column:last_send_error_at"`
	ConsecutiveSendFailures int        `gorm:"column:consecutive_send_failures"`
	CreatedAt               time.Time  `gorm:"column:created_at"`
	UpdatedAt              time.Time  `gorm:"column:updated_at"`
}

func (wechatUserSettingsModel) TableName() string { return "wechat_user_settings" }

func (m wechatUserSettingsModel) toDomain() domain.WeChatUserSettings {
	return domain.WeChatUserSettings{
		UserID:                 m.UserID,
		Enabled:                m.Enabled,
		BotTokenCiphertext:     m.BotTokenCiphertext,
		BaseURL:                m.BaseURL,
		BotID:                  m.BotID,
		Status:                 m.Status,
		ExternalUserID:         m.ExternalUserID,
		ContextTokenCiphertext: m.ContextTokenCiphertext,
		PollCursor:             m.PollCursor,
		LoginAt:                m.LoginAt,
		TokenExpiresAt:         m.TokenExpiresAt,
		LastPollAt:              m.LastPollAt,
		LastPollError:           m.LastPollError,
		LastSendError:           m.LastSendError,
		LastSendErrorAt:         m.LastSendErrorAt,
		ConsecutiveSendFailures: m.ConsecutiveSendFailures,
		CreatedAt:               m.CreatedAt,
		UpdatedAt:              m.UpdatedAt,
	}
}

type wechatSendLedgerModel struct {
	IdempotencyKey string    `gorm:"column:idempotency_key;primaryKey"`
	ClientID       string    `gorm:"column:client_id"`
	ToUserID       string    `gorm:"column:to_user_id"`
	Status         string    `gorm:"column:status"`
	MessageID      string    `gorm:"column:message_id"`
	CreatedAt      time.Time `gorm:"column:created_at"`
	UpdatedAt      time.Time `gorm:"column:updated_at"`
}

func (wechatSendLedgerModel) TableName() string { return "wechat_send_ledger" }

func (m wechatSendLedgerModel) toDomain() domain.WeChatSendLedgerEntry {
	return domain.WeChatSendLedgerEntry{
		IdempotencyKey: m.IdempotencyKey,
		ClientID:       m.ClientID,
		ToUserID:       m.ToUserID,
		Status:         m.Status,
		MessageID:      m.MessageID,
		CreatedAt:      m.CreatedAt,
		UpdatedAt:      m.UpdatedAt,
	}
}

type wechatSeenMessageModel struct {
	MessageID string    `gorm:"column:message_id;primaryKey"`
	SeenAt    time.Time `gorm:"column:seen_at"`
}

func (wechatSeenMessageModel) TableName() string { return "wechat_seen_messages" }

type wechatQuoteCacheModel struct {
	MessageID   string    `gorm:"column:message_id;primaryKey"`
	SvrID       string    `gorm:"column:svr_id"`
	FromRole    string    `gorm:"column:from_role"`
	Kind        string    `gorm:"column:kind"`
	TextContent string    `gorm:"column:text_content"`
	MediaRef    string    `gorm:"column:media_ref"`
	CreatedAt   time.Time `gorm:"column:created_at"`
}

func (wechatQuoteCacheModel) TableName() string { return "wechat_quote_cache" }

func (m wechatQuoteCacheModel) toDomain() domain.WeChatQuoteEntry {
	return domain.WeChatQuoteEntry{
		MessageID:   m.MessageID,
		SvrID:       m.SvrID,
		FromRole:    m.FromRole,
		Kind:        m.Kind,
		TextContent: m.TextContent,
		MediaRef:    m.MediaRef,
		CreatedAt:   m.CreatedAt,
	}
}

type WeChatSettingsRepository struct {
	database *gorm.DB
}

func NewWeChatSettingsRepository(database *gorm.DB) *WeChatSettingsRepository {
	return &WeChatSettingsRepository{database: database}
}

func (r *WeChatSettingsRepository) GetWeChatUserSettings(ctx context.Context, userID int64) (domain.WeChatUserSettings, error) {
	var row wechatUserSettingsModel
	if err := r.database.WithContext(ctx).Where("user_id = ?", userID).First(&row).Error; err != nil {
		return domain.WeChatUserSettings{}, mapRepositoryError(err)
	}
	return row.toDomain(), nil
}

func (r *WeChatSettingsRepository) ListActiveWeChatUserSettings(ctx context.Context) ([]domain.WeChatUserSettings, error) {
	var rows []wechatUserSettingsModel
	if err := r.database.WithContext(ctx).
		Where("enabled = ? AND bot_token_ciphertext <> ?", true, "").
		Order("user_id ASC").
		Find(&rows).Error; err != nil {
		return nil, mapRepositoryError(err)
	}
	out := make([]domain.WeChatUserSettings, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.toDomain())
	}
	return out, nil
}

func (r *WeChatSettingsRepository) SaveWeChatUserSettings(ctx context.Context, settings domain.WeChatUserSettings) error {
	now := settings.UpdatedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	createdAt := settings.CreatedAt
	if createdAt.IsZero() {
		createdAt = now
	}
	model := wechatUserSettingsModel{
		UserID:                 settings.UserID,
		Enabled:                settings.Enabled,
		BotTokenCiphertext:     settings.BotTokenCiphertext,
		BaseURL:                settings.BaseURL,
		BotID:                  settings.BotID,
		Status:                 settings.Status,
		ExternalUserID:         settings.ExternalUserID,
		ContextTokenCiphertext: settings.ContextTokenCiphertext,
		PollCursor:             settings.PollCursor,
		LoginAt:                settings.LoginAt,
		TokenExpiresAt:         settings.TokenExpiresAt,
		LastPollAt:              settings.LastPollAt,
		LastPollError:           settings.LastPollError,
		LastSendError:           settings.LastSendError,
		LastSendErrorAt:         settings.LastSendErrorAt,
		ConsecutiveSendFailures: settings.ConsecutiveSendFailures,
		CreatedAt:               createdAt,
		UpdatedAt:              now,
	}
	if err := r.database.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "user_id"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"enabled", "bot_token_ciphertext", "base_url", "bot_id", "status",
			"external_user_id", "context_token_ciphertext", "poll_cursor",
			"login_at", "token_expires_at", "last_poll_at", "last_poll_error",
			"last_send_error", "last_send_error_at", "consecutive_send_failures", "updated_at",
		}),
	}).Create(&model).Error; err != nil {
		return mapRepositoryError(err)
	}
	return nil
}

func (r *WeChatSettingsRepository) UpdateWeChatUserPollState(ctx context.Context, userID int64, cursor string, status string, expiresAt *time.Time, pollAt *time.Time, pollErr string, now time.Time) error {
	updates := map[string]any{
		"poll_cursor":      cursor,
		"status":           status,
		"token_expires_at": expiresAt,
		"last_poll_error":  pollErr,
		"updated_at":       now.UTC(),
	}
	if pollAt != nil {
		updates["last_poll_at"] = pollAt.UTC()
	}
	res := r.database.WithContext(ctx).Model(&wechatUserSettingsModel{}).Where("user_id = ?", userID).Updates(updates)
	if res.Error != nil {
		return mapRepositoryError(res.Error)
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *WeChatSettingsRepository) UpdateWeChatUserContextToken(ctx context.Context, userID int64, externalUserID string, ciphertext string, now time.Time) error {
	res := r.database.WithContext(ctx).Model(&wechatUserSettingsModel{}).
		Where("user_id = ?", userID).
		Updates(map[string]any{
			"external_user_id":         strings.TrimSpace(externalUserID),
			"context_token_ciphertext": strings.TrimSpace(ciphertext),
			"updated_at":               now.UTC(),
		})
	if res.Error != nil {
		return mapRepositoryError(res.Error)
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *WeChatSettingsRepository) UpdateWeChatUserSendHealth(ctx context.Context, userID int64, lastErr string, errAt *time.Time, consecutiveFailures int, now time.Time) error {
	if consecutiveFailures < 0 {
		consecutiveFailures = 0
	}
	updates := map[string]any{
		"last_send_error":           strings.TrimSpace(lastErr),
		"last_send_error_at":        errAt,
		"consecutive_send_failures": consecutiveFailures,
		"updated_at":                now.UTC(),
	}
	res := r.database.WithContext(ctx).Model(&wechatUserSettingsModel{}).Where("user_id = ?", userID).Updates(updates)
	if res.Error != nil {
		return mapRepositoryError(res.Error)
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *WeChatSettingsRepository) ClearWeChatUserSettings(ctx context.Context, userID int64) error {
	if err := r.database.WithContext(ctx).Where("user_id = ?", userID).Delete(&wechatUserSettingsModel{}).Error; err != nil {
		return mapRepositoryError(err)
	}
	return nil
}

func (r *WeChatSettingsRepository) MarkWeChatMessageSeen(ctx context.Context, messageID string, now time.Time) (bool, error) {
	id := strings.TrimSpace(messageID)
	if id == "" {
		return true, nil
	}
	res := r.database.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&wechatSeenMessageModel{
		MessageID: id,
		SeenAt:    now.UTC(),
	})
	if res.Error != nil {
		return false, mapRepositoryError(res.Error)
	}
	return res.RowsAffected > 0, nil
}

func (r *WeChatSettingsRepository) UnmarkWeChatMessageSeen(ctx context.Context, messageID string) error {
	id := strings.TrimSpace(messageID)
	if id == "" {
		return nil
	}
	if err := r.database.WithContext(ctx).Where("message_id = ?", id).Delete(&wechatSeenMessageModel{}).Error; err != nil {
		return mapRepositoryError(err)
	}
	return nil
}

func (r *WeChatSettingsRepository) PruneWeChatSeenMessages(ctx context.Context, keep int) error {
	if keep <= 0 {
		keep = 500
	}
	err := r.database.WithContext(ctx).Exec(
		`DELETE FROM wechat_seen_messages WHERE message_id IN (SELECT message_id FROM wechat_seen_messages ORDER BY seen_at DESC OFFSET ?)`,
		keep,
	).Error
	return mapRepositoryError(err)
}

func (r *WeChatSettingsRepository) ReserveWeChatSendLedger(ctx context.Context, entry domain.WeChatSendLedgerEntry) (domain.WeChatSendLedgerEntry, bool, error) {
	now := entry.UpdatedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	model := wechatSendLedgerModel{
		IdempotencyKey: strings.TrimSpace(entry.IdempotencyKey),
		ClientID:       strings.TrimSpace(entry.ClientID),
		ToUserID:       strings.TrimSpace(entry.ToUserID),
		Status:         domain.WeChatSendStatusIntent,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	res := r.database.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&model)
	if res.Error != nil {
		return domain.WeChatSendLedgerEntry{}, false, mapRepositoryError(res.Error)
	}
	if res.RowsAffected > 0 {
		return model.toDomain(), true, nil
	}
	var existing wechatSendLedgerModel
	if err := r.database.WithContext(ctx).Where("idempotency_key = ?", model.IdempotencyKey).First(&existing).Error; err != nil {
		return domain.WeChatSendLedgerEntry{}, false, mapRepositoryError(err)
	}
	return existing.toDomain(), false, nil
}

func (r *WeChatSettingsRepository) UpdateWeChatSendLedger(ctx context.Context, key, status, messageID string, now time.Time) error {
	err := r.database.WithContext(ctx).Model(&wechatSendLedgerModel{}).
		Where("idempotency_key = ?", strings.TrimSpace(key)).
		Updates(map[string]any{
			"status":     status,
			"message_id": strings.TrimSpace(messageID),
			"updated_at": now.UTC(),
		}).Error
	return mapRepositoryError(err)
}

func (r *WeChatSettingsRepository) PruneWeChatSendLedger(ctx context.Context, cutoff time.Time) error {
	err := r.database.WithContext(ctx).Where("created_at < ?", cutoff.UTC()).Delete(&wechatSendLedgerModel{}).Error
	return mapRepositoryError(err)
}

func (r *WeChatSettingsRepository) UpsertWeChatQuote(ctx context.Context, entry domain.WeChatQuoteEntry) error {
	id := strings.TrimSpace(entry.MessageID)
	if id == "" {
		return nil
	}
	createdAt := entry.CreatedAt
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	model := wechatQuoteCacheModel{
		MessageID:   id,
		SvrID:       strings.TrimSpace(entry.SvrID),
		FromRole:    strings.TrimSpace(entry.FromRole),
		Kind:        strings.TrimSpace(entry.Kind),
		TextContent: entry.TextContent,
		MediaRef:    entry.MediaRef,
		CreatedAt:   createdAt,
	}
	err := r.database.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "message_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"svr_id", "from_role", "kind", "text_content", "media_ref"}),
	}).Create(&model).Error
	return mapRepositoryError(err)
}

func (r *WeChatSettingsRepository) FindWeChatQuote(ctx context.Context, messageID string, svrID string) (domain.WeChatQuoteEntry, error) {
	var row wechatQuoteCacheModel
	if id := strings.TrimSpace(messageID); id != "" {
		if err := r.database.WithContext(ctx).Where("message_id = ?", id).First(&row).Error; err == nil {
			return row.toDomain(), nil
		}
	}
	if sid := strings.TrimSpace(svrID); sid != "" {
		if err := r.database.WithContext(ctx).Where("svr_id = ?", sid).First(&row).Error; err == nil {
			return row.toDomain(), nil
		}
	}
	return domain.WeChatQuoteEntry{}, domain.ErrNotFound
}

func (r *WeChatSettingsRepository) PruneWeChatQuotes(ctx context.Context, cutoff time.Time) error {
	err := r.database.WithContext(ctx).Where("created_at < ?", cutoff.UTC()).Delete(&wechatQuoteCacheModel{}).Error
	return mapRepositoryError(err)
}
