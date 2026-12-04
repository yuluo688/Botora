package store

func (s *Store) AppSettings() (string, error) {
	var sealed string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key='application_v1'`).Scan(&sealed)
	return sealed, err
}

func (s *Store) SaveAppSettings(sealed string) error {
	_, err := s.db.Exec(`INSERT OR REPLACE INTO settings VALUES('application_v1',?)`, sealed)
	return err
}

func (s *Store) ChatGPTOAuthVault() (string, error) {
	var sealed string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key='chatgpt_oauth_v1'`).Scan(&sealed)
	return sealed, err
}

func (s *Store) SaveChatGPTOAuthVault(sealed string) error {
	_, err := s.db.Exec(`INSERT OR REPLACE INTO settings VALUES('chatgpt_oauth_v1',?)`, sealed)
	return err
}

func (s *Store) UILocale() (string, error) {
	var raw string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key='ui_locale_v1'`).Scan(&raw)
	return raw, err
}

func (s *Store) SaveUILocale(pref string) error {
	_, err := s.db.Exec(`INSERT OR REPLACE INTO settings VALUES('ui_locale_v1',?)`, pref)
	return err
}
