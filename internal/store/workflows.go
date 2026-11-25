package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
	_ "time/tzdata"

	"bothub/internal/sites"
)

func migrateWorkflows(tx *sql.Tx) error {
	_, err := tx.Exec(`ALTER TABLE bots ADD COLUMN memory TEXT NOT NULL DEFAULT '';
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
CREATE TABLE webhook_deliveries(id TEXT PRIMARY KEY, fingerprint TEXT NOT NULL UNIQUE, task_id TEXT NOT NULL REFERENCES tasks(id));
PRAGMA user_version=5;`)
	return err
}

func (s *Store) Memory(bot string) (string, error) {
	var memory string
	err := s.db.QueryRow(`SELECT memory FROM bots WHERE id=?`, bot).Scan(&memory)
	return memory, err
}

func (s *Store) SaveMemory(bot, text string) (string, error) {
	var saved string
	err := s.db.QueryRow(`UPDATE bots SET memory=? WHERE id=? RETURNING memory`, text, bot).Scan(&saved)
	return saved, err
}

func (s *Store) SubmitProfile(bot, key string) (Task, error) {
	return s.submit(key, Task{BotID: bot, Goal: "GitHub · 人工登录会话", Site: "github", Tabs: 1, Kind: KindProfile})
}

func (s *Store) SubmitBrowserLogin(bot, key, entry string) (Task, error) {
	return s.submit(key, Task{BotID: bot, Goal: "人工登录会话", Site: entry, Tabs: 1, Kind: KindProfile})
}

type Routine struct {
	ID       string `json:"id"`
	BotID    string `json:"bot_id"`
	Name     string `json:"name"`
	Goal     string `json:"goal"`
	Site     string `json:"site"`
	Zone     string `json:"zone"`
	At       string `json:"at"`
	Enabled  bool   `json:"enabled"`
	Next     int64  `json:"next_at"`
	Last     string `json:"last_task,omitempty"`
	Source   string `json:"source_task,omitempty"`
	Expected string `json:"expected_url,omitempty"`
	Lesson   string `json:"lesson_task,omitempty"`
}

const routineColumns = `id,bot_id,name,goal,site,zone,wall_time,enabled,next_at,COALESCE(last_task,''),COALESCE(source_task,''),expected_url,COALESCE(lesson_task,'')`

func scanRoutine(row interface{ Scan(...any) error }) (r Routine, err error) {
	err = row.Scan(&r.ID, &r.BotID, &r.Name, &r.Goal, &r.Site, &r.Zone, &r.At, &r.Enabled, &r.Next, &r.Last, &r.Source, &r.Expected, &r.Lesson)
	return
}

var ErrSchedule = errors.New("请填写有效的每日时间和 IANA 时区，例如 09:00、Asia/Shanghai")
var ErrRoutineLimit = errors.New("每个 Bot 最多保存 8 个每日例程")

// Search real instants so nonexistent local times are skipped. On a repeated
// clock hour only the first occurrence for the local date is used.
func (r Routine) nextAfter(after time.Time) (int64, error) {
	if r.Zone == "" || r.Zone == "Local" || strings.HasPrefix(r.Zone, "/") || strings.Contains(r.Zone, "\\") {
		return 0, ErrSchedule
	}
	loc, err := time.LoadLocation(r.Zone)
	if err != nil {
		return 0, ErrSchedule
	}
	wall, err := time.Parse("15:04", r.At)
	if err != nil || wall.Format("15:04") != r.At {
		return 0, ErrSchedule
	}
	// Look back before the last possible fold so the first matching instant on
	// a date is remembered even if the scheduler restarted between occurrences.
	start := after.UTC().Truncate(time.Minute).Add(-26 * time.Hour)
	end := after.Add(4 * 24 * time.Hour)
	lastDate := ""
	for ts := start; ts.Before(end); ts = ts.Add(time.Minute) {
		local := ts.In(loc)
		if local.Hour() != wall.Hour() || local.Minute() != wall.Minute() {
			continue
		}
		date := local.Format("2006-01-02")
		if date == lastDate {
			continue
		}
		lastDate = date
		if ts.After(after) {
			return ts.Unix(), nil
		}
	}
	return 0, ErrSchedule
}

