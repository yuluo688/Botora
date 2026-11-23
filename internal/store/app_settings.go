package store

func (s *Store) AppSettings() (string, error) {
	var sealed string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key='application_v1'`).Scan(&sealed)
	return sealed, err
}

func (s *Store) SaveAppSettings(sealed string, revokeX bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`INSERT OR REPLACE INTO settings VALUES('application_v1',?)`, sealed); err != nil {
		return err
	}
	if revokeX {
		if err = revokePublicationApprovals(tx, "X 连接设置已更改，请重新审核"); err != nil {
			return err
		}
	}
	return tx.Commit()
}
