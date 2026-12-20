package repository

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"messagefeed/internal/domain"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newDryRunPostgresDB(t *testing.T) (*gorm.DB, *[]string) {
	t.Helper()
	sqlDB := sql.OpenDB(noopSQLConnector{})
	t.Cleanup(func() { _ = sqlDB.Close() })
	db, err := gorm.Open(postgres.New(postgres.Config{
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
	sqls := make([]string, 0)
	record := func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.SQL.Len() > 0 {
			sqls = append(sqls, tx.Statement.SQL.String())
		}
	}
	_ = db.Callback().Query().After("gorm:query").Register("test:record_query_sql", record)
	_ = db.Callback().Create().After("gorm:create").Register("test:record_create_sql", record)
	_ = db.Callback().Update().After("gorm:update").Register("test:record_update_sql", record)
	return db, &sqls
}

func TestWorkerQueriesFilterInactiveUsers(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

	t.Run("ListDueForFetch", func(t *testing.T) {
		db, sqls := newDryRunPostgresDB(t)
		_, err := NewSourceRepository(db).ListDueForFetch(ctx, domain.SourceDueFetchOptions{Now: now, Limit: 10})
		if err != nil {
			t.Fatalf("ListDueForFetch dry-run error: %v", err)
		}
		assertSQLHasActiveUserGuard(t, *sqls)
	})

	t.Run("ListDueAgentProactiveRules", func(t *testing.T) {
		db, sqls := newDryRunPostgresDB(t)
		_, err := NewAgentRepository(db).ListDueAgentProactiveRules(ctx, now, 10)
		if err != nil {
			t.Fatalf("ListDueAgentProactiveRules dry-run error: %v", err)
		}
		assertSQLHasActiveUserGuard(t, *sqls)
	})

	t.Run("ListEnabledEventProactiveRules", func(t *testing.T) {
		db, sqls := newDryRunPostgresDB(t)
		_, err := NewAgentRepository(db).ListEnabledEventProactiveRules(ctx, 10)
		if err != nil {
			t.Fatalf("ListEnabledEventProactiveRules dry-run error: %v", err)
		}
		assertSQLHasActiveUserGuard(t, *sqls)
	})

	t.Run("ListPrimaryAgentSessions paginates and filters", func(t *testing.T) {
		db, sqls := newDryRunPostgresDB(t)
		_, err := NewAgentRepository(db).ListPrimaryAgentSessions(ctx, 20, 7)
		if err != nil {
			t.Fatalf("ListPrimaryAgentSessions dry-run error: %v", err)
		}
		assertSQLHasActiveUserGuard(t, *sqls)
		joined := strings.Join(*sqls, "\n")
		if !strings.Contains(joined, `"id" >`) && !strings.Contains(joined, "id >") {
			t.Fatalf("ListPrimaryAgentSessions SQL missing cursor condition: %s", joined)
		}
	})

	t.Run("ClaimNextPendingEventCluster", func(t *testing.T) {
		db, sqls := newDryRunPostgresDB(t)
		_, _, _, _, _ = NewAgentEventWatchRepository(db).ClaimNextPendingEventCluster(ctx, now)
		assertSQLHasActiveUserGuard(t, *sqls)
	})

	t.Run("ListDueDeferredClusters", func(t *testing.T) {
		db, sqls := newDryRunPostgresDB(t)
		repo := NewAgentEventWatchRepository(db)
		_, _ = repo.ListDueDeferredQuietClusters(ctx, now, 10)
		_, _ = repo.ListDueDeferredChannelClusters(ctx, now, now.Add(-12*time.Hour), 10)
		assertSQLHasActiveUserGuard(t, *sqls)
	})

	t.Run("ClaimDueJobs notification", func(t *testing.T) {
		db, sqls := newDryRunPostgresDB(t)
		_, _ = NewNotificationRepository(db).ClaimDueJobs(ctx, domain.NotificationJobClaimInput{Now: now, WorkerID: "w", Limit: 5, LeaseDuration: time.Minute})
		assertSQLHasActiveUserGuard(t, *sqls)
	})

	t.Run("ClaimDueAgentScheduledTasks", func(t *testing.T) {
		db, sqls := newDryRunPostgresDB(t)
		_, _ = NewAgentRepository(db).ClaimDueAgentScheduledTasks(ctx, domain.AgentScheduledTaskClaimInput{Now: now, WorkerID: "w", Limit: 5, LeaseDuration: time.Minute})
		assertSQLHasActiveUserGuard(t, *sqls)
	})

	t.Run("ClaimQueuedAgentTurns", func(t *testing.T) {
		db, sqls := newDryRunPostgresDB(t)
		_, _ = NewAgentRepository(db).ClaimQueuedAgentTurns(ctx, domain.AgentTurnClaimInput{Now: now, WorkerID: "w", Limit: 5, LeaseDuration: time.Minute})
		assertSQLHasActiveUserGuard(t, *sqls)
	})

	t.Run("ClaimDue source fetch jobs", func(t *testing.T) {
		db, sqls := newDryRunPostgresDB(t)
		_, _ = NewSourceFetchJobRepository(db).ClaimDueJobs(ctx, domain.SourceFetchJobClaimInput{Now: now, WorkerID: "w", Limit: 5, LeaseDuration: time.Minute})
		assertSQLHasActiveUserGuard(t, *sqls)
	})

	t.Run("ClaimPending item events", func(t *testing.T) {
		db, sqls := newDryRunPostgresDB(t)
		_, _ = NewItemEventRepository(db).ClaimPending(ctx, domain.ItemEventClaimInput{Now: now, WorkerID: "w", Limit: 5, LeaseDuration: time.Minute})
		assertSQLHasActiveUserGuard(t, *sqls)
	})

	t.Run("ClaimDue ai analysis jobs", func(t *testing.T) {
		db, sqls := newDryRunPostgresDB(t)
		_, _ = NewAIAnalysisJobRepository(db).ClaimDue(ctx, domain.AIAnalysisJobClaimInput{Now: now, WorkerID: "w", Limit: 5, LeaseDuration: time.Minute})
		assertSQLHasActiveUserGuard(t, *sqls)
	})
}

func TestResolveUserSlackChannelIsUserScoped(t *testing.T) {
	ctx := context.Background()
	captured := &sqlCaptureLogger{Interface: logger.Default.LogMode(logger.Silent)}
	sqlDB := sql.OpenDB(noopSQLConnector{})
	t.Cleanup(func() { _ = sqlDB.Close() })
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB, PreferSimpleProtocol: true}), &gorm.Config{
		DryRun:                 true,
		SkipDefaultTransaction: true,
		Logger:                 captured,
	})
	if err != nil {
		t.Fatalf("open dry-run gorm db: %v", err)
	}
	repo := NewAgentRepository(db)
	if got, err := repo.ResolveUserSlackChannel(ctx, 0); err != nil || got != "" {
		t.Fatalf("userID<=0 must return empty without query: got=%q err=%v", got, err)
	}
	if len(captured.sqls) != 0 {
		t.Fatalf("userID<=0 must not issue SQL: %v", captured.sqls)
	}
	if _, err := repo.ResolveUserSlackChannel(ctx, 7); err != nil && !errors.Is(err, gorm.ErrDryRunModeUnsupported) {
		t.Fatalf("ResolveUserSlackChannel dry-run error: %v", err)
	}
	if len(captured.sqls) == 0 {
		t.Fatalf("expected user-scoped SQL queries")
	}
	for _, query := range captured.sqls {
		if !strings.Contains(strings.ToLower(query), "user_id = ") {
			t.Fatalf("ResolveUserSlackChannel must stay user-scoped, got: %s", query)
		}
	}
}

