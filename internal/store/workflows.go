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
)

type Routine struct {
	ID              string `json:"id"`
	BotID           string `json:"bot_id"`
	Name            string `json:"name"`
	Goal            string `json:"goal"`
	Zone            string `json:"zone"`
	At              string `json:"at"`
	Enabled         bool   `json:"enabled"`
	Next            int64  `json:"next_at"`
	Last            string `json:"last_task,omitempty"`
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

const routineColumns = `id,bot_id,name,goal,zone,wall_time,enabled,next_at,COALESCE(last_task,''),kind,schedule,run_at,interval_seconds,weekdays`

func scanRoutine(row interface{ Scan(...any) error }) (r Routine, err error) {
	var weekdays string
	err = row.Scan(&r.ID, &r.BotID, &r.Name, &r.Goal, &r.Zone, &r.At, &r.Enabled, &r.Next, &r.Last, &r.Kind, &r.Schedule, &r.RunAt, &r.IntervalSeconds, &weekdays)
	if err == nil {
		err = json.Unmarshal([]byte(weekdays), &r.Weekdays)
	}
	return
}

var ErrSchedule = errors.New("请按触发方式填写有效的时间、间隔、星期或时区")
var ErrRoutineSpec = errors.New("请填写有效的任务类型、名称和内容")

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
	r.Zone, r.At = strings.TrimSpace(r.Zone), strings.TrimSpace(r.At)
	if r.Kind == "" {
		r.Kind = RoutineBot
	}
	if r.Schedule == "" {
		r.Schedule = ScheduleDaily
	}
	if r.Kind != RoutineBot && r.Kind != RoutineReminder {
		return ErrRoutineSpec
	}
	if r.Name == "" || utf8.RuneCountInString(r.Name) > 40 || strings.ContainsRune(r.Name, 0) || len(r.Zone) > 80 ||
		r.Goal == "" || utf8.RuneCountInString(r.Goal) > 1000 || strings.ContainsRune(r.Goal, 0) {
		return ErrRoutineSpec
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
		WHERE t.id=? AND t.version=? AND t.state='running' AND t.kind='chat' AND b.archived=0`, taskID, version).Scan(&botID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && r.BotID != "" && r.BotID != botID) {
		return r, ErrConflict
	}
	if err != nil {
		return r, err
	}
	// The persisted key excludes the computed wall clock for relative requests.
	r = Routine{BotID: botID, Name: r.Name, Goal: r.Goal, Zone: r.Zone, At: r.At, Kind: r.Kind,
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
	weekdays, err := json.Marshal(r.Weekdays)
	if err != nil {
		return r, err
	}
	res, err := tx.Exec(`INSERT INTO routines(id,bot_id,name,goal,zone,wall_time,enabled,next_at,kind,schedule,run_at,interval_seconds,weekdays,request_key)
SELECT ?,id,?,?,?,?,1,?,?,?,?,?,?,? FROM bots WHERE id=? AND archived=0`,
		r.ID, r.Name, r.Goal, r.Zone, r.At, r.Next, r.Kind, r.Schedule, r.RunAt, r.IntervalSeconds, string(weekdays), key, r.BotID)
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
	rows, err := s.db.Query(`SELECT ` + routineColumns + ` FROM routines
		WHERE bot_id IN (SELECT id FROM bots WHERE archived=0) ORDER BY enabled DESC,next_at,name,id`)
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
