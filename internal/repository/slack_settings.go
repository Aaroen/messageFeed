package repository

import (
	"context"
	"strings"
	"time"

	"messagefeed/internal/domain"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type slackUserSettingsModel struct {
	UserID             int64     `gorm:"column:user_id;primaryKey"`
	Enabled            bool      `gorm:"column:enabled"`
	BotTokenCiphertext string    `gorm:"column:bot_token_ciphertext"`
	AppTokenCiphertext string    `gorm:"column:app_token_ciphertext"`
	TeamID             string    `gorm:"column:team_id"`
	BotUserID          string    `gorm:"column:bot_user_id"`
	DefaultChannelID   string    `gorm:"column:default_channel_id"`
	CreatedAt          time.Time `gorm:"column:created_at"`
	UpdatedAt          time.Time `gorm:"column:updated_at"`
}

func (slackUserSettingsModel) TableName() string { return "slack_user_settings" }

func (m slackUserSettingsModel) toDomain() domain.SlackUserSettings {
	return domain.SlackUserSettings{
		UserID:             m.UserID,
		Enabled:            m.Enabled,
		BotTokenCiphertext: m.BotTokenCiphertext,
		AppTokenCiphertext: m.AppTokenCiphertext,
		TeamID:             m.TeamID,
		BotUserID:          m.BotUserID,
		DefaultChannelID:   m.DefaultChannelID,
		CreatedAt:          m.CreatedAt,
		UpdatedAt:          m.UpdatedAt,
	}
}

type SlackSettingsRepository struct {
	database *gorm.DB
}

func NewSlackSettingsRepository(database *gorm.DB) *SlackSettingsRepository {
	return &SlackSettingsRepository{database: database}
}

func (r *SlackSettingsRepository) SlackSettings(ctx context.Context) (domain.SlackSettings, error) {
	var settings domain.SlackSettings
	if err := r.database.WithContext(ctx).First(&settings, 1).Error; err != nil {
		return domain.SlackSettings{}, mapRepositoryError(err)
	}
	return settings, nil
}

func (r *SlackSettingsRepository) SaveSlackSettings(ctx context.Context, settings domain.SlackSettings) error {
	settings.ID = 1
	result := r.database.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "id"}},
		DoUpdates: clause.AssignmentColumns([]string{"bot_token_ciphertext", "app_token_ciphertext"}),
		Where: clause.Where{Exprs: []clause.Expression{
			clause.Eq{Column: clause.Column{Table: "slack_settings", Name: "team_id"}, Value: settings.TeamID},
			clause.Eq{Column: clause.Column{Table: "slack_settings", Name: "bot_user_id"}, Value: settings.BotUserID},
		}},
	}).Create(&settings)
	if result.Error != nil {
		return mapRepositoryError(result.Error)
	}
	if result.RowsAffected == 0 {
		return domain.ErrConflict
	}
	return nil
}

func (r *SlackSettingsRepository) GetSlackUserSettings(ctx context.Context, userID int64) (domain.SlackUserSettings, error) {
	var row slackUserSettingsModel
	if err := r.database.WithContext(ctx).Where("user_id = ?", userID).First(&row).Error; err != nil {
		return domain.SlackUserSettings{}, mapRepositoryError(err)
	}
	return row.toDomain(), nil
}

func (r *SlackSettingsRepository) ListActiveSlackUserSettings(ctx context.Context) ([]domain.SlackUserSettings, error) {
	var rows []slackUserSettingsModel
	if err := r.database.WithContext(ctx).
		Model(&slackUserSettingsModel{}).
		Select("slack_user_settings.*").
		Joins("JOIN users ON users.id = slack_user_settings.user_id").
		Where("slack_user_settings.enabled = ? AND slack_user_settings.bot_token_ciphertext <> ? AND slack_user_settings.app_token_ciphertext <> ? AND users.status = ?", true, "", "", string(domain.UserStatusActive)).
		Order("slack_user_settings.user_id ASC").
		Find(&rows).Error; err != nil {
		return nil, mapRepositoryError(err)
	}
	out := make([]domain.SlackUserSettings, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.toDomain())
	}
	return out, nil
}

func (r *SlackSettingsRepository) SaveSlackUserSettings(ctx context.Context, settings domain.SlackUserSettings) error {
	now := settings.UpdatedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	createdAt := settings.CreatedAt
	if createdAt.IsZero() {
		createdAt = now
	}
	model := slackUserSettingsModel{
		UserID:             settings.UserID,
		Enabled:            settings.Enabled,
		BotTokenCiphertext: strings.TrimSpace(settings.BotTokenCiphertext),
		AppTokenCiphertext: strings.TrimSpace(settings.AppTokenCiphertext),
		TeamID:             strings.TrimSpace(settings.TeamID),
		BotUserID:          strings.TrimSpace(settings.BotUserID),
		DefaultChannelID:   strings.TrimSpace(settings.DefaultChannelID),
		CreatedAt:          createdAt.UTC(),
		UpdatedAt:          now.UTC(),
	}
	if err := r.database.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "user_id"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"enabled", "bot_token_ciphertext", "app_token_ciphertext",
			"team_id", "bot_user_id", "default_channel_id", "updated_at",
		}),
	}).Create(&model).Error; err != nil {
		return mapRepositoryError(err)
	}
	return nil
}

func (r *SlackSettingsRepository) DeleteSlackUserSettings(ctx context.Context, userID int64) error {
	if err := r.database.WithContext(ctx).Where("user_id = ?", userID).Delete(&slackUserSettingsModel{}).Error; err != nil {
		return mapRepositoryError(err)
	}
	return nil
}

// SlackOwnerUserID 返回系统中首个处于 active 状态的 owner 用户 ID，用于旧全局配置兜底。
func (r *SlackSettingsRepository) SlackOwnerUserID(ctx context.Context) (int64, error) {
	var ownerID int64
	result := r.database.WithContext(ctx).
		Table("users").
		Select("id").
		Where("role = ? AND status = ?", domain.UserRoleOwner, string(domain.UserStatusActive)).
		Order("id ASC").
		Limit(1).
		Scan(&ownerID)
	if result.Error != nil {
		return 0, mapRepositoryError(result.Error)
	}
	if ownerID < 1 {
		return 0, domain.ErrNotFound
	}
	return ownerID, nil
}
