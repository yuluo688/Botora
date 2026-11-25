package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"

	"bothub/internal/botid"
)

var ErrBotLimit = errors.New("此实例已达到 Bot 数量上限")

func (s *Store) BotExists(id string) error {
	var n int
	return s.db.QueryRow(`SELECT 1 FROM bots WHERE id=? AND archived=0`, id).Scan(&n)
}

func (s *Store) CreateBot(key, name, role string, appearances ...BotAppearance) (Bot, error) {
	appearance := DefaultBotAppearance()
	if len(appearances) > 0 {
		appearance = appearances[0].Normalized()
	}
	encoded := appearanceJSON(appearance)
	tx, err := s.db.Begin()
	if err != nil {
		return Bot{}, err
	}
	defer tx.Rollback()
	var bot Bot
	var savedName, savedRole, savedAppearance, actualAppearance string
	err = tx.QueryRow(`SELECT b.id,b.name,b.role,r.name,r.role,r.appearance,b.appearance,b.model_provider_id,b.model_id,b.host_control,b.pinned,b.archived FROM bot_requests r JOIN bots b ON b.id=r.bot_id WHERE r.request_id=?`, key).Scan(&bot.ID, &bot.Name, &bot.Role, &savedName, &savedRole, &savedAppearance, &actualAppearance, &bot.ModelProviderID, &bot.ModelID, &bot.HostControl, &bot.Pinned, &bot.Archived)
	if err == nil {
		if savedName != name || savedRole != role || !sameAppearance(parseAppearance(savedAppearance), appearance) || bot.Archived {
			return Bot{}, ErrConflict
		}
		bot.Appearance = parseAppearance(actualAppearance)
		bot.HostControl = NormalizeHostControl(bot.HostControl)
		return bot, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Bot{}, err
	}
	var last int
	if err = tx.QueryRow(`SELECT COALESCE(MAX(CAST(substr(id,2) AS INTEGER)),0) FROM bots`).Scan(&last); err != nil {
		return Bot{}, err
	}
	bot = Bot{ID: botid.Of(last + 1), Name: name, Role: role, Appearance: appearance, HostControl: HostControlStandard}
	root, err := openBotRoot(s.dir, bot.ID)
	if err != nil {
		return Bot{}, err
	}
	defer root.Close()
	if err = root.MkdirAll("workspace", 0700); err != nil {
		return Bot{}, err
	}
	if info, err := root.Lstat("workspace"); err != nil || !info.IsDir() {
		return Bot{}, errors.New("工作区必须为实际目录")
	}
	work := filepath.Join(s.dir, "bots", bot.ID, "workspace")
	if _, err = tx.Exec(`INSERT INTO bots(id,name,role,workspace,appearance) VALUES(?,?,?,?,?)`, bot.ID, name, role, work, encoded); err != nil {
		return Bot{}, err
	}
	if _, err = tx.Exec(`INSERT INTO conversations(id,bot_id) VALUES(?,?)`, ID(), bot.ID); err != nil {
		return Bot{}, err
	}
	if _, err = tx.Exec(`INSERT INTO bot_requests(bot_id,request_id,name,role,appearance) VALUES(?,?,?,?,?)`, bot.ID, key, name, role, encoded); err != nil {
		return Bot{}, err
	}
	return bot, tx.Commit()
}

func openBotRoot(dir, id string) (*os.Root, error) {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	for _, part := range []string{"bots", filepath.Join("bots", id)} {
		if err = r.Mkdir(part, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		if info, err := r.Lstat(part); err != nil || !info.IsDir() {
			return nil, errors.New("Bot 数据必须位于实际目录")
		}
	}
	return r.OpenRoot(filepath.Join("bots", id))
}
