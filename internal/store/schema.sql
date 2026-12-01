-- SQLite schema 32. The routine run history is declared in routine_schema.go.

CREATE TABLE assistant_checkpoints (
  task_id TEXT PRIMARY KEY REFERENCES tasks(id),
  data TEXT NOT NULL,
  resume INTEGER NOT NULL DEFAULT 0 CHECK(resume IN (0,1))
);

CREATE TABLE auth_sessions (
  token_hash TEXT PRIMARY KEY,
  csrf TEXT NOT NULL,
  expires INTEGER NOT NULL
);

CREATE TABLE bot_browser_workspaces (
  bot_id TEXT PRIMARY KEY REFERENCES bots(id),
  revision TEXT NOT NULL,
  pages TEXT NOT NULL,
  selected_page TEXT NOT NULL
);

CREATE TABLE bot_exchanges (
  id TEXT PRIMARY KEY,
  parent_task_id TEXT NOT NULL REFERENCES tasks(id),
  seq INTEGER NOT NULL,
  from_bot_id TEXT NOT NULL REFERENCES bots(id),
  to_bot_id TEXT NOT NULL REFERENCES bots(id),
  prompt TEXT NOT NULL,
  reply TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL CHECK(state IN ('running','succeeded','failed')),
  created_at TEXT NOT NULL,
  delegated_task_id TEXT REFERENCES tasks(id),
  UNIQUE(parent_task_id, seq)
);

CREATE TABLE bot_requests (
  bot_id TEXT PRIMARY KEY REFERENCES bots(id),
  request_id TEXT NOT NULL UNIQUE,
  name TEXT NOT NULL,
  role TEXT NOT NULL,
  appearance TEXT NOT NULL DEFAULT '{}'
);

CREATE TABLE bot_workspace_restore (
  bot_id TEXT PRIMARY KEY REFERENCES bots(id),
  revision TEXT NOT NULL,
  candidates TEXT NOT NULL
);

CREATE TABLE bots (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  workspace TEXT NOT NULL,
  role TEXT NOT NULL DEFAULT '',
  memory TEXT NOT NULL DEFAULT '',
  appearance TEXT NOT NULL DEFAULT '{}',
  pinned INTEGER NOT NULL DEFAULT 0,
  archived INTEGER NOT NULL DEFAULT 0,
  model_provider_id TEXT NOT NULL DEFAULT '',
  model_id TEXT NOT NULL DEFAULT '',
  reasoning_effort TEXT NOT NULL DEFAULT '',
  mcp_servers TEXT NOT NULL DEFAULT '[]',
  skills TEXT NOT NULL DEFAULT '[]',
  host_control TEXT NOT NULL DEFAULT 'standard'
);

CREATE TABLE browse_artifacts (
  task_id TEXT PRIMARY KEY REFERENCES tasks(id),
  observed_url TEXT NOT NULL,
  evidence TEXT NOT NULL DEFAULT ''
);

CREATE TABLE chat_attachment_extras (
  task_id TEXT NOT NULL REFERENCES tasks(id),
  position INTEGER NOT NULL CHECK(position BETWEEN 1 AND 3),
  name TEXT NOT NULL,
  data BLOB NOT NULL CHECK(length(data)<=8388608),
  PRIMARY KEY(task_id,position)
);

CREATE TABLE chat_attachments (
  task_id TEXT PRIMARY KEY REFERENCES tasks(id),
  name TEXT NOT NULL,
  data BLOB NOT NULL CHECK(length(data)<=8388608)
);

