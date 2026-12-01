package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
)

// Test-only schema and transaction: not a production API or migration. A real
// implementation must also coordinate the live browser/action gate.
type experimentPayload struct {
	Original string   `json:"original"`
	Notes    []string `json:"notes"`
	Followup string   `json:"followup"`
}

func experimentPrepareContinuation(db *Store, bot, parentID string, version int, key, followup string, budget int, failAt string) (Task, error) {
	if key == "" || strings.HasPrefix(key, "internal:") || strings.TrimSpace(followup) == "" || budget <= 0 {
		return Task{}, ErrConflict
	}
	tx, err := db.db.Begin()
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	var linkedID, linkedKey, payload string
	err = tx.QueryRow(`SELECT child, request_key, payload FROM experiment_continuations WHERE parent=?`, parentID).Scan(&linkedID, &linkedKey, &payload)
	if err == nil {
		var prior experimentPayload
		if json.Unmarshal([]byte(payload), &prior) != nil || linkedKey != key || prior.Followup != followup || len(payload) > budget {
			return Task{}, ErrConflict
		}
		child, e := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=?`, linkedID))
		if e != nil || child.BotID != bot {
			return Task{}, ErrConflict
		}
		return child, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Task{}, err
	}
	parent, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=?`, parentID))
	if err != nil {
		return Task{}, err
	}
	if parent.BotID != bot || parent.Kind != KindChat || parent.Version != version || parent.State != "manual" {
		return Task{}, ErrConflict
	}
	rows, err := tx.Query(`SELECT t.goal FROM chat_interjections i JOIN tasks t ON t.id=i.task_id WHERE i.parent_task_id=? ORDER BY t.created_at,t.rowid`, parentID)
	if err != nil {
		return Task{}, err
	}
	notes := []string{}
	for rows.Next() {
		var note string
		if err := rows.Scan(&note); err != nil {
			rows.Close()
			return Task{}, err
		}
		notes = append(notes, note)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return Task{}, err
	}
	if err := rows.Close(); err != nil {
		return Task{}, err
	}
	encoded, err := json.Marshal(experimentPayload{Original: parent.Goal, Notes: notes, Followup: followup})
	if err != nil {
		return Task{}, err
	}
	if len(encoded) > budget {
		return Task{}, ErrConflict
	}
	parent, err = transition(tx, parent, "cancelled", "用户停止旧任务；未完成")
	if err != nil {
		return Task{}, err
	}
	if failAt == "after-stop" {
		return Task{}, errors.New("injected failure after stop")
	}
	// Prefix isolates this internal request key from ordinary user messages.
	child, err := db.submitTx(tx, "internal:experiment-continuation:"+key, newChatTask(bot, followup, ""))
	if err != nil {
		return Task{}, err
	}
	if failAt == "after-child" {
		return Task{}, errors.New("injected failure after child")
	}
	if _, err := tx.Exec(`INSERT INTO experiment_continuations(parent,child,request_key,payload) VALUES(?,?,?,?)`, parent.ID, child.ID, key, string(encoded)); err != nil {
		return Task{}, err
	}
	if failAt == "after-link" {
		return Task{}, errors.New("injected failure after link")
	}
	return child, tx.Commit()
}

