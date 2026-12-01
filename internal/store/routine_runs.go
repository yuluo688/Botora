package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const maxRoutineAttempts = 3

type RoutineRun struct {
	TaskID      string `json:"task_id"`
	ScheduledAt int64  `json:"scheduled_at"`
	Attempts    int    `json:"attempts"`
	RetryAt     int64  `json:"retry_at,omitempty"`
	State       string `json:"state"`
	Message     string `json:"message"`
	Updated     string `json:"updated_at"`
}

func (s *Store) RoutineRuns(bot, routine string, before int64) ([]RoutineRun, error) {
	var exists bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM routines WHERE id=? AND bot_id=? AND `+supportedRoutine+`)`, routine, bot).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, sql.ErrNoRows
	}
	if before <= 0 {
		before = 253402300800 // First second outside the supported date range.
	}
	rows, err := s.db.Query(`SELECT rr.task_id,rr.scheduled_at,rr.attempts,rr.retry_at,t.state,t.message,t.updated_at
		FROM routine_runs rr JOIN tasks t ON t.id=rr.task_id
		WHERE rr.routine_id=? AND t.bot_id=? AND rr.scheduled_at<? ORDER BY rr.scheduled_at DESC LIMIT 30`, routine, bot, before)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	runs := []RoutineRun{}
	for rows.Next() {
		var r RoutineRun
		if err := rows.Scan(&r.TaskID, &r.ScheduledAt, &r.Attempts, &r.RetryAt, &r.State, &r.Message, &r.Updated); err != nil {
			return nil, err
		}
		runs = append(runs, r)
	}
	return runs, rows.Err()
}

func registerRoutineRun(tx *sql.Tx, r Routine, taskID string) error {
	_, err := tx.Exec(`INSERT INTO routine_runs(routine_id,scheduled_at,routine_name,task_id) VALUES(?,?,?,?)
		ON CONFLICT(routine_id,scheduled_at) DO NOTHING`, r.ID, r.Next, r.Name, taskID)
	return err
}

func startRoutineRun(tx *sql.Tx, taskID string) error {
	_, err := tx.Exec(`INSERT INTO task_events(task_id,type,message,time)
		SELECT task_id,'routine_started','',? FROM routine_runs WHERE task_id=?`, now(), taskID)
	return err
}

// RetryRoutineTask delays the same task, retaining its durable mutation
// receipts and conversation turn. The scheduler releases it when due.
func (s *Store) RetryRoutineTask(id string, version int, reason string, at time.Time) (Task, bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, false, err
	}
	defer tx.Rollback()
	var attempts int
	err = tx.QueryRow(`SELECT attempts FROM routine_runs WHERE task_id=?`, id).Scan(&attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, false, nil
	}
	if err != nil || attempts >= maxRoutineAttempts {
		return Task{}, false, err
	}
	t, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=?`, id))
	if err != nil {
		return t, false, err
	}
	if t.State != "running" || t.Version != version {
		return t, false, ErrConflict
	}
	delay := (5 * time.Second) << (attempts - 1)
	retryAt := at.Add(delay).Truncate(time.Second).Add(time.Second).Unix()
	if _, err := tx.Exec(`UPDATE routine_runs SET attempts=attempts+1,retry_at=? WHERE task_id=?`, retryAt, id); err != nil {
		return t, false, err
	}
	message := fmt.Sprintf("定时任务第 %d 次执行失败，将在 %d 秒后重试。%s", attempts, int(delay.Seconds()), reason)
	if err := event(tx, id, "routine_retry", message); err != nil {
		return t, false, err
	}
	t, err = requeueTask(tx, t, message)
	if err != nil {
		return t, false, err
	}
	if err = s.commitTaskAndEvents(tx); err != nil {
		return t, false, err
	}
	return t, true, nil
}

func finishRoutineRun(tx *sql.Tx, t Task) error {
	var name string
	err := tx.QueryRow(`UPDATE routine_runs SET retry_at=0 WHERE task_id=? RETURNING routine_name`, t.ID).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if t.State == "failed" || t.State == "interrupted" {
		return event(tx, t.ID, "routine_failed", "定时任务「"+name+"」未完成。"+t.Message)
	}
	// Completion and cancellation refresh open schedule history without
	// introducing another user-facing status into the parent chat timeline.
	return event(tx, t.ID, "routine_"+t.State, "")
}
