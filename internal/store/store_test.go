package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func openWithTestBot(dir string) (*Store, error) {
	db, err := Open(dir)
	if err != nil {
		return nil, err
	}
	if _, err := db.CreateBot("test-initial-bot", "通用助手", ""); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func TestUnknownSchemaIsRejectedWithoutChangingData(t *testing.T) {
	for _, unsupported := range []int{1, schemaVersion + 1} {
		t.Run(fmt.Sprint(unsupported), func(t *testing.T) {
			dir := t.TempDir()
			old, err := openSQLite(filepath.Join(dir, dbFilename), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer old.Close()
			if _, err := old.Exec(fmt.Sprintf(`CREATE TABLE saved_data(value TEXT); INSERT INTO saved_data VALUES('existing'); PRAGMA user_version=%d`, unsupported)); err != nil {
				t.Fatal(err)
			}
			if db, err := Open(dir); err == nil {
				db.Close()
				t.Fatal("opened an unsupported schema")
			}
			var version int
			if err := old.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != unsupported {
				t.Fatalf("unsupported schema version changed: %d (%v)", version, err)
			}
			var value, journal string
			if err := old.QueryRow(`SELECT value FROM saved_data`).Scan(&value); err != nil || value != "existing" {
				t.Fatalf("unsupported schema row changed: %q (%v)", value, err)
			}
			if err := old.QueryRow(`PRAGMA journal_mode`).Scan(&journal); err != nil || journal != "delete" {
				t.Fatalf("unsupported database journal mode changed: %q (%v)", journal, err)
			}
		})
	}
}

func TestSchemaVersionAndRejectsUnsupportedDatabase(t *testing.T) {
	dir := t.TempDir()
	initial, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	var ver int
	if err := initial.db.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil || ver != SchemaVersion() {
		t.Fatalf("unexpected user_version=%d err=%v", ver, err)
	}
	if err := initial.Close(); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(dir, "bad")
	if err := os.MkdirAll(bad, 0700); err != nil {
		t.Fatal(err)
	}
	badDB, err := openSQLite(filepath.Join(bad, dbFilename), nil)
	if err == nil {
		_, _ = badDB.Exec(`PRAGMA user_version = 999`)
		_ = badDB.Close()
		if _, err := Open(bad); err == nil {
			t.Fatal("expected Open to reject incompatible schema version")
		}
	}
}

func TestExistingV2GetsAdditiveGroupIndexes(t *testing.T) {
	dir := t.TempDir()
	previous, err := openSQLite(filepath.Join(dir, dbFilename), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := previous.Exec(schema + `; PRAGMA user_version=2; INSERT INTO settings(key,value) VALUES('audit-existing','keep');`); err != nil {
		previous.Close()
		t.Fatal(err)
	}
	if err := previous.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		db, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		var indexes, version int
		var seed string
		err = db.db.QueryRow(`SELECT (SELECT count(*) FROM sqlite_schema WHERE type='index' AND name IN ('group_task_links_run_message','group_messages_run_bot')),
			(SELECT user_version FROM pragma_user_version), (SELECT value FROM settings WHERE key='audit-existing')`).Scan(&indexes, &version, &seed)
		if closeErr := db.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if err != nil || indexes != 2 || version != 2 || seed != "keep" {
			t.Fatalf("indexes=%d version=%d seed=%q: %v", indexes, version, seed, err)
		}
	}
}

func TestQueueRecovery(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "数据 目录 #%")
	db, err := openWithTestBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	a, err := db.SubmitChat("b1", "a", "first", "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := db.SubmitChat("b1", "b", "second", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.SubmitChat("b1", "a", "changed", ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("idempotence: %v", err)
	}
	run, err := db.Claim(t.Context(), "b1")
	if err != nil || run.ID != a.ID || run.RunID == "" {
		t.Fatalf("claim: %+v %v", run, err)
	}
	if _, err = db.Transition(run.ID, a.Version, "cancelled", "stale"); !errors.Is(err, ErrConflict) {
		t.Fatalf("non-atomic version: %v", err)
	}
	addSampleBots(t, db)
	for _, bot := range []string{"b1", "b2", "b3"} {
		if err = os.WriteFile(filepath.Join(dir, "bots", bot, "workspace", "同名 标记.txt"), []byte(bot), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.Recover(); err != nil {
		t.Fatal(err)
	}
	x, _ := db.Task(a.ID)
	y, _ := db.Task(b.ID)
	if x.State != "queued" || y.State != "queued" {
		t.Fatalf("incorrect recovery: %s / %s", x.State, y.State)
	}
	es, err := db.Events(a.ID, 0)
	if err != nil || len(es) != 3 || es[0].ID >= es[1].ID || es[1].ID >= es[2].ID {
		t.Fatalf("events: %+v %v", es, err)
	}
	for _, bot := range []string{"b1", "b2", "b3"} {
		got, err := os.ReadFile(filepath.Join(dir, "bots", bot, "workspace", "同名 标记.txt"))
		if err != nil || string(got) != bot {
			t.Fatalf("workspace: %s %v", got, err)
		}
	}
}
