package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode/utf8"

	"botora/internal/sites"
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

// DeleteMemory clears a Bot's saved long-term memory.
func (s *Store) DeleteMemory(bot string) error {
	res, err := s.db.Exec(`UPDATE bots SET memory='' WHERE id=? AND archived=0`, bot)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) SubmitProfile(bot, key string) (Task, error) {
	return s.submit(key, Task{BotID: bot, Goal: "GitHub · 人工登录会话", Site: "github", Tabs: 1, Kind: KindProfile})
}

func (s *Store) SubmitBrowserLogin(bot, key, entry string) (Task, error) {
	return s.submit(key, Task{BotID: bot, Goal: "人工登录会话", Site: entry, Tabs: 1, Kind: KindProfile})
}

type Routine struct {
	ID              string `json:"id"`
	BotID           string `json:"bot_id"`
	Name            string `json:"name"`
	Goal            string `json:"goal"`
	Site            string `json:"site"`
	Zone            string `json:"zone"`
	At              string `json:"at"`
	Enabled         bool   `json:"enabled"`
	Next            int64  `json:"next_at"`
	Last            string `json:"last_task,omitempty"`
	Source          string `json:"source_task,omitempty"`
	Expected        string `json:"expected_url,omitempty"`
	Lesson          string `json:"lesson_task,omitempty"`
	Kind            string `json:"kind"`
	Schedule        string `json:"schedule"`
	RunAt           int64  `json:"run_at,omitempty"`
	IntervalSeconds int64  `json:"interval_seconds,omitempty"`
	Weekdays        []int  `json:"weekdays,omitempty"`
}

const (
	RoutineBot       = "bot"
	RoutineReminder  = "reminder"
	ScheduleOnce     = "once"
	ScheduleInterval = "interval"
	ScheduleDaily    = "daily"
	ScheduleWeekly   = "weekly"
	MaxRoutineDelay  = 30 * 24 * 60 * 60
)

const routineColumns = `id,bot_id,name,goal,site,zone,wall_time,enabled,next_at,COALESCE(last_task,''),COALESCE(source_task,''),expected_url,COALESCE(lesson_task,''),kind,schedule,run_at,interval_seconds,weekdays`

func scanRoutine(row interface{ Scan(...any) error }) (r Routine, err error) {
	var weekdays string
	err = row.Scan(&r.ID, &r.BotID, &r.Name, &r.Goal, &r.Site, &r.Zone, &r.At, &r.Enabled, &r.Next, &r.Last, &r.Source, &r.Expected, &r.Lesson, &r.Kind, &r.Schedule, &r.RunAt, &r.IntervalSeconds, &weekdays)
	if err == nil {
		err = json.Unmarshal([]byte(weekdays), &r.Weekdays)
	}
	return
}

var ErrSchedule = errors.New("请按触发方式填写有效的时间、间隔、星期或时区")
var ErrRoutineSpec = errors.New("请填写有效的任务类型、名称和内容")
var ErrRoutineSite = errors.New("请输入公开 HTTPS 网址")
var ErrRoutineLimit = errors.New("已达到定时任务数量上限")

