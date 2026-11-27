package store

import (
	"database/sql"
	"encoding/json"
	"errors"

	"botora/internal/sites"
)

func migrateTeaching(tx *sql.Tx) error {
	_, err := tx.Exec(`CREATE TABLE lessons(task_id TEXT PRIMARY KEY REFERENCES tasks(id), steps TEXT NOT NULL);
CREATE TABLE lesson_sessions(task_id TEXT PRIMARY KEY REFERENCES tasks(id));
CREATE TABLE lesson_runs(task_id TEXT PRIMARY KEY REFERENCES tasks(id), source_task TEXT NOT NULL REFERENCES lessons(task_id));
ALTER TABLE routines ADD COLUMN lesson_task TEXT REFERENCES lessons(task_id);
PRAGMA user_version=6;`)
	return err
}

func (s *Store) StartLesson(bot, key, site string) (Task, error) {
	address, ok := sites.PublicWeb(site)
	if !ok {
		return Task{}, ErrConflict
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	t, err := submitTx(tx, "internal:teach:"+bot+":"+key, Task{BotID: bot, Goal: "人工示教公开浏览", Kind: KindLesson, Site: address.URL, Tabs: 1})
	if err != nil {
		return t, err
	}
	if _, err = tx.Exec(`INSERT INTO lesson_sessions VALUES(?) ON CONFLICT DO NOTHING`, t.ID); err != nil {
		return t, err
	}
	return t, s.commitTaskAndEvents(tx)
}

type SavedLesson struct {
	Task    string `json:"task_id"`
	Site    string `json:"site"`
	Created string `json:"created_at"`
}

func (s *Store) SavedLessons(bot string) ([]SavedLesson, error) {
	rows, err := s.db.Query(`SELECT t.id,t.site,t.created_at FROM tasks t JOIN lessons l ON l.task_id=t.id WHERE t.bot_id=? ORDER BY t.created_at DESC,t.id LIMIT 20`, bot)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []SavedLesson{}
	for rows.Next() {
		var l SavedLesson
		if err = rows.Scan(&l.Task, &l.Site, &l.Created); err != nil {
			return nil, err
		}
		list = append(list, l)
	}
	return list, rows.Err()
}

const MaxLessonSteps = 6

type LessonStep struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Action string `json:"action"`
}

func validateLesson(site sites.Site, steps []LessonStep) bool {
	if len(steps) == 0 || len(steps) > MaxLessonSteps {
		return false
	}
	current := site.URL
	for _, step := range steps {
		if step.From != current {
			return false
		}
		if url, ok := site.BrowseURL(step.To); !ok || url != step.To {
			return false
		}
		switch step.Action {
		case "open":
			if step.To == current {
				return false
			}
		case "up", "down":
			if step.To != current {
				return false
			}
		default:
			return false
		}
		current = step.To
	}
	return true
}

func (s *Store) SaveLesson(id string, version int, steps []LessonStep) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	t, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=?`, id))
	if err != nil {
		return err
	}
	site, ok := sites.PublicWeb(t.Site)
	if !ok || (t.Kind != KindChatBrowse && t.Kind != KindLesson) || t.State != "manual" || t.Version != version || !validateLesson(site, steps) {
		return ErrConflict
	}
	var replay bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM lesson_runs WHERE task_id=?)`, id).Scan(&replay); err != nil {
		return err
	}
	if replay {
		return ErrConflict
	}
	data, err := json.Marshal(steps)
	if err != nil {
		return err
	}
	res, err := tx.Exec(`INSERT INTO lessons VALUES(?,?) ON CONFLICT DO NOTHING`, id, string(data))
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return ErrConflict
	}
	if err = event(tx, id, "lesson_saved", "已保存经核对的公开浏览示教，可单独试跑"); err != nil {
		return err
	}
	return s.commitEvents(tx)
}

func loadLesson(row interface{ Scan(...any) error }) ([]LessonStep, error) {
	var data string
	if err := row.Scan(&data); errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var steps []LessonStep
	return steps, json.Unmarshal([]byte(data), &steps)
}

func (s *Store) Lesson(id string) ([]LessonStep, error) {
	return loadLesson(s.db.QueryRow(`SELECT steps FROM lessons WHERE task_id=?`, id))
}

func (s *Store) LessonRun(id string) ([]LessonStep, error) {
	return loadLesson(s.db.QueryRow(`SELECT steps FROM lessons JOIN lesson_runs ON lessons.task_id=lesson_runs.source_task WHERE lesson_runs.task_id=?`, id))
}

func (s *Store) TestLesson(source, key string) (Task, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	var bot string
	if err = tx.QueryRow(`SELECT t.bot_id FROM tasks t JOIN lessons l ON l.task_id=t.id WHERE t.id=?`, source).Scan(&bot); err != nil {
		return Task{}, err
	}
	site, err := lessonStartURL(tx, source)
	if err != nil {
		return Task{}, err
	}
	t, err := submitTx(tx, "internal:lesson:"+source+":"+key, newChatTask(bot, "试跑公开浏览示教", site))
	if err != nil {
		return t, err
	}
	if _, err = tx.Exec(`INSERT INTO lesson_runs VALUES(?,?) ON CONFLICT DO NOTHING`, t.ID, source); err != nil {
		return t, err
	}
	return t, s.commitTaskAndEvents(tx)
}

// Read the already observed origin from the saved lesson, rather than relying
// on old preset IDs. Validate the complete chain under today's browser rules.
func lessonStartURL(tx interface{ QueryRow(string, ...any) *sql.Row }, source string) (string, error) {
	steps, err := loadLesson(tx.QueryRow(`SELECT steps FROM lessons WHERE task_id=?`, source))
	if err != nil {
		return "", err
	}
	if len(steps) == 0 {
		return "", ErrConflict
	}
	site, ok := sites.PublicWeb(steps[0].From)
	if !ok || !validateLesson(site, steps) {
		return "", ErrConflict
	}
	return site.URL, nil
}
