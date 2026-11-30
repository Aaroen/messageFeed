package repository

import (
	"context"

	"messagefeed/internal/domain"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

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
