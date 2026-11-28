package store

import (
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
)

const schemaVersion = 30

// SchemaVersion returns the SQLite schema version required by this build.
func SchemaVersion() int { return schemaVersion }

//go:embed schema.sql
var schema string

func initDB(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var version int
	if err := tx.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	switch {
	case version == schemaVersion:
		return nil
	case version > schemaVersion:
		return errors.New("数据库版本比当前程序更新")
	case version != 0:
		return fmt.Errorf("不支持数据库版本 %d，当前版本为 %d", version, schemaVersion)
	}

	var initialized bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sqlite_master)`).Scan(&initialized); err != nil {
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
}
