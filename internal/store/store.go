package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct {
	db  *sql.DB
	dir string
}

const (
	KindFixture    = "fixture"
	KindPreview    = "preview"
	KindPublic     = "public"
	KindChat       = "chat"
	KindChatBrowse = "chat_browse"
	KindProfile    = "profile"
	KindPatch      = "patch"
	KindLesson     = "lesson"
	KindDesktop    = "desktop"
)

type Task struct {
	ID       string `json:"id"`
	BotID    string `json:"bot_id"`
	Goal     string `json:"goal"`
	State    string `json:"state"`
	Version  int    `json:"version"`
	RunID    string `json:"run_id,omitempty"`
	Message  string `json:"message"`
	Notice   string `json:"notice,omitempty"`
	Created  string `json:"created_at"`
	Updated  string `json:"updated_at"`
	Site     string `json:"site,omitempty"`
	Tabs     int    `json:"tabs,omitempty"`
	Automate bool   `json:"automate,omitempty"`
	Kind     string `json:"kind"`
}

func (t Task) IsChat() bool {
	return t.Kind == KindChat || t.Kind == KindChatBrowse || t.Kind == KindPatch || (t.Kind == KindDesktop && t.Automate)
}

func (t Task) IsChatOpen() bool { return t.Kind == KindChatBrowse && !t.Automate }

type Bot struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Role        string        `json:"role"`
	Task        *Task         `json:"task,omitempty"`
	Queued      int           `json:"queued"`
	Preview     string        `json:"preview,omitempty"`
	LastMessage string        `json:"last_message_at,omitempty"`
	Appearance  BotAppearance `json:"appearance"`
	Pinned      bool          `json:"pinned"`
	Archived    bool          `json:"archived,omitempty"`
}

type Event struct {
	ID      int64  `json:"id"`
	TaskID  string `json:"task_id"`
	Type    string `json:"type"`
	Message string `json:"message"`
	Time    string `json:"time"`
}

var ErrConflict = errors.New("任务已变更或状态不允许此操作")
var ErrQueueFull = errors.New("该 Bot 的待办队列已满，请取消或等待现有任务")

func ID() string {
	var b [24]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func now() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z") }

func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	file := filepath.Join(dir, "bothub.sqlite")
	f, err := os.OpenFile(file, os.O_CREATE|os.O_RDONLY, 0600)
	if err != nil {
		return nil, err
	}
	f.Close()
	// Use a URI so Windows drive letters, Unicode, spaces and literal #/% are
	// preserved. The per-connection PRAGMAs also apply if database/sql reconnects.
	name := filepath.ToSlash(file)
	if filepath.VolumeName(file) != "" && !strings.HasPrefix(name, "/") {
		name = "/" + name
	}
	u := url.URL{Scheme: "file", Path: name, RawQuery: url.Values{"_pragma": {"busy_timeout(3000)", "foreign_keys(ON)", "journal_mode(WAL)"}}.Encode()}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := initDB(db, dir); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, dir: dir}, nil
}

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

func (s *Store) Close() error { return s.db.Close() }

const columns = `id,bot_id,goal,state,version,run_id,message,created_at,updated_at,site,tabs,automate,CASE WHEN manual_profile=1 THEN 'profile' WHEN EXISTS(SELECT 1 FROM work_patches WHERE task_id=tasks.id) THEN 'patch' WHEN EXISTS(SELECT 1 FROM lesson_sessions WHERE task_id=tasks.id) THEN 'lesson' WHEN (automate=1 OR client_request_id LIKE 'internal:desktop:%') AND EXISTS(SELECT 1 FROM desktop_notes WHERE task_id=tasks.id) THEN 'desktop' ELSE kind END,COALESCE((SELECT message FROM task_events WHERE task_id=tasks.id AND type='assistant_notice' ORDER BY id DESC LIMIT 1),'')`

func scan(row interface{ Scan(...any) error }) (Task, error) {
	var t Task
	err := row.Scan(&t.ID, &t.BotID, &t.Goal, &t.State, &t.Version, &t.RunID, &t.Message, &t.Created, &t.Updated, &t.Site, &t.Tabs, &t.Automate, &t.Kind, &t.Notice)
	return t, err
}

