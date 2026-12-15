package repository

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"messagefeed/internal/domain"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"
)

func TestSourceModelRoundTrip(t *testing.T) {
	now := time.Date(2026, 6, 16, 9, 0, 0, 0, time.UTC)
	durationMS := 120
	itemCount := 3
	nextFetchAt := now.Add(time.Hour)
	source := domain.Source{
		ID:                   11,
		UserID:               1,
		Name:                 "Go Blog",
		Type:                 domain.SourceTypeAtom,
		URL:                  "https://go.dev/blog/feed.atom",
		NormalizedURL:        "https://go.dev/blog/feed.atom",
		Status:               domain.SourceStatusActive,
		FetchIntervalSeconds: 3600,
		Tags:                 []string{"go", "official"},
		Weight:               5,
		LastFetchedAt:        &now,
		LastFetchStatus:      "success",
		LastFetchError:       "",
		LastFetchDurationMS:  &durationMS,
		LastFetchItemCount:   &itemCount,
		NextFetchAt:          &nextFetchAt,
		ETag:                 `"etag-value"`,
		LastModified:         "Tue, 23 Jun 2026 09:00:00 GMT",
		FetchPriority:        2,
		CreatedAt:            now,
		UpdatedAt:            now,
	}

	model := sourceModelFromDomain(source)
	converted := sourceModelToDomain(model)

	if converted.ID != source.ID {
		t.Fatalf("ID = %d, want %d", converted.ID, source.ID)
	}
	if converted.Type != source.Type {
		t.Fatalf("Type = %q, want %q", converted.Type, source.Type)
	}
	if converted.Status != source.Status {
		t.Fatalf("Status = %q, want %q", converted.Status, source.Status)
	}
	if converted.NormalizedURL != source.NormalizedURL {
		t.Fatalf("NormalizedURL = %q, want %q", converted.NormalizedURL, source.NormalizedURL)
	}
	if got, want := len(converted.Tags), len(source.Tags); got != want {
		t.Fatalf("Tags length = %d, want %d", got, want)
	}
	if converted.Tags[0] != "go" || converted.Tags[1] != "official" {
		t.Fatalf("Tags = %#v", converted.Tags)
	}
	if converted.LastFetchDurationMS == nil || *converted.LastFetchDurationMS != durationMS {
		t.Fatalf("LastFetchDurationMS = %#v, want %d", converted.LastFetchDurationMS, durationMS)
	}
	if converted.LastFetchItemCount == nil || *converted.LastFetchItemCount != itemCount {
		t.Fatalf("LastFetchItemCount = %#v, want %d", converted.LastFetchItemCount, itemCount)
	}
	if converted.NextFetchAt == nil || !converted.NextFetchAt.Equal(nextFetchAt) {
		t.Fatalf("NextFetchAt = %#v, want %s", converted.NextFetchAt, nextFetchAt)
	}
	if converted.ETag != source.ETag {
		t.Fatalf("ETag = %q, want %q", converted.ETag, source.ETag)
	}
	if converted.LastModified != source.LastModified {
		t.Fatalf("LastModified = %q, want %q", converted.LastModified, source.LastModified)
	}
	if converted.FetchPriority != source.FetchPriority {
		t.Fatalf("FetchPriority = %d, want %d", converted.FetchPriority, source.FetchPriority)
	}
}

func TestSourceModelETagColumnName(t *testing.T) {
	parsed, err := schema.Parse(&sourceModel{}, &sync.Map{}, schema.NamingStrategy{})
	if err != nil {
		t.Fatalf("parse source model schema: %v", err)
	}
	field := parsed.LookUpField("ETag")
	if field == nil {
		t.Fatal("ETag field not found")
	}
	if field.DBName != "etag" {
		t.Fatalf("ETag DBName = %q, want etag", field.DBName)
	}
}

