package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
)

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
	ChildTaskID  string `json:"child_task_id,omitempty"`
}

func (s *Store) StartBotExchange(parentTaskID, fromBotID, toBotID, prompt string) (BotExchange, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return BotExchange{}, err
	}
	defer tx.Rollback()
	ex, err := insertBotExchange(tx, parentTaskID, fromBotID, toBotID, prompt, nil)
	if err != nil {
		return ex, err
	}
	return ex, s.commitEvents(tx)
}

func insertBotExchange(tx *sql.Tx, parentTaskID, fromBotID, toBotID, prompt string, delegatedID any) (BotExchange, error) {
	ex := BotExchange{
		ID:           ID(),
		ParentTaskID: parentTaskID,
		FromBotID:    fromBotID,
		ToBotID:      toBotID,
		Prompt:       prompt,
		State:        "running",
		CreatedAt:    now(),
	}
	err := tx.QueryRow(`INSERT INTO bot_exchanges(id,parent_task_id,seq,from_bot_id,to_bot_id,prompt,state,created_at,delegated_task_id)
		SELECT ?,?,COALESCE(MAX(seq),0)+1,?,?,?,'running',?,? FROM bot_exchanges WHERE parent_task_id=? RETURNING seq`,
		ex.ID, ex.ParentTaskID, ex.FromBotID, ex.ToBotID, ex.Prompt, ex.CreatedAt, delegatedID, parentTaskID).Scan(&ex.Seq)
	return ex, err
}

func delegationKey(parent, bot, goal string) string {
	fingerprint := sha256.Sum256([]byte(bot + "\x00" + goal))
	return fmt.Sprintf("internal:delegate:%s:%x", parent, fingerprint)
}

func (s *Store) ExistingDelegation(parent, bot, goal string) (string, error) {
	var id string
	err := s.db.QueryRow(`SELECT t.id FROM tasks t JOIN bot_exchanges e ON e.delegated_task_id=t.id
		WHERE t.client_request_id=? AND e.parent_task_id=?`, delegationKey(parent, bot, goal), parent).Scan(&id)
	return id, err
}

// DelegateTask commits the child and its relation to the parent in one transaction.
func (s *Store) DelegateTask(parent Task, bot, goal string) (string, error) {
	if bot == parent.BotID {
		return "", ErrConflict
	}
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var source string
	err = tx.QueryRow(`SELECT b.name FROM tasks t JOIN bots b ON b.id=t.bot_id
		WHERE t.id=? AND t.bot_id=? AND t.state='running' AND t.kind='chat' AND t.version=?`,
		parent.ID, parent.BotID, parent.Version).Scan(&source)
	if err != nil {
		return "", err
	}
	chain, err := delegationAncestors(tx, parent.ID)
	if err != nil {
		return "", err
	}
	for _, id := range chain {
		if bot == id {
			return "", ErrConflict
		}
	}
	key := delegationKey(parent.ID, bot, goal)
	var existing string
	err = tx.QueryRow(`SELECT id FROM tasks WHERE client_request_id=?`, key).Scan(&existing)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	childGoal := fmt.Sprintf("来自 Bot「%s」的委派任务\n%s", source, goal)
	child, err := s.submitTx(tx, key, newChatTask(bot, childGoal, ""))
	if err != nil {
		return "", err
	}
	if _, err := insertBotExchange(tx, parent.ID, parent.BotID, bot, goal, child.ID); err != nil {
		return "", err
	}
	return child.ID, s.commitTaskAndEvents(tx)
}

func (s *Store) DelegationAncestors(task string) ([]string, error) {
	return delegationAncestors(s.readDB(), task)
}

func delegationAncestors(q interface {
	Query(string, ...any) (*sql.Rows, error)
}, task string) ([]string, error) {
	rows, err := q.Query(`WITH RECURSIVE ancestors(task_id,bot_id) AS (
		SELECT parent_task_id,from_bot_id FROM bot_exchanges WHERE delegated_task_id=?
		UNION
		SELECT e.parent_task_id,e.from_bot_id FROM bot_exchanges e JOIN ancestors a ON e.delegated_task_id=a.task_id
	) SELECT bot_id FROM ancestors`, task)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var bots []string
	for rows.Next() {
		var bot string
		if err := rows.Scan(&bot); err != nil {
			return nil, err
		}
		bots = append(bots, bot)
	}
	return bots, rows.Err()
}

