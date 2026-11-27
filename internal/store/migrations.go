package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func migrateV19ToV20(db *sql.DB) error {
	if _, err := db.Exec(`PRAGMA foreign_keys = OFF`); err != nil {
		return err
	}
	defer func() {
		_, _ = db.Exec(`PRAGMA foreign_keys = ON`)
	}()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`
CREATE TABLE chat_groups_v20(
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 topic TEXT NOT NULL DEFAULT '',
 mode TEXT NOT NULL DEFAULT 'discuss' CHECK(mode IN ('discuss','mention')),
 max_rounds INTEGER NOT NULL DEFAULT 0 CHECK(max_rounds >= 0),
 pinned INTEGER NOT NULL DEFAULT 0 CHECK(pinned IN (0,1)),
 archived INTEGER NOT NULL DEFAULT 0 CHECK(archived IN (0,1)),
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL
);
INSERT INTO chat_groups_v20(id,name,topic,mode,max_rounds,pinned,archived,created_at,updated_at)
 SELECT id,name,topic,mode,0,pinned,archived,created_at,updated_at FROM chat_groups;
DROP TABLE chat_groups;
ALTER TABLE chat_groups_v20 RENAME TO chat_groups;
PRAGMA user_version=20;`); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if _, err := db.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		return err
	}
	rows, err := db.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		return err
	}
	defer rows.Close()
	if rows.Next() {
		return errors.New("数据库外键一致性检查失败")
	}
	return rows.Err()
}

const schemaVersion = 30

