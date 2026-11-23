package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func initDB(db *sql.DB, dir string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version > 18 {
		return errors.New("数据库 schema 比当前程序更新")
	}
	if version == 0 {
		if _, err := tx.Exec(`
CREATE TABLE bots(id TEXT PRIMARY KEY, name TEXT NOT NULL, workspace TEXT NOT NULL);
CREATE TABLE tasks(id TEXT PRIMARY KEY, bot_id TEXT NOT NULL REFERENCES bots(id), client_request_id TEXT NOT NULL UNIQUE,
 goal TEXT NOT NULL, state TEXT NOT NULL, version INTEGER NOT NULL, run_id TEXT NOT NULL, message TEXT NOT NULL,
 created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE INDEX task_queue ON tasks(bot_id,state,created_at,id);
CREATE TABLE task_events(id INTEGER PRIMARY KEY AUTOINCREMENT, task_id TEXT NOT NULL REFERENCES tasks(id),
 type TEXT NOT NULL, message TEXT NOT NULL, time TEXT NOT NULL);
CREATE INDEX events_task ON task_events(task_id,id);
CREATE TABLE settings(key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE auth_sessions(token_hash TEXT PRIMARY KEY, csrf TEXT NOT NULL, expires INTEGER NOT NULL);
PRAGMA user_version=1;`); err != nil {
			return err
		}
	}
	if version < 2 {
		if _, err := tx.Exec(`ALTER TABLE tasks ADD COLUMN site TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN tabs INTEGER NOT NULL DEFAULT 0;
PRAGMA user_version=2;`); err != nil {
			return err
		}
	}
	if version < 3 {
		if _, err := tx.Exec(`ALTER TABLE tasks ADD COLUMN automate INTEGER NOT NULL DEFAULT 0 CHECK(automate IN (0,1));
PRAGMA user_version=3;`); err != nil {
			return err
		}
	}
	if version < 4 {
		if _, err := tx.Exec(`ALTER TABLE bots ADD COLUMN role TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN kind TEXT NOT NULL DEFAULT 'fixture' CHECK(kind IN ('fixture','preview','public','chat','chat_browse'));
UPDATE tasks SET kind=CASE WHEN automate=1 THEN 'public' ELSE 'preview' END WHERE site<>'';
CREATE TABLE conversations(id TEXT PRIMARY KEY, bot_id TEXT NOT NULL UNIQUE REFERENCES bots(id));
CREATE TABLE chat_messages(id INTEGER PRIMARY KEY AUTOINCREMENT, conversation_id TEXT NOT NULL REFERENCES conversations(id),
 task_id TEXT NOT NULL REFERENCES tasks(id), role TEXT NOT NULL CHECK(role IN ('user','assistant')),
 body TEXT NOT NULL, created_at TEXT NOT NULL, UNIQUE(task_id,role));
CREATE INDEX chat_thread ON chat_messages(conversation_id,role,id);
PRAGMA user_version=4;`); err != nil {
			return err
		}
	}
	if version < 5 {
		if err := migrateWorkflows(tx); err != nil {
			return err
		}
	}
	if version < 6 {
		if err := migrateTeaching(tx); err != nil {
			return err
		}
	}
	if version < 7 {
		if err := migrateDesktop(tx); err != nil {
			return err
		}
	}
	if version < 8 {
		if _, err := tx.Exec(`CREATE TABLE bot_requests(bot_id TEXT PRIMARY KEY REFERENCES bots(id), request_id TEXT NOT NULL UNIQUE, name TEXT NOT NULL, role TEXT NOT NULL);
CREATE INDEX chat_latest ON chat_messages(conversation_id,id);
CREATE INDEX bot_task_history ON tasks(bot_id,created_at DESC,id DESC);
CREATE INDEX eligible_task_queue ON tasks(created_at,id) WHERE state='queued';
PRAGMA user_version=8;`); err != nil {
			return err
		}
		// Existing instances keep their three original IDs; a fresh installation
		// starts with one assistant and lets the administrator add specialists.
		count := 3
		if version == 0 {
			count = 1
		}
		for i := 1; i <= count; i++ {
			id := fmt.Sprintf("b%d", i)
			work := filepath.Join(dir, "bots", id, "workspace")
			if err := os.MkdirAll(work, 0700); err != nil {
				return err
			}
			name := fmt.Sprintf("Bot %02d", i)
			if version == 0 {
				name = "通用助手"
			}
			if _, err := tx.Exec(`INSERT OR IGNORE INTO bots(id,name,workspace) VALUES(?,?,?)`, id, name, work); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT OR IGNORE INTO conversations(id,bot_id) VALUES(?,?)`, ID(), id); err != nil {
				return err
			}
		}
	}
	if version < 9 {
		if _, err := tx.Exec(`CREATE TABLE bot_browser_workspaces(bot_id TEXT PRIMARY KEY REFERENCES bots(id), revision TEXT NOT NULL, pages TEXT NOT NULL, selected_page TEXT NOT NULL);
PRAGMA user_version=9;`); err != nil {
			return err
		}
	}
	if version < 10 {
		if _, err := tx.Exec(`ALTER TABLE browse_artifacts ADD COLUMN evidence TEXT NOT NULL DEFAULT '';
PRAGMA user_version=10;`); err != nil {
			return err
		}
	}
	if version < 11 {
		if _, err := tx.Exec(`CREATE TABLE public_screenshots(task_id TEXT PRIMARY KEY REFERENCES tasks(id), source_url TEXT NOT NULL,
 reopened INTEGER NOT NULL CHECK(reopened IN (0,1)), jpeg BLOB NOT NULL CHECK(length(jpeg) BETWEEN 1 AND 393216));
 CREATE TABLE conversation_summaries(conversation_id TEXT NOT NULL REFERENCES conversations(id), through_id INTEGER NOT NULL REFERENCES chat_messages(id),
 body TEXT NOT NULL CHECK(length(CAST(body AS BLOB)) BETWEEN 1 AND 8192), PRIMARY KEY(conversation_id,through_id));
 PRAGMA user_version=11;`); err != nil {
			return err
		}
	}
	if version < 12 {
		if _, err := tx.Exec(`ALTER TABLE public_screenshots ADD COLUMN width INTEGER NOT NULL DEFAULT 520 CHECK(width IN (520,1440));
 ALTER TABLE public_screenshots ADD COLUMN height INTEGER NOT NULL DEFAULT 760 CHECK((width=520 AND height=760) OR (width=1440 AND height=810));
 PRAGMA user_version=12;`); err != nil {
			return err
		}
	}
	if version < 13 {
		if _, err := tx.Exec(`CREATE TABLE public_screenshots_v13(task_id TEXT PRIMARY KEY REFERENCES tasks(id), source_url TEXT NOT NULL,
 reopened INTEGER NOT NULL CHECK(reopened IN (0,1)), jpeg BLOB NOT NULL CHECK(length(jpeg) BETWEEN 1 AND 8388608),
 width INTEGER NOT NULL CHECK(width BETWEEN 1 AND 32767), height INTEGER NOT NULL CHECK(height BETWEEN 1 AND 32767));
 INSERT INTO public_screenshots_v13 SELECT task_id,source_url,reopened,jpeg,width,height FROM public_screenshots;
 DROP TABLE public_screenshots;
 ALTER TABLE public_screenshots_v13 RENAME TO public_screenshots;
 PRAGMA user_version=13;`); err != nil {
			return err
		}
	}
	if version < 14 {
		if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS chat_interjections(task_id TEXT PRIMARY KEY REFERENCES tasks(id), parent_task_id TEXT NOT NULL REFERENCES tasks(id));
 CREATE INDEX IF NOT EXISTS chat_interjections_parent ON chat_interjections(parent_task_id,task_id);
 PRAGMA user_version=14;`); err != nil {
			return err
		}
	}
	if version < 15 {
		if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS chat_attachments(task_id TEXT PRIMARY KEY REFERENCES tasks(id), name TEXT NOT NULL, data BLOB NOT NULL CHECK(length(data)<=8388608));
 PRAGMA user_version=15;`); err != nil {
			return err
		}
	}
	if version < 16 {
		if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS bot_workspace_restore(bot_id TEXT PRIMARY KEY REFERENCES bots(id), revision TEXT NOT NULL, candidates TEXT NOT NULL); PRAGMA user_version=16;`); err != nil {
			return err
		}
	}
	if version < 17 {
		if _, err := tx.Exec(`CREATE TABLE chat_attachment_extras(task_id TEXT NOT NULL REFERENCES tasks(id), position INTEGER NOT NULL CHECK(position BETWEEN 1 AND 3), name TEXT NOT NULL, data BLOB NOT NULL CHECK(length(data)<=8388608), PRIMARY KEY(task_id,position)); PRAGMA user_version=17;`); err != nil {
			return err
		}
	}
	if version < 18 {
		for _, col := range []struct{ table, name, definition string }{
			{"bots", "appearance", "TEXT NOT NULL DEFAULT '{}'"}, {"bots", "pinned", "INTEGER NOT NULL DEFAULT 0"}, {"bots", "archived", "INTEGER NOT NULL DEFAULT 0"}, {"bot_requests", "appearance", "TEXT NOT NULL DEFAULT '{}'"}, {"chat_messages", "deleted", "INTEGER NOT NULL DEFAULT 0"},
		} {
			var found bool
			if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info(?) WHERE name=?)`, col.table, col.name).Scan(&found); err != nil {
				return err
			}
			if !found {
				if _, err := tx.Exec(`ALTER TABLE ` + col.table + ` ADD COLUMN ` + col.name + ` ` + col.definition); err != nil {
					return err
				}
			}
		}
		if _, err := tx.Exec(`UPDATE bots SET appearance=json_object(
'color',CASE (CAST(substr(id,2) AS INTEGER)-1)%6 WHEN 0 THEN 'blue' WHEN 1 THEN 'red' WHEN 2 THEN 'mint' WHEN 3 THEN 'purple' WHEN 4 THEN 'orange' ELSE 'teal' END,
'shape',CASE (CAST(substr(id,2) AS INTEGER)-1)%6 WHEN 0 THEN 'square' WHEN 1 THEN 'capsule' WHEN 2 THEN 'hexagon' WHEN 3 THEN 'round' WHEN 4 THEN 'triangle' ELSE 'flower' END,
'style','volume','eyes',CASE (CAST(substr(id,2) AS INTEGER)-1)%4 WHEN 1 THEN 'curious' WHEN 2 THEN 'focused' WHEN 3 THEN 'round' ELSE 'natural' END)
WHERE appearance='{}'; PRAGMA user_version=18;`); err != nil {
			return err
		}
	}
	return tx.Commit()
}
