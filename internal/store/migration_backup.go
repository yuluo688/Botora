package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"botora/internal/appsecret"

	"modernc.org/sqlite"
)

const (
	legacyDBFilename    = "bothub.sqlite"
	migrationBackupsDir = "migration-backups"
)

func sqliteURI(file string, options url.Values) string {
	name := filepath.ToSlash(file)
	if filepath.VolumeName(file) != "" && !strings.HasPrefix(name, "/") {
		name = "/" + name
	}
	u := url.URL{Scheme: "file", Path: name, RawQuery: options.Encode()}
	return u.String()
}

func openSQLite(file string, options url.Values) (*sql.DB, error) {
	if options == nil {
		options = make(url.Values)
	}
	options.Add("_pragma", "busy_timeout(3000)")
	options.Add("_pragma", "foreign_keys(ON)")
	db, err := sql.Open("sqlite", sqliteURI(file, options))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func backupSQLite(db *sql.DB, path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}

	conn, err := db.Conn(context.Background())
	if err != nil {
		return err
	}
	defer conn.Close()
	err = conn.Raw(func(driverConn any) error {
		source, ok := driverConn.(interface {
			NewBackup(string) (*sqlite.Backup, error)
		})
		if !ok {
			return errors.New("SQLite 驱动不支持数据库快照")
		}
		backup, err := source.NewBackup(sqliteURI(path, nil))
		if err != nil {
			return err
		}
		_, stepErr := backup.Step(-1)
		return errors.Join(stepErr, backup.Finish())
	})
	if err != nil {
		return err
	}

	// A backup copied from a WAL database must also open without its sidecars.
	copyDB, err := openSQLite(path, nil)
	if err != nil {
		return err
	}
	var mode string
	err = copyDB.QueryRow("PRAGMA journal_mode=DELETE").Scan(&mode)
	if err = errors.Join(err, copyDB.Close()); err != nil {
		return err
	}
	if mode != "delete" {
		return errors.New("数据库快照未能脱离 WAL 日志")
	}
	f, err = os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

func createMigrationBackup(db *sql.DB, dir string, version int) (string, error) {
	parent := filepath.Join(dir, migrationBackupsDir)
	if err := os.Mkdir(parent, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	info, err := os.Lstat(parent)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return "", errors.New("数据库迁移备份必须保存在实际的私有目录内")
	}
	staging, err := os.MkdirTemp(parent, ".incomplete-")
	if err != nil {
		return "", err
	}
	defer removeMigrationStage(staging)
	if err := backupSQLite(db, filepath.Join(staging, dbFilename)); err != nil {
		return "", err
	}
	key, err := appsecret.ReadKey(filepath.Join(dir, appsecret.KeyFilename))
	if err == nil {
		defer clear(key[:])
		f, err := os.OpenFile(filepath.Join(staging, appsecret.KeyFilename), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return "", err
		}
		_, writeErr := f.Write(key[:])
		if err := errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
			return "", err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := syncMigrationDirectory(staging); err != nil {
		return "", err
	}
	suffix := strings.TrimPrefix(filepath.Base(staging), ".incomplete-")
	backup := filepath.Join(parent, fmt.Sprintf("v%d-%s-%s", version, time.Now().UTC().Format("20060102T150405Z"), suffix))
	if err := os.Rename(staging, backup); err != nil {
		return "", err
	}
	return backup, errors.Join(syncMigrationDirectory(parent), syncMigrationDirectory(dir))
}

func syncMigrationDirectory(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

func importLegacyDatabase(dir, target string) error {
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	path := filepath.Join(dir, legacyDBFilename)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("旧版 BotHub 数据库不是有效文件")
	}
	source, err := openSQLite(path, url.Values{"mode": {"ro"}})
	if err != nil {
		return err
	}
	defer source.Close()
	staging, err := os.MkdirTemp(dir, ".botora-migration-")
	if err != nil {
		return err
	}
	defer removeMigrationStage(staging)
	file := filepath.Join(staging, dbFilename)
	if err := backupSQLite(source, file); err != nil {
		return err
	}
	db, err := openSQLite(file, nil)
	if err != nil {
		return err
	}
	if err := errors.Join(initDB(db, file, dir), db.Close()); err != nil {
		return err
	}
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(file, target)
}

// Only files created in this invocation's os.MkdirTemp directory are removed.
func removeMigrationStage(dir string) {
	for _, name := range []string{dbFilename, dbFilename + "-journal", dbFilename + "-wal", dbFilename + "-shm", appsecret.KeyFilename} {
		_ = os.Remove(filepath.Join(dir, name))
	}
	_ = os.Remove(dir)
}
