package platform

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// Backup copies a stopped, exclusively locked instance to a new directory.
// A staging directory keeps an interrupted copy from looking restorable.
func Backup(source, destination string) error {
	root, err := filepath.EvalSymlinks(source)
	if err != nil {
		return err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(destination))
	if err != nil {
		return err
	}
	parent, err = filepath.Abs(parent)
	if err != nil {
		return err
	}
	destination = filepath.Join(parent, filepath.Base(destination))
	root, err = filepath.Abs(root)
	if err != nil {
		return err
	}
	within, err := filepath.Rel(root, destination)
	if err == nil && (within == "." || filepath.IsLocal(within)) {
		return errors.New("备份必须保存在数据目录以外")
	}
	if _, err = os.Lstat(destination); !errors.Is(err, fs.ErrNotExist) {
		return errors.New("备份目标必须是尚不存在的目录")
	}
	unlock, err := LockData(root)
	if err != nil {
		return err
	}
	defer unlock()
	hasDB := false
	for _, name := range []string{"botora.sqlite", "bothub.sqlite"} {
		info, statErr := os.Lstat(filepath.Join(root, name))
		if statErr == nil && info.Mode().IsRegular() {
			hasDB = true
			break
		}
	}
	if !hasDB {
		return errors.New("数据目录缺少有效的数据库文件")
	}
	stage, err := os.MkdirTemp(parent, ".botora-backup-incomplete-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage) // Only the newly created private staging directory.
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || rel == "." {
			return err
		}
		if rel == ".botora.lock" || rel == ".bothub.lock" {
			return nil
		}
		output := filepath.Join(stage, rel)
		if d.IsDir() {
			return os.Mkdir(output, 0700)
		}
		if !d.Type().IsRegular() {
			return errors.New("备份拒绝符号链接或特殊文件：" + rel)
		}
		return copyBackup(path, output)
	})
	if err != nil {
		return err
	}
	if _, err = os.Lstat(destination); !errors.Is(err, fs.ErrNotExist) {
		return errors.New("备份期间目标目录已被占用")
	}
	return os.Rename(stage, destination)
}

func copyBackup(path, output string) error {
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(output, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	return errors.Join(err, out.Close())
}
