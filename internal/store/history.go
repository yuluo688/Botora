package store

type TaskPage struct {
	Tasks []Task `json:"tasks"`
	Next  string `json:"next_before,omitempty"`
}

// BotTasks returns a bounded history including pre-chat diagnostics. Cursors
// cannot refer to a task in a different Bot's history.
func (s *Store) BotTasks(bot, before string) (TaskPage, error) {
	const limit = 20
	page := TaskPage{Tasks: make([]Task, 0, limit+1)}
	query := `SELECT ` + columns + ` FROM tasks WHERE bot_id=?`
	args := []any{bot}
	if before != "" {
		var stamp string
		if err := s.db.QueryRow(`SELECT created_at FROM tasks WHERE id=? AND bot_id=?`, before, bot).Scan(&stamp); err != nil {
			return page, err
		}
		query += ` AND (created_at,id)<(?,?)`
		args = append(args, stamp, before)
	}
	rows, err := s.db.Query(query+` ORDER BY created_at DESC,id DESC LIMIT ?`, append(args, limit+1)...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		task, err := scan(rows)
		if err != nil {
			return page, err
		}
		page.Tasks = append(page.Tasks, task)
	}
	if len(page.Tasks) > limit {
		page.Tasks = page.Tasks[:limit]
		page.Next = page.Tasks[limit-1].ID
	}
	return page, rows.Err()
}
