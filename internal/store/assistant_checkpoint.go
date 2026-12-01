package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
)

// AssistantCheckpoint contains action fingerprints and statuses only. Tool
// arguments, raw results and masked fields remain outside the database.
type AssistantCheckpoint struct {
	JournalStarted bool                              `json:"journal_started,omitempty"`
	PromptID       string                            `json:"prompt_id"`
	ApprovalHash   string                            `json:"approval_hash,omitempty"`
	Category       string                            `json:"category,omitempty"`
	Decision       string                            `json:"decision,omitempty"`
	Actions        map[string]string                 `json:"actions,omitempty"` // Earlier checkpoints recorded attempts only.
	Receipts       map[string]AssistantActionReceipt `json:"receipts,omitempty"`
	AwaitBrowser   bool                              `json:"await_browser,omitempty"`
	PendingAction  string                            `json:"-"`
}

type AssistantActionReceipt struct {
	Tool      string `json:"tool"`
	Completed bool   `json:"completed,omitempty"`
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

func saveAssistantWaitCheckpoint(tx *sql.Tx, id string, checkpoint AssistantCheckpoint) error {
	previous, _, err := loadAssistantCheckpoint(tx, id)
	if err != nil {
		return err
	}
	if previous.Actions != nil {
		maps.Copy(previous.Actions, checkpoint.Actions)
		checkpoint.Actions = previous.Actions
	}
	checkpoint.Receipts = previous.Receipts
	checkpoint.JournalStarted = previous.JournalStarted
	// The confirmation card records that this operation stopped before making
	// changes. Commit that fact with the card so a crash cannot fence approval.
	delete(checkpoint.Receipts, checkpoint.PendingAction)
	return saveAssistantCheckpoint(tx, id, checkpoint, false)
}

func startAssistantJournal(tx *sql.Tx, id string) error {
	_, err := tx.Exec(`INSERT INTO assistant_checkpoints(task_id,data,resume) VALUES(?,'{"journal_started":true}',0)
		ON CONFLICT(task_id) DO UPDATE SET data=json_set(data,'$.journal_started',json('true'))`, id)
	return err
}

func (s *Store) BeginAssistantAction(id, runID, fingerprint, name string) error {
	return s.beginAssistantAction(id, runID, fingerprint, name, false)
}

// BeginMCPAction records the outcome of a new invocation even when the same
// MCP tool and arguments were used successfully earlier in this run.
func (s *Store) BeginMCPAction(id, runID, fingerprint, name string) error {
	return s.beginAssistantAction(id, runID, fingerprint, name, true)
}

func (s *Store) beginAssistantAction(id, runID, fingerprint, name string, replace bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var active bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks WHERE id=? AND run_id=? AND state='running')`, id, runID).Scan(&active); err != nil {
		return err
	}
	if !active {
		return ErrConflict
	}
	checkpoint, resume, err := loadAssistantCheckpoint(tx, id)
	if err != nil {
		return err
	}
	if checkpoint.Receipts == nil {
		checkpoint.Receipts = make(map[string]AssistantActionReceipt)
	}
	if previous, ok := checkpoint.Receipts[fingerprint]; replace || !ok || !previous.Completed {
		checkpoint.Receipts[fingerprint] = AssistantActionReceipt{Tool: name}
	}
	if err := saveAssistantCheckpoint(tx, id, checkpoint, resume); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) CompleteAssistantAction(id, runID, fingerprint string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var current bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks WHERE id=? AND run_id=?)`, id, runID).Scan(&current); err != nil || !current {
		return err
	}
	checkpoint, resume, err := loadAssistantCheckpoint(tx, id)
	if err != nil {
		return err
	}
	receipt, ok := checkpoint.Receipts[fingerprint]
	if !ok {
		return nil
	}
	receipt.Completed = true
	checkpoint.Receipts[fingerprint] = receipt
	if err := saveAssistantCheckpoint(tx, id, checkpoint, resume); err != nil {
		return err
	}
	return tx.Commit()
}