func TestExperimentalAtomicContinuation(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	addSampleBots(t, db)
	_, err = db.db.Exec(`CREATE TABLE experiment_continuations(parent TEXT PRIMARY KEY REFERENCES tasks(id), child TEXT NOT NULL UNIQUE REFERENCES tasks(id), request_key TEXT NOT NULL UNIQUE, payload TEXT NOT NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := db.SubmitChat("b1", "exp-parent", "不要自行点击；登录和验证由我处理", "")
	if err != nil {
		t.Fatal(err)
	}
	parent, err = db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	note, _, err := db.SubmitInterjection("b1", "exp-note", "不要提交表单", parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.CompleteChat(note.ID, note.Version, "收到"); err != nil {
		t.Fatal(err)
	}
	parent, err = db.Transition(parent.ID, parent.Version, "manual", "人工控制")
	if err != nil {
		t.Fatal(err)
	}
	assertUnchanged := func() {
		t.Helper()
		current, e := db.Task(parent.ID)
		if e != nil || current.State != "manual" || current.Version != parent.Version {
			t.Fatalf("parent changed: %+v %v", current, e)
		}
		var links, children int
		if e = db.db.QueryRow(`SELECT count(*) FROM experiment_continuations`).Scan(&links); e != nil {
			t.Fatal(e)
		}
		if e = db.db.QueryRow(`SELECT count(*) FROM tasks WHERE client_request_id LIKE 'internal:experiment-continuation:%'`).Scan(&children); e != nil {
			t.Fatal(e)
		}
		if links != 0 || children != 0 {
			t.Fatalf("partial transaction: links=%d children=%d", links, children)
		}
	}
	for _, point := range []string{"after-stop", "after-child", "after-link"} {
		if _, err := experimentPrepareContinuation(db, "b1", parent.ID, parent.Version, "retry", "继续观察", 4096, point); err == nil {
			t.Fatalf("injected %s did not fail", point)
		}
		assertUnchanged()
	}
	for _, tc := range []struct {
		bot             string
		version, budget int
	}{{"b2", parent.Version, 4096}, {"b1", parent.Version - 1, 4096}, {"b1", parent.Version, 1}} {
		if _, err := experimentPrepareContinuation(db, tc.bot, parent.ID, tc.version, "retry", "继续观察", tc.budget, ""); err == nil {
			t.Fatal("invalid request accepted", tc)
		}
		assertUnchanged()
	}
	const n = 8
	var wg sync.WaitGroup
	ids := make(chan string, n)
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			child, e := experimentPrepareContinuation(db, "b1", parent.ID, parent.Version, "retry", "继续观察", 4096, "")
			if e != nil {
				errs <- e
				return
			}
			ids <- child.ID
		}()
	}
	wg.Wait()
	close(ids)
	close(errs)
	for e := range errs {
		t.Error(e)
	}
	var id string
	count := 0
	for got := range ids {
		if id == "" {
			id = got
		}
		if got != id {
			t.Fatalf("different child ids: %s %s", id, got)
		}
		count++
	}
	if count != n {
		t.Fatalf("only %d successful retries", count)
	}
	if _, err := experimentPrepareContinuation(db, "b1", parent.ID, parent.Version, "other", "继续观察", 4096, ""); !errors.Is(err, ErrConflict) {
		t.Fatal("different retry key accepted", err)
	}
	if _, err := experimentPrepareContinuation(db, "b1", parent.ID, parent.Version, "retry", "修改目标", 4096, ""); !errors.Is(err, ErrConflict) {
		t.Fatal("changed retry accepted", err)
	}
	if _, err := experimentPrepareContinuation(db, "b2", parent.ID, parent.Version, "retry", "继续观察", 4096, ""); !errors.Is(err, ErrConflict) {
		t.Fatal("cross-Bot retry accepted", err)
	}
	if _, err := experimentPrepareContinuation(db, "b1", parent.ID, parent.Version, "retry", "继续观察", 1, ""); !errors.Is(err, ErrConflict) {
		t.Fatal("oversize retry accepted", err)
	}
	var raw string
	if err := db.db.QueryRow(`SELECT payload FROM experiment_continuations WHERE parent=? AND child=?`, parent.ID, id).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var got experimentPayload
	if err := json.Unmarshal([]byte(raw), &got); err != nil || got.Original != parent.Goal || len(got.Notes) != 1 || got.Notes[0] != "不要提交表单" || got.Followup != "继续观察" {
		t.Fatalf("bad snapshot: %+v %v", got, err)
	}
	current, err := db.Task(parent.ID)
	if err != nil || current.State != "cancelled" {
		t.Fatal(current, err)
	}
	var links, children int
	if err = db.db.QueryRow(`SELECT count(*) FROM experiment_continuations`).Scan(&links); err != nil {
		t.Fatal(err)
	}
	if err = db.db.QueryRow(`SELECT count(*) FROM tasks WHERE client_request_id LIKE 'internal:experiment-continuation:%'`).Scan(&children); err != nil {
		t.Fatal(err)
	}
	if links != 1 || children != 1 {
		t.Fatal(fmt.Sprintf("links=%d children=%d", links, children))
	}
	t.Log("test-only transaction: injected failures rolled back; cross-Bot/stale/oversize rejected; 8 concurrent retries returned one child with full stored snapshot")
}
