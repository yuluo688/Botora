package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func createHistoricalSchema(t *testing.T, file string, version int) *sql.DB {
	t.Helper()
	db, err := openSQLite(file, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for v := 1; v <= version; v++ {
		if err := applyLegacyMigration(tx, v); err != nil {
			t.Fatalf("build historical schema %d: %v", v, err)
		}
	}
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version=%d", version)); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return db
}

func execMigrationFixture(t *testing.T, db *sql.DB, ddl string, args ...any) {
	t.Helper()
	if _, err := db.Exec(ddl, args...); err != nil {
		t.Fatal(err)
	}
}

func checkDatabaseValue[T comparable](t *testing.T, db *sql.DB, query string, want T) {
	t.Helper()
	var got T
	if err := db.QueryRow(query).Scan(&got); err != nil || got != want {
		t.Fatalf("%s: got %v, want %v (%v)", query, got, want, err)
	}
}

func openMigrationBackup(t *testing.T, dir string) *sql.DB {
	t.Helper()
	parent := filepath.Join(dir, migrationBackupsDir)
	entries, err := os.ReadDir(parent)
	if err != nil || len(entries) != 1 || !entries[0].IsDir() || strings.HasPrefix(entries[0].Name(), ".") {
		t.Fatalf("expected one completed migration backup, got %v (%v)", entries, err)
	}
	path := filepath.Join(parent, entries[0].Name(), dbFilename)
	backup, err := openSQLite(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = backup.Close() })
	checkDatabaseValue(t, backup, "PRAGMA journal_mode", "delete")
	return backup
}

func TestMigrationImportsLegacyWALAndKeepsOriginal(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "旧数据 #%")
	workspace := filepath.Join(dir, "bots", "b1", "workspace")
	if err := os.MkdirAll(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "existing.txt"), []byte("old workspace"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "bots", "b2", "workspace"), 0700); err != nil {
		t.Fatal(err)
	}
	old := createHistoricalSchema(t, filepath.Join(dir, legacyDBFilename), 1)
	checkDatabaseValue(t, old, "PRAGMA journal_mode=WAL", "wal")
	execMigrationFixture(t, old, `PRAGMA wal_autocheckpoint=0;
INSERT INTO bots VALUES('b1','原有 Bot',?);
INSERT INTO tasks VALUES('old','b1','old-request','历史任务','queued',1,'','waiting','now','now');
INSERT INTO task_events(task_id,type,message,time) VALUES('old','queued','历史记录','now');`, workspace)
	execMigrationFixture(t, old, "INSERT INTO settings VALUES('admin_password','original-hash')")
	if info, err := os.Stat(filepath.Join(dir, legacyDBFilename+"-wal")); err != nil || info.Size() == 0 {
		t.Fatalf("fixture did not write WAL: %v", err)
	}

	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	checkDatabaseValue(t, db.db, "PRAGMA user_version", schemaVersion)
	checkDatabaseValue(t, old, "PRAGMA user_version", 1)
	checkDatabaseValue(t, old, "SELECT goal FROM tasks WHERE id='old'", "历史任务")
	checkDatabaseValue(t, db.db, "SELECT name FROM bots WHERE id='b1'", "原有 Bot")
	checkDatabaseValue(t, db.db, "SELECT count(*) FROM conversations WHERE bot_id='b1'", 1)
	checkDatabaseValue(t, db.db, "SELECT count(*) FROM conversations WHERE bot_id='b2'", 1)
	task, err := db.Task("old")
	if err != nil || task.Goal != "历史任务" || task.Kind != KindFixture || task.State != "queued" {
		t.Fatalf("old task unavailable: %+v (%v)", task, err)
	}
	events, err := db.Events("old", 0)
	if err != nil || len(events) != 1 || events[0].Message != "历史记录" {
		t.Fatalf("old events unavailable: %+v (%v)", events, err)
	}
	if hash, err := db.Password(); err != nil || hash != "original-hash" {
		t.Fatalf("administrator password was lost: %v", err)
	}
	if body, err := os.ReadFile(filepath.Join(workspace, "existing.txt")); err != nil || string(body) != "old workspace" {
		t.Fatalf("workspace changed: %v", err)
	}
	backup := openMigrationBackup(t, dir)
	checkDatabaseValue(t, backup, "PRAGMA user_version", 1)
	checkDatabaseValue(t, backup, "SELECT message FROM task_events WHERE task_id='old'", "历史记录")

	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	checkDatabaseValue(t, again.db, "SELECT count(*) FROM conversations WHERE bot_id='b1'", 1)
	openMigrationBackup(t, dir)
}

func TestMigrationPreservesGroupReferencesAndConfiguredRounds(t *testing.T) {
	dir := t.TempDir()
	old := createHistoricalSchema(t, filepath.Join(dir, dbFilename), 19)
	execMigrationFixture(t, old, `INSERT INTO bots(id,name,workspace) VALUES('b1','Bot','work');
INSERT INTO chat_groups(id,name,max_rounds,created_at,updated_at) VALUES('g1','群聊',7,'now','now');
INSERT INTO group_members(group_id,bot_id,joined_at) VALUES('g1','b1','now');
INSERT INTO group_messages(group_id,sender_type,body,created_at) VALUES('g1','user','已有消息','now');`)
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	checkDatabaseValue(t, db.db, "SELECT max_rounds FROM chat_groups WHERE id='g1'", 7)
	checkDatabaseValue(t, db.db, "SELECT bot_id FROM group_members WHERE group_id='g1'", "b1")
	checkDatabaseValue(t, db.db, "SELECT body FROM group_messages WHERE group_id='g1'", "已有消息")
	checkDatabaseValue(t, openMigrationBackup(t, dir), "PRAGMA user_version", 19)
}