func (s *Store) Task(id string) (Task, error) {
	return scan(s.db.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=?`, id))
}

func (s *Store) TaskCounts() (map[string]int, error) {
	rows, err := s.db.Query(`SELECT state,COUNT(*) FROM tasks GROUP BY state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var state string
		var n int
		if err := rows.Scan(&state, &n); err != nil {
			return nil, err
		}
		out[state] = n
	}
	return out, rows.Err()
}

func (s *Store) Bots() ([]Bot, error) {
	bots := make([]Bot, 0, 3)
	rows, err := s.db.Query(`SELECT id,name,role,appearance,pinned FROM bots WHERE archived=0 ORDER BY pinned DESC,length(id),id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var b Bot
		var appearance string
		if err = rows.Scan(&b.ID, &b.Name, &b.Role, &appearance, &b.Pinned); err != nil {
			rows.Close()
			return nil, err
		}
		b.Appearance = parseAppearance(appearance)
		bots = append(bots, b)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range bots {
		b := &bots[i]
		t, e := scan(s.db.QueryRow(`SELECT `+columns+` FROM tasks WHERE bot_id=? ORDER BY
 CASE WHEN state IN ('running','manual','waiting_user','pausing') THEN 0 WHEN state='queued' THEN 1 ELSE 2 END,
 CASE WHEN state='queued' THEN created_at END ASC, updated_at DESC,id LIMIT 1`, b.ID))
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return nil, e
		}
		if e == nil {
			b.Task = &t
		}
		if e = s.db.QueryRow(`SELECT COUNT(*) FROM tasks WHERE bot_id=? AND state='queued'`, b.ID).Scan(&b.Queued); e != nil {
			return nil, e
		}
		if e = s.db.QueryRow(`SELECT substr(body,1,100),created_at FROM chat_messages WHERE deleted=0 AND conversation_id=(SELECT id FROM conversations WHERE bot_id=?) ORDER BY id DESC LIMIT 1`, b.ID).Scan(&b.Preview, &b.LastMessage); e != nil && !errors.Is(e, sql.ErrNoRows) {
			return nil, e
		}
	}
	return bots, nil
}

func (s *Store) Submit(botID, key, goal string) (Task, error) {
	return s.submit(key, Task{BotID: botID, Goal: goal, Kind: KindFixture})
}

// submit commits the user turn and queued task together. A retry returns the
// original task, even if a worker has already completed the response.
func (s *Store) submit(key string, wanted Task) (Task, error) {
	if strings.HasPrefix(key, "internal:") {
		return Task{}, ErrConflict
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	t, err := submitTx(tx, key, wanted)
	if err != nil {
		return t, err
	}
	return t, tx.Commit()
}

func submitTx(tx *sql.Tx, key string, wanted Task) (Task, error) {
	t, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE client_request_id=?`, key))
	if err == nil {
		if t.BotID != wanted.BotID || t.Goal != wanted.Goal || t.Site != wanted.Site || t.Tabs != wanted.Tabs || t.Kind != wanted.Kind || t.Automate != wanted.Automate {
			return Task{}, ErrConflict
		}
		return t, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Task{}, err
	}
	var queued int
	var exists int
	if err = tx.QueryRow(`SELECT 1 FROM bots WHERE id=? AND archived=0`, wanted.BotID).Scan(&exists); err != nil {
		return t, err
	}
	if err = tx.QueryRow(`SELECT COUNT(*) FROM tasks WHERE bot_id=? AND state='queued'`, wanted.BotID).Scan(&queued); err != nil {
		return t, err
	}
	if queued >= 20 {
		return t, ErrQueueFull
	}
	t = wanted
	t.ID, t.State, t.Version, t.Message, t.Created = ID(), "queued", 1, "已加入队列", now()
	t.Updated = t.Created
	kind := t.Kind
	if kind == KindProfile {
		kind = KindPreview
	} else if kind == KindPatch || kind == KindDesktop {
		kind = KindChat
	} else if kind == KindLesson {
		kind = KindChatBrowse
	}
	_, err = tx.Exec(`INSERT INTO tasks(id,bot_id,client_request_id,goal,state,version,run_id,message,created_at,updated_at,site,tabs,automate,kind,manual_profile) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, t.ID, t.BotID, key, t.Goal, t.State, t.Version, t.RunID, t.Message, t.Created, t.Updated, t.Site, t.Tabs, t.Automate, kind, t.Kind == KindProfile)
	if err != nil {
		return Task{}, err
	}
	if err = event(tx, t.ID, t.State, t.Message); err != nil {
		return Task{}, err
	}
	if t.IsChat() {
		var thread string
		if err = tx.QueryRow(`SELECT id FROM conversations WHERE bot_id=?`, t.BotID).Scan(&thread); err != nil {
			return Task{}, err
		}
		if _, err = tx.Exec(`INSERT INTO chat_messages(conversation_id,task_id,role,body,created_at) VALUES(?,?,'user',?,?)`, thread, t.ID, t.Goal, t.Created); err != nil {
			return Task{}, err
		}
	}
	return t, nil
}

func (s *Store) Claim(ctx context.Context, botID string) (Task, error) {
	return s.claim(ctx, `bot_id=?`, []any{botID})
}

// ClaimNext picks the oldest eligible task without pinning a worker to a Bot.
// The scheduler supplies Bots whose previous runtime is still being cleaned up.
func (s *Store) ClaimNext(ctx context.Context, busy []string) (Task, error) {
	filter := `1=1`
	args := make([]any, 0, len(busy))
	if len(busy) != 0 {
		filter += ` AND bot_id NOT IN (` + strings.TrimSuffix(strings.Repeat("?,", len(busy)), ",") + `)`
		for _, id := range busy {
			args = append(args, id)
		}
	}
	return s.claim(ctx, filter, args)
}

func (s *Store) claim(ctx context.Context, filter string, args []any) (Task, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	t, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE state='queued' AND `+filter+`
 AND NOT EXISTS (SELECT 1 FROM tasks other WHERE other.bot_id=tasks.bot_id AND other.state IN ('running','waiting_user','pausing','manual'))
 ORDER BY created_at,id LIMIT 1`, args...))
	if err != nil {
		return t, err
	}
	t.RunID = ID()
	message := "已领取，正在准备浏览器标签页"
	if t.Kind == KindChatBrowse && t.Site == "" {
		message = "已领取，正在查找公开网页"
	} else if t.Kind == KindChat {
		message = "已领取，等待模型判断如何处理"
	} else if t.Kind == KindPatch {
		message = "已领取，准备读取授权的工作区文件"
	} else if t.Kind == KindDesktop {
		message = "已领取，准备隔离编辑器任务"
	}
	t, err = transition(tx, t, "running", message)
	if err != nil {
		return t, err
	}
	return t, tx.Commit()
}

