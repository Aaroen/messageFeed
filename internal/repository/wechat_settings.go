package repository

import (
	"context"
	"strings"
	"time"

	"messagefeed/internal/domain"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type wechatSettingsModel struct {
	ID                  int64      `gorm:"column:id;primaryKey"`
	Enabled             bool       `gorm:"column:enabled"`
	BotTokenCiphertext  string     `gorm:"column:bot_token_ciphertext"`
	BaseURL             string     `gorm:"column:base_url"`
	BotID               string     `gorm:"column:bot_id"`
	Status              string     `gorm:"column:status"`
	OwnerUserID         int64      `gorm:"column:owner_user_id"`
	OwnerExternalUserID string     `gorm:"column:owner_external_user_id"`
	PollCursor          string     `gorm:"column:poll_cursor"`
	LoginAt             *time.Time `gorm:"column:login_at"`
	TokenExpiresAt      *time.Time `gorm:"column:token_expires_at"`
	LastPollAt          *time.Time `gorm:"column:last_poll_at"`
	LastPollError       string     `gorm:"column:last_poll_error"`
	CreatedAt           time.Time  `gorm:"column:created_at"`
	UpdatedAt           time.Time  `gorm:"column:updated_at"`
}

func (wechatSettingsModel) TableName() string { return "wechat_settings" }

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
	LastPollAt             *time.Time `gorm:"column:last_poll_at"`
	LastPollError          string     `gorm:"column:last_poll_error"`
	CreatedAt              time.Time  `gorm:"column:created_at"`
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
		LastPollAt:             m.LastPollAt,
		LastPollError:          m.LastPollError,
		CreatedAt:              m.CreatedAt,
		UpdatedAt:              m.UpdatedAt,
	}
}

func (m wechatSettingsModel) toDomain() domain.WeChatSettings {
	return domain.WeChatSettings{
		ID:                  m.ID,
		Enabled:             m.Enabled,
		BotTokenCiphertext:  m.BotTokenCiphertext,
		BaseURL:             m.BaseURL,
		BotID:               m.BotID,
		Status:              m.Status,
		OwnerUserID:         m.OwnerUserID,
		OwnerExternalUserID: m.OwnerExternalUserID,
		PollCursor:          m.PollCursor,
		LoginAt:             m.LoginAt,
		TokenExpiresAt:      m.TokenExpiresAt,
		LastPollAt:          m.LastPollAt,
		LastPollError:       m.LastPollError,
		CreatedAt:           m.CreatedAt,
		UpdatedAt:           m.UpdatedAt,
	}
}

type wechatContactModel struct {
	ExternalUserID         string    `gorm:"column:external_user_id;primaryKey"`
	UserID                 int64     `gorm:"column:user_id"`
	Role                   string    `gorm:"column:role"`
	ContextTokenCiphertext string    `gorm:"column:context_token_ciphertext"`
	FirstSeenAt            time.Time `gorm:"column:first_seen_at"`
	LastSeenAt             time.Time `gorm:"column:last_seen_at"`
	SeenCount              int64     `gorm:"column:seen_count"`
	CreatedAt              time.Time `gorm:"column:created_at"`
	UpdatedAt              time.Time `gorm:"column:updated_at"`
}

func (wechatContactModel) TableName() string { return "wechat_contacts" }

