package db

import (
	"context"
	"strings"
	"testing"

	"gorm.io/gorm"
)

func TestWithUserRLSRejectsInvalidArguments(t *testing.T) {
	database := &gorm.DB{}
	callback := func(tx *gorm.DB) error { return nil }

	tests := []struct {
		name     string
		database *gorm.DB
		userID   int64
		role     string
		fn       func(tx *gorm.DB) error
		want     string
	}{
		{name: "nil database", database: nil, userID: 1, role: DefaultRLSRole, fn: callback, want: "database is nil"},
		{name: "zero user id", database: database, userID: 0, role: DefaultRLSRole, fn: callback, want: "must be positive"},
		{name: "negative user id", database: database, userID: -7, role: DefaultRLSRole, fn: callback, want: "must be positive"},
		{name: "nil callback", database: database, userID: 1, role: DefaultRLSRole, fn: nil, want: "callback is nil"},
		{name: "role injection", database: database, userID: 1, role: "messagefeed_app; DROP TABLE users", fn: callback, want: "invalid rls role"},
		{name: "role with quotes", database: database, userID: 1, role: `messagefeed_app"; --`, fn: callback, want: "invalid rls role"},
		{name: "role starting with digit", database: database, userID: 1, role: "1role", fn: callback, want: "invalid rls role"},
		{name: "role with dash", database: database, userID: 1, role: "messagefeed-app", fn: callback, want: "invalid rls role"},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			err := WithUserRLS(context.Background(), testCase.database, testCase.userID, testCase.role, testCase.fn)
			if err == nil {
				t.Fatalf("WithUserRLS() error = nil, want error containing %q", testCase.want)
			}
			if !strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("WithUserRLS() error = %q, want error containing %q", err.Error(), testCase.want)
			}
		})
	}
}

func TestRLSRolePatternAcceptsValidIdentifiers(t *testing.T) {
	for _, role := range []string{DefaultRLSRole, "messagefeed_app", "app_role_2", "_internal"} {
		if !rlsRolePattern.MatchString(role) {
			t.Fatalf("rlsRolePattern rejected valid role %q", role)
		}
	}
}
