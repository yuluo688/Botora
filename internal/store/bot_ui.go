package store

import (
	"database/sql"
	"encoding/json"
	"slices"
)

type BotAppearance struct {
	Color       string `json:"color"`
	Shape       string `json:"shape"`
	Style       string `json:"style"`
	Eyes        string `json:"eyes"`
	FollowState *bool  `json:"followState,omitempty"`
}

func DefaultBotAppearance() BotAppearance {
	return BotAppearance{Color: "blue", Shape: "square", Style: "volume", Eyes: "natural"}
}
func (a BotAppearance) Valid() bool {
	return slices.Contains([]string{
		"blue", "sky", "teal", "mint", "lime", "yellow", "orange", "red", "pink",
		"navy", "indigo", "purple", "lavender", "blush", "crimson", "caramel", "sand", "silver",
	}, a.Color) &&
		slices.Contains([]string{
			"square", "round", "capsule", "triangle", "hexagon", "flower",
			"droplet", "cloud", "diamond", "shield", "cat", "star",
		}, a.Shape) &&
		slices.Contains([]string{"flat", "volume"}, a.Style) &&
		slices.Contains([]string{"natural", "round", "bean", "slim", "dot", "focused", "curious", "happy", "sleepy", "surprised", "wink", "sideeye", "sparkle", "playful", "calm", "concerned"}, a.Eyes)
}
func (a BotAppearance) Normalized() BotAppearance {
	if !a.Valid() {
		return DefaultBotAppearance()
	}
	if a.FollowState != nil && *a.FollowState {
		a.FollowState = nil
	}
	return a
}
func appearanceJSON(a BotAppearance) string { b, _ := json.Marshal(a.Normalized()); return string(b) }
func parseAppearance(raw string) BotAppearance {
	var a BotAppearance
	_ = json.Unmarshal([]byte(raw), &a)
	return a.Normalized()
}
func sameAppearance(a, b BotAppearance) bool { return appearanceJSON(a) == appearanceJSON(b) }

func (s *Store) Bot(id string) (Bot, error) {
	var b Bot
	var raw string
	err := s.db.QueryRow(`SELECT id,name,role,appearance,model_provider_id,model_id,pinned,archived FROM bots WHERE id=?`, id).Scan(&b.ID, &b.Name, &b.Role, &raw, &b.ModelProviderID, &b.ModelID, &b.Pinned, &b.Archived)
	b.Appearance = parseAppearance(raw)
	return b, err
}
func (s *Store) UpdateBotModel(id, providerID, modelID string) (Bot, error) {
	res, err := s.db.Exec(`UPDATE bots SET model_provider_id=?,model_id=? WHERE id=? AND archived=0`, providerID, modelID, id)
	if err != nil {
		return Bot{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Bot{}, sql.ErrNoRows
	}
	return s.Bot(id)
}
func (s *Store) UpdateBotUI(id string, appearance *BotAppearance, pinned *bool) (Bot, error) {
	if appearance != nil {
		if !appearance.Valid() {
			return Bot{}, ErrConflict
		}
		if _, err := s.db.Exec(`UPDATE bots SET appearance=? WHERE id=? AND archived=0`, appearanceJSON(*appearance), id); err != nil {
			return Bot{}, err
		}
	}
	if pinned != nil {
		if _, err := s.db.Exec(`UPDATE bots SET pinned=? WHERE id=? AND archived=0`, *pinned, id); err != nil {
			return Bot{}, err
		}
	}
	return s.Bot(id)
}

// Preserve files and history so removing a Bot can be undone. Active work
// cannot be removed; schedules are paused in the same transaction.
func (s *Store) ArchiveBot(id string, archived bool) (Bot, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Bot{}, err
	}
	defer tx.Rollback()
	var exists int
	if err = tx.QueryRow(`SELECT 1 FROM bots WHERE id=?`, id).Scan(&exists); err != nil {
		return Bot{}, err
	}
	if archived {
		var busy bool
		if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks WHERE bot_id=? AND state IN ('queued','running','pausing','waiting_user','manual'))`, id).Scan(&busy); err != nil {
			return Bot{}, err
		}
		if busy {
			return Bot{}, ErrConflict
		}
		if _, err = tx.Exec(`UPDATE routines SET enabled=0 WHERE bot_id=?`, id); err != nil {
			return Bot{}, err
		}
	}
	if _, err = tx.Exec(`UPDATE bots SET archived=?,pinned=CASE WHEN ? THEN 0 ELSE pinned END WHERE id=?`, archived, archived, id); err != nil {
		return Bot{}, err
	}
	if err = tx.Commit(); err != nil {
		return Bot{}, err
	}
	return s.Bot(id)
}
func (s *Store) ArchivedBots() ([]Bot, error) {
	rows, err := s.db.Query(`SELECT id,name,role,appearance,model_provider_id,model_id FROM bots WHERE archived=1 ORDER BY length(id),id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Bot{}
	for rows.Next() {
		var b Bot
		var raw string
		if err = rows.Scan(&b.ID, &b.Name, &b.Role, &raw, &b.ModelProviderID, &b.ModelID); err != nil {
			return nil, err
		}
		b.Appearance = parseAppearance(raw)
		b.Archived = true
		list = append(list, b)
	}
	return list, rows.Err()
}

func (s *Store) DeleteChatMessage(bot, task, role string) error {
	if role != "user" && role != "assistant" {
		return sql.ErrNoRows
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists int
	if err = tx.QueryRow(`SELECT 1 FROM tasks WHERE id=? AND bot_id=?`, task, bot).Scan(&exists); err != nil {
		return err
	}
	var busy bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks WHERE bot_id=? AND state IN ('queued','running','pausing','waiting_user','manual'))`, bot).Scan(&busy); err != nil {
		return err
	}
	if busy {
		return ErrConflict
	}
	res, err := tx.Exec(`UPDATE chat_messages SET deleted=1 WHERE task_id=? AND role=? AND conversation_id=(SELECT id FROM conversations WHERE bot_id=?)`, task, role, bot)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	if _, err = tx.Exec(`DELETE FROM conversation_summaries WHERE conversation_id=(SELECT id FROM conversations WHERE bot_id=?)`, bot); err != nil {
		return err
	}
	return tx.Commit()
}
