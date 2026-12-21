package bootstrap

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

func TestParseMigrationVersion(t *testing.T) {
	version, err := parseMigrationVersion("37\n")
	if err != nil || version != 37 {
		t.Fatalf("parseMigrationVersion() = %d, %v", version, err)
	}
	if _, err := parseMigrationVersion("37 (dirty)"); err == nil {
		t.Fatal("parseMigrationVersion(dirty) error = nil")
	}
	if _, err := parseMigrationVersion(""); err == nil {
		t.Fatal("parseMigrationVersion(empty) error = nil")
	}
}

func TestHelmMigrationCopiesMatchSourceFilenameSet(test *testing.T) {
	readNames := func(path string) map[string]struct{} {
		test.Helper()
		entries, err := os.ReadDir(path)
		if err != nil {
			test.Fatalf("读取迁移目录失败：%s，%v", path, err)
		}
		names := make(map[string]struct{}, len(entries))
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			names[entry.Name()] = struct{}{}
		}
		return names
	}
	source := readNames("../../migrations")
	helm := readNames("../../deploy/helm/messagefeed/files/migrations")
	var missing, extra []string
	for name := range source {
		if _, ok := helm[name]; !ok {
			missing = append(missing, name)
		}
	}
	for name := range helm {
		if _, ok := source[name]; !ok {
			extra = append(extra, name)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) > 0 || len(extra) > 0 {
		test.Fatalf("Helm 迁移副本与源目录不一致：缺少 %v，多出 %v", missing, extra)
	}
}

func TestRepositoryMigrationsFollowDeploymentPolicy(test *testing.T) {
	for _, path := range []string{"../../migrations", "../../deploy/helm/messagefeed/files/migrations"} {
		entries, err := os.ReadDir(path)
		if err != nil {
			test.Fatalf("读取迁移目录失败：%s，%v", path, err)
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".up.sql") {
				continue
			}
			matches := migrationFilenamePattern.FindStringSubmatch(entry.Name())
			if len(matches) != 3 {
				test.Fatalf("正式迁移目录包含非法文件名：%s/%s", path, entry.Name())
			}
			version, err := strconv.ParseUint(matches[1], 10, 64)
			if err != nil {
				test.Fatalf("解析迁移版本失败：%s，%v", entry.Name(), err)
			}
			if version <= migrationPolicyBaselineVersion {
				continue
			}
			description := "_" + strings.ToLower(matches[2]) + "_"
			phase := "expand"
			if strings.Contains(description, "_contract_") {
				phase = "contract"
			}
			directory := test.TempDir()
			contents, err := os.ReadFile(filepath.Join(path, entry.Name()))
			if err != nil {
				test.Fatalf("读取迁移文件失败：%s，%v", entry.Name(), err)
			}
			if err := os.WriteFile(filepath.Join(directory, entry.Name()), contents, 0o600); err != nil {
				test.Fatalf("准备迁移校验目录失败：%s，%v", entry.Name(), err)
			}
			if err := validatePendingMigrations(directory, version-1, phase); err != nil {
				test.Fatalf("正式迁移目录未满足部署规则：%s，%v", path, err)
			}
		}
	}
}

func TestValidatePendingMigrationsEnforcesExpandContract(t *testing.T) {
	tests := []struct {
		name           string
		filename       string
		sql            string
		currentVersion uint64
		phase          string
		wantError      string
	}{
		{
			name:           "expand accepts additive schema",
			filename:       "000038_expand_add_probe.up.sql",
			sql:            "CREATE TABLE migration_probe (id BIGINT PRIMARY KEY);",
			currentVersion: 37,
			phase:          "expand",
		},
		{
			name:           "expand rejects destructive schema",
			filename:       "000038_expand_drop_probe.up.sql",
			sql:            "ALTER TABLE migration_probe DROP COLUMN obsolete_value;",
			currentVersion: 37,
			phase:          "expand",
			wantError:      "destructive operation DROP",
		},
		{
			name:           "comments and string literals are ignored",
			filename:       "000038_expand_add_comment.up.sql",
			sql:            "-- DROP TABLE ignored\nCOMMENT ON TABLE migration_probe IS 'DELETE FROM ignored';",
			currentVersion: 37,
			phase:          "expand",
		},
		{
			name:           "procedural destructive schema is rejected",
			filename:       "000038_expand_procedural_drop.up.sql",
			sql:            "DO $$ BEGIN DROP TABLE migration_probe; END $$;",
			currentVersion: 37,
			phase:          "expand",
			wantError:      "destructive operation DROP",
		},
		{
			name:           "expand permits replacing a constraint",
			filename:       "000038_expand_replace_constraint.up.sql",
			sql:            "ALTER TABLE migration_probe DROP CONSTRAINT IF EXISTS old_constraint; ALTER TABLE migration_probe ADD CONSTRAINT new_constraint CHECK (id > 0);",
			currentVersion: 37,
			phase:          "expand",
		},
		{
			name:           "legacy agent turn migration is treated as expand",
			filename:       "000039_add_agent_turn_queue.up.sql",
			sql:            "ALTER TABLE agent_turns ADD COLUMN IF NOT EXISTS lease_until TIMESTAMP WITH TIME ZONE;",
			currentVersion: 37,
			phase:          "expand",
		},
		{
			name:           "contract accepts explicit destructive schema",
			filename:       "000038_contract_drop_probe.up.sql",
			sql:            "DROP TABLE migration_probe;",
			currentVersion: 37,
			phase:          "contract",
		},
		{
			name:           "phase mismatch is rejected",
			filename:       "000038_contract_drop_probe.up.sql",
			sql:            "DROP TABLE migration_probe;",
			currentVersion: 37,
			phase:          "expand",
			wantError:      "MIGRATION_PHASE=expand",
		},
		{
			name:           "missing phase marker is rejected",
			filename:       "000038_add_probe.up.sql",
			sql:            "CREATE TABLE migration_probe (id BIGINT PRIMARY KEY);",
			currentVersion: 37,
			phase:          "expand",
			wantError:      "must include _expand_ or _contract_",
		},
		{
			name:           "applied contract migration is ignored",
			filename:       "000038_contract_drop_probe.up.sql",
			sql:            "DROP TABLE migration_probe;",
			currentVersion: 38,
			phase:          "expand",
		},
		{
			name:           "legacy migration is below policy baseline",
			filename:       "000001_init_schema.up.sql",
			sql:            "DROP TABLE legacy_probe;",
			currentVersion: 0,
			phase:          "expand",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			directory := t.TempDir()
			if err := os.WriteFile(filepath.Join(directory, test.filename), []byte(test.sql), 0o600); err != nil {
				t.Fatalf("WriteFile() error = %v", err)
			}
			err := validatePendingMigrations(directory, test.currentVersion, test.phase)
			if test.wantError == "" {
				if err != nil {
					t.Fatalf("validatePendingMigrations() error = %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), test.wantError) {
				t.Fatalf("validatePendingMigrations() error = %v, want %q", err, test.wantError)
			}
		})
	}
}