func (m wechatContactModel) toDomain() domain.WeChatContact {
	return domain.WeChatContact{
		ExternalUserID:         m.ExternalUserID,
		UserID:                 m.UserID,
		Role:                   m.Role,
		ContextTokenCiphertext: m.ContextTokenCiphertext,
		FirstSeenAt:            m.FirstSeenAt,
		LastSeenAt:             m.LastSeenAt,
		SeenCount:              m.SeenCount,
		CreatedAt:              m.CreatedAt,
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

func (r *WeChatSettingsRepository) WeChatSettings(ctx context.Context) (domain.WeChatSettings, error) {
	var row wechatSettingsModel
	if err := r.database.WithContext(ctx).First(&row, 1).Error; err != nil {
		return domain.WeChatSettings{}, mapRepositoryError(err)
	}
	return row.toDomain(), nil
}

func (r *WeChatSettingsRepository) SaveWeChatSettings(ctx context.Context, settings domain.WeChatSettings) error {
	now := settings.UpdatedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	createdAt := settings.CreatedAt
	if createdAt.IsZero() {
		createdAt = now
	}
	model := wechatSettingsModel{
		ID:                  1,
		Enabled:             settings.Enabled,
		BotTokenCiphertext:  settings.BotTokenCiphertext,
		BaseURL:             settings.BaseURL,
		BotID:               settings.BotID,
		Status:              settings.Status,
		OwnerUserID:         settings.OwnerUserID,
		OwnerExternalUserID: settings.OwnerExternalUserID,
		PollCursor:          settings.PollCursor,
		LoginAt:             settings.LoginAt,
		TokenExpiresAt:      settings.TokenExpiresAt,
		LastPollAt:          settings.LastPollAt,
		LastPollError:       settings.LastPollError,
		CreatedAt:           createdAt,
		UpdatedAt:           now,
	}
	if err := r.database.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "id"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"enabled", "bot_token_ciphertext", "base_url", "bot_id", "status",
			"owner_user_id", "owner_external_user_id", "poll_cursor",
			"login_at", "token_expires_at", "last_poll_at", "last_poll_error", "updated_at",
		}),
	}).Create(&model).Error; err != nil {
		return mapRepositoryError(err)
	}
	return nil
}

func (r *WeChatSettingsRepository) UpdateWeChatPollState(ctx context.Context, cursor string, status string, expiresAt *time.Time, pollAt *time.Time, pollErr string, now time.Time) error {
	updates := map[string]any{
		"poll_cursor":      cursor,
		"status":           status,
		"token_expires_at": expiresAt,
		"last_poll_error":  pollErr,
		"updated_at":       now.UTC(),
	}
	if pollAt != nil {
		updates["last_poll_at"] = pollAt
	}
	res := r.database.WithContext(ctx).Model(&wechatSettingsModel{}).Where("id = ?", 1).Updates(updates)
	if res.Error != nil {
		return mapRepositoryError(res.Error)
	}
	return nil
}

func (r *WeChatSettingsRepository) ListWeChatContacts(ctx context.Context) ([]domain.WeChatContact, error) {
	var rows []wechatContactModel
	if err := r.database.WithContext(ctx).Order("role ASC, last_seen_at DESC").Find(&rows).Error; err != nil {
		return nil, mapRepositoryError(err)
	}
	out := make([]domain.WeChatContact, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.toDomain())
	}
	return out, nil
}

func (r *WeChatSettingsRepository) GetWeChatContact(ctx context.Context, externalUserID string) (domain.WeChatContact, error) {
	var row wechatContactModel
	if err := r.database.WithContext(ctx).Where("external_user_id = ?", strings.TrimSpace(externalUserID)).First(&row).Error; err != nil {
		return domain.WeChatContact{}, mapRepositoryError(err)
	}
	return row.toDomain(), nil
}

func (r *WeChatSettingsRepository) GetOwnerWeChatContact(ctx context.Context, userID int64) (domain.WeChatContact, error) {
	var row wechatContactModel
	query := r.database.WithContext(ctx).Where("role = ?", domain.WeChatContactRoleOwner)
	if userID > 0 {
		query = query.Where("user_id = ?", userID)
	}
	if err := query.Order("last_seen_at DESC").First(&row).Error; err != nil {
		return domain.WeChatContact{}, mapRepositoryError(err)
	}
	return row.toDomain(), nil
}

