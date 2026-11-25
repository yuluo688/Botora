package store

import "database/sql"

type BotExchange struct {
	ID           string `json:"id"`
	ParentTaskID string `json:"parent_task_id,omitempty"`
	Seq          int    `json:"seq"`
	FromBotID    string `json:"from_bot_id"`
	ToBotID      string `json:"to_bot_id"`
	ToBotName    string `json:"to_bot_name,omitempty"`
	Prompt       string `json:"prompt"`
	Reply        string `json:"reply,omitempty"`
	State        string `json:"state"`
	CreatedAt    string `json:"created_at"`
}

func (s *Store) StartBotExchange(parentTaskID string, seq int, fromBotID, toBotID, prompt string) (BotExchange, error) {
	ex := BotExchange{
		ID:           ID(),
		ParentTaskID: parentTaskID,
		Seq:          seq,
		FromBotID:    fromBotID,
		ToBotID:      toBotID,
		Prompt:       prompt,
		State:        "running",
		CreatedAt:    now(),
	}
	if _, err := s.db.Exec(`INSERT INTO bot_exchanges(id,parent_task_id,seq,from_bot_id,to_bot_id,prompt,reply,state,created_at) VALUES(?,?,?,?,?,?,'','running',?)`,
		ex.ID, ex.ParentTaskID, ex.Seq, ex.FromBotID, ex.ToBotID, ex.Prompt, ex.CreatedAt); err != nil {
		return BotExchange{}, err
	}
	s.events.notify()
	return ex, nil
}

func (s *Store) FinishBotExchange(id, state, reply string) error {
	if _, err := s.db.Exec(`UPDATE bot_exchanges SET state=?,reply=? WHERE id=?`, state, reply, id); err != nil {
		return err
	}
	s.events.notify()
	return nil
}

func (s *Store) BotExchanges(parentTaskID string) ([]BotExchange, error) {
	return queryBotExchanges(s.db, parentTaskID)
}

func queryBotExchanges(q interface {
	Query(string, ...any) (*sql.Rows, error)
}, parentTaskID string) ([]BotExchange, error) {
	rows, err := q.Query(`SELECT e.id,e.parent_task_id,e.seq,e.from_bot_id,e.to_bot_id,COALESCE(b.name,''),e.prompt,e.reply,e.state,e.created_at
		FROM bot_exchanges e LEFT JOIN bots b ON b.id=e.to_bot_id
		WHERE e.parent_task_id=? ORDER BY e.seq ASC`, parentTaskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BotExchange
	for rows.Next() {
		var ex BotExchange
		if err := rows.Scan(&ex.ID, &ex.ParentTaskID, &ex.Seq, &ex.FromBotID, &ex.ToBotID, &ex.ToBotName, &ex.Prompt, &ex.Reply, &ex.State, &ex.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, ex)
	}
	return out, rows.Err()
}