// Search real instants so nonexistent local times are skipped. On a repeated
// clock hour only the first occurrence for the local date is used.
func (r Routine) nextAfter(after time.Time) (int64, error) {
	switch r.Schedule {
	case ScheduleOnce:
		if r.RunAt <= 0 || r.RunAt > 253402300799 {
			return 0, ErrSchedule
		}
		if r.RunAt <= after.Unix() {
			return 0, nil
		}
		return r.RunAt, nil
	case ScheduleInterval:
		if r.IntervalSeconds < 1 || r.IntervalSeconds > MaxRoutineDelay {
			return 0, ErrSchedule
		}
		if r.Next > 0 && r.Next <= after.Unix() {
			return r.Next + ((after.Unix()-r.Next)/r.IntervalSeconds+1)*r.IntervalSeconds, nil
		}
		return after.Unix() + r.IntervalSeconds, nil
	case ScheduleDaily, ScheduleWeekly, "":
	default:
		return 0, ErrSchedule
	}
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
	if r.Schedule == ScheduleWeekly {
		// A spring-forward gap can skip this week's only selected day.
		end = after.Add(15 * 24 * time.Hour)
	}
	lastDate := ""
	for ts := start; ts.Before(end); ts = ts.Add(time.Minute) {
		local := ts.In(loc)
		if r.Schedule == ScheduleWeekly && !slices.Contains(r.Weekdays, int(local.Weekday())) {
			continue
		}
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

func (r *Routine) normalize(delaySeconds int64) error {
	r.Name, r.Goal = strings.TrimSpace(r.Name), strings.TrimSpace(r.Goal)
	r.Site, r.Zone, r.At = strings.TrimSpace(r.Site), strings.TrimSpace(r.Zone), strings.TrimSpace(r.At)
	if r.Kind == "" {
		r.Kind = RoutineBot
	}
	if r.Schedule == "" {
		r.Schedule = ScheduleDaily
	}
	if r.Kind != RoutineBot && r.Kind != RoutineReminder {
		return ErrRoutineSpec
	}
	derived := r.Source != "" || r.Lesson != ""
	if r.Name == "" || utf8.RuneCountInString(r.Name) > 40 || strings.ContainsRune(r.Name, 0) || len(r.Zone) > 80 ||
		(!derived && (r.Goal == "" || utf8.RuneCountInString(r.Goal) > 1000 || strings.ContainsRune(r.Goal, 0))) ||
		(derived && (r.Kind != RoutineBot || r.Source != "" && r.Lesson != "" || r.Goal != "" || r.Site != "")) ||
		(r.Kind == RoutineReminder && r.Site != "") {
		return ErrRoutineSpec
	}
	if r.Site != "" {
		site, ok := sites.PublicWeb(r.Site)
		if !ok {
			return ErrRoutineSite
		}
		r.Site = site.URL
	}
	if delaySeconds < 0 || delaySeconds > MaxRoutineDelay || (delaySeconds != 0 && (r.RunAt != 0 || r.Schedule != ScheduleOnce)) ||
		(r.Schedule != ScheduleOnce && r.RunAt != 0) || (r.Schedule != ScheduleInterval && r.IntervalSeconds != 0) ||
		(r.Schedule != ScheduleWeekly && len(r.Weekdays) != 0) {
		return ErrSchedule
	}
	if r.Schedule == ScheduleOnce || r.Schedule == ScheduleInterval {
		r.At, r.Zone = "", ""
	}
	if r.Schedule == ScheduleWeekly {
		if len(r.Weekdays) == 0 || len(r.Weekdays) > 7 {
			return ErrSchedule
		}
		r.Weekdays = slices.Clone(r.Weekdays)
		slices.Sort(r.Weekdays)
		for i, day := range r.Weekdays {
			if day < 0 || day > 6 || (i > 0 && day == r.Weekdays[i-1]) {
				return ErrSchedule
			}
		}
	}
	return nil
}

func (s *Store) AddRoutine(r Routine, at time.Time) (Routine, error) {
	return s.AddRoutineWithDelay(r, at, 0)
}

func (s *Store) AddRoutineWithDelay(r Routine, at time.Time, delaySeconds int64) (Routine, error) {
	if err := r.normalize(delaySeconds); err != nil {
		return r, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return r, err
	}
	defer tx.Rollback()
	r, err = insertRoutine(tx, r, at, delaySeconds, "")
	if err != nil {
		return r, err
	}
	return r, tx.Commit()
}

func (s *Store) AddRoutineForTask(r Routine, taskID string, version int, at time.Time, delaySeconds int64) (Routine, error) {
	if r.Source != "" || r.Lesson != "" {
		return r, ErrRoutineSpec
	}
	if err := r.normalize(delaySeconds); err != nil {
		return r, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return r, err
	}
	defer tx.Rollback()
	var botID string
	err = tx.QueryRow(`SELECT t.bot_id FROM tasks t JOIN bots b ON t.bot_id=b.id
		WHERE t.id=? AND t.version=? AND t.state='running' AND t.kind='chat'
			AND t.client_request_id NOT LIKE 'internal:github:%' AND b.archived=0`, taskID, version).Scan(&botID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && r.BotID != "" && r.BotID != botID) {
		return r, ErrConflict
	}
	if err != nil {
		return r, err
	}
	// The persisted key excludes the computed wall clock for relative requests.
	r = Routine{BotID: botID, Name: r.Name, Goal: r.Goal, Site: r.Site, Zone: r.Zone, At: r.At, Kind: r.Kind,
		Schedule: r.Schedule, RunAt: r.RunAt, IntervalSeconds: r.IntervalSeconds, Weekdays: r.Weekdays}
	spec, err := json.Marshal(r)
	if err != nil {
		return r, err
	}
	key := fmt.Sprintf("%s:%d:%x", taskID, delaySeconds, sha256.Sum256(spec))
	previous, err := scanRoutine(tx.QueryRow(`SELECT `+routineColumns+` FROM routines WHERE request_key=?`, key))
	if !errors.Is(err, sql.ErrNoRows) {
		return previous, err
	}
	r, err = insertRoutine(tx, r, at, delaySeconds, key)
	if err != nil {
		return r, err
	}
	if err = event(tx, taskID, "routine_created", "已创建 Botora 定时任务"); err != nil {
		return r, err
	}
	return r, s.commitEvents(tx)
}

func insertRoutine(tx *sql.Tx, r Routine, at time.Time, delaySeconds int64, key string) (Routine, error) {
	if delaySeconds > 0 {
		r.RunAt = at.Add(time.Duration(delaySeconds)*time.Second + time.Second - time.Nanosecond).Unix()
	}
	r.Next = 0
	var err error
	r.Next, err = r.nextAfter(at)
	if err != nil || r.Next == 0 {
		return r, ErrSchedule
	}
	r.ID, r.Enabled = ID(), true
	if r.Lesson != "" {
		r.Source, r.Expected, r.Goal = "", "", "复跑公开浏览示教："+r.Name
		var exists int
		if err = tx.QueryRow(`SELECT 1 FROM tasks t JOIN lessons l ON l.task_id=t.id WHERE t.id=? AND t.bot_id=?`, r.Lesson, r.BotID).Scan(&exists); err != nil {
			return r, err
		}
		if r.Site, err = lessonStartURL(tx, r.Lesson); err != nil {
			return r, err
		}
	} else if r.Source != "" {
		// Only capture completed public browsing; never use manual login or
		// copy input events, screens, session data, or model-supplied URLs.
		err = tx.QueryRow(`SELECT t.goal,COALESCE(NULLIF(t.site,''),a.observed_url),a.observed_url FROM tasks t JOIN browse_artifacts a ON t.id=a.task_id WHERE t.id=? AND t.bot_id=? AND (t.kind='chat' OR (t.kind='chat_browse' AND t.automate=1)) AND t.state='succeeded'`, r.Source, r.BotID).Scan(&r.Goal, &r.Site, &r.Expected)
		if err != nil {
			return r, err
		}
		if _, ok := sites.PublicWeb(r.Site); !ok {
			return r, ErrConflict
		}
	} else {
		r.Expected = ""
	}
	weekdays, err := json.Marshal(r.Weekdays)
	if err != nil {
		return r, err
	}
	res, err := tx.Exec(`INSERT INTO routines(id,bot_id,name,goal,site,zone,wall_time,enabled,next_at,source_task,expected_url,lesson_task,kind,schedule,run_at,interval_seconds,weekdays,request_key)
SELECT ?,id,?,?,?,?,?,1,?,NULLIF(?,''),?,NULLIF(?,''),?,?,?,?,?,? FROM bots WHERE id=? AND archived=0`,
		r.ID, r.Name, r.Goal, r.Site, r.Zone, r.At, r.Next, r.Source, r.Expected, r.Lesson, r.Kind, r.Schedule, r.RunAt, r.IntervalSeconds, string(weekdays), key, r.BotID)
	if err != nil {
		return r, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		if err != nil {
			return r, err
		}
		return r, sql.ErrNoRows
	}
	return scanRoutine(tx.QueryRow(`SELECT `+routineColumns+` FROM routines WHERE id=?`, r.ID))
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
		if err != nil || r.Next == 0 {
			return r, ErrSchedule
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
