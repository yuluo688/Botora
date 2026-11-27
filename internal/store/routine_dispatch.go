package store

import (
	"database/sql"
	"errors"
	"time"

	"bothub/internal/sites"
)

func (s *Store) FireRoutines(at time.Time, browse bool) error {
	return s.FireAvailableRoutines(at, true, browse)
}

// Commit the schedule advance and its task together. Repeating routines skip
// stale ticks and never queue behind their own unfinished run.
func (s *Store) FireAvailableRoutines(at time.Time, chat, browse bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	due, err := dueRoutines(tx, at)
	if err != nil {
		return err
	}

	fired := false
	for _, r := range due {
		reminder := r.Kind == RoutineReminder
		if !reminder && !chat {
			continue
		}
		once := r.Schedule == ScheduleOnce
		var taskID string
		if once || at.Unix()-r.Next <= 90 {
			key := "internal:routine:" + r.ID + ":" + time.Unix(r.Next, 0).UTC().Format(time.RFC3339)
			if reminder {
				taskID, err = deliverRoutineReminder(tx, r, key)
			} else if (r.Site == "" && r.Lesson == "") || browse {
				taskID, err = enqueueRoutine(tx, r, key)
			}
			if err != nil {
				return err
			}
		}
		// Keep an overdue once job pending until it can actually run, including
		// during an interruption or after a restart with unavailable capabilities.
		if once && taskID == "" {
			continue
		}
		if taskID != "" {
			r.Last = taskID
			fired = true
		}
		next, err := r.nextAfter(at)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE routines SET enabled=?,next_at=?,last_task=NULLIF(?,'') WHERE id=?`, !once, next, r.Last, r.ID); err != nil {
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
		WHERE enabled=1 AND next_at<=? AND bot_id IN (SELECT id FROM bots WHERE archived=0)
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
	if r.Last != "" {
		var blocked bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks WHERE id=? AND state IN ('queued','running','waiting_user','manual','pausing'))`, r.Last).Scan(&blocked); err != nil || blocked {
			return "", err
		}
	}
	site := r.Site
	if r.Lesson != "" {
		var err error
		site, err = lessonStartURL(tx, r.Lesson)
		if errors.Is(err, ErrConflict) || errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
	}
	if _, valid := sites.PublicWeb(site); !valid && (r.Site != "" || r.Lesson != "") {
		return "", nil // Preserve legacy schedules that have no verified origin.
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
