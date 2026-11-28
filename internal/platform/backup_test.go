package platform

import (
	"botora/internal/store"
	"botora/internal/teststore"
	"os"
	"path/filepath"
	"testing"
)

func TestStoppedBackupRestoresAnIndependentStore(t *testing.T) {
	base := t.TempDir()
	data := filepath.Join(base, "source")
	backup := filepath.Join(base, "backup")
	db, err := teststore.OpenWithBot(data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.SaveMemory("b1", "persistent memory"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.CreateBot("writer", "Writer", ""); err != nil {
		t.Fatal(err)
	}
	if _, err = db.SubmitChat("b2", "key", "pending", ""); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join("bots", "b2", "workspace", "doc.txt")
	if err = os.WriteFile(filepath.Join(data, marker), []byte("workspace content"), 0600); err != nil {
		t.Fatal(err)
	}
	unlock, err := LockData(data)
	if err != nil {
		t.Fatal(err)
	}
	err = Backup(data, backup)
	unlock()
	if err == nil {
		t.Fatal("backup accepted an active data directory")
	}
	if err = Backup(data, filepath.Join(data, "inside")); err == nil {
		t.Fatal("recursive copy allowed")
	}
	if err = Backup(data, backup); err != nil {
		t.Fatal(err)
	}
	if err = Backup(data, backup); err == nil {
		t.Fatal("overwrote backup")
	}
	restored, err := store.Open(backup)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if memory, err := restored.Memory("b1"); err != nil || memory != "persistent memory" {
		t.Fatal("missing memory", err)
	}
	if c, err := restored.Conversation("b2", 0); err != nil || len(c.Turns) != 1 || c.Turns[0].State != "queued" {
		t.Fatal("missing queued task", err)
	}
	if text, err := os.ReadFile(filepath.Join(backup, marker)); err != nil || string(text) != "workspace content" {
		t.Fatal("workspace not copied", err)
	}
}

func TestBackupRefusesDestinationWithinDirectoryAlias(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "Store")
	alias := filepath.Join(dir, "STORE")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(alias); os.IsNotExist(err) {
		t.Skip("requires a case-insensitive volume")
	} else if err != nil {
		t.Fatal(err)
	}
	if err := Backup(source, filepath.Join(alias, "backup")); err == nil || err.Error() != "备份必须保存在数据目录以外" {
		t.Fatalf("backup failed to reject the destination before inspecting the data directory: %v", err)
	}
}
