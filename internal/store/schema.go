package store

import (
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	"botora/internal/appsecret"
)

const schemaVersion = 32

// MinSchemaVersion is the oldest schema that can be upgraded directly.
const MinSchemaVersion = 1

// SchemaVersion returns the schema version written by this build.
func SchemaVersion() int { return schemaVersion }

//go:embed schema.sql
var schema string

func initDB(db *sql.DB, file, dir string) error {
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version == schemaVersion {
		return nil
	}
	// Keep the migration's writer lock and connection settings separate from
	// ordinary store operations and take the snapshot on another connection.
	migrationDB, err := openSQLite(file, url.Values{"_txlock": {"immediate"}, "_pragma": {"synchronous(FULL)"}})
	if err != nil {
		return err
	}
	defer migrationDB.Close()
	tx, err := migrationDB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	var backup string
	switch {
	case version == schemaVersion:
		return nil
	case version == 0:
		var initialized bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_schema)").Scan(&initialized); err != nil {
			return err
		}
		if initialized {
			return errors.New("不支持无版本号的数据库")
		}
		if _, err := tx.Exec(schema + routineSchema); err != nil {
			return err
		}
	case version < MinSchemaVersion || version > schemaVersion:
		return fmt.Errorf("不支持数据库版本 %d，当前版本为 %d", version, schemaVersion)
	default:
		backup, err = createMigrationBackup(db, dir, version)
		if err != nil {
			return fmt.Errorf("创建迁移前备份失败：%w", err)
		}
		if err := upgradeSchema(tx, dir, version); err != nil {
			return fmt.Errorf("数据库升级失败，已保留原始数据与备份 %s：%w", backup, err)
		}
	}
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version=%d", schemaVersion)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		if backup != "" {
			return fmt.Errorf("无法提交数据库升级，备份位于 %s：%w", backup, err)
		}
		return err
	}
	return nil
}

func upgradeSchema(tx *sql.Tx, dir string, version int) error {
	for next := version + 1; next <= schemaVersion; next++ {
		if next == 8 {
			if err := restoreLegacyWorkspaceBots(tx, dir); err != nil {
				return fmt.Errorf("恢复旧版 Bot 工作区：%w", err)
			}
		}
		if err := applyLegacyMigration(tx, next); err != nil {
			return fmt.Errorf("升级到版本 %d：%w", next, err)
		}
	}
	var hasRoutineRuns bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='routine_runs')").Scan(&hasRoutineRuns); err != nil {
		return fmt.Errorf("检查定时任务历史表：%w", err)
	}
	if !hasRoutineRuns {
		if _, err := tx.Exec(routineSchema); err != nil {
			return fmt.Errorf("迁移定时任务历史：%w", err)
		}
	}
	if err := migrateVault(tx, filepath.Join(dir, appsecret.KeyFilename)); err != nil {
		return fmt.Errorf("迁移加密设置：%w", err)
	}
	var integrity string
	if err := tx.QueryRow("PRAGMA quick_check").Scan(&integrity); err != nil {
		return err
	}
	if integrity != "ok" {
		return fmt.Errorf("数据库一致性检查失败：%s", integrity)
	}
	rows, err := tx.Query("PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	defer rows.Close()
	if rows.Next() {
		return errors.New("数据库外键一致性检查失败")
	}
	return rows.Err()
}

// Before schema 8, a fixed workspace could outlive its corresponding Bot row.
func restoreLegacyWorkspaceBots(tx *sql.Tx, dir string) error {
	for number := 1; number <= 3; number++ {
		id := fmt.Sprintf("b%d", number)
		workspace := filepath.Join(dir, "bots", id, "workspace")
		info, err := os.Lstat(workspace)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if info.IsDir() {
			if _, err := tx.Exec("INSERT OR IGNORE INTO bots(id,name,workspace) VALUES(?,?,?)", id, fmt.Sprintf("Bot %02d", number), workspace); err != nil {
				return err
			}
		}
	}
	return nil
}