type DelegatedTask struct {
	ID         string               `json:"task_id"`
	BotID      string               `json:"bot_id"`
	State      string               `json:"state"`
	Reply      string               `json:"reply,omitempty"`
	Artifacts  []TaskAttachmentInfo `json:"attachments,omitempty"`
	Screenshot bool                 `json:"has_screenshot,omitempty"`
}

func (s *Store) DelegatedTask(ctx context.Context, parent, child string) (DelegatedTask, error) {
	var result DelegatedTask
	err := s.readDB().QueryRowContext(ctx, `SELECT t.id,t.bot_id,t.state,e.reply,EXISTS(SELECT 1 FROM public_screenshots WHERE task_id=t.id)
		FROM bot_exchanges e JOIN tasks t ON t.id=e.delegated_task_id
		WHERE e.parent_task_id=? AND e.delegated_task_id=?`, parent, child).Scan(&result.ID, &result.BotID, &result.State, &result.Reply, &result.Screenshot)
	if err == nil && result.State == "succeeded" {
		result.Artifacts, err = s.TaskAttachmentInfos(ctx, result.BotID, result.ID)
	}
	return result, err
}

func (s *Store) FinishBotExchange(id, state, reply string) error {
	if _, err := s.db.Exec(`UPDATE bot_exchanges SET state=?,reply=? WHERE id=?`, state, reply, id); err != nil {
		return err
	}
	s.events.notify()
	return nil
}

func (s *Store) BotExchanges(parentTaskID string) ([]BotExchange, error) {
	return queryBotExchanges(s.readDB(), parentTaskID)
}

func scanBotExchange(rows *sql.Rows) (BotExchange, error) {
	var ex BotExchange
	err := rows.Scan(&ex.ID, &ex.ParentTaskID, &ex.Seq, &ex.FromBotID, &ex.ToBotID, &ex.ToBotName, &ex.Prompt, &ex.Reply, &ex.State, &ex.CreatedAt, &ex.ChildTaskID)
	return ex, err
}

func (s *Store) botExchangesBatch(taskIDs []string) (map[string][]BotExchange, error) {
	placeholders, args := inPlaceholders(taskIDs)
	if placeholders == "" {
		return nil, nil
	}
	rows, err := s.readDB().Query(`SELECT e.id,e.parent_task_id,e.seq,e.from_bot_id,e.to_bot_id,COALESCE(b.name,''),e.prompt,e.reply,e.state,e.created_at,COALESCE(e.delegated_task_id,'')
		FROM bot_exchanges e LEFT JOIN bots b ON b.id=e.to_bot_id
		WHERE e.parent_task_id IN (`+placeholders+`) ORDER BY e.parent_task_id, e.seq ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string][]BotExchange)
	for rows.Next() {
		ex, err := scanBotExchange(rows)
		if err != nil {
			return nil, err
		}
		out[ex.ParentTaskID] = append(out[ex.ParentTaskID], ex)
	}
	return out, rows.Err()
}

func queryBotExchanges(q interface {
	Query(string, ...any) (*sql.Rows, error)
}, parentTaskID string) ([]BotExchange, error) {
	rows, err := q.Query(`SELECT e.id,e.parent_task_id,e.seq,e.from_bot_id,e.to_bot_id,COALESCE(b.name,''),e.prompt,e.reply,e.state,e.created_at,COALESCE(e.delegated_task_id,'')
		FROM bot_exchanges e LEFT JOIN bots b ON b.id=e.to_bot_id
		WHERE e.parent_task_id=? ORDER BY e.seq ASC`, parentTaskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BotExchange
	for rows.Next() {
		ex, err := scanBotExchange(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ex)
	}
	return out, rows.Err()
}
