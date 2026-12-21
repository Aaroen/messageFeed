package db

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"gorm.io/gorm"
)

// DefaultRLSRole 是启用行级安全时切换到的最小权限数据库角色。
const DefaultRLSRole = "messagefeed_app"

var rlsRolePattern = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// WithUserRLS 在单个事务内切换到受限角色并写入当前用户上下文，使行级安全策略生效。
// SET LOCAL ROLE 与 set_config(..., true) 的作用域都是当前事务，事务结束后自动复位，
// 因此可以安全复用 PgBouncer 事务级连接池。
func WithUserRLS(ctx context.Context, database *gorm.DB, userID int64, role string, fn func(tx *gorm.DB) error) error {
	if database == nil {
		return fmt.Errorf("database is nil")
	}
	if userID <= 0 {
		return fmt.Errorf("rls user id must be positive: %d", userID)
	}
	if fn == nil {
		return fmt.Errorf("rls callback is nil")
	}

	trimmedRole := strings.TrimSpace(role)
	if trimmedRole != "" && !rlsRolePattern.MatchString(trimmedRole) {
		return fmt.Errorf("invalid rls role %q", role)
	}

	return database.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if trimmedRole != "" {
			// 角色名已经通过标识符校验，无法使用参数占位符，只能拼接。
			if err := tx.Exec("SET LOCAL ROLE " + trimmedRole).Error; err != nil {
				return fmt.Errorf("set local role %s: %w", trimmedRole, err)
			}
		}
		if err := tx.Exec("SELECT set_config('app.current_user_id', ?, true)", strconv.FormatInt(userID, 10)).Error; err != nil {
			return fmt.Errorf("set app.current_user_id: %w", err)
		}
		return fn(tx)
	})
}
