package store

import (
	"encoding/json"
	"net/url"
	"strings"
)

type RestoreCandidates struct {
	Origins  []string `json:"origins"`
	Selected int      `json:"selected"`
	Omitted  int      `json:"omitted"`
}
type WorkspaceRestore struct {
	Revision string `json:"revision"`
	RestoreCandidates
}

func validRestore(c RestoreCandidates) bool {
	if len(c.Origins) > 32 || c.Selected < -1 || c.Selected >= len(c.Origins) || c.Omitted < 0 || c.Omitted > 32 {
		return false
	}
	for _, raw := range c.Origins {
		u, err := url.Parse(raw)
		if err != nil || len(raw) > 2048 || strings.ContainsAny(raw, "\r\n\t") || u.Opaque != "" || u.User != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.Path != "/" || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" {
			return false
		}
	}
	return true
}

func (s *Store) SaveWorkspaceRestore(bot string, candidates RestoreCandidates) error {
	if !validRestore(candidates) {
		return ErrConflict
	}
	data, err := json.Marshal(candidates)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO bot_workspace_restore(bot_id,revision,candidates) VALUES(?,?,?) ON CONFLICT(bot_id) DO UPDATE SET revision=excluded.revision,candidates=excluded.candidates WHERE bot_workspace_restore.candidates<>excluded.candidates`, bot, ID(), string(data))
	return err
}

func (s *Store) WorkspaceRestore(bot string) (WorkspaceRestore, error) {
	var result WorkspaceRestore
	var data string
	err := s.db.QueryRow(`SELECT revision,candidates FROM bot_workspace_restore WHERE bot_id=?`, bot).Scan(&result.Revision, &data)
	if err != nil {
		return result, err
	}
	if json.Unmarshal([]byte(data), &result.RestoreCandidates) != nil || !validRestore(result.RestoreCandidates) {
		return WorkspaceRestore{}, ErrConflict
	}
	return result, nil
}
