// Package teststore provides database fixtures for tests outside the store package.
package teststore

import "botora/internal/store"

func OpenWithBot(dir string) (*store.Store, error) {
	db, err := store.Open(dir)
	if err != nil {
		return nil, err
	}
	if _, err := db.CreateBot("test-initial-bot", "通用助手", ""); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}
