package store

import "context"

type SealedPersonalVaultEntry struct {
	ID         string
	Revision   int
	Ciphertext []byte
}

func (s *Store) PersonalVaultEntries(ctx context.Context) ([]SealedPersonalVaultEntry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,revision,ciphertext FROM personal_vault_entries ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []SealedPersonalVaultEntry
	for rows.Next() {
		var entry SealedPersonalVaultEntry
		if err := rows.Scan(&entry.ID, &entry.Revision, &entry.Ciphertext); err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

func (s *Store) PersonalVaultEntry(ctx context.Context, id string) (SealedPersonalVaultEntry, error) {
	var entry SealedPersonalVaultEntry
	err := s.db.QueryRowContext(ctx, `SELECT id,revision,ciphertext FROM personal_vault_entries WHERE id=?`, id).
		Scan(&entry.ID, &entry.Revision, &entry.Ciphertext)
	return entry, err
}

func (s *Store) SavePersonalVaultEntry(ctx context.Context, entry SealedPersonalVaultEntry) error {
	if entry.Revision == 1 {
		_, err := s.db.ExecContext(ctx, `INSERT INTO personal_vault_entries(id,revision,ciphertext) VALUES(?,?,?)`,
			entry.ID, entry.Revision, entry.Ciphertext)
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE personal_vault_entries SET revision=?,ciphertext=? WHERE id=? AND revision=?`,
		entry.Revision, entry.Ciphertext, entry.ID, entry.Revision-1)
	if err != nil {
		return err
	}
	return vaultEntryChanged(res)
}

func (s *Store) DeletePersonalVaultEntry(ctx context.Context, id string, revision int) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM personal_vault_entries WHERE id=? AND revision=?`, id, revision)
	if err != nil {
		return err
	}
	return vaultEntryChanged(res)
}
