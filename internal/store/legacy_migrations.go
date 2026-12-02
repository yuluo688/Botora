package store

import "database/sql"

// These steps preserve the database layout used by released schemas.
// Keep new installation DDL in schema.sql and add upgrades separately.
var legacyMigrations = [schemaVersion + 1]string{
	1: `CREATE TABLE bots(id TEXT PRIMARY KEY, name TEXT NOT NULL, workspace TEXT NOT NULL);
CREATE TABLE tasks(id TEXT PRIMARY KEY, bot_id TEXT NOT NULL REFERENCES bots(id), client_request_id TEXT NOT NULL UNIQUE,
 goal TEXT NOT NULL, state TEXT NOT NULL, version INTEGER NOT NULL, run_id TEXT NOT NULL, message TEXT NOT NULL,
 created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE INDEX task_queue ON tasks(bot_id,state,created_at,id);
CREATE TABLE task_events(id INTEGER PRIMARY KEY AUTOINCREMENT, task_id TEXT NOT NULL REFERENCES tasks(id),
 type TEXT NOT NULL, message TEXT NOT NULL, time TEXT NOT NULL);
CREATE INDEX events_task ON task_events(task_id,id);
CREATE TABLE settings(key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE auth_sessions(token_hash TEXT PRIMARY KEY, csrf TEXT NOT NULL, expires INTEGER NOT NULL);`,
	2: `ALTER TABLE tasks ADD COLUMN site TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN tabs INTEGER NOT NULL DEFAULT 0;`,
	3: `ALTER TABLE tasks ADD COLUMN automate INTEGER NOT NULL DEFAULT 0 CHECK(automate IN (0,1));`,
	4: `ALTER TABLE bots ADD COLUMN role TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN kind TEXT NOT NULL DEFAULT 'fixture' CHECK(kind IN ('fixture','preview','public','chat','chat_browse'));
UPDATE tasks SET kind=CASE WHEN automate=1 THEN 'public' ELSE 'preview' END WHERE site<>'';
CREATE TABLE conversations(id TEXT PRIMARY KEY, bot_id TEXT NOT NULL UNIQUE REFERENCES bots(id));
CREATE TABLE chat_messages(id INTEGER PRIMARY KEY AUTOINCREMENT, conversation_id TEXT NOT NULL REFERENCES conversations(id),
 task_id TEXT NOT NULL REFERENCES tasks(id), role TEXT NOT NULL CHECK(role IN ('user','assistant')),
 body TEXT NOT NULL, created_at TEXT NOT NULL, UNIQUE(task_id,role));
CREATE INDEX chat_thread ON chat_messages(conversation_id,role,id);`,
	5: `ALTER TABLE bots ADD COLUMN memory TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN manual_profile INTEGER NOT NULL DEFAULT 0 CHECK(manual_profile IN (0,1));
CREATE TABLE work_patches(task_id TEXT PRIMARY KEY REFERENCES tasks(id), path TEXT NOT NULL, input_hash TEXT NOT NULL DEFAULT '', diff TEXT NOT NULL DEFAULT '');
CREATE TABLE browse_artifacts(task_id TEXT PRIMARY KEY REFERENCES tasks(id), observed_url TEXT NOT NULL);
CREATE TABLE routine_expectations(task_id TEXT PRIMARY KEY REFERENCES tasks(id), expected_url TEXT NOT NULL);
CREATE TABLE routines(id TEXT PRIMARY KEY, bot_id TEXT NOT NULL REFERENCES bots(id), name TEXT NOT NULL, goal TEXT NOT NULL,
 site TEXT NOT NULL, zone TEXT NOT NULL, wall_time TEXT NOT NULL, enabled INTEGER NOT NULL, next_at INTEGER NOT NULL,
 last_task TEXT REFERENCES tasks(id), source_task TEXT REFERENCES tasks(id), expected_url TEXT NOT NULL DEFAULT '');
CREATE TABLE handoffs(parent TEXT PRIMARY KEY REFERENCES tasks(id), child TEXT NOT NULL UNIQUE REFERENCES tasks(id));
CREATE TABLE publications(id TEXT PRIMARY KEY, bot_id TEXT NOT NULL REFERENCES bots(id), account TEXT NOT NULL, body TEXT NOT NULL,
 state TEXT NOT NULL, version INTEGER NOT NULL, message TEXT NOT NULL, post_id TEXT NOT NULL, created_at TEXT NOT NULL, approved_at INTEGER NOT NULL DEFAULT 0,
 source_task TEXT NOT NULL REFERENCES tasks(id), started_at INTEGER NOT NULL DEFAULT 0);
CREATE UNIQUE INDEX publication_post_id ON publications(post_id) WHERE post_id<>'';
CREATE INDEX publication_queue ON publications(state,approved_at,id);
CREATE UNIQUE INDEX publication_source_account ON publications(source_task,account);
CREATE TABLE publication_limits(account TEXT PRIMARY KEY, retry_at INTEGER NOT NULL);
CREATE TABLE webhook_deliveries(id TEXT PRIMARY KEY, fingerprint TEXT NOT NULL UNIQUE, task_id TEXT NOT NULL REFERENCES tasks(id));`,
	6: `CREATE TABLE lessons(task_id TEXT PRIMARY KEY REFERENCES tasks(id), steps TEXT NOT NULL);
CREATE TABLE lesson_sessions(task_id TEXT PRIMARY KEY REFERENCES tasks(id));
CREATE TABLE lesson_runs(task_id TEXT PRIMARY KEY REFERENCES tasks(id), source_task TEXT NOT NULL REFERENCES lessons(task_id));
ALTER TABLE routines ADD COLUMN lesson_task TEXT REFERENCES lessons(task_id);`,
	7: `CREATE TABLE desktop_notes(task_id TEXT PRIMARY KEY REFERENCES tasks(id), content TEXT, digest TEXT);`,
	8: `CREATE TABLE bot_requests(bot_id TEXT PRIMARY KEY REFERENCES bots(id), request_id TEXT NOT NULL UNIQUE, name TEXT NOT NULL, role TEXT NOT NULL);
CREATE INDEX chat_latest ON chat_messages(conversation_id,id);
CREATE INDEX bot_task_history ON tasks(bot_id,created_at DESC,id DESC);
CREATE INDEX eligible_task_queue ON tasks(created_at,id) WHERE state='queued';
INSERT OR IGNORE INTO conversations(id,bot_id) SELECT lower(hex(randomblob(24))),id FROM bots;`,
	9:  `CREATE TABLE bot_browser_workspaces(bot_id TEXT PRIMARY KEY REFERENCES bots(id), revision TEXT NOT NULL, pages TEXT NOT NULL, selected_page TEXT NOT NULL);`,
	10: `ALTER TABLE browse_artifacts ADD COLUMN evidence TEXT NOT NULL DEFAULT '';`,
	11: `CREATE TABLE public_screenshots(task_id TEXT PRIMARY KEY REFERENCES tasks(id), source_url TEXT NOT NULL,
 reopened INTEGER NOT NULL CHECK(reopened IN (0,1)), jpeg BLOB NOT NULL CHECK(length(jpeg) BETWEEN 1 AND 393216));
 CREATE TABLE conversation_summaries(conversation_id TEXT NOT NULL REFERENCES conversations(id), through_id INTEGER NOT NULL REFERENCES chat_messages(id),
 body TEXT NOT NULL CHECK(length(CAST(body AS BLOB)) BETWEEN 1 AND 8192), PRIMARY KEY(conversation_id,through_id));`,
	12: `ALTER TABLE public_screenshots ADD COLUMN width INTEGER NOT NULL DEFAULT 520 CHECK(width IN (520,1440));
 ALTER TABLE public_screenshots ADD COLUMN height INTEGER NOT NULL DEFAULT 760 CHECK((width=520 AND height=760) OR (width=1440 AND height=810));`,
	13: `CREATE TABLE public_screenshots_v13(task_id TEXT PRIMARY KEY REFERENCES tasks(id), source_url TEXT NOT NULL,
 reopened INTEGER NOT NULL CHECK(reopened IN (0,1)), jpeg BLOB NOT NULL CHECK(length(jpeg) BETWEEN 1 AND 8388608),
 width INTEGER NOT NULL CHECK(width BETWEEN 1 AND 32767), height INTEGER NOT NULL CHECK(height BETWEEN 1 AND 32767));
 INSERT INTO public_screenshots_v13 SELECT task_id,source_url,reopened,jpeg,width,height FROM public_screenshots;
 DROP TABLE public_screenshots;
 ALTER TABLE public_screenshots_v13 RENAME TO public_screenshots;`,
	14: `CREATE TABLE IF NOT EXISTS chat_interjections(task_id TEXT PRIMARY KEY REFERENCES tasks(id), parent_task_id TEXT NOT NULL REFERENCES tasks(id));
 CREATE INDEX IF NOT EXISTS chat_interjections_parent ON chat_interjections(parent_task_id,task_id);`,
	15: `CREATE TABLE IF NOT EXISTS chat_attachments(task_id TEXT PRIMARY KEY REFERENCES tasks(id), name TEXT NOT NULL, data BLOB NOT NULL CHECK(length(data)<=8388608));`,
	16: `CREATE TABLE IF NOT EXISTS bot_workspace_restore(bot_id TEXT PRIMARY KEY REFERENCES bots(id), revision TEXT NOT NULL, candidates TEXT NOT NULL);`,
	17: `CREATE TABLE chat_attachment_extras(task_id TEXT NOT NULL REFERENCES tasks(id), position INTEGER NOT NULL CHECK(position BETWEEN 1 AND 3), name TEXT NOT NULL, data BLOB NOT NULL CHECK(length(data)<=8388608), PRIMARY KEY(task_id,position));`,
	18: `UPDATE bots SET appearance=json_object(
'color',CASE (CAST(substr(id,2) AS INTEGER)-1)%6 WHEN 0 THEN 'blue' WHEN 1 THEN 'red' WHEN 2 THEN 'mint' WHEN 3 THEN 'purple' WHEN 4 THEN 'orange' ELSE 'teal' END,
'shape',CASE (CAST(substr(id,2) AS INTEGER)-1)%6 WHEN 0 THEN 'square' WHEN 1 THEN 'capsule' WHEN 2 THEN 'hexagon' WHEN 3 THEN 'round' WHEN 4 THEN 'triangle' ELSE 'flower' END,
'style','volume','eyes',CASE (CAST(substr(id,2) AS INTEGER)-1)%4 WHEN 1 THEN 'curious' WHEN 2 THEN 'focused' WHEN 3 THEN 'round' ELSE 'natural' END)
WHERE appearance='{}';`,
	19: `CREATE TABLE IF NOT EXISTS uploaded_images(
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
CREATE INDEX IF NOT EXISTS group_message_images_msg ON group_message_images(group_message_id, position);`,
	22: `CREATE TABLE IF NOT EXISTS uploaded_files(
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
CREATE INDEX IF NOT EXISTS group_message_files_msg ON group_message_files(group_message_id, position);`,
	25: `CREATE TABLE IF NOT EXISTS model_token_usage(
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
CREATE INDEX IF NOT EXISTS model_token_usage_task ON model_token_usage(task_id);`,
	26: `CREATE TABLE IF NOT EXISTS website_logins(
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 bot_id TEXT NOT NULL REFERENCES bots(id),
 login_url TEXT NOT NULL,
 origin TEXT NOT NULL,
 ciphertext BLOB NOT NULL,
 revision INTEGER NOT NULL CHECK(revision>0),
 UNIQUE(bot_id,login_url)
);`,
	27: `CREATE UNIQUE INDEX IF NOT EXISTS routine_request_key ON routines(request_key) WHERE request_key<>'';
CREATE INDEX IF NOT EXISTS routine_due ON routines(next_at, id) WHERE enabled=1;`,
	28: `CREATE UNIQUE INDEX IF NOT EXISTS bot_exchanges_delegate
	ON bot_exchanges(delegated_task_id) WHERE delegated_task_id IS NOT NULL;
CREATE TABLE IF NOT EXISTS assistant_checkpoints(
 task_id TEXT PRIMARY KEY REFERENCES tasks(id),
 data TEXT NOT NULL,
 resume INTEGER NOT NULL DEFAULT 0 CHECK(resume IN (0,1))
);`,
	29: `CREATE TABLE IF NOT EXISTS personal_vault_entries(
 id TEXT PRIMARY KEY,
 revision INTEGER NOT NULL CHECK(revision>0),
 ciphertext BLOB NOT NULL
);`,
	30: `CREATE INDEX IF NOT EXISTS website_logins_page ON website_logins(login_url);
CREATE INDEX IF NOT EXISTS website_logins_origin ON website_logins(origin);`,
	33: v33UpgradeSchema,
}