func initDB(db *sql.DB, dir string) error {
	var preVersion int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&preVersion); err != nil {
		return err
	}
	if preVersion > schemaVersion {
		return errors.New("数据库 schema 比当前程序更新")
	}
	if preVersion == 19 {
		if err := migrateV19ToV20(db); err != nil {
			return err
		}
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version > schemaVersion {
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
	if version < 19 {
		if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS uploaded_images(
 id TEXT PRIMARY KEY,
 owner TEXT NOT NULL,
 name TEXT NOT NULL,
 mime_type TEXT NOT NULL CHECK(mime_type IN ('image/jpeg','image/png','image/webp')),
 width INTEGER NOT NULL CHECK(width BETWEEN 1 AND 32767),
 height INTEGER NOT NULL CHECK(height BETWEEN 1 AND 32767),
 data BLOB NOT NULL CHECK(length(data) BETWEEN 1 AND 4194304),
 created_at TEXT NOT NULL,
 bound_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS uploaded_images_created ON uploaded_images(bound_at, created_at);
CREATE TABLE IF NOT EXISTS chat_input_images(
 id TEXT PRIMARY KEY,
 task_id TEXT NOT NULL REFERENCES tasks(id),
 position INTEGER NOT NULL CHECK(position BETWEEN 0 AND 3),
 name TEXT NOT NULL,
 mime_type TEXT NOT NULL CHECK(mime_type IN ('image/jpeg','image/png','image/webp')),
 width INTEGER NOT NULL CHECK(width BETWEEN 1 AND 32767),
 height INTEGER NOT NULL CHECK(height BETWEEN 1 AND 32767),
 data BLOB NOT NULL CHECK(length(data) BETWEEN 1 AND 4194304),
 UNIQUE(task_id, position)
);
CREATE INDEX IF NOT EXISTS chat_input_images_task ON chat_input_images(task_id, position);
CREATE TABLE IF NOT EXISTS bot_exchanges(
 id TEXT PRIMARY KEY,
 parent_task_id TEXT NOT NULL REFERENCES tasks(id),
 seq INTEGER NOT NULL,
 from_bot_id TEXT NOT NULL REFERENCES bots(id),
 to_bot_id TEXT NOT NULL REFERENCES bots(id),
 prompt TEXT NOT NULL,
 reply TEXT NOT NULL DEFAULT '',
 state TEXT NOT NULL CHECK(state IN ('running','succeeded','failed')),
 created_at TEXT NOT NULL,
 UNIQUE(parent_task_id, seq)
);
CREATE INDEX IF NOT EXISTS bot_exchanges_task ON bot_exchanges(parent_task_id, seq);
CREATE TABLE IF NOT EXISTS chat_groups(
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 topic TEXT NOT NULL DEFAULT '',
 mode TEXT NOT NULL DEFAULT 'discuss' CHECK(mode IN ('discuss','mention')),
 max_rounds INTEGER NOT NULL DEFAULT 0 CHECK(max_rounds >= 0),
 pinned INTEGER NOT NULL DEFAULT 0 CHECK(pinned IN (0,1)),
 archived INTEGER NOT NULL DEFAULT 0 CHECK(archived IN (0,1)),
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS group_members(
 group_id TEXT NOT NULL REFERENCES chat_groups(id),
 bot_id TEXT NOT NULL REFERENCES bots(id),
 position INTEGER NOT NULL DEFAULT 0,
 joined_at TEXT NOT NULL,
 PRIMARY KEY(group_id, bot_id)
);
CREATE TABLE IF NOT EXISTS group_requests(
 group_id TEXT PRIMARY KEY REFERENCES chat_groups(id),
 request_id TEXT NOT NULL UNIQUE,
 name TEXT NOT NULL,
 topic TEXT NOT NULL,
 members TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS group_runs(
 id TEXT PRIMARY KEY,
 group_id TEXT NOT NULL REFERENCES chat_groups(id),
 trigger_message_id INTEGER NOT NULL,
 state TEXT NOT NULL CHECK(state IN ('running','stopped','completed','failed')),
 current_round INTEGER NOT NULL DEFAULT 1,
 max_rounds INTEGER NOT NULL DEFAULT 3,
 pin_single_bot INTEGER NOT NULL DEFAULT 0 CHECK(pin_single_bot IN (0,1)),
 pending_bots TEXT NOT NULL DEFAULT '[]',
 last_bot_id TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS group_runs_group ON group_runs(group_id, state, created_at DESC);
CREATE TABLE IF NOT EXISTS group_messages(
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 group_id TEXT NOT NULL REFERENCES chat_groups(id),
 client_request_id TEXT UNIQUE,
 sender_type TEXT NOT NULL CHECK(sender_type IN ('user','bot','system')),
 sender_bot_id TEXT REFERENCES bots(id),
 task_id TEXT REFERENCES tasks(id),
 group_run_id TEXT REFERENCES group_runs(id),
 round INTEGER NOT NULL DEFAULT 0,
 body TEXT NOT NULL,
 state TEXT NOT NULL DEFAULT 'succeeded' CHECK(state IN ('queued','running','waiting_user','manual','pausing','succeeded','failed','cancelled','interrupted')),
 status_text TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL,
 deleted INTEGER NOT NULL DEFAULT 0 CHECK(deleted IN (0,1))
);
CREATE INDEX IF NOT EXISTS group_messages_thread ON group_messages(group_id, id);
CREATE TABLE IF NOT EXISTS group_task_links(
 task_id TEXT PRIMARY KEY REFERENCES tasks(id),
 group_id TEXT NOT NULL REFERENCES chat_groups(id),
 group_run_id TEXT NOT NULL REFERENCES group_runs(id),
 group_message_id INTEGER NOT NULL REFERENCES group_messages(id)
);
CREATE TABLE IF NOT EXISTS group_message_images(
 id TEXT PRIMARY KEY,
 group_message_id INTEGER NOT NULL REFERENCES group_messages(id),
 position INTEGER NOT NULL CHECK(position BETWEEN 0 AND 3),
 name TEXT NOT NULL,
 mime_type TEXT NOT NULL CHECK(mime_type IN ('image/jpeg','image/png','image/webp')),
 width INTEGER NOT NULL CHECK(width BETWEEN 1 AND 32767),
 height INTEGER NOT NULL CHECK(height BETWEEN 1 AND 32767),
 data BLOB NOT NULL CHECK(length(data) BETWEEN 1 AND 4194304),
 UNIQUE(group_message_id, position)
);
CREATE INDEX IF NOT EXISTS group_message_images_msg ON group_message_images(group_message_id, position);
PRAGMA user_version=19;`); err != nil {
			return err
		}
	}
	if version < 20 {
		if _, err := tx.Exec(`PRAGMA user_version=20;`); err != nil {
			return err
		}
	}
	if version < 21 {
		if err := ensureColumns(tx, []columnDef{
			{"bots", "model_provider_id", "TEXT NOT NULL DEFAULT ''"},
			{"bots", "model_id", "TEXT NOT NULL DEFAULT ''"},
		}); err != nil {
			return err
		}
		if _, err := tx.Exec(`PRAGMA user_version=21;`); err != nil {
			return err
		}
	}
	if version < 22 {
		if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS uploaded_files(
 id TEXT PRIMARY KEY,
 owner TEXT NOT NULL,
 name TEXT NOT NULL,
 mime_type TEXT NOT NULL,
 data BLOB NOT NULL CHECK(length(data) BETWEEN 0 AND 8388608),
 created_at TEXT NOT NULL,
 bound_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS uploaded_files_created ON uploaded_files(bound_at, created_at);
CREATE TABLE IF NOT EXISTS chat_input_files(
 id TEXT PRIMARY KEY,
 task_id TEXT NOT NULL REFERENCES tasks(id),
 position INTEGER NOT NULL CHECK(position BETWEEN 0 AND 7),
 name TEXT NOT NULL,
 mime_type TEXT NOT NULL,
 data BLOB NOT NULL CHECK(length(data) BETWEEN 0 AND 8388608),
 UNIQUE(task_id, position)
);
CREATE INDEX IF NOT EXISTS chat_input_files_task ON chat_input_files(task_id, position);
CREATE TABLE IF NOT EXISTS group_message_files(
 id TEXT PRIMARY KEY,
 group_message_id INTEGER NOT NULL REFERENCES group_messages(id),
 position INTEGER NOT NULL CHECK(position BETWEEN 0 AND 7),
 name TEXT NOT NULL,
 mime_type TEXT NOT NULL,
 data BLOB NOT NULL CHECK(length(data) BETWEEN 0 AND 8388608),
 UNIQUE(group_message_id, position)
);
CREATE INDEX IF NOT EXISTS group_message_files_msg ON group_message_files(group_message_id, position);
PRAGMA user_version=22;`); err != nil {
			return err
		}
	}
	if version < 23 {
		if err := ensureColumns(tx, []columnDef{
			{"bots", "mcp_servers", "TEXT NOT NULL DEFAULT '[]'"},
			{"bots", "skills", "TEXT NOT NULL DEFAULT '[]'"},
		}); err != nil {
			return err
		}
		if _, err := tx.Exec(`PRAGMA user_version=23;`); err != nil {
			return err
		}
	}
	if version < 24 {
		if err := ensureColumns(tx, []columnDef{
			{"bots", "host_control", "TEXT NOT NULL DEFAULT 'standard'"},
		}); err != nil {
			return err
		}
		if _, err := tx.Exec(`PRAGMA user_version=24;`); err != nil {
			return err
		}
	}
	if version < 25 {
		if _, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS model_token_usage(
 id INTEGER PRIMARY KEY,
 task_id TEXT NOT NULL REFERENCES tasks(id),
 bot_id TEXT NOT NULL REFERENCES bots(id),
 provider_id TEXT NOT NULL,
 provider_name TEXT NOT NULL,
 protocol TEXT NOT NULL,
 model_id TEXT NOT NULL,
 input_tokens INTEGER NOT NULL CHECK(input_tokens>=0),
 output_tokens INTEGER NOT NULL CHECK(output_tokens>=0),
 total_tokens INTEGER NOT NULL CHECK(total_tokens>=0),
 reported INTEGER NOT NULL CHECK(reported IN (0,1)),
 recorded_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS model_token_usage_time ON model_token_usage(recorded_at);
CREATE INDEX IF NOT EXISTS model_token_usage_task ON model_token_usage(task_id);
PRAGMA user_version=25;`); err != nil {
			return err
		}
	}
	if version < 26 {
		if _, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS website_logins(
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 bot_id TEXT NOT NULL REFERENCES bots(id),
 login_url TEXT NOT NULL,
 origin TEXT NOT NULL,
 ciphertext BLOB NOT NULL,
 revision INTEGER NOT NULL CHECK(revision>0),
 UNIQUE(bot_id,login_url)
);
PRAGMA user_version=26;`); err != nil {
			return err
		}
	}
	if version < 27 {
		if err := ensureColumns(tx, []columnDef{
			{"routines", "kind", "TEXT NOT NULL DEFAULT 'bot' CHECK(kind IN ('bot','reminder'))"},
			{"routines", "schedule", "TEXT NOT NULL DEFAULT 'daily' CHECK(schedule IN ('once','interval','daily','weekly'))"},
			{"routines", "run_at", "INTEGER NOT NULL DEFAULT 0"},
			{"routines", "interval_seconds", "INTEGER NOT NULL DEFAULT 0"},
			{"routines", "weekdays", "TEXT NOT NULL DEFAULT '[]'"},
			{"routines", "request_key", "TEXT NOT NULL DEFAULT ''"},
		}); err != nil {
			return err
		}
		if _, err := tx.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS routine_request_key ON routines(request_key) WHERE request_key<>'';
CREATE INDEX IF NOT EXISTS routine_due ON routines(next_at, id) WHERE enabled=1;
PRAGMA user_version=27;`); err != nil {
			return err
		}
	}
	if version < 28 {
		if err := ensureColumns(tx, []columnDef{
			{"bot_exchanges", "delegated_task_id", "TEXT REFERENCES tasks(id)"},
		}); err != nil {
			return err
		}
		if _, err := tx.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS bot_exchanges_delegate
	ON bot_exchanges(delegated_task_id) WHERE delegated_task_id IS NOT NULL;
CREATE TABLE IF NOT EXISTS assistant_checkpoints(
 task_id TEXT PRIMARY KEY REFERENCES tasks(id),
 data TEXT NOT NULL,
 resume INTEGER NOT NULL DEFAULT 0 CHECK(resume IN (0,1))
);
PRAGMA user_version=28;`); err != nil {
			return err
		}
	}
	if version < 29 {
		if _, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS personal_vault_entries(
 id TEXT PRIMARY KEY,
 revision INTEGER NOT NULL CHECK(revision>0),
 ciphertext BLOB NOT NULL
);
PRAGMA user_version=29;`); err != nil {
			return err
		}
	}
	if version < 30 {
		var shared bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('website_logins') WHERE name='legacy_bot_id')`).Scan(&shared); err != nil {
			return err
		}
		if !shared {
			// Keep the former Bot ID as associated data for existing ciphertexts.
			if _, err := tx.Exec(`
CREATE TABLE shared_website_logins(
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 login_url TEXT NOT NULL,
 origin TEXT NOT NULL,
 ciphertext BLOB NOT NULL,
 revision INTEGER NOT NULL CHECK(revision>0),
 legacy_bot_id TEXT NOT NULL DEFAULT ''
);
INSERT INTO shared_website_logins(id,name,login_url,origin,ciphertext,revision,legacy_bot_id)
 SELECT id,name,login_url,origin,ciphertext,revision,bot_id FROM website_logins;
DROP TABLE website_logins;
ALTER TABLE shared_website_logins RENAME TO website_logins;`); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`CREATE INDEX IF NOT EXISTS website_logins_page ON website_logins(login_url);
CREATE INDEX IF NOT EXISTS website_logins_origin ON website_logins(origin);
PRAGMA user_version=30;`); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type columnDef struct {
	table, name, definition string
}

func ensureColumns(tx *sql.Tx, cols []columnDef) error {
	for _, col := range cols {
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
	return nil
}
