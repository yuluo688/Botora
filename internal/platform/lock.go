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
	var legacy *os.File
	if _, statErr := os.Lstat(filepath.Join(dir, ".bothub.lock")); statErr == nil {
		legacy, err = os.OpenFile(filepath.Join(dir, ".bothub.lock"), os.O_RDWR, 0600)
		if err != nil {
			f.Close()
			return nil, errors.New("数据目录已被占用或不支持独占锁；请使用独立目录")
		}
		if err = lockData(legacy); err != nil {
			legacy.Close()
			f.Close()
			return nil, errors.New("数据目录已被占用或不支持独占锁；请使用独立目录")
		}
	}
	return func() {
		if legacy != nil {
			_ = legacy.Close()
		}
		_ = f.Close()
	}, nil
}