func (s *Store) AddRoutine(r Routine, at time.Time) (Routine, error) {
	var err error
	r.Next, err = r.nextAfter(at)
	if err != nil {
		return r, err
	}
	r.ID, r.Enabled = ID(), true
	if r.Lesson != "" {
		r.Source, r.Expected, r.Goal = "", "", "复跑公开浏览示教："+r.Name
		var exists int
		if err = s.db.QueryRow(`SELECT 1 FROM tasks t JOIN lessons l ON l.task_id=t.id WHERE t.id=? AND t.bot_id=?`, r.Lesson, r.BotID).Scan(&exists); err != nil {
			return r, err
		}
		if r.Site, err = lessonStartURL(s.db, r.Lesson); err != nil {
			return r, err
		}
	} else if r.Source != "" {
		// Only capture completed public browsing; never use manual login or
		// copy input events, screens, session data, or model-supplied URLs.
		err = s.db.QueryRow(`SELECT t.goal,COALESCE(NULLIF(t.site,''),a.observed_url),a.observed_url FROM tasks t JOIN browse_artifacts a ON t.id=a.task_id WHERE t.id=? AND t.bot_id=? AND (t.kind='chat' OR (t.kind='chat_browse' AND t.automate=1)) AND t.state='succeeded'`, r.Source, r.BotID).Scan(&r.Goal, &r.Site, &r.Expected)
		if err != nil {
			return r, err
		}
		if _, ok := sites.PublicWeb(r.Site); !ok {
			return r, ErrConflict
		}
	} else {
		r.Expected = ""
		if r.Site != "" {
			site, ok := sites.PublicWeb(r.Site)
			if !ok {
				return r, ErrConflict
			}
			r.Site = site.URL
		}
	}
	res, err := s.db.Exec(`INSERT INTO routines(id,bot_id,name,goal,site,zone,wall_time,enabled,next_at,source_task,expected_url,lesson_task)
SELECT ?,id,?,?,?,?,?,1,?,NULLIF(?,''),?,NULLIF(?,'') FROM bots WHERE id=?`, r.ID, r.Name, r.Goal, r.Site, r.Zone, r.At, r.Next, r.Source, r.Expected, r.Lesson, r.BotID)
	if err != nil {
		return r, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		if err != nil {
			return r, err
		}
		return r, sql.ErrNoRows
	}
	return scanRoutine(s.db.QueryRow(`SELECT `+routineColumns+` FROM routines WHERE id=?`, r.ID))
}

