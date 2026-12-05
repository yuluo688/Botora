package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"

	"botora/internal/botid"
)

func (s *Store) BotExists(id string) error {
	var n int
	return s.readDB().QueryRow(`SELECT 1 FROM bots WHERE id=? AND archived=0`, id).Scan(&n)
}

type BotCreation struct {
	Key, Name, RequestedRole, Role, Welcome string
	Config                                  BotConfigUpdate
	Owner                                   string
}

func (s *Store) FindBotRequest(req BotCreation) (Bot, bool, error) {
	return findBotRequest(s.db, req)
}

func findBotRequest(q botQuery, req BotCreation) (Bot, bool, error) {
	var id, name, role, appearance string
	err := q.QueryRow(`SELECT bot_id,name,role,appearance FROM bot_requests WHERE request_id=?`, req.Key).
		Scan(&id, &name, &role, &appearance)
	if errors.Is(err, sql.ErrNoRows) {
		return Bot{}, false, nil
	}
	if err != nil {
		return Bot{}, false, err
	}
	bot, err := queryBot(q, id)
	if err != nil {
		return Bot{}, false, err
	}
	if name != req.Name || role != req.RequestedRole || bot.Archived ||
		req.Config.Appearance != nil && !req.Config.Appearance.Normalized().Equal(parseAppearance(appearance)) {
		return Bot{}, false, ErrConflict
	}
	return bot, true, nil
}

func (s *Store) CreateBot(key, name, role string, appearances ...BotAppearance) (Bot, error) {
	appearance := DefaultBotAppearance()
	if len(appearances) > 0 {
		appearance = appearances[0].Normalized()
	}
	bot, _, err := s.CreateBotWithRequest(BotCreation{
		Key: key, Name: name, RequestedRole: role, Role: role,
		Config: BotConfigUpdate{Appearance: &appearance},
	})
	return bot, err
}

func (s *Store) CreateBotWithRequest(req BotCreation) (Bot, bool, error) {
	if err := validateBotConfig(req.Config); err != nil {
		return Bot{}, false, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Bot{}, false, err
	}
	defer tx.Rollback()
	if bot, exists, err := findBotRequest(tx, req); exists || err != nil {
		return bot, false, err
	}
	var last int
	if err = tx.QueryRow(`SELECT COALESCE(MAX(CAST(substr(id,2) AS INTEGER)),0) FROM bots`).Scan(&last); err != nil {
		return Bot{}, false, err
	}
	appearance := RandomBotAppearance()
	if req.Config.Appearance != nil {
		appearance = req.Config.Appearance.Normalized()
	}
	encoded := appearanceJSON(appearance)
	botID := botid.Of(last + 1)
	if appearance.ImageID != "" {
		owner := req.Owner
		if owner == "" {
			owner = req.Config.Owner
		}
		if _, err = syncAvatarImageTx(tx, owner, "avatar:bot:"+botID, "", appearance.ImageID); err != nil {
			return Bot{}, false, err
		}
	}
	root, err := openBotRoot(s.dir, botID)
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
	work := filepath.Join(s.dir, "bots", botID, "workspace")
	if _, err = tx.Exec(`INSERT INTO bots(id,name,role,workspace,appearance) VALUES(?,?,?,?,?)`, botID, req.Name, req.Role, work, encoded); err != nil {
		return Bot{}, false, err
	}
	req.Config.Appearance = nil // written with the new Bot above
	if err = applyBotConfig(tx, botID, req.Config); err != nil {
		return Bot{}, false, err
	}
	convID := ID()
	if _, err = tx.Exec(`INSERT INTO conversations(id,bot_id) VALUES(?,?)`, convID, botID); err != nil {
		return Bot{}, false, err
	}
	if _, err = tx.Exec(`INSERT INTO bot_requests(bot_id,request_id,name,role,appearance) VALUES(?,?,?,?,?)`, botID, req.Key, req.Name, req.RequestedRole, encoded); err != nil {
		return Bot{}, false, err
	}
	if err = saveBotWelcome(tx, botID, convID, req.Welcome); err != nil {
		return Bot{}, false, err
	}
	bot, err := queryBot(tx, botID)
	if err != nil {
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
