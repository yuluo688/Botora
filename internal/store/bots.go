package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"

	"botora/internal/botid"
)

var ErrBotLimit = errors.New("此实例已达到 Bot 数量上限")

func (s *Store) BotExists(id string) error {
	var n int
	return s.db.QueryRow(`SELECT 1 FROM bots WHERE id=? AND archived=0`, id).Scan(&n)
}

func (s *Store) FindBotRequest(key string) (Bot, string, BotAppearance, bool, error) {
	var bot Bot
	var savedName, savedRole, savedAppearance, actualAppearance string
	err := s.db.QueryRow(`SELECT b.id,b.name,b.role,r.name,r.role,r.appearance,b.appearance,b.model_provider_id,b.model_id,b.host_control,b.pinned,b.archived FROM bot_requests r JOIN bots b ON b.id=r.bot_id WHERE r.request_id=?`, key).
		Scan(&bot.ID, &bot.Name, &bot.Role, &savedName, &savedRole, &savedAppearance, &actualAppearance, &bot.ModelProviderID, &bot.ModelID, &bot.HostControl, &bot.Pinned, &bot.Archived)
	if errors.Is(err, sql.ErrNoRows) {
		return Bot{}, "", BotAppearance{}, false, nil
	}
	if err != nil {
		return Bot{}, "", BotAppearance{}, false, err
	}
	bot.Name = savedName
	bot.Appearance = parseAppearance(actualAppearance)
	bot.HostControl = NormalizeHostControl(bot.HostControl)
	return bot, savedRole, parseAppearance(savedAppearance), true, nil
}

func (s *Store) CreateBot(key, name, role string, appearances ...BotAppearance) (Bot, error) {
	appearance := DefaultBotAppearance()
	if len(appearances) > 0 {
		appearance = appearances[0].Normalized()
	}
	bot, _, err := s.CreateBotWithRequest(key, name, role, role, appearance)
	return bot, err
}

func (s *Store) CreateBotWithRequest(key, name, requestedRole, effectiveRole string, appearance BotAppearance) (Bot, bool, error) {
	appearance = appearance.Normalized()
	encoded := appearanceJSON(appearance)
	tx, err := s.db.Begin()
	if err != nil {
		return Bot{}, false, err
	}
	defer tx.Rollback()
	var bot Bot
	var savedName, savedRole, savedAppearance, actualAppearance string
	err = tx.QueryRow(`SELECT b.id,b.name,b.role,r.name,r.role,r.appearance,b.appearance,b.model_provider_id,b.model_id,b.host_control,b.pinned,b.archived FROM bot_requests r JOIN bots b ON b.id=r.bot_id WHERE r.request_id=?`, key).Scan(&bot.ID, &bot.Name, &bot.Role, &savedName, &savedRole, &savedAppearance, &actualAppearance, &bot.ModelProviderID, &bot.ModelID, &bot.HostControl, &bot.Pinned, &bot.Archived)
	if err == nil {
		if savedName != name || savedRole != requestedRole || !sameAppearance(parseAppearance(savedAppearance), appearance) || bot.Archived {
			return Bot{}, false, ErrConflict
		}
		bot.Appearance = parseAppearance(actualAppearance)
		bot.HostControl = NormalizeHostControl(bot.HostControl)
		return bot, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Bot{}, false, err
	}
	var last int
	if err = tx.QueryRow(`SELECT COALESCE(MAX(CAST(substr(id,2) AS INTEGER)),0) FROM bots`).Scan(&last); err != nil {
		return Bot{}, false, err
	}
	bot = Bot{ID: botid.Of(last + 1), Name: name, Role: effectiveRole, Appearance: appearance, HostControl: HostControlStandard}
	root, err := openBotRoot(s.dir, bot.ID)
	if err != nil {
		return Bot{}, false, err
	}
	defer root.Close()
	if err = root.MkdirAll("workspace", 0700); err != nil {
		return Bot{}, false, err
	}
	if info, err := root.Lstat("workspace"); err != nil || !info.IsDir() {
		return Bot{}, false, errors.New("工作区必须为实际目录")
	}
	work := filepath.Join(s.dir, "bots", bot.ID, "workspace")
	if _, err = tx.Exec(`INSERT INTO bots(id,name,role,workspace,appearance) VALUES(?,?,?,?,?)`, bot.ID, name, effectiveRole, work, encoded); err != nil {
		return Bot{}, false, err
	}
	if _, err = tx.Exec(`INSERT INTO conversations(id,bot_id) VALUES(?,?)`, ID(), bot.ID); err != nil {
		return Bot{}, false, err
	}
	if _, err = tx.Exec(`INSERT INTO bot_requests(bot_id,request_id,name,role,appearance) VALUES(?,?,?,?,?)`, bot.ID, key, name, requestedRole, encoded); err != nil {
		return Bot{}, false, err
	}
	if err = s.commitEvents(tx); err != nil {
		return Bot{}, false, err
	}
	return bot, true, nil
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
