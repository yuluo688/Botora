package systemlog

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
)

const maxLogBytes = 2 << 20
const appendLog = os.O_WRONLY | os.O_CREATE | os.O_APPEND

var (
	ErrDisabled    = errors.New("系统日志未开启")
	ErrUnavailable = errors.New("无法开启系统日志")
)

// File records service logs in the data directory and keeps one rotated file.
type File struct {
	mu      sync.Mutex
	path    string
	enabled bool
}

func New(dir string) *File {
	return &File{path: filepath.Join(dir, "botora.log")}
}

// Configure changes collection only after persist succeeds. An enabled file is
// opened first so a filesystem error cannot leave a new preference saved.
func (l *File) Configure(enabled bool, persist func() error) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if enabled && !l.enabled {
		if err := checkWritable(l.path); err != nil {
			return fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
	}
	if persist != nil {
		if err := persist(); err != nil {
			return err
		}
	}
	l.enabled = enabled
	return nil
}

func checkWritable(path string) error {
	if _, err := logFileSize(path); err != nil {
		return err
	}
	f, err := os.OpenFile(path, appendLog, 0600)
	if err != nil {
		return err
	}
	return f.Close()
}

func logFileSize(path string) (int64, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, errors.New("日志路径不是普通文件")
	}
	return info.Size(), nil
}

func (l *File) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.enabled || len(p) > maxLogBytes {
		return len(p), nil
	}
	size, err := logFileSize(l.path)
	if err != nil {
		return 0, err
	}
	if size > int64(maxLogBytes-len(p)) {
		if err := os.Rename(l.path, l.path+".1"); err != nil {
			return 0, err
		}
	}
	f, err := os.OpenFile(l.path, appendLog, 0600)
	if err != nil {
		return 0, err
	}
	n, err := f.Write(p)
	return n, errors.Join(err, f.Close())
}

func (l *File) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.enabled {
		return nil, ErrDisabled
	}
	var result []byte
	for _, path := range []string{l.path + ".1", l.path} {
		if size, err := logFileSize(path); err != nil {
			return nil, err
		} else if size == 0 {
			continue
		}
		f, err := os.Open(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(f, maxLogBytes))
		_ = f.Close()
		if err != nil {
			return nil, err
		}
		result = append(result, data...)
	}
	return result, nil
}