func (s *Store) Transition(id string, version int, state, message string) (Task, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	t, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=?`, id))
	if err != nil {
		return t, err
	}
	if t.Version != version {
		return t, ErrConflict
	}
	t, err = transition(tx, t, state, message)
	if err != nil {
		return t, err
	}
	return t, tx.Commit()
}

func transition(tx *sql.Tx, t Task, state, message string) (Task, error) {
	if state == "running" && t.State != "running" && t.Notice != "" {
		if err := event(tx, t.ID, assistantNoticeEvent, ""); err != nil {
			return t, err
		}
		t.Notice = ""
	}
	t.State, t.Message, t.Updated = state, message, now()
	t.Version++
	if _, err := tx.Exec(`UPDATE tasks SET state=?,message=?,updated_at=?,version=?,run_id=? WHERE id=?`, t.State, t.Message, t.Updated, t.Version, t.RunID, t.ID); err != nil {
		return t, err
	}
	return t, event(tx, t.ID, state, message)
}

func (s *Store) Recover() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT ` + columns + ` FROM tasks WHERE state IN ('running','waiting_user','pausing','manual')`)
	if err != nil {
		return err
	}
	var interrupted []Task
	for rows.Next() {
		t, e := scan(rows)
		if e != nil {
			rows.Close()
			return e
		}
		interrupted = append(interrupted, t)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	rows.Close()
	for _, t := range interrupted {
		message := "浏览器现场已丢失，最后动作可能未确认；未自动重放"
		if t.Kind == KindChat || t.Kind == KindPatch {
			message = "服务重启，未完成的模型回复未自动重试"
		} else if t.Kind == KindDesktop {
			message = "服务重启，未完成的隔离编辑内容未保存；未自动重试"
		}
		if _, err = transition(tx, t, "interrupted", message); err != nil {
			return err
		}
	}
	if err := recoverPublications(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func event(tx *sql.Tx, id, kind, message string) error {
	_, err := tx.Exec(`INSERT INTO task_events(task_id,type,message,time) VALUES(?,?,?,?)`, id, kind, message, now())
	return err
}

func (s *Store) Event(id, kind, message string) error {
	_, err := s.db.Exec(`INSERT INTO task_events(task_id,type,message,time) VALUES(?,?,?,?)`, id, kind, message, now())
	return err
}

func (s *Store) Events(taskID string, after int64) ([]Event, error) {
	var rows *sql.Rows
	var err error
	if taskID != "" {
		rows, err = s.db.Query(`SELECT id,task_id,type,message,time FROM (SELECT * FROM task_events WHERE task_id=? ORDER BY id DESC LIMIT 60) ORDER BY id`, taskID)
	} else {
		rows, err = s.db.Query(`SELECT id,task_id,type,message,time FROM task_events WHERE id>? ORDER BY id LIMIT 100`, after)
	}
	result := make([]Event, 0)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var e Event
		if err = rows.Scan(&e.ID, &e.TaskID, &e.Type, &e.Message, &e.Time); err != nil {
			return nil, err
		}
		result = append(result, e)
	}
	return result, rows.Err()
}

func (s *Store) Password() (string, error) {
	var hash string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key='admin_password'`).Scan(&hash)
	return hash, err
}

func (s *Store) SetPassword(hash string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`INSERT OR REPLACE INTO settings VALUES('admin_password',?)`, hash); err != nil {
		return err
	}
	if _, err = tx.Exec(`DELETE FROM auth_sessions`); err != nil {
		return err
	}
	if err = revokePublicationApprovals(tx, "管理员密码已更新，旧批准已撤销"); err != nil {
		return err
	}
	return tx.Commit()
}

// InitPassword only succeeds once, even with simultaneous setup requests.
func (s *Store) InitPassword(hash string) error {
	result, err := s.db.Exec(`INSERT INTO settings VALUES('admin_password',?) ON CONFLICT(key) DO NOTHING`, hash)
	if err != nil {
		return err
	}
	if changed, err := result.RowsAffected(); err != nil {
		return err
	} else if changed != 1 {
		return ErrConflict
	}
	return nil
}

func (s *Store) AddSession(hash, csrf string, expires int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`DELETE FROM auth_sessions WHERE expires<=?`, time.Now().Unix()); err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO auth_sessions VALUES(?,?,?)`, hash, csrf, expires); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Session(hash string) (string, error) {
	var csrf string
	err := s.db.QueryRow(`SELECT csrf FROM auth_sessions WHERE token_hash=? AND expires>?`, hash, time.Now().Unix()).Scan(&csrf)
	return csrf, err
}

func (s *Store) SessionDeadline(hash string) (time.Time, error) {
	var expires int64
	err := s.db.QueryRow(`SELECT expires FROM auth_sessions WHERE token_hash=? AND expires>?`, hash, time.Now().Unix()).Scan(&expires)
	return time.Unix(expires, 0), err
}

func (s *Store) DeleteSession(hash string) error {
	_, err := s.db.Exec(`DELETE FROM auth_sessions WHERE token_hash=?`, hash)
	return err
}
