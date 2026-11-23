package httpapi_test

import (
	"testing"

	"bothub/internal/store"
)

func addTestBots(t *testing.T, db *store.Store) {
	t.Helper()
	for _, name := range []string{"Second", "Third"} {
		if _, err := db.CreateBot(name, name, ""); err != nil {
			t.Fatal(err)
		}
	}
}