func (s *Store) AllRoutines() ([]Routine, error) {
	rows, err := s.db.Query(`SELECT ` + routineColumns + ` FROM routines WHERE bot_id IN (SELECT id FROM bots WHERE archived=0) ORDER BY enabled DESC,next_at,name,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Routine{}
	for rows.Next() {
		r, err := scanRoutine(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, r)
	}
	return result, rows.Err()
}

func (s *Store) Routines(bot string) ([]Routine, error) {
	rows, err := s.db.Query(`SELECT `+routineColumns+` FROM routines WHERE bot_id=? ORDER BY name,id`, bot)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Routine{}
	for rows.Next() {
		r, err := scanRoutine(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, r)
	}
	return result, rows.Err()
}

func (s *Store) ToggleRoutine(bot, id string, enabled bool, at time.Time) (Routine, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Routine{}, err
	}
	defer tx.Rollback()
	r, err := scanRoutine(tx.QueryRow(`SELECT `+routineColumns+` FROM routines WHERE bot_id=? AND id=?`, bot, id))
	if err != nil || r.Enabled == enabled {
		return r, err
	}
	r.Enabled, r.Next = enabled, 0
	if enabled {
		r.Next, err = r.nextAfter(at)
		if err != nil {
			return r, err
		}
	}
	if _, err = tx.Exec(`UPDATE routines SET enabled=?,next_at=? WHERE id=?`, enabled, r.Next, r.ID); err != nil {
		return r, err
	}
	return r, tx.Commit()
}

func (s *Store) DeleteRoutine(bot, id string) error {
	r, err := s.db.Exec(`DELETE FROM routines WHERE id=? AND bot_id=?`, id, bot)
	if err != nil {
		return err
	}
	if n, err := r.RowsAffected(); err != nil || n == 0 {
		if err != nil {
			return err
		}
		return sql.ErrNoRows
	}
	return nil
}

// The next tick and its task are committed together. Old ticks are skipped;
// do not pile up jobs behind a previously queued or paused run of the routine.
func (s *Store) FireRoutines(at time.Time, browse bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT `+routineColumns+` FROM routines WHERE enabled=1 AND next_at<=? ORDER BY next_at,id`, at.Unix())
	if err != nil {
		return err
	}
	var due []Routine
	for rows.Next() {
		r, err := scanRoutine(rows)
		if err != nil {
			rows.Close()
			return err
		}
		due = append(due, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	fired := false
	for _, r := range due {
		next, err := r.nextAfter(at)
		if err != nil {
			return err
		}
		var blocked bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks WHERE id=? AND state IN ('queued','running','waiting_user','manual','pausing'))`, r.Last).Scan(&blocked); err != nil {
			return err
		}
		if !blocked && at.Unix()-r.Next <= 90 && (r.Site == "" || browse) {
			site := r.Site
			if r.Lesson != "" {
				site, err = lessonStartURL(tx, r.Lesson)
				if errors.Is(err, ErrConflict) || errors.Is(err, sql.ErrNoRows) {
					site = ""
				} else if err != nil {
					return err
				}
			}
			var t Task
			if _, valid := sites.PublicWeb(site); valid || (r.Site == "" && r.Lesson == "") {
				t, err = submitTx(tx, "internal:routine:"+r.ID+":"+time.Unix(r.Next, 0).UTC().Format(time.RFC3339), newChatTask(r.BotID, r.Goal, site))
			} else {
				err = nil // Legacy site ID without a verified origin: keep the record, skip the tick.
			}
			if err != nil && !errors.Is(err, ErrQueueFull) {
				return err
			}
			if err == nil && t.ID != "" {
				fired = true
				r.Last = t.ID
				if r.Lesson != "" {
					if _, err = tx.Exec(`INSERT INTO lesson_runs VALUES(?,?) ON CONFLICT DO NOTHING`, t.ID, r.Lesson); err != nil {
						return err
					}
				}
				if r.Expected != "" {
					if _, err = tx.Exec(`INSERT INTO routine_expectations VALUES(?,?) ON CONFLICT(task_id) DO NOTHING`, t.ID, r.Expected); err != nil {
						return err
					}
				}
			}
		}
		if _, err := tx.Exec(`UPDATE routines SET next_at=?,last_task=NULLIF(?,'') WHERE id=?`, next, r.Last, r.ID); err != nil {
			return err
		}
	}
	if fired {
		return s.commitTaskAndEvents(tx)
	}
	return tx.Commit()
}

func (s *Store) RoutineExpectation(id string) (string, error) {
	var url string
	err := s.db.QueryRow(`SELECT expected_url FROM routine_expectations WHERE task_id=?`, id).Scan(&url)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return url, err
}

func (s *Store) BrowseArtifact(id string) (string, error) {
	r, err := s.BrowseReceipt(id)
	return r.URL, err
}

func (s *Store) BrowseReceipt(id string) (BrowseReceipt, error) {
	var r BrowseReceipt
	err := s.db.QueryRow(`SELECT observed_url,evidence FROM browse_artifacts WHERE task_id=?`, id).Scan(&r.URL, &r.Evidence)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return r, err
}

func (s *Store) Handoff(parent, bot, goal string) (Task, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	source, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=?`, parent))
	if err != nil {
		return Task{}, err
	}
	if (source.Kind != KindChat && source.Kind != KindChatBrowse) || source.State != "succeeded" || source.BotID == bot {
		return Task{}, ErrConflict
	}
	var checks bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM bots WHERE id=?) AND NOT EXISTS(SELECT 1 FROM handoffs WHERE child=?) AND NOT EXISTS(SELECT 1 FROM task_events WHERE task_id=? AND type=?)`, bot, parent, parent, authorizedReadEvent).Scan(&checks); err != nil || !checks {
		if err != nil {
			return Task{}, err
		}
		return Task{}, ErrConflict
	}
	t, err := submitTx(tx, "internal:handoff:"+parent, newChatTask(bot, goal, ""))
	if err != nil {
		return t, err
	}
	if _, err = tx.Exec(`INSERT INTO handoffs(parent,child) VALUES(?,?) ON CONFLICT(parent) DO NOTHING`, parent, t.ID); err != nil {
		return t, err
	}
	return t, s.commitTaskAndEvents(tx)
}

func (s *Store) HandoffSource(taskID string) (string, error) {
	var body string
	err := s.db.QueryRow(`SELECT m.body FROM handoffs h JOIN chat_messages m ON m.task_id=h.parent AND m.role='assistant' WHERE h.child=?`, taskID).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return body, err
}

func (s *Store) HandoffLinks(id string) (parent, child string, err error) {
	err = s.db.QueryRow(`SELECT COALESCE((SELECT parent FROM handoffs WHERE child=?),''),COALESCE((SELECT child FROM handoffs WHERE parent=?),'')`, id, id).Scan(&parent, &child)
	return
}

func (s *Store) SubmitEvent(delivery, fingerprint, bot, goal string) (Task, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	var previousID, previousFingerprint string
	err = tx.QueryRow(`SELECT task_id,fingerprint FROM webhook_deliveries WHERE id=? OR fingerprint=? ORDER BY id=? DESC LIMIT 1`, delivery, fingerprint, delivery).Scan(&previousID, &previousFingerprint)
	if err == nil {
		if previousFingerprint != fingerprint {
			return Task{}, ErrConflict
		}
		return scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=?`, previousID))
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Task{}, err
	}
	t, err := submitTx(tx, "internal:github:"+fingerprint, newChatTask(bot, goal, ""))
	if err != nil {
		return t, err
	}
	if _, err = tx.Exec(`INSERT INTO webhook_deliveries VALUES(?,?,?)`, delivery, fingerprint, t.ID); err != nil {
		return t, err
	}
	return t, s.commitTaskAndEvents(tx)
}
