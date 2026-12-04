package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const errDiskSpace = "磁盘可用空间不足"

// ErrInsufficientDisk indicates that destination storage does not have enough free bytes.
var ErrInsufficientDisk = errors.New(errDiskSpace)

// CheckDiskSpace checks available disk space at dir (or its nearest existing ancestor)
// when requiredBytes is positive, failing fast with ErrInsufficientDisk if free < requiredBytes.
func CheckDiskSpace(dir string, requiredBytes int64) error {
	if requiredBytes <= 0 {
		return nil
	}
	probe, err := existingAncestor(dir)
	if err != nil {
		return err
	}
	free, err := FreeDiskBytes(probe)
	if err != nil {
		// Fail open only if filesystem metadata cannot be queried; actual I/O enforces ENOSPC.
		return nil
	}
	if free < uint64(requiredBytes) {
		return fmt.Errorf("%w（需要 %d MiB，当前剩余 %d MiB）", ErrInsufficientDisk, (requiredBytes+(1<<20)-1)>>20, free>>20)
	}
	return nil
}

func existingAncestor(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	cur := abs
	for {
		if _, err := os.Stat(cur); err == nil {
			return cur, nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		cur = parent
	}
}
