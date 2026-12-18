package domain

import (
	"strings"
	"time"
)

const AgentProactiveTurnPrefix = "[主动引擎"

func IsProactiveTurnText(text string) bool {
	return strings.HasPrefix(strings.TrimSpace(text), AgentProactiveTurnPrefix)
}

func IsProactiveTranscriptEntry(entry AgentTranscriptEntry) bool {
	if entry.Metadata != nil {
		switch flag := entry.Metadata["proactive"].(type) {
		case bool:
			if flag {
				return true
			}
		case string:
			if strings.EqualFold(strings.TrimSpace(flag), "true") {
				return true
			}
		}
	}
	return IsProactiveTurnText(entry.Content)
}

const (
	AgentProactiveRuleTypeDailyDigest  = "daily_digest"
	AgentProactiveRuleTypeTopicWatch   = "topic_watch"
	AgentProactiveRuleTypeCustomPrompt = "custom_prompt"

	AgentProactiveTriggerSchedule = "schedule"
	AgentProactiveTriggerEvent    = "event"

	AgentProactiveRunStatusRunning            = "running"
	AgentProactiveRunStatusPushed             = "pushed"
	AgentProactiveRunStatusSkippedNoPush      = "skipped_no_push"
	AgentProactiveRunStatusDeferredQuietHours = "deferred_quiet_hours"
	AgentProactiveRunStatusSkippedCooldown    = "skipped_cooldown"
	AgentProactiveRunStatusFailed             = "failed"
)

type AgentProactiveRule struct {
	ID              int64
	UserID          int64
	Name            string
	RuleType        string
	TriggerKind     string
	SkillName       string
	ScheduleCron    string
	Timezone        string
	PromptTemplate  string
	Keywords        []string
	TargetChannel   string
	CooldownMinutes int
	Enabled         bool
	NextRunAt       *time.Time
	LastRunAt       *time.Time
	LastPushedAt    *time.Time
	LastStatus      string
	LastSummary     string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

type AgentProactiveRun struct {
	ID           int64
	RuleID       int64
	UserID       int64
	TriggerKind  string
	Status       string
	TurnID       int64
	SlackChannel string
	SlackTS      string
	Summary      string
	ErrorMessage string
	CreatedAt    time.Time
	CompletedAt  *time.Time
}