CREATE TABLE chat_groups (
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

CREATE TABLE chat_input_files (
  id TEXT PRIMARY KEY,
  task_id TEXT NOT NULL REFERENCES tasks(id),
  position INTEGER NOT NULL CHECK(position BETWEEN 0 AND 7),
  name TEXT NOT NULL,
  mime_type TEXT NOT NULL,
  data BLOB NOT NULL CHECK(length(data) BETWEEN 0 AND 8388608),
  UNIQUE(task_id, position)
);

CREATE TABLE chat_input_images (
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

CREATE TABLE chat_interjections (
  task_id TEXT PRIMARY KEY REFERENCES tasks(id),
  parent_task_id TEXT NOT NULL REFERENCES tasks(id)
);

CREATE TABLE chat_messages (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  conversation_id TEXT NOT NULL REFERENCES conversations(id),
  task_id TEXT NOT NULL REFERENCES tasks(id),
  role TEXT NOT NULL CHECK(role IN ('user','assistant')),
  body TEXT NOT NULL,
  created_at TEXT NOT NULL,
  deleted INTEGER NOT NULL DEFAULT 0,
  UNIQUE(task_id,role)
);

CREATE TABLE conversation_summaries (
  conversation_id TEXT NOT NULL REFERENCES conversations(id),
  through_id INTEGER NOT NULL REFERENCES chat_messages(id),
  body TEXT NOT NULL CHECK(length(CAST(body AS BLOB)) BETWEEN 1 AND 8192),
  PRIMARY KEY(conversation_id,through_id)
);

CREATE TABLE conversations (
  id TEXT PRIMARY KEY,
  bot_id TEXT NOT NULL UNIQUE REFERENCES bots(id)
);

CREATE TABLE desktop_notes (
  task_id TEXT PRIMARY KEY REFERENCES tasks(id),
  content TEXT,
  digest TEXT
);

CREATE TABLE group_members (
  group_id TEXT NOT NULL REFERENCES chat_groups(id),
  bot_id TEXT NOT NULL REFERENCES bots(id),
  position INTEGER NOT NULL DEFAULT 0,
  joined_at TEXT NOT NULL,
  PRIMARY KEY(group_id, bot_id)
);

CREATE TABLE group_message_files (
  id TEXT PRIMARY KEY,
  group_message_id INTEGER NOT NULL REFERENCES group_messages(id),
  position INTEGER NOT NULL CHECK(position BETWEEN 0 AND 7),
  name TEXT NOT NULL,
  mime_type TEXT NOT NULL,
  data BLOB NOT NULL CHECK(length(data) BETWEEN 0 AND 8388608),
  UNIQUE(group_message_id, position)
);

CREATE TABLE group_message_images (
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

CREATE TABLE group_messages (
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

CREATE TABLE group_requests (
  group_id TEXT PRIMARY KEY REFERENCES chat_groups(id),
  request_id TEXT NOT NULL UNIQUE,
  name TEXT NOT NULL,
  topic TEXT NOT NULL,
  members TEXT NOT NULL
);

CREATE TABLE group_runs (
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

CREATE TABLE group_task_links (
  task_id TEXT PRIMARY KEY REFERENCES tasks(id),
  group_id TEXT NOT NULL REFERENCES chat_groups(id),
  group_run_id TEXT NOT NULL REFERENCES group_runs(id),
  group_message_id INTEGER NOT NULL REFERENCES group_messages(id)
);

CREATE TABLE handoffs (
  parent TEXT PRIMARY KEY REFERENCES tasks(id),
  child TEXT NOT NULL UNIQUE REFERENCES tasks(id)
);

CREATE TABLE lesson_runs (
  task_id TEXT PRIMARY KEY REFERENCES tasks(id),
  source_task TEXT NOT NULL REFERENCES lessons(task_id)
);

CREATE TABLE lesson_sessions (
  task_id TEXT PRIMARY KEY REFERENCES tasks(id)
);

CREATE TABLE lessons (
  task_id TEXT PRIMARY KEY REFERENCES tasks(id),
  steps TEXT NOT NULL
);

CREATE TABLE model_token_usage (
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

CREATE TABLE personal_vault_entries (
  id TEXT PRIMARY KEY,
  revision INTEGER NOT NULL CHECK(revision>0),
  ciphertext BLOB NOT NULL
);

CREATE TABLE "public_screenshots" (
  task_id TEXT PRIMARY KEY REFERENCES tasks(id),
  source_url TEXT NOT NULL,
  reopened INTEGER NOT NULL CHECK(reopened IN (0,1)),
  jpeg BLOB NOT NULL CHECK(length(jpeg) BETWEEN 1 AND 8388608),
  width INTEGER NOT NULL CHECK(width BETWEEN 1 AND 32767),
  height INTEGER NOT NULL CHECK(height BETWEEN 1 AND 32767)
);

CREATE TABLE publication_limits (
  account TEXT PRIMARY KEY,
  retry_at INTEGER NOT NULL
);

CREATE TABLE publications (
  id TEXT PRIMARY KEY,
  bot_id TEXT NOT NULL REFERENCES bots(id),
  account TEXT NOT NULL,
  body TEXT NOT NULL,
  state TEXT NOT NULL,
  version INTEGER NOT NULL,
  message TEXT NOT NULL,
  post_id TEXT NOT NULL,
  created_at TEXT NOT NULL,
  approved_at INTEGER NOT NULL DEFAULT 0,
  source_task TEXT NOT NULL REFERENCES tasks(id),
  started_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE routine_expectations (
  task_id TEXT PRIMARY KEY REFERENCES tasks(id),
  expected_url TEXT NOT NULL
);

CREATE TABLE routines (
  id TEXT PRIMARY KEY,
  bot_id TEXT NOT NULL REFERENCES bots(id),
  name TEXT NOT NULL,
  goal TEXT NOT NULL,
  site TEXT NOT NULL,
  zone TEXT NOT NULL,
  wall_time TEXT NOT NULL,
  enabled INTEGER NOT NULL,
  next_at INTEGER NOT NULL,
  last_task TEXT REFERENCES tasks(id),
  source_task TEXT REFERENCES tasks(id),
  expected_url TEXT NOT NULL DEFAULT '',
  lesson_task TEXT REFERENCES lessons(task_id),
  kind TEXT NOT NULL DEFAULT 'bot' CHECK(kind IN ('bot','reminder')),
  schedule TEXT NOT NULL DEFAULT 'daily' CHECK(schedule IN ('once','interval','daily','weekly')),
  run_at INTEGER NOT NULL DEFAULT 0,
  interval_seconds INTEGER NOT NULL DEFAULT 0,
  weekdays TEXT NOT NULL DEFAULT '[]',
  request_key TEXT NOT NULL DEFAULT ''
);

CREATE TABLE settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE TABLE task_events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  task_id TEXT NOT NULL REFERENCES tasks(id),
  type TEXT NOT NULL,
  message TEXT NOT NULL,
  time TEXT NOT NULL
);

CREATE TABLE tasks (
  id TEXT PRIMARY KEY,
  bot_id TEXT NOT NULL REFERENCES bots(id),
  client_request_id TEXT NOT NULL UNIQUE,
  goal TEXT NOT NULL,
  state TEXT NOT NULL,
  version INTEGER NOT NULL,
  run_id TEXT NOT NULL,
  message TEXT NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  site TEXT NOT NULL DEFAULT '',
  tabs INTEGER NOT NULL DEFAULT 0,
  automate INTEGER NOT NULL DEFAULT 0 CHECK(automate IN (0,1)),
  kind TEXT NOT NULL DEFAULT 'fixture' CHECK(kind IN ('fixture','preview','public','chat','chat_browse')),
  manual_profile INTEGER NOT NULL DEFAULT 0 CHECK(manual_profile IN (0,1))
);

CREATE TABLE uploaded_files (
  id TEXT PRIMARY KEY,
  owner TEXT NOT NULL,
  name TEXT NOT NULL,
  mime_type TEXT NOT NULL,
  data BLOB NOT NULL CHECK(length(data) BETWEEN 0 AND 8388608),
  created_at TEXT NOT NULL,
  bound_at TEXT NOT NULL DEFAULT ''
);

CREATE TABLE uploaded_images (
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

CREATE TABLE webhook_deliveries (
  id TEXT PRIMARY KEY,
  fingerprint TEXT NOT NULL UNIQUE,
  task_id TEXT NOT NULL REFERENCES tasks(id)
);

CREATE TABLE "website_logins" (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  login_url TEXT NOT NULL,
  origin TEXT NOT NULL,
  ciphertext BLOB NOT NULL,
  revision INTEGER NOT NULL CHECK(revision>0),
  legacy_bot_id TEXT NOT NULL DEFAULT ''
);

CREATE TABLE work_patches (
  task_id TEXT PRIMARY KEY REFERENCES tasks(id),
  path TEXT NOT NULL,
  input_hash TEXT NOT NULL DEFAULT '',
  diff TEXT NOT NULL DEFAULT ''
);

CREATE UNIQUE INDEX bot_exchanges_delegate
	ON bot_exchanges(delegated_task_id) WHERE delegated_task_id IS NOT NULL;

CREATE INDEX bot_exchanges_task ON bot_exchanges(parent_task_id, seq);

CREATE INDEX bot_task_history ON tasks(bot_id,created_at DESC,id DESC);

CREATE INDEX chat_input_files_task ON chat_input_files(task_id, position);

CREATE INDEX chat_input_images_task ON chat_input_images(task_id, position);

CREATE INDEX chat_interjections_parent ON chat_interjections(parent_task_id,task_id);

CREATE INDEX chat_latest ON chat_messages(conversation_id,id);

CREATE INDEX chat_thread ON chat_messages(conversation_id,role,id);

CREATE INDEX eligible_task_queue ON tasks(created_at,id) WHERE state='queued';

CREATE INDEX events_task ON task_events(task_id,id);

CREATE INDEX group_message_files_msg ON group_message_files(group_message_id, position);

CREATE INDEX group_message_images_msg ON group_message_images(group_message_id, position);

CREATE INDEX group_messages_thread ON group_messages(group_id, id);

CREATE INDEX group_runs_group ON group_runs(group_id, state, created_at DESC);

CREATE INDEX model_token_usage_task ON model_token_usage(task_id);

CREATE INDEX model_token_usage_time ON model_token_usage(recorded_at);

CREATE UNIQUE INDEX publication_post_id ON publications(post_id) WHERE post_id<>'';

CREATE INDEX publication_queue ON publications(state,approved_at,id);

CREATE UNIQUE INDEX publication_source_account ON publications(source_task,account);

CREATE INDEX routine_due ON routines(next_at, id) WHERE enabled=1;

CREATE UNIQUE INDEX routine_request_key ON routines(request_key) WHERE request_key<>'';

CREATE INDEX task_queue ON tasks(bot_id,state,created_at,id);

CREATE INDEX uploaded_files_created ON uploaded_files(bound_at, created_at);

CREATE INDEX uploaded_images_created ON uploaded_images(bound_at, created_at);

CREATE INDEX website_logins_origin ON website_logins(origin);

CREATE INDEX website_logins_page ON website_logins(login_url);