func TestMigrationFailureRollsBackEveryStep(t *testing.T) {
	dir := t.TempDir()
	old := createHistoricalSchema(t, filepath.Join(dir, dbFilename), 26)
	execMigrationFixture(t, old, `INSERT INTO bots(id,name,workspace) VALUES('b1','Bot','work');
INSERT INTO website_logins(id,name,bot_id,login_url,origin,ciphertext,revision)
 VALUES('login','凭据','b1','https://example.test/','https://example.test',x'0011',1);`)
	// Match the historical column order explicitly below when checking the
	// roll-back, including DDL that had succeeded before key loading failed.
	if db, err := Open(dir); err == nil {
		db.Close()
		t.Fatal("upgrade succeeded without the encryption key")
	} else if !strings.Contains(err.Error(), "迁移加密设置") {
		t.Fatalf("did not reach encryption migration: %v", err)
	}
	checkDatabaseValue(t, old, "PRAGMA user_version", 26)
	checkDatabaseValue(t, old, "PRAGMA journal_mode", "delete")
	checkDatabaseValue(t, old, "SELECT hex(ciphertext) FROM website_logins WHERE id='login'", "0011")
	checkDatabaseValue(t, old, "SELECT count(*) FROM pragma_table_info('website_logins') WHERE name='legacy_bot_id'", 0)
	checkDatabaseValue(t, old, "SELECT count(*) FROM sqlite_schema WHERE name IN ('assistant_checkpoints','personal_vault_entries','routine_runs')", 0)
	backup := openMigrationBackup(t, dir)
	checkDatabaseValue(t, backup, "PRAGMA user_version", 26)
	checkDatabaseValue(t, backup, "SELECT hex(ciphertext) FROM website_logins WHERE id='login'", "0011")
}

func TestMigrationDoesNotModifyDatabaseWhenBackupFails(t *testing.T) {
	dir := t.TempDir()
	old := createHistoricalSchema(t, filepath.Join(dir, dbFilename), 29)
	if err := os.WriteFile(filepath.Join(dir, migrationBackupsDir), []byte("already occupied"), 0600); err != nil {
		t.Fatal(err)
	}
	if db, err := Open(dir); err == nil {
		db.Close()
		t.Fatal("upgrade succeeded without establishing a backup")
	}
	checkDatabaseValue(t, old, "PRAGMA user_version", 29)
	checkDatabaseValue(t, old, "SELECT count(*) FROM pragma_table_info('website_logins') WHERE name='bot_id'", 1)
}

func TestMigrationBackupDoesNotFollowDirectorySymlink(t *testing.T) {
	dir := t.TempDir()
	redirect := t.TempDir()
	old := createHistoricalSchema(t, filepath.Join(dir, dbFilename), 29)
	if err := os.Symlink(redirect, filepath.Join(dir, migrationBackupsDir)); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}
	if db, err := Open(dir); err == nil {
		_ = db.Close()
		t.Fatal("upgrade accepted a redirected migration backup")
	}
	if entries, err := os.ReadDir(redirect); err != nil || len(entries) != 0 {
		t.Fatalf("backup was redirected through a symlink: %v", err)
	}
	checkDatabaseValue(t, old, "PRAGMA user_version", 29)
}

func TestCorruptLegacyFileCannotLookLikeEmptyInstallation(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, legacyDBFilename), []byte("invalid legacy database"), 0600); err != nil {
		t.Fatal(err)
	}
	if db, err := Open(dir); err == nil {
		_ = db.Close()
		t.Fatal("bad legacy database was silently treated as a new installation")
	}
	if _, err := os.Stat(filepath.Join(dir, dbFilename)); !os.IsNotExist(err) {
		t.Fatalf("unexpected new database after failed import: %v", err)
	}
}

func TestMigrationFromSchema31PreservesRoutineRunsAndAddsBotReasoningEffort(t *testing.T) {
	dir := t.TempDir()
	old := createHistoricalSchema(t, filepath.Join(dir, dbFilename), 30)
	execMigrationFixture(t, old, routineSchema+`
INSERT INTO bots(id,name,workspace) VALUES('b1','Bot','work');
INSERT INTO tasks(id,bot_id,client_request_id,goal,state,version,run_id,message,created_at,updated_at)
 VALUES('t1','b1','internal:routine:r1:1700000000','g','succeeded',1,'run1','ok','now','now');
INSERT INTO routine_runs(routine_id,scheduled_at,routine_name,task_id) VALUES('r1',1700000000,'每日简报','t1');
PRAGMA user_version=31;`)

	db, err := Open(dir)
	if err != nil {
		t.Fatalf("upgrade from v31 failed: %v", err)
	}
	defer db.Close()
	checkDatabaseValue(t, db.db, "PRAGMA user_version", schemaVersion)
	checkDatabaseValue(t, db.db, "SELECT count(*) FROM pragma_table_info('bots') WHERE name='reasoning_effort'", 1)
	checkDatabaseValue(t, db.db, "SELECT routine_name FROM routine_runs WHERE task_id='t1'", "每日简报")
	checkDatabaseValue(t, openMigrationBackup(t, dir), "PRAGMA user_version", 31)
}
