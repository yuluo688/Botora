package store

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const assistantNoticeEvent = "assistant_notice"

func ValidAssistantNotice(text string) bool {
	return strings.TrimSpace(text) != "" && utf8.ValidString(text) && utf8.RuneCountInString(text) <= 600 &&
		!strings.ContainsFunc(text, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' })
}

// RecordAssistantNotice stores the model's own wording, separately from machine
// state and diagnostic events. Waiting and its notice commit atomically.
func (s *Store) RecordAssistantNotice(id string, version int, text string, waiting bool) (Task, error) {
	return s.recordAssistantNotice(id, version, text, waiting, nil)
}

func (s *Store) RecordBrowserHelp(id string, version int, text string, checkpoint AssistantCheckpoint) (Task, error) {
	checkpoint.AwaitBrowser = true
	return s.recordAssistantNotice(id, version, text, true, &checkpoint)
}

func (s *Store) recordAssistantNotice(id string, version int, text string, waiting bool, checkpoint *AssistantCheckpoint) (Task, error) {
	if !ValidAssistantNotice(text) {
		return Task{}, ErrConflict
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	t, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=?`, id))
	if err != nil {
		return t, err
	}
	if t.Kind != KindChat || t.State != "running" || t.Version != version {
		return t, ErrConflict
	}
	if err := event(tx, id, assistantNoticeEvent, text); err != nil {
		return t, err
	}
	t.Notice = text
	if waiting {
		if checkpoint != nil {
			if err := saveAssistantCheckpoint(tx, id, *checkpoint, false); err != nil {
				return t, err
			}
		}
		t, err = transition(tx, t, "waiting_user", "")
		if err != nil {
			return t, err
		}
	}
	return t, s.commitEvents(tx)
}