type sqlCaptureLogger struct {
	logger.Interface
	sqls []string
}

func (l *sqlCaptureLogger) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	sql, _ := fc()
	l.sqls = append(l.sqls, sql)
}

func assertSQLHasActiveUserGuard(t *testing.T, sqls []string) {
	t.Helper()
	joined := strings.ToLower(strings.Join(sqls, "\n"))
	if !strings.Contains(joined, "from users") || !strings.Contains(joined, "u.status") {
		t.Fatalf("SQL missing inactive user guard: %s", strings.Join(sqls, "\n"))
	}
}

func TestBindExternalAccountUsesOwnershipScopedConflictForAllProviders(t *testing.T) {
	ctx := context.Background()
	for _, provider := range []string{domain.AgentProviderWeChatILink, domain.AgentProviderWeChatWorkApp, domain.AgentProviderSlack} {
		t.Run(provider, func(t *testing.T) {
			db, sqls := newDryRunPostgresDB(t)
			_, err := NewAuthRepository(db).BindExternalAccount(ctx, domain.ExternalAccount{
				UserID:         2,
				Provider:       provider,
				CorpID:         "corp-1",
				AgentID:        "agent-1",
				ExternalUserID: "external-1",
				BindingStatus:  domain.ExternalAccountBindingStatusActive,
			})
			if err == nil {
				t.Fatalf("empty dry-run create must not report success")
			}
			joined := strings.ToLower(strings.Join(*sqls, "\n"))
			if !strings.Contains(joined, "on conflict") {
				t.Fatalf("BindExternalAccount missing ON CONFLICT: %s", joined)
			}
			if !strings.Contains(joined, "where") || !strings.Contains(joined, "external_accounts") || !strings.Contains(joined, "user_id") {
				t.Fatalf("BindExternalAccount missing ownership-scoped conflict WHERE: %s", joined)
			}
		})
	}
}
