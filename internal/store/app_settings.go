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
