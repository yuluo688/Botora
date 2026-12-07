package store

import (
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"

	_ "modernc.org/sqlite"
)

const schemaVersion = 2

// MinSchemaVersion is the minimum database schema version required by this build.
const MinSchemaVersion = schemaVersion

// SchemaVersion returns the schema version written by this build.
func SchemaVersion() int { return schemaVersion }

//go:embed schema.sql
var schema string

// These indexes are additive, so existing and older v2 binaries can share the
// same data format. Install them atomically on both fresh and existing stores.
func ensureGroupIndexes(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`CREATE INDEX IF NOT EXISTS group_task_links_run_message ON group_task_links(group_run_id,group_message_id);
		CREATE INDEX IF NOT EXISTS group_messages_run_bot ON group_messages(group_run_id) WHERE sender_type='bot';`); err != nil {
		return fmt.Errorf("初始化群聊索引: %w", err)
	}
	return tx.Commit()
}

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

func openSQLiteReader(file string) (*sql.DB, error) {
	options := make(url.Values)
	options.Add("_pragma", "query_only(ON)")
	options.Add("_pragma", "busy_timeout(3000)")
	options.Add("_pragma", "foreign_keys(ON)")
	db, err := sql.Open("sqlite", sqliteURI(file, options))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(max(4, min(16, runtime.NumCPU()*2)))
	return db, nil
}

func initDB(db *sql.DB, file string) error {
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version == schemaVersion {
		return nil
	}
	if version != 0 {
		return fmt.Errorf("不支持数据库版本 %d，当前版本为 %d", version, schemaVersion)
	}
	initConn, err := openSQLite(file, url.Values{"_txlock": {"immediate"}, "_pragma": {"synchronous(FULL)"}})
	if err != nil {
		return err
	}
	defer initConn.Close()
	tx, err := initConn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	switch version {
	case schemaVersion:
		return nil
	case 0:
		var initialized bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_schema)").Scan(&initialized); err != nil {
			return err
		}
		if initialized {
			return errors.New("不支持无版本号的数据库")
		}
		if _, err := tx.Exec(schema); err != nil {
			return err
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version=%d", schemaVersion)); err != nil {
			return err
		}
		return tx.Commit()
	default:
		return fmt.Errorf("不支持数据库版本 %d，当前版本为 %d", version, schemaVersion)
	}
}
