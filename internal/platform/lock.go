package platform

import (
	"errors"
	"os"
	"path/filepath"
)

// LockData prevents two Botora executors from recovering or operating the same
// queues and browser profiles at once. The file stays in place while unlocked.
func LockData(dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, ".botora.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = lockData(f); err != nil {
		f.Close()
		return nil, errors.New("数据目录已被占用或不支持独占锁；请使用独立目录")
	}
	// Older executors may still open the same workspace under their lock name.
	legacyPath := filepath.Join(dir, ".bothub.lock")
	_, lockErr := os.Lstat(legacyPath)
	_, dbErr := os.Lstat(filepath.Join(dir, "bothub.sqlite"))
	var legacy *os.File
	if dbErr == nil || !errors.Is(lockErr, os.ErrNotExist) {
		legacy, err = os.OpenFile(legacyPath, os.O_CREATE|os.O_RDWR, 0600)
		if err == nil {
			err = lockData(legacy)
		}
		if err != nil {
			if legacy != nil {
				_ = legacy.Close()
			}
			_ = f.Close()
			return nil, errors.New("旧版数据目录已被占用或无法锁定")
		}
	}
	return func() {
		if legacy != nil {
			_ = legacy.Close()
		}
		_ = f.Close()
	}, nil
}
