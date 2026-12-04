package platform

import "testing"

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
