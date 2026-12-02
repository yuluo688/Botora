package store

import (
	"path/filepath"
	"testing"
)

func TestMigrationV33SeedsLegacyBotMemoryAndIndexesFTS5Trigram(t *testing.T) {
	dir := t.TempDir()
	old := createHistoricalSchema(t, filepath.Join(dir, dbFilename), 32)
	execMigrationFixture(t, old, `INSERT INTO bots(id,name,workspace,memory) VALUES('b1','研究助手','work','喜欢使用中文总结报告，并在结尾列出Action Items');
INSERT INTO bots(id,name,workspace,memory) VALUES('b2','空记忆','work','   ');`)
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	checkDatabaseValue(t, s.db, "PRAGMA user_version", schemaVersion)
	checkDatabaseValue(t, s.db, "SELECT count(*) FROM memories WHERE bot_id='b1' AND source_type='legacy'", 1)
	checkDatabaseValue(t, s.db, "SELECT count(*) FROM memories WHERE bot_id='b2'", 0)

	// Verify FTS5 trigram supports both CJK and ASCII substring matching without CGO.
	var matchedID string
	if err := s.db.QueryRow(`SELECT id FROM memories_fts WHERE memories_fts MATCH '"中文总结"'`).Scan(&matchedID); err != nil {
		t.Fatalf("CJK FTS5 trigram query failed: %v", err)
	}
	if matchedID != "legacy:b1" {
		t.Fatalf("unexpected matched id: %s", matchedID)
	}
	if err := s.db.QueryRow(`SELECT id FROM memories_fts WHERE memories_fts MATCH '"Action Items"'`).Scan(&matchedID); err != nil {
		t.Fatalf("ASCII FTS5 trigram query failed: %v", err)
	}
	if matchedID != "legacy:b1" {
		t.Fatalf("unexpected ASCII matched id: %s", matchedID)
	}

	// Verify UPDATE OF does not break FTS sync when content changes.
	if _, err := s.db.Exec(`UPDATE memories SET content='改用表格输出关键结论' WHERE id='legacy:b1'`); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`SELECT id FROM memories_fts WHERE memories_fts MATCH '"表格输出"'`).Scan(&matchedID); err != nil {
		t.Fatalf("updated FTS5 trigram query failed: %v", err)
	}
}
