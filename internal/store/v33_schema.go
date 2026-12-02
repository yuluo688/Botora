package store

import "database/sql"

// DB returns the underlying shared SQLite handle so domain modules can execute
// transactions against the single connection pool and WAL lifecycle.
func (s *Store) DB() *sql.DB {
	if s == nil {
		return nil
	}
	return s.db
}

const v33UpgradeSchema = `
CREATE TABLE IF NOT EXISTS memories (
 id TEXT PRIMARY KEY,
 bot_id TEXT REFERENCES bots(id) ON DELETE CASCADE,
 group_id TEXT REFERENCES chat_groups(id) ON DELETE CASCADE,
 scope TEXT NOT NULL DEFAULT 'bot' CHECK(scope IN ('bot','group','user','global')),
 kind TEXT NOT NULL DEFAULT 'fact' CHECK(kind IN ('fact','preference','episodic','procedural','lesson')),
 content TEXT NOT NULL,
 summary TEXT NOT NULL DEFAULT '',
 keywords TEXT NOT NULL DEFAULT '',
 entities_json TEXT NOT NULL DEFAULT '[]',
 embedding BLOB,
 importance REAL NOT NULL DEFAULT 0.5 CHECK(importance BETWEEN 0.0 AND 1.0),
 confidence REAL NOT NULL DEFAULT 0.8 CHECK(confidence BETWEEN 0.0 AND 1.0),
 access_count INTEGER NOT NULL DEFAULT 0 CHECK(access_count >= 0),
 source_type TEXT NOT NULL DEFAULT 'auto' CHECK(source_type IN ('auto','manual','takeover','compaction','tool','legacy')),
 source_task_id TEXT NOT NULL DEFAULT '',
 trust_level TEXT NOT NULL DEFAULT 'trusted' CHECK(trust_level IN ('trusted','untrusted')),
 content_hash TEXT NOT NULL,
 pinned INTEGER NOT NULL DEFAULT 0 CHECK(pinned IN (0,1)),
 expires_at INTEGER NOT NULL DEFAULT 0,
 archived_at INTEGER NOT NULL DEFAULT 0,
 created_at INTEGER NOT NULL,
 updated_at INTEGER NOT NULL,
 last_accessed_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS memories_scope ON memories(scope, bot_id, group_id, archived_at, expires_at);
CREATE INDEX IF NOT EXISTS memories_hash ON memories(scope, COALESCE(bot_id,''), COALESCE(group_id,''), content_hash) WHERE archived_at = 0;

CREATE VIRTUAL TABLE IF NOT EXISTS memories_fts USING fts5(
 id UNINDEXED,
 content,
 keywords,
 summary,
 content='memories',
 content_rowid='rowid',
 tokenize='trigram'
);

CREATE TRIGGER IF NOT EXISTS memories_ai AFTER INSERT ON memories BEGIN
 INSERT INTO memories_fts(rowid, id, content, keywords, summary)
 VALUES (new.rowid, new.id, new.content, new.keywords, new.summary);
END;

CREATE TRIGGER IF NOT EXISTS memories_ad AFTER DELETE ON memories BEGIN
 INSERT INTO memories_fts(memories_fts, rowid, id, content, keywords, summary)
 VALUES ('delete', old.rowid, old.id, old.content, old.keywords, old.summary);
END;

CREATE TRIGGER IF NOT EXISTS memories_au AFTER UPDATE OF content, keywords, summary ON memories BEGIN
 INSERT INTO memories_fts(memories_fts, rowid, id, content, keywords, summary)
 VALUES ('delete', old.rowid, old.id, old.content, old.keywords, old.summary);
 INSERT INTO memories_fts(rowid, id, content, keywords, summary)
 VALUES (new.rowid, new.id, new.content, new.keywords, new.summary);
END;

CREATE TABLE IF NOT EXISTS memory_links (
 src_id TEXT NOT NULL REFERENCES memories(id) ON DELETE CASCADE,
 dst_id TEXT NOT NULL REFERENCES memories(id) ON DELETE CASCADE,
 relation TEXT NOT NULL DEFAULT 'related',
 weight REAL NOT NULL DEFAULT 1.0,
 created_at INTEGER NOT NULL,
 PRIMARY KEY(src_id, dst_id, relation)
);
CREATE INDEX IF NOT EXISTS memory_links_dst ON memory_links(dst_id);

CREATE TABLE IF NOT EXISTS memory_history (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 memory_id TEXT NOT NULL,
 event TEXT NOT NULL CHECK(event IN ('ADD','UPDATE','DELETE','ARCHIVE','RESTORE')),
 old_content TEXT NOT NULL DEFAULT '',
 new_content TEXT NOT NULL DEFAULT '',
 actor TEXT NOT NULL DEFAULT 'system',
 reason TEXT NOT NULL DEFAULT '',
 created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS memory_history_mem ON memory_history(memory_id, id DESC);

CREATE TABLE IF NOT EXISTS context_summaries (
 id TEXT PRIMARY KEY,
 conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
 kind TEXT NOT NULL CHECK(kind IN ('leaf','condensed')),
 depth INTEGER NOT NULL DEFAULT 0 CHECK(depth >= 0),
 start_msg_id INTEGER NOT NULL DEFAULT 0,
 end_msg_id INTEGER NOT NULL DEFAULT 0,
 parent_ids_json TEXT NOT NULL DEFAULT '[]',
 content TEXT NOT NULL,
 token_estimate INTEGER NOT NULL DEFAULT 0,
 created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS context_summaries_conv ON context_summaries(conversation_id, depth, end_msg_id DESC);

CREATE VIRTUAL TABLE IF NOT EXISTS context_summaries_fts USING fts5(
 id UNINDEXED,
 conversation_id UNINDEXED,
 content,
 content='context_summaries',
 content_rowid='rowid',
 tokenize='trigram'
);

CREATE TRIGGER IF NOT EXISTS context_summaries_ai AFTER INSERT ON context_summaries BEGIN
 INSERT INTO context_summaries_fts(rowid, id, conversation_id, content)
 VALUES (new.rowid, new.id, new.conversation_id, new.content);
END;

CREATE TRIGGER IF NOT EXISTS context_summaries_ad AFTER DELETE ON context_summaries BEGIN
 INSERT INTO context_summaries_fts(context_summaries_fts, rowid, id, conversation_id, content)
 VALUES ('delete', old.rowid, old.id, old.conversation_id, old.content);
END;

CREATE TABLE IF NOT EXISTS tool_output_archives (
 id TEXT PRIMARY KEY,
 task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
 conversation_id TEXT NOT NULL DEFAULT '',
 tool_name TEXT NOT NULL,
 summary TEXT NOT NULL DEFAULT '',
 content TEXT NOT NULL,
 byte_size INTEGER NOT NULL,
 created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS tool_output_archives_task ON tool_output_archives(task_id, created_at DESC);

CREATE TABLE IF NOT EXISTS event_rules (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 bot_id TEXT REFERENCES bots(id) ON DELETE CASCADE,
 group_id TEXT REFERENCES chat_groups(id) ON DELETE CASCADE,
 enabled INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0,1)),
 logic_type TEXT NOT NULL DEFAULT 'single' CHECK(logic_type IN ('single','and','or','chain')),
 triggers_json TEXT NOT NULL DEFAULT '[]',
 condition_expr TEXT NOT NULL DEFAULT 'true',
 guard_expr TEXT NOT NULL DEFAULT '',
 window_seconds INTEGER NOT NULL DEFAULT 0 CHECK(window_seconds >= 0),
 cooldown_seconds INTEGER NOT NULL DEFAULT 60 CHECK(cooldown_seconds >= 0),
 max_per_hour INTEGER NOT NULL DEFAULT 30 CHECK(max_per_hour >= 0),
 action_type TEXT NOT NULL CHECK(action_type IN ('enqueue_task','send_group_message','emit_event','save_memory','run_skill')),
 action_config_json TEXT NOT NULL DEFAULT '{}',
 chain_state_json TEXT NOT NULL DEFAULT '{}',
 hit_count INTEGER NOT NULL DEFAULT 0,
 pass_count INTEGER NOT NULL DEFAULT 0,
 inhibited_count INTEGER NOT NULL DEFAULT 0,
 consecutive_errors INTEGER NOT NULL DEFAULT 0,
 circuit_open_until INTEGER NOT NULL DEFAULT 0,
 last_fired_at INTEGER NOT NULL DEFAULT 0,
 last_error TEXT NOT NULL DEFAULT '',
 created_at INTEGER NOT NULL,
 updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS event_rules_enabled ON event_rules(enabled, bot_id);

CREATE TABLE IF NOT EXISTS event_rule_logs (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 rule_id TEXT NOT NULL REFERENCES event_rules(id) ON DELETE CASCADE,
 event_topic TEXT NOT NULL,
 status TEXT NOT NULL CHECK(status IN ('fired','inhibited','guard_false','error','step_advanced')),
 detail TEXT NOT NULL DEFAULT '',
 created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS event_rule_logs_rule ON event_rule_logs(rule_id, id DESC);

CREATE TABLE IF NOT EXISTS evolution_cases (
 id TEXT PRIMARY KEY,
 bot_id TEXT NOT NULL REFERENCES bots(id) ON DELETE CASCADE,
 task_id TEXT NOT NULL DEFAULT '',
 outcome TEXT NOT NULL CHECK(outcome IN ('success','failure','corrected','takeover')),
 category TEXT NOT NULL DEFAULT '',
 goal_summary TEXT NOT NULL DEFAULT '',
 tool_chain_json TEXT NOT NULL DEFAULT '[]',
 error_summary TEXT NOT NULL DEFAULT '',
 correction_summary TEXT NOT NULL DEFAULT '',
 skill_used TEXT NOT NULL DEFAULT '',
 duration_ms INTEGER NOT NULL DEFAULT 0,
 token_cost INTEGER NOT NULL DEFAULT 0,
 cluster_key TEXT NOT NULL DEFAULT '',
 processed INTEGER NOT NULL DEFAULT 0 CHECK(processed IN (0,1)),
 created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS evolution_cases_bot ON evolution_cases(bot_id, processed, created_at DESC);
CREATE INDEX IF NOT EXISTS evolution_cases_cluster ON evolution_cases(cluster_key, processed);

CREATE TABLE IF NOT EXISTS skill_telemetry (
 skill_id TEXT PRIMARY KEY,
 bot_id TEXT REFERENCES bots(id) ON DELETE CASCADE,
 uses INTEGER NOT NULL DEFAULT 0,
 successes INTEGER NOT NULL DEFAULT 0,
 failures INTEGER NOT NULL DEFAULT 0,
 corrections INTEGER NOT NULL DEFAULT 0,
 confidence REAL NOT NULL DEFAULT 0.6 CHECK(confidence BETWEEN 0.0 AND 1.0),
 lifecycle_state TEXT NOT NULL DEFAULT 'active' CHECK(lifecycle_state IN ('draft','probation','active','cold','archived')),
 user_locked INTEGER NOT NULL DEFAULT 0 CHECK(user_locked IN (0,1)),
 provenance TEXT NOT NULL DEFAULT 'manual',
 last_scan_status TEXT NOT NULL DEFAULT 'unscanned',
 last_verified_at INTEGER NOT NULL DEFAULT 0,
 last_verify_ok INTEGER NOT NULL DEFAULT 0 CHECK(last_verify_ok IN (0,1)),
 last_used_at INTEGER NOT NULL DEFAULT 0,
 updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS browser_action_cache (
 id TEXT PRIMARY KEY,
 bot_id TEXT NOT NULL REFERENCES bots(id) ON DELETE CASCADE,
 url_pattern TEXT NOT NULL,
 intent_key TEXT NOT NULL,
 method TEXT NOT NULL,
 role TEXT NOT NULL DEFAULT '',
 name TEXT NOT NULL DEFAULT '',
 xpath TEXT NOT NULL DEFAULT '',
 css_selector TEXT NOT NULL DEFAULT '',
 frame_path_json TEXT NOT NULL DEFAULT '[]',
 hit_count INTEGER NOT NULL DEFAULT 0,
 heal_count INTEGER NOT NULL DEFAULT 0,
 fail_count INTEGER NOT NULL DEFAULT 0,
 last_used_at INTEGER NOT NULL,
 updated_at INTEGER NOT NULL,
 UNIQUE(bot_id, url_pattern, intent_key)
);

CREATE TABLE IF NOT EXISTS browser_playbooks (
 id TEXT PRIMARY KEY,
 bot_id TEXT NOT NULL REFERENCES bots(id) ON DELETE CASCADE,
 name TEXT NOT NULL,
 start_url TEXT NOT NULL DEFAULT '',
 steps_json TEXT NOT NULL DEFAULT '[]',
 source TEXT NOT NULL DEFAULT 'takeover' CHECK(source IN ('takeover','learned','manual')),
 runs INTEGER NOT NULL DEFAULT 0,
 successes INTEGER NOT NULL DEFAULT 0,
 last_run_at INTEGER NOT NULL DEFAULT 0,
 created_at INTEGER NOT NULL,
 updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS browser_playbooks_bot ON browser_playbooks(bot_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS extensions (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 kind TEXT NOT NULL CHECK(kind IN ('builtin','hook_webhook','hook_process','skill_bundle')),
 enabled INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0,1)),
 config_json TEXT NOT NULL DEFAULT '{}',
 permissions_json TEXT NOT NULL DEFAULT '[]',
 version TEXT NOT NULL DEFAULT '1.0.0',
 created_at INTEGER NOT NULL,
 updated_at INTEGER NOT NULL
);

INSERT OR IGNORE INTO memories(
 id, bot_id, scope, kind, content, summary, keywords, entities_json,
 importance, confidence, access_count, source_type, trust_level, content_hash,
 pinned, created_at, updated_at, last_accessed_at
)
SELECT
 'legacy:' || id,
 id,
 'bot',
 'preference',
 memory,
 substr(memory, 1, 160),
 'legacy,profile',
 '[]',
 0.9,
 1.0,
 0,
 'legacy',
 'trusted',
 'legacy:' || id,
 1,
 unixepoch(),
 unixepoch(),
 unixepoch()
FROM bots
WHERE trim(memory) <> '';
`
