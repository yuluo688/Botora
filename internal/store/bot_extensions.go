package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
)

var ErrExtensionIDInUse = errors.New("扩展 ID 已被其他 Bot 绑定，请换一个 ID")

func (s *Store) SaveAppSettingsWithBotMCP(ctx context.Context, task Task, id, sealed string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := appendTaskBotExtension(ctx, tx, task, "mcp_servers", id, true); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO settings VALUES('application_v1',?)`, sealed); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) BindTaskBotSkill(ctx context.Context, task Task, id string, created bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := appendTaskBotExtension(ctx, tx, task, "skills", id, created); err != nil {
		return err
	}
	return tx.Commit()
}

func appendTaskBotExtension(ctx context.Context, tx *sql.Tx, task Task, column, id string, created bool) error {
	var raw string
	err := tx.QueryRowContext(ctx, `SELECT `+column+` FROM bots WHERE id=? AND archived=0 AND EXISTS (
		SELECT 1 FROM tasks WHERE id=? AND bot_id=bots.id AND version=? AND state='running'
	)`, task.BotID, task.ID, task.Version).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	if created {
		// Old bindings can outlive a removed extension. A fresh definition must
		// never activate an old binding on a different Bot.
		var inUse bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bots,
			json_each(CASE WHEN json_valid(bots.`+column+`) THEN bots.`+column+` ELSE '[]' END) AS binding
			WHERE bots.id<>? AND binding.value=?)`, task.BotID, id).Scan(&inUse)
		if err != nil {
			return err
		}
		if inUse {
			return ErrExtensionIDInUse
		}
	}
	ids := parseStringList(raw)
	if slices.Contains(ids, id) {
		return nil
	}
	if len(ids) >= 64 {
		return errors.New("此 Bot 的同类扩展已达 64 个，请先移除一个再安装")
	}
	_, err = tx.ExecContext(ctx, `UPDATE bots SET `+column+`=? WHERE id=?`, encodeStringList(append(ids, id)), task.BotID)
	return err
}
