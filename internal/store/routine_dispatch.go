package store

import (
	"database/sql"
	"errors"
	"time"

	"botora/internal/sites"
)

func (s *Store) FireRoutines(at time.Time, browse bool) error {
	return s.FireAvailableRoutines(at, true, browse)
}

var errRoutineSource = errors.New("例程的示教或公开网页入口已失效")

// Commit the schedule advance with its task. Coalesce missed occurrences into
// one run, while keeping recurring runs from overlapping.
func (s *Store) FireAvailableRoutines(at time.Time, chat, browse bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var retries int64
	if chat {
		released, err := tx.Exec(`UPDATE routine_runs SET retry_at=0
			WHERE retry_at>0 AND retry_at<=? AND (? OR NOT EXISTS(SELECT 1 FROM tasks WHERE id=routine_runs.task_id AND kind='chat_browse'))`, at.Unix(), browse)
		if err != nil {
			return err
		}
		retries, err = released.RowsAffected()
		if err != nil {
			return err
		}
	}
	due, err := dueRoutines(tx, at)
	if err != nil {
		return err
	}

	fired := retries > 0
	for _, r := range due {
		reminder := r.Kind == RoutineReminder
		if !reminder && !chat {
			continue
		}
		if !reminder && (r.Source != "" || r.Lesson != "") && !browse {
			continue
		}
		once := r.Schedule == ScheduleOnce
		next, scheduleErr := r.nextAfter(at)
		key := "internal:routine:" + r.ID + ":" + time.Unix(r.Next, 0).UTC().Format(time.RFC3339)
		var taskID string
		switch {
		case scheduleErr != nil:
			taskID, err = failRoutineDispatch(tx, r, key, scheduleErr.Error())
			once = true // Disable a schedule whose timing no longer validates.
		case reminder:
			taskID, err = deliverRoutineReminder(tx, r, key)
		default:
			taskID, err = enqueueRoutine(tx, r, key)
			if errors.Is(err, errRoutineSource) {
				taskID, err = failRoutineDispatch(tx, r, key, err.Error())
			}
		}
		if err != nil {
			return err
		}
		if taskID == "" {
			// Keep the occurrence due while the last run is active or the
			// Bot queue is full. Coalesce it once the Bot can catch up.
			continue
		}
		if err := registerRoutineRun(tx, r, taskID); err != nil {
			return err
		}
		fired = true
		if _, err := tx.Exec(`UPDATE routines SET enabled=?,next_at=?,last_task=? WHERE id=?`, !once, next, taskID, r.ID); err != nil {
			return err
		}
	}
	if fired {
		return s.commitTaskAndEvents(tx)
	}
	return tx.Commit()
}

func dueRoutines(tx *sql.Tx, at time.Time) ([]Routine, error) {
	rows, err := tx.Query(`SELECT `+routineColumns+` FROM routines
		WHERE enabled=1 AND next_at<=? AND `+supportedRoutine+` AND bot_id IN (SELECT id FROM bots WHERE archived=0)
		AND NOT EXISTS(SELECT 1 FROM tasks WHERE id=routines.last_task AND state IN ('queued','running','waiting_user','manual','pausing'))
		ORDER BY next_at,id`, at.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var due []Routine
	for rows.Next() {
		routine, err := scanRoutine(rows)
		if err != nil {
			return nil, err
		}
		due = append(due, routine)
	}
	return due, rows.Err()
}

func enqueueRoutine(tx *sql.Tx, r Routine, key string) (string, error) {
	site := r.Site
	if r.Lesson != "" {
		var err error
		site, err = lessonStartURL(tx, r.Lesson)
		if errors.Is(err, ErrConflict) || errors.Is(err, sql.ErrNoRows) {
			return "", errRoutineSource
		}
		if err != nil {
			return "", err
		}
	}
	if _, valid := sites.PublicWeb(site); !valid && (r.Source != "" || r.Lesson != "") {
		return "", errRoutineSource
	}
	task, err := submitTx(tx, key, newChatTask(r.BotID, r.Goal, site))
	if errors.Is(err, ErrQueueFull) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if r.Lesson != "" {
		if _, err := tx.Exec(`INSERT INTO lesson_runs VALUES(?,?) ON CONFLICT DO NOTHING`, task.ID, r.Lesson); err != nil {
			return "", err
		}
	}
	if r.Expected != "" {
		if _, err := tx.Exec(`INSERT INTO routine_expectations VALUES(?,?) ON CONFLICT(task_id) DO NOTHING`, task.ID, r.Expected); err != nil {
			return "", err
		}
	}
	_, err = tx.Exec(`INSERT INTO task_events(task_id,type,message,time)
		SELECT ?,'routine_triggered','定时任务已触发',?
		WHERE NOT EXISTS(SELECT 1 FROM task_events WHERE task_id=? AND type='routine_triggered')`,
		task.ID, now(), task.ID)
	return task.ID, err
}

func failRoutineDispatch(tx *sql.Tx, r Routine, key, reason string) (string, error) {
	task, err := submitTx(tx, key, newChatTask(r.BotID, r.Goal, ""))
	if err != nil {
		return "", err
	}
	if err := registerRoutineRun(tx, r, task.ID); err != nil {
		return "", err
	}
	_, err = transition(tx, task, "failed", reason)
	return task.ID, err
}

func deliverRoutineReminder(tx *sql.Tx, r Routine, key string) (string, error) {
	task, err := submitTaskCoreTx(tx, key, newChatTask(r.BotID, r.Name, ""), false)
	if err != nil {
		return "", err
	}
	if task.State == "succeeded" {
		return task.ID, nil
	}
	// The conversation cursor uses user rows. A hidden row lets us use the
	// usual reply path without displaying or replaying a fabricated prompt.
	if _, err := tx.Exec(`INSERT INTO chat_messages(conversation_id,task_id,role,body,created_at,deleted)
		SELECT id,?,'user','',?,1 FROM conversations WHERE bot_id=?`, task.ID, task.Created, r.BotID); err != nil {
		return "", err
	}
	if err := appendChatReply(tx, task.ID, r.Goal); err != nil {
		return "", err
	}
	if err := event(tx, task.ID, "routine_reminder", r.Goal); err != nil {
		return "", err
	}
	_, err = transition(tx, task, "succeeded", "定时提醒已送达")
	return task.ID, err
}
