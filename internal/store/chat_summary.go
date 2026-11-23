package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"unicode/utf8"
)

type ChatSummary struct {
	Through int64
	Text    string
}

func (s *Store) ChatSummaryBatch(t Task, before int64, budget int) (ChatSummary, []ChatTurn, bool, error) {
	thread, current, _, err := s.chatPosition(t)
	if err != nil || before <= 0 || before > current {
		return ChatSummary{}, nil, false, errors.Join(ErrConflict, err)
	}
	var prior ChatSummary
	err = s.db.QueryRow(`SELECT through_id,body FROM conversation_summaries WHERE conversation_id=? AND through_id<? ORDER BY through_id DESC LIMIT 1`, thread, before).Scan(&prior.Through, &prior.Text)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return prior, nil, false, err
	}
	turns, more, err := s.chatTurns(thread, before, -1, max(1, budget), "", prior.Through, false)
	return prior, turns, more != 0, err
}

func (s *Store) SaveChatSummary(ctx context.Context, t Task, prior, next ChatSummary) error {
	if next.Through <= prior.Through || len(next.Text) > 8192 || strings.TrimSpace(next.Text) == "" || !utf8.ValidString(next.Text) || strings.ContainsRune(next.Text, 0) {
		return ErrConflict
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO conversation_summaries(conversation_id,through_id,body)
 SELECT current.conversation_id,u.id,? FROM chat_messages current JOIN tasks active ON active.id=current.task_id
 JOIN chat_messages u ON u.conversation_id=current.conversation_id AND u.id=? AND u.role='user'
 JOIN tasks t ON t.id=u.task_id LEFT JOIN chat_messages a ON a.task_id=t.id AND a.role='assistant'
 WHERE current.task_id=? AND current.role='user' AND active.bot_id=? AND active.version=? AND active.state='running' AND u.id<current.id`+chatContextEligible+`
 AND COALESCE((SELECT MAX(through_id) FROM conversation_summaries WHERE conversation_id=current.conversation_id AND through_id<=u.id),0)=?
 ON CONFLICT(conversation_id,through_id) DO NOTHING`, next.Text, next.Through, t.ID, t.BotID, t.Version, authorizedReadEvent, prior.Through)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 1 {
		return err
	}
	return ErrConflict
}
