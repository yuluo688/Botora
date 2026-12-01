package platform

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDataDirectoryLock(t *testing.T) {
	dir := t.TempDir()
	close, err := LockData(dir)
	if err != nil {
		t.Fatal(err)
	}
	if other, err := LockData(dir); err == nil {
		other()
		close()
		t.Fatal("opened the same data directory twice")
	}
	close()
	again, err := LockData(dir)
	if err != nil {
		t.Fatal("lock was not released", err)
	}
	again()
}

func TestDataDirectoryLockHonorsLegacyExecutor(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".bothub.lock")
	legacy, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	if err := lockData(legacy); err != nil {
		t.Fatal(err)
	}
	if unlock, err := LockData(dir); err == nil {
		unlock()
		t.Fatal("opened the data directory of an old executor")
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	unlock, err := LockData(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	legacy, err = os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	if err := lockData(legacy); err == nil {
		t.Fatal("legacy executor opened the data of a new executor")
	}
}

func TestDefaultDataDirectoryFindsLegacyDatabase(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, "BotHub")
	current := filepath.Join(dir, "Botora")
	if got := defaultDataDir(dir, "Botora", "BotHub"); got != current {
		t.Fatal("fresh instance did not select its normal default directory")
	}
	if err := os.Mkdir(legacy, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "bothub.sqlite"), []byte("old db fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := defaultDataDir(dir, "Botora", "BotHub"); got != legacy {
		t.Fatal("missed legacy default data directory")
	}
	if err := os.Mkdir(current, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(current, "botora.sqlite"), []byte("current db fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := defaultDataDir(dir, "Botora", "BotHub"); got != current {
		t.Fatal("legacy default unexpectedly took precedence")
	}
}
