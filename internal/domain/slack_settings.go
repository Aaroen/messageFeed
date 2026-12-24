package domain

import "time"

type SlackSettings struct {
	ID                 int `gorm:"primaryKey;autoIncrement:false"`
	BotTokenCiphertext string
	AppTokenCiphertext string
	TeamID             string
	BotUserID          string
}

// SlackUserSettings 保存单个用户的 Slack App 凭据与默认推送频道。
type SlackUserSettings struct {
	UserID             int64
	Enabled            bool
	BotTokenCiphertext string
	AppTokenCiphertext string
	TeamID             string
	BotUserID          string
	DefaultChannelID   string
	CreatedAt          time.Time
	UpdatedAt          time.Time
}