// The v30 migration handles both Bot-scoped and early shared vaults.
const sharedWebsiteSchema = `CREATE TABLE shared_website_logins(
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
ALTER TABLE shared_website_logins RENAME TO website_logins;`

type migrationColumn struct {
	table      string
	name       string
	definition string
}

var legacyMigrationColumns = map[int][]migrationColumn{
	18: {
		{"bots", "appearance", "TEXT NOT NULL DEFAULT '{}'"},
		{"bots", "pinned", "INTEGER NOT NULL DEFAULT 0"},
		{"bots", "archived", "INTEGER NOT NULL DEFAULT 0"},
		{"bot_requests", "appearance", "TEXT NOT NULL DEFAULT '{}'"},
		{"chat_messages", "deleted", "INTEGER NOT NULL DEFAULT 0"},
	},
	20: {
		{"chat_groups", "max_rounds", "INTEGER NOT NULL DEFAULT 0 CHECK(max_rounds >= 0)"},
	},
	21: {
		{"bots", "model_provider_id", "TEXT NOT NULL DEFAULT ''"},
		{"bots", "model_id", "TEXT NOT NULL DEFAULT ''"},
	},
	23: {
		{"bots", "mcp_servers", "TEXT NOT NULL DEFAULT '[]'"},
		{"bots", "skills", "TEXT NOT NULL DEFAULT '[]'"},
	},
	24: {
		{"bots", "host_control", "TEXT NOT NULL DEFAULT 'standard'"},
	},
	27: {
		{"routines", "kind", "TEXT NOT NULL DEFAULT 'bot' CHECK(kind IN ('bot','reminder'))"},
		{"routines", "schedule", "TEXT NOT NULL DEFAULT 'daily' CHECK(schedule IN ('once','interval','daily','weekly'))"},
		{"routines", "run_at", "INTEGER NOT NULL DEFAULT 0"},
		{"routines", "interval_seconds", "INTEGER NOT NULL DEFAULT 0"},
		{"routines", "weekdays", "TEXT NOT NULL DEFAULT '[]'"},
		{"routines", "request_key", "TEXT NOT NULL DEFAULT ''"},
	},
	28: {
		{"bot_exchanges", "delegated_task_id", "TEXT REFERENCES tasks(id)"},
	},
	32: {
		{"bots", "reasoning_effort", "TEXT NOT NULL DEFAULT ''"},
	},
}

func applyLegacyMigration(tx *sql.Tx, version int) error {
	for _, col := range legacyMigrationColumns[version] {
		exists, err := migrationColumnExists(tx, col.table, col.name)
		if err != nil {
			return err
		}
		if !exists {
			if _, err := tx.Exec("ALTER TABLE " + col.table + " ADD COLUMN " + col.name + " " + col.definition); err != nil {
				return err
			}
		}
	}
	if version == 30 {
		shared, err := migrationColumnExists(tx, "website_logins", "legacy_bot_id")
		if err != nil {
			return err
		}
		if !shared {
			if _, err := tx.Exec(sharedWebsiteSchema); err != nil {
				return err
			}
		}
	}
	if ddl := legacyMigrations[version]; ddl != "" {
		_, err := tx.Exec(ddl)
		return err
	}
	return nil
}

func migrationColumnExists(tx *sql.Tx, table, name string) (bool, error) {
	var found bool
	err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info(?) WHERE name=?)", table, name).Scan(&found)
	return found, err
}
