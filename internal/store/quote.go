package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"
)

const (
	messageQuoteEvent    = "message_quote"
	maxMessageQuoteRunes = 8000
	maxQuoteSenderRunes  = 80
)

// MessageQuote represents the structured metadata of a quoted message attached
// to a user chat turn or group message.
type MessageQuote struct {
	Text       string `json:"text"`
	Role       string `json:"role,omitempty"`
	SenderName string `json:"sender_name,omitempty"`
	TaskID     string `json:"task_id,omitempty"`
	MessageID  int64  `json:"message_id,omitempty"`
}

// InterjectionItem describes an interjection prompt and its optional quote.
type InterjectionItem struct {
	Prompt string
	Quote  *MessageQuote
}

var ErrInvalidQuote = errors.New("引用消息格式无效")

// NormalizeMessageQuote validates and normalizes optional quote metadata.
func NormalizeMessageQuote(raw *MessageQuote) (*MessageQuote, error) {
	if raw == nil {
		return nil, nil
	}
	text := strings.TrimSpace(raw.Text)
	if text == "" || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return nil, ErrInvalidQuote
	}
	text = clipQuoteRunes(text, maxMessageQuoteRunes)

	role := strings.TrimSpace(raw.Role)
	switch role {
	case "", "user", "assistant", "bot":
	default:
		return nil, ErrInvalidQuote
	}

	sender := strings.TrimSpace(raw.SenderName)
	if sender != "" {
		if !utf8.ValidString(sender) || strings.ContainsAny(sender, "\r\n\x00") || utf8.RuneCountInString(sender) > maxQuoteSenderRunes {
			return nil, ErrInvalidQuote
		}
	}

	taskID := strings.TrimSpace(raw.TaskID)
	if taskID != "" {
		if !utf8.ValidString(taskID) || strings.ContainsAny(taskID, "\r\n\x00") || len(taskID) > 64 {
			return nil, ErrInvalidQuote
		}
	}

	if raw.MessageID < 0 {
		return nil, ErrInvalidQuote
	}

	return &MessageQuote{
		Text:       text,
		Role:       role,
		SenderName: sender,
		TaskID:     taskID,
		MessageID:  raw.MessageID,
	}, nil
}

func optionalMessageQuote(quotes []*MessageQuote) (*MessageQuote, error) {
	if len(quotes) == 0 || quotes[0] == nil {
		return nil, nil
	}
	return NormalizeMessageQuote(quotes[0])
}

func clipQuoteRunes(text string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(text) <= maxRunes {
		return text
	}
	runes := []rune(text)
	return string(runes[:maxRunes]) + "…"
}

func parseMessageQuote(raw string) *MessageQuote {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var q MessageQuote
	if err := json.Unmarshal([]byte(raw), &q); err != nil {
		return nil
	}
	normalized, err := NormalizeMessageQuote(&q)
	if err != nil {
		return nil
	}
	return normalized
}

func messageQuotesEqual(a, b *MessageQuote) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Text == b.Text &&
		a.Role == b.Role &&
		a.SenderName == b.SenderName &&
		a.TaskID == b.TaskID &&
		a.MessageID == b.MessageID
}

func saveMessageQuoteTx(tx *sql.Tx, taskID string, quote *MessageQuote) error {
	if quote == nil {
		return nil
	}
	encoded, err := json.Marshal(quote)
	if err != nil {
		return err
	}
	return event(tx, taskID, messageQuoteEvent, string(encoded))
}

func taskMessageQuoteTx(tx *sql.Tx, taskID string) (*MessageQuote, error) {
	var raw string
	err := tx.QueryRow(`SELECT COALESCE((SELECT message FROM task_events WHERE task_id=? AND type=? ORDER BY id DESC LIMIT 1),'')`, taskID, messageQuoteEvent).Scan(&raw)
	if err != nil {
		return nil, err
	}
	return parseMessageQuote(raw), nil
}

// TaskMessageQuote loads the quote attached to a task's user message, if any.
func (s *Store) TaskMessageQuote(taskID string) (*MessageQuote, error) {
	var raw string
	err := s.db.QueryRow(`SELECT COALESCE((SELECT message FROM task_events WHERE task_id=? AND type=? ORDER BY id DESC LIMIT 1),'')`, taskID, messageQuoteEvent).Scan(&raw)
	if err != nil {
		return nil, err
	}
	return parseMessageQuote(raw), nil
}

func groupMessageQuoteTx(tx *sql.Tx, msgID int64) (*MessageQuote, error) {
	var raw string
	err := tx.QueryRow(`SELECT COALESCE((
		SELECT e.message
		FROM group_runs r
		JOIN group_task_links l ON l.group_run_id = r.id
		JOIN task_events e ON e.task_id = l.task_id
		WHERE r.trigger_message_id = ? AND e.type = ?
		ORDER BY e.id DESC LIMIT 1
	),'')`, msgID, messageQuoteEvent).Scan(&raw)
	if err != nil {
		return nil, err
	}
	return parseMessageQuote(raw), nil
}

func (s *Store) groupMessageQuotesBatch(msgIDs []int64) (map[int64]*MessageQuote, error) {
	placeholders, inArgs := inPlaceholders(msgIDs)
	if placeholders == "" {
		return nil, nil
	}
	args := append(inArgs, messageQuoteEvent)
	rows, err := s.db.Query(`SELECT r.trigger_message_id, e.message
		FROM group_runs r
		JOIN group_task_links l ON l.group_run_id = r.id
		JOIN task_events e ON e.task_id = l.task_id
		WHERE r.trigger_message_id IN (`+placeholders+`) AND e.type = ?
		ORDER BY e.id ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]*MessageQuote)
	for rows.Next() {
		var msgID int64
		var raw string
		if err := rows.Scan(&msgID, &raw); err != nil {
			return nil, err
		}
		if parsed := parseMessageQuote(raw); parsed != nil {
			out[msgID] = parsed
		}
	}
	return out, rows.Err()
}
