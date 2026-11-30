package domain

type SlackSettings struct {
	ID                 int `gorm:"primaryKey;autoIncrement:false"`
	BotTokenCiphertext string
	AppTokenCiphertext string
	TeamID             string
	BotUserID          string
}
