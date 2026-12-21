package db

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gorm.io/gorm"
)

// openTestPostgres 连接 TEST_POSTGRES_DSN 指向的测试数据库，未设置环境变量时跳过集成测试。
func openTestPostgres(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN"))
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN not set")
	}
	database, err := Open(Config{DSN: dsn})
	if err != nil {
		t.Fatalf("打开测试数据库失败：%v", err)
	}
	t.Cleanup(func() { _ = Close(database) })
	return database
}

// applyRLSMigration 执行 000063 迁移脚本，使测试不依赖外部 migrate 命令。
func applyRLSMigration(t *testing.T, database *gorm.DB) {
	t.Helper()
	path := filepath.Join("..", "..", "migrations", "000063_expand_postgres_rls_isolation.up.sql")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 RLS 迁移文件失败：%v", err)
	}
	if err := database.Exec(string(contents)).Error; err != nil {
		t.Fatalf("执行 RLS 迁移失败：%v", err)
	}
}

func TestPostgresRLSIsolation(t *testing.T) {
	database := openTestPostgres(t)
	ctx := context.Background()

	applyRLSMigration(t, database)

	// 清理历史测试数据，保证计数断言稳定。
	cleanup := func() {
		for _, table := range append([]string{"external_accounts"}, rlsIntegrationTables...) {
			if err := database.Exec("DELETE FROM " + table + " WHERE user_id IN (1, 2)").Error; err != nil {
				t.Fatalf("清理表 %s 失败：%v", table, err)
			}
		}
	}
	cleanup()

	insertSeed := func() {
		statements := []string{
			`INSERT INTO sources (user_id, name, type, url, normalized_url) VALUES
			 (1, 'rls-source-1', 'rss', 'https://example.test/1.xml', 'https://example.test/1.xml'),
			 (2, 'rls-source-2', 'rss', 'https://example.test/2.xml', 'https://example.test/2.xml')`,
			`INSERT INTO agent_sessions (user_id, external_account_id, provider, channel_session_key) VALUES
			 (1, (SELECT id FROM external_accounts WHERE user_id = 1 LIMIT 1), 'wechat', 'rls-session-1'),
			 (2, (SELECT id FROM external_accounts WHERE user_id = 2 LIMIT 1), 'wechat', 'rls-session-2')`,
			`INSERT INTO agent_llm_provider_configs (user_id, name, provider, model, api_key_ciphertext) VALUES
			 (1, 'rls-config-1', 'openai', 'gpt-test', 'cipher'),
			 (2, 'rls-config-2', 'openai', 'gpt-test', 'cipher')`,
			`INSERT INTO wechat_user_settings (user_id, bot_id) VALUES (1, 'rls-bot-1'), (2, 'rls-bot-2')`,
			`INSERT INTO llm_usage_ledger (user_id, model_provider, model) VALUES (1, 'openai', 'gpt-test'), (2, 'openai', 'gpt-test')`,
		}
		for _, statement := range statements {
			if err := database.Exec(statement).Error; err != nil {
				t.Fatalf("写入种子数据失败：%v", err)
			}
		}
	}

	if err := database.Exec(
		`INSERT INTO users (id, username, email) VALUES (1, 'rls_user_one', 'rls1@example.test'), (2, 'rls_user_two', 'rls2@example.test')
		 ON CONFLICT (id) DO NOTHING`,
	).Error; err != nil {
		t.Fatalf("写入测试用户失败：%v", err)
	}
	for _, userID := range []int64{1, 2} {
		if err := database.Exec(
			`INSERT INTO external_accounts (user_id, provider, external_user_id)
			 VALUES (?, 'wechat', ?) ON CONFLICT DO NOTHING`,
			userID, fmt.Sprintf("rls-external-%d", userID),
		).Error; err != nil {
			t.Fatalf("写入 external_accounts 失败：%v", err)
		}
	}
	insertSeed()

	t.Cleanup(func() {
		for _, table := range append([]string{"external_accounts"}, rlsIntegrationTables...) {
			_ = database.Exec("DELETE FROM " + table + " WHERE user_id IN (1, 2)").Error
		}
	})

	err := WithUserRLS(ctx, database, 2, DefaultRLSRole, func(tx *gorm.DB) error {
		for _, table := range rlsIntegrationTables {
			var count int64
			if err := tx.Raw("SELECT COUNT(*) FROM " + table).Row().Scan(&count); err != nil {
				t.Fatalf("统计表 %s 失败：%v", table, err)
			}
			if count != 1 {
				t.Fatalf("表 %s 在用户 2 上下文中可见行数 = %d，期望 1", table, count)
			}

			var visibleUserID int64
			if err := tx.Raw("SELECT user_id FROM " + table + " LIMIT 1").Row().Scan(&visibleUserID); err != nil {
				t.Fatalf("读取表 %s 的 user_id 失败：%v", table, err)
			}
			if visibleUserID != 2 {
				t.Fatalf("表 %s 在用户 2 上下文中可见 user_id = %d，期望 2", table, visibleUserID)
			}
		}

		updateResult := tx.Exec("UPDATE sources SET name = 'rls-hacked' WHERE user_id = 1")
		if updateResult.Error != nil {
			t.Fatalf("更新用户 1 的记录返回错误：%v", updateResult.Error)
		}
		if updateResult.RowsAffected != 0 {
			t.Fatalf("更新用户 1 的记录受影响行数 = %d，期望 0", updateResult.RowsAffected)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WithUserRLS 执行失败：%v", err)
	}

	// 单独的受限事务验证写入越权记录被 RLS 拒绝，失败后事务回滚不影响其余断言。
	insertErr := WithUserRLS(ctx, database, 2, DefaultRLSRole, func(tx *gorm.DB) error {
		return tx.Exec(
			`INSERT INTO sources (user_id, name, type, url, normalized_url)
			 VALUES (1, 'rls-forbidden', 'rss', 'https://example.test/forbidden.xml', 'https://example.test/forbidden.xml')`,
		).Error
	})
	if insertErr == nil {
		t.Fatal("以用户 1 身份插入记录返回 nil，期望 RLS 违规错误")
	}
	if !strings.Contains(strings.ToLower(insertErr.Error()), "row-level security") {
		t.Fatalf("插入用户 1 记录返回错误 %q，期望包含 row-level security", insertErr.Error())
	}

	for _, table := range rlsIntegrationTables {
		var count int64
		if err := database.Raw("SELECT COUNT(*) FROM " + table + " WHERE user_id IN (1, 2)").Row().Scan(&count); err != nil {
			t.Fatalf("worker 角色统计表 %s 失败：%v", table, err)
		}
		if count != 2 {
			t.Fatalf("worker 角色在表 %s 可见行数 = %d，期望 2", table, count)
		}
	}
}

// rlsIntegrationTables 是集成测试覆盖的核心多租户表。
var rlsIntegrationTables = []string{
	"sources",
	"agent_sessions",
	"agent_llm_provider_configs",
	"wechat_user_settings",
	"llm_usage_ledger",
}