func (r *WeChatSettingsRepository) GetWeChatContactByUserID(ctx context.Context, userID int64) (domain.WeChatContact, error) {
	var row wechatContactModel
	err := r.database.WithContext(ctx).
		Where("user_id = ? AND role IN ?", userID, []string{domain.WeChatContactRoleOwner, domain.WeChatContactRoleAllowed}).
		Order("CASE WHEN role = 'owner' THEN 0 ELSE 1 END, last_seen_at DESC").
		First(&row).Error
	if err != nil {
		return domain.WeChatContact{}, mapRepositoryError(err)
	}
	return row.toDomain(), nil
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
		LastPollAt:             settings.LastPollAt,
		LastPollError:          settings.LastPollError,
		CreatedAt:              createdAt,
		UpdatedAt:              now,
	}
	if err := r.database.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "user_id"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"enabled", "bot_token_ciphertext", "base_url", "bot_id", "status",
			"external_user_id", "context_token_ciphertext", "poll_cursor",
			"login_at", "token_expires_at", "last_poll_at", "last_poll_error", "updated_at",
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

func (r *WeChatSettingsRepository) ClearWeChatUserSettings(ctx context.Context, userID int64) error {
	if err := r.database.WithContext(ctx).Where("user_id = ?", userID).Delete(&wechatUserSettingsModel{}).Error; err != nil {
		return mapRepositoryError(err)
	}
	return nil
}

func (r *WeChatSettingsRepository) UpsertWeChatContact(ctx context.Context, contact domain.WeChatContact) error {
	now := contact.UpdatedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	firstSeen := contact.FirstSeenAt
	if firstSeen.IsZero() {
		firstSeen = now
	}
	lastSeen := contact.LastSeenAt
	if lastSeen.IsZero() {
		lastSeen = now
	}
	seenCount := contact.SeenCount
	if seenCount < 1 {
		seenCount = 1
	}
	model := wechatContactModel{
		ExternalUserID:         strings.TrimSpace(contact.ExternalUserID),
		UserID:                 contact.UserID,
		Role:                   contact.Role,
		ContextTokenCiphertext: contact.ContextTokenCiphertext,
		FirstSeenAt:            firstSeen,
		LastSeenAt:             lastSeen,
		SeenCount:              seenCount,
		CreatedAt:              now,
		UpdatedAt:              now,
	}
	updateCols := []string{"last_seen_at", "updated_at"}
	if contact.UserID > 0 {
		updateCols = append(updateCols, "user_id")
	}
	if strings.TrimSpace(contact.Role) != "" {
		updateCols = append(updateCols, "role")
	}
	if strings.TrimSpace(contact.ContextTokenCiphertext) != "" {
		updateCols = append(updateCols, "context_token_ciphertext")
	}
	if err := r.database.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "external_user_id"}},
		DoUpdates: clause.AssignmentColumns(updateCols),
	}).Create(&model).Error; err != nil {
		return mapRepositoryError(err)
	}
	return nil
}

func (r *WeChatSettingsRepository) NoteUnknownWeChatSender(ctx context.Context, externalUserID string, now time.Time) error {
	id := strings.TrimSpace(externalUserID)
	if id == "" {
		return nil
	}
	model := wechatContactModel{
		ExternalUserID: id,
		Role:           domain.WeChatContactRolePending,
		FirstSeenAt:    now.UTC(),
		LastSeenAt:     now.UTC(),
		SeenCount:      1,
		CreatedAt:      now.UTC(),
		UpdatedAt:      now.UTC(),
	}
	if err := r.database.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "external_user_id"}},
		DoUpdates: clause.Assignments(map[string]any{
			"last_seen_at": now.UTC(),
			"seen_count":   gorm.Expr("wechat_contacts.seen_count + 1"),
			"updated_at":   now.UTC(),
		}),
	}).Create(&model).Error; err != nil {
		return mapRepositoryError(err)
	}
	return nil
}

func (r *WeChatSettingsRepository) DeleteWeChatContact(ctx context.Context, externalUserID string) error {
	if err := r.database.WithContext(ctx).Where("external_user_id = ?", strings.TrimSpace(externalUserID)).Delete(&wechatContactModel{}).Error; err != nil {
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
