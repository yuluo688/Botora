package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestPreviewMigrationPreservesV1Tasks(t *testing.T) {
	dir := t.TempDir()
	old, err := sql.Open("sqlite", filepath.Join(dir, "bothub.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(`CREATE TABLE bots(id TEXT PRIMARY KEY,name TEXT NOT NULL,workspace TEXT NOT NULL);
CREATE TABLE tasks(id TEXT PRIMARY KEY,bot_id TEXT NOT NULL,client_request_id TEXT NOT NULL UNIQUE,goal TEXT NOT NULL,state TEXT NOT NULL,version INTEGER NOT NULL,run_id TEXT NOT NULL,message TEXT NOT NULL,created_at TEXT NOT NULL,updated_at TEXT NOT NULL);
CREATE TABLE task_events(id INTEGER PRIMARY KEY,task_id TEXT,type TEXT,message TEXT,time TEXT);
INSERT INTO bots VALUES('b1','custom name','workspace');
INSERT INTO tasks VALUES('old','b1','request','old task','queued',1,'','waiting','now','now');
PRAGMA user_version=1;`)
	old.Close()
	if err != nil {
		t.Fatal(err)
	}
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := os.Stat(filepath.Join(dir, dbFilename)); err != nil {
		t.Fatalf("expected migrated %s: %v", dbFilename, err)
	}
	if _, err := os.Lstat(filepath.Join(dir, legacyDBFilename)); !os.IsNotExist(err) {
		t.Fatalf("expected %s to be migrated away, stat=%v", legacyDBFilename, err)
	}
	tr, err := db.Task("old")
	if err != nil || tr.Goal != "old task" || tr.Site != "" || tr.Tabs != 0 || tr.Automate || tr.Kind != KindFixture {
		t.Fatalf("old task not preserved: %+v %v", tr, err)
	}
}

func TestLegacyDatabaseAndWALMigration(t *testing.T) {
	dir := t.TempDir()
	legacyPath := filepath.Join(dir, legacyDBFilename)
	old, err := sql.Open("sqlite", legacyPath+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(`CREATE TABLE bots(id TEXT PRIMARY KEY,name TEXT NOT NULL,workspace TEXT NOT NULL);
CREATE TABLE tasks(id TEXT PRIMARY KEY,bot_id TEXT NOT NULL,client_request_id TEXT NOT NULL UNIQUE,goal TEXT NOT NULL,state TEXT NOT NULL,version INTEGER NOT NULL,run_id TEXT NOT NULL,message TEXT NOT NULL,created_at TEXT NOT NULL,updated_at TEXT NOT NULL);
CREATE TABLE task_events(id INTEGER PRIMARY KEY,task_id TEXT,type TEXT,message TEXT,time TEXT);
INSERT INTO bots VALUES('b1','Legacy Bot','workspace');
INSERT INTO tasks VALUES('t-wal','b1','req-wal','wal task','queued',1,'','waiting','now','now');
PRAGMA user_version=1;`)
	if err != nil {
		old.Close()
		t.Fatal(err)
	}
	old.Close()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tr, err := db.Task("t-wal")
	if err != nil || tr.Goal != "wal task" {
		t.Fatalf("migrated WAL task missing: %+v %v", tr, err)
	}
}

func TestQueueRecovery(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "数据 目录 #%")
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a, err := db.Submit("b1", "a", "first")
	if err != nil {
		t.Fatal(err)
	}
	b, err := db.Submit("b1", "b", "second")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Submit("b1", "a", "changed"); !errors.Is(err, ErrConflict) {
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
	if x.State != "interrupted" || y.State != "queued" {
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
