package repository

import (
	"database/sql"
	"messagefeed/internal/domain"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestRecoverExpiredLeasesBuildIndependentUpdateQueries(t *testing.T) {
	sqlDB := sql.OpenDB(noopSQLConnector{})
	defer sqlDB.Close()

	database, err := gorm.Open(postgres.New(postgres.Config{
		Conn:                 sqlDB,
		PreferSimpleProtocol: true,
	}), &gorm.Config{
		DryRun:                 true,
		SkipDefaultTransaction: true,
		Logger:                 logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open dry-run gorm db: %v", err)
	}

	now := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	var sqls []string
	recordSQL := func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.SQL.Len() > 0 {
			sqls = append(sqls, tx.Statement.SQL.String())
		}
	}
	if err := database.Callback().Update().After("gorm:update").Register("test:record_lease_recovery_sql", recordSQL); err != nil {
		t.Fatalf("register update callback: %v", err)
	}

	cases := []struct {
		name    string
		recover func(*gorm.DB) error
	}{
		{
			name: "source_fetch_job",
			recover: func(tx *gorm.DB) error {
				return recoverExpiredSourceFetchJobs(tx, normalizeSourceFetchJobClaimInput(domain.SourceFetchJobClaimInput{Now: now}))
			},
		},
		{
			name: "agent_fact_embedding",
			recover: func(tx *gorm.DB) error {
				return recoverExpiredAgentFactIndexJobs(tx, normalizeAgentFactIndexJobClaimInput(domain.AgentFactIndexJobClaimInput{Now: now}))
			},
		},
		{
			name: "agent_schedule_eval",
			recover: func(tx *gorm.DB) error {
				return recoverExpiredAgentScheduledTasks(tx, normalizeAgentScheduledTaskClaimInput(domain.AgentScheduledTaskClaimInput{Now: now}))
			},
		},
		{
			name: "ai_analysis_job",
			recover: func(tx *gorm.DB) error {
				return recoverExpiredAIAnalysisJobs(tx, normalizeAIAnalysisJobClaimInput(domain.AIAnalysisJobClaimInput{Now: now}))
			},
		},
		{
			name: "item_event",
			recover: func(tx *gorm.DB) error {
				return recoverExpiredItemEvents(tx, normalizeItemEventClaimInput(domain.ItemEventClaimInput{Now: now}))
			},
		},
		{
			name: "notification",
			recover: func(tx *gorm.DB) error {
				return recoverExpiredNotificationJobs(tx, normalizeNotificationJobClaimInput(domain.NotificationJobClaimInput{Now: now}))
			},
		},
	}

	for _, scenario := range cases {
		t.Run(scenario.name, func(t *testing.T) {
			sqls = nil
			if err := scenario.recover(database); err != nil {
				t.Fatalf("recover expired leases: %v", err)
			}
			if len(sqls) != 2 {
				t.Fatalf("update statement count = %d, want 2: %v", len(sqls), sqls)
			}
			requeueSQL, failedSQL := sqls[0], sqls[1]
			if !strings.Contains(requeueSQL, "attempt_count < max_attempts") || strings.Contains(requeueSQL, "attempt_count >= max_attempts") {
				t.Fatalf("requeue SQL = %s", requeueSQL)
			}
			if !strings.Contains(failedSQL, "attempt_count >= max_attempts") || strings.Contains(failedSQL, "attempt_count < max_attempts") {
				t.Fatalf("failed SQL = %s", failedSQL)
			}
		})
	}
}