func TestMapRepositoryError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want error
	}{
		{
			name: "record not found",
			err:  gorm.ErrRecordNotFound,
			want: domain.ErrNotFound,
		},
		{
			name: "unique violation",
			err:  &pgconn.PgError{Code: "23505"},
			want: domain.ErrConflict,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mapRepositoryError(tt.err)
			if !errors.Is(got, tt.want) {
				t.Fatalf("error = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNormalizeSourceDueFetchOptions(t *testing.T) {
	now := time.Date(2026, 6, 23, 16, 0, 0, 0, time.FixedZone("UTC+8", 8*60*60))
	options := normalizeSourceDueFetchOptions(domain.SourceDueFetchOptions{
		Now:   now,
		Limit: maxDueSourceFetchLimit + 1,
	})

	if options.Limit != maxDueSourceFetchLimit {
		t.Fatalf("Limit = %d, want %d", options.Limit, maxDueSourceFetchLimit)
	}
	if options.Now.Location() != time.UTC {
		t.Fatalf("Now location = %s, want UTC", options.Now.Location())
	}

	defaulted := normalizeSourceDueFetchOptions(domain.SourceDueFetchOptions{})
	if defaulted.Limit != defaultDueSourceFetchLimit {
		t.Fatalf("default Limit = %d, want %d", defaulted.Limit, defaultDueSourceFetchLimit)
	}
	if defaulted.Now.IsZero() {
		t.Fatal("default Now is zero")
	}
}

type noopSQLConnector struct{}

func (noopSQLConnector) Connect(context.Context) (driver.Conn, error) { return noopSQLConn{}, nil }
func (noopSQLConnector) Driver() driver.Driver                        { return nil }

type noopSQLConn struct{}

func (noopSQLConn) Prepare(string) (driver.Stmt, error) { return nil, nil }
func (noopSQLConn) Close() error                        { return nil }
func (noopSQLConn) Begin() (driver.Tx, error)           { return noopSQLTx{}, nil }

type noopSQLTx struct{}

func (noopSQLTx) Commit() error   { return nil }
func (noopSQLTx) Rollback() error { return nil }

func TestSourceRepositoryDryRunSQLContracts(t *testing.T) {
	sqlDB := sql.OpenDB(noopSQLConnector{})
	defer sqlDB.Close()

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

	var sqls []string
	recordSQL := func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.SQL.Len() > 0 {
			sqls = append(sqls, tx.Statement.SQL.String())
		}
	}
	_ = db.Callback().Query().After("gorm:query").Register("test:record_query_sql", recordSQL)
	_ = db.Callback().Update().After("gorm:update").Register("test:record_update_sql", recordSQL)

	repo := NewSourceRepository(db)
	now := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)

	if _, err := repo.ListDueForFetch(context.Background(), domain.SourceDueFetchOptions{Now: now, Limit: 50}); err != nil {
		t.Fatalf("ListDueForFetch dry-run: %v", err)
	}
	if len(sqls) == 0 {
		t.Fatal("no SQL recorded for ListDueForFetch")
	}
	dueSQL := sqls[0]
	for _, want := range []string{"fetch_interval_seconds > 0", "next_fetch_at IS NULL OR next_fetch_at <=", "NULLS FIRST"} {
		if !strings.Contains(dueSQL, want) {
			t.Fatalf("ListDueForFetch SQL %q missing %q", dueSQL, want)
		}
	}

	sqls = nil
	next := now.Add(time.Hour)
	_, _ = repo.UpdateFetchResult(context.Background(), domain.Source{
		ID:                   7,
		UserID:               1,
		Status:               domain.SourceStatusActive,
		FetchIntervalSeconds: 3600,
		LastFetchedAt:        &now,
		LastFetchStatus:      domain.SourceLastFetchStatusSuccess,
		NextFetchAt:          &next,
		ETag:                 `"etag-value"`,
		LastModified:         "Tue, 23 Jun 2026 09:00:00 GMT",
	})
	if len(sqls) == 0 {
		t.Fatal("no SQL recorded for UpdateFetchResult")
	}
	updateSQL := sqls[0]
	if strings.Contains(updateSQL, "next_fetch_at IS NOT NULL") {
		t.Fatalf("UpdateFetchResult SQL must not gate on next_fetch_at IS NOT NULL: %s", updateSQL)
	}
	if !strings.Contains(updateSQL, "fetch_interval_seconds > 0") {
		t.Fatalf("UpdateFetchResult SQL missing fetch_interval_seconds > 0 guard: %s", updateSQL)
	}
	if !strings.Contains(updateSQL, "etag") || !strings.Contains(updateSQL, "last_modified") {
		t.Fatalf("UpdateFetchResult SQL missing validator columns: %s", updateSQL)
	}
}

func TestSourceRepositorySchedulingPostgres(t *testing.T) {
	databaseURL := os.Getenv("FEED_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("设置 FEED_TEST_DATABASE_URL 后执行 PostgreSQL 验收")
	}
	database, err := gorm.Open(postgres.Open(databaseURL), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	connection, err := database.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()

	tx := database.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()

	stamp := time.Now().UnixNano()
	var userID int64
	if err := tx.Raw("INSERT INTO users (username, role) VALUES (?, 'owner') RETURNING id", fmt.Sprintf("sched-%d", stamp)).Scan(&userID).Error; err != nil {
		t.Fatal(err)
	}

	repo := NewSourceRepository(tx)
	ctx := context.Background()
	nullNextSource, err := repo.Create(ctx, domain.Source{
		UserID:               userID,
		Name:                 "NullNext",
		Type:                 domain.SourceTypeRSS,
		URL:                  fmt.Sprintf("https://null-next-%d.example/rss", stamp),
		NormalizedURL:        fmt.Sprintf("https://null-next-%d.example/rss", stamp),
		Status:               domain.SourceStatusActive,
		FetchIntervalSeconds: 3600,
		Tags:                 []string{},
	})
	if err != nil {
		t.Fatalf("create null-next source: %v", err)
	}
	internalSource, err := repo.Create(ctx, domain.Source{
		UserID:               userID,
		Name:                 "InternalZeroInterval",
		Type:                 domain.SourceTypeInternal,
		URL:                  fmt.Sprintf("internal://zero-%d", stamp),
		NormalizedURL:        fmt.Sprintf("internal://zero-%d", stamp),
		Status:               domain.SourceStatusActive,
		FetchIntervalSeconds: 0,
		Tags:                 []string{},
	})
	if err != nil {
		t.Fatalf("create internal source: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	due, err := repo.ListDueForFetch(ctx, domain.SourceDueFetchOptions{Now: now, Limit: 200})
	if err != nil {
		t.Fatalf("ListDueForFetch: %v", err)
	}
	var foundNullNext, foundInternal bool
	for _, s := range due {
		if s.ID == nullNextSource.ID {
			foundNullNext = true
		}
		if s.ID == internalSource.ID {
			foundInternal = true
		}
	}
	if !foundNullNext {
		t.Fatalf("expected active source with NULL next_fetch_at to be due")
	}
	if foundInternal {
		t.Fatalf("did not expect fetch_interval_seconds=0 source to be due")
	}

	nullNextSource.LastFetchedAt = &now
	nullNextSource.LastFetchStatus = domain.SourceLastFetchStatusSuccess
	updated, err := repo.UpdateFetchResult(ctx, nullNextSource)
	if err != nil {
		t.Fatalf("UpdateFetchResult: %v", err)
	}
	wantNext := now.Add(time.Hour)
	if updated.NextFetchAt == nil || !updated.NextFetchAt.Equal(wantNext) {
		t.Fatalf("NextFetchAt = %v, want %v", updated.NextFetchAt, wantNext)
	}

	if err := tx.Exec("UPDATE sources SET status = 'inactive' WHERE id = ?", updated.ID).Error; err != nil {
		t.Fatal(err)
	}
	cleared, err := repo.UpdateFetchResult(ctx, updated)
	if err != nil {
		t.Fatalf("UpdateFetchResult inactive: %v", err)
	}
	if cleared.NextFetchAt != nil {
		t.Fatalf("expected inactive NextFetchAt = nil, got %v", cleared.NextFetchAt)
	}

	stats, err := repo.GetSchedulingStats(ctx, now, 15*time.Minute)
	if err != nil {
		t.Fatalf("GetSchedulingStats: %v", err)
	}
	if stats.ActiveSchedulableCount < 0 {
		t.Fatalf("unexpected negative stats: %+v", stats)
	}
}
