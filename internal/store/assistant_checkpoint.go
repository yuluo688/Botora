package store

import (
	"database/sql"
	"encoding/json"
	"errors"
)

// AssistantCheckpoint contains action fingerprints and statuses only. Tool
// arguments, raw results and masked fields remain outside the database.
type AssistantCheckpoint struct {
	PromptID     string            `json:"prompt_id"`
	ApprovalHash string            `json:"approval_hash,omitempty"`
	Category     string            `json:"category,omitempty"`
	Decision     string            `json:"decision,omitempty"`
	Actions      map[string]string `json:"actions,omitempty"`
	AwaitBrowser bool              `json:"await_browser,omitempty"`
}

func loadAssistantCheckpoint(q interface {
	QueryRow(string, ...any) *sql.Row
}, id string) (AssistantCheckpoint, bool, error) {
	var checkpoint AssistantCheckpoint
	var raw string
	var resume bool
	err := q.QueryRow(`SELECT data,resume FROM assistant_checkpoints WHERE task_id=?`, id).Scan(&raw, &resume)
	if errors.Is(err, sql.ErrNoRows) {
		return checkpoint, false, nil
	}
	if err != nil {
		return checkpoint, false, err
	}
	err = json.Unmarshal([]byte(raw), &checkpoint)
	return checkpoint, resume, err
}

func (s *Store) AssistantCheckpoint(id string) (AssistantCheckpoint, bool, error) {
	return loadAssistantCheckpoint(s.db, id)
}

func saveAssistantCheckpoint(tx *sql.Tx, id string, checkpoint AssistantCheckpoint, resume bool) error {
	data, err := json.Marshal(checkpoint)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO assistant_checkpoints(task_id,data,resume) VALUES(?,?,?)
		ON CONFLICT(task_id) DO UPDATE SET data=excluded.data,resume=excluded.resume`, id, string(data), resume)
	return err
}
