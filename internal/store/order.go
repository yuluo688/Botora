package store

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"botora/internal/botid"
)

const (
	botOrderKey   = "bot_order_v1"
	groupOrderKey = "group_order_v1"
)

type orderSpec struct {
	orderKey string
	table    string
	validID  func(string) bool
}

var (
	botOrderSpec   = orderSpec{orderKey: botOrderKey, table: "bots", validID: botid.Valid}
	groupOrderSpec = orderSpec{orderKey: groupOrderKey, table: "chat_groups", validID: ValidGroupID}
)

type orderEntry struct {
	id     string
	pinned bool
}

func loadOrderList(q botQuery, key string) ([]string, error) {
	var raw string
	err := q.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ids []string
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return nil, err
	}
	return ids, nil
}

func saveOrderList(tx *sql.Tx, key string, ids []string) error {
	raw, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT OR REPLACE INTO settings(key,value) VALUES(?,?)`, key, string(raw))
	return err
}

func applyCustomOrder[T any](items []T, savedOrder []string, idOf func(T) string, pinnedOf func(T) bool) {
	if len(items) < 2 {
		return
	}
	rank := make(map[string]int, len(savedOrder))
	for _, id := range savedOrder {
		if _, exists := rank[id]; !exists {
			rank[id] = len(rank)
		}
	}
	slices.SortStableFunc(items, func(a, b T) int {
		pa, pb := pinnedOf(a), pinnedOf(b)
		if pa != pb {
			if pa {
				return -1
			}
			return 1
		}
		if len(rank) == 0 {
			return 0
		}
		ra, okA := rank[idOf(a)]
		rb, okB := rank[idOf(b)]
		switch {
		case okA && okB:
			return cmp.Compare(ra, rb)
		case okA:
			return -1
		case okB:
			return 1
		default:
			return 0
		}
	})
}

func queryActiveOrderEntries(tx *sql.Tx, table string) ([]orderEntry, error) {
	rows, err := tx.Query(`SELECT id, pinned FROM ` + table + ` WHERE archived=0 ORDER BY pinned DESC, length(id), id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []orderEntry
	for rows.Next() {
		var item orderEntry
		if err := rows.Scan(&item.id, &item.pinned); err != nil {
			return nil, err
		}
		entries = append(entries, item)
	}
	return entries, rows.Err()
}

// syncPinnedPosition keeps custom order aligned when an item's pinned status is toggled explicitly.
func syncPinnedPosition(tx *sql.Tx, spec orderSpec, targetID string, nowPinned bool) error {
	entries, err := queryActiveOrderEntries(tx, spec.table)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return nil
	}
	savedOrder, err := loadOrderList(tx, spec.orderKey)
	if err != nil {
		return err
	}
	applyCustomOrder(entries, savedOrder, func(e orderEntry) string { return e.id }, func(e orderEntry) bool { return e.pinned })

	rest := make([]orderEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.id != targetID {
			rest = append(rest, entry)
		}
	}
	reordered := make([]string, 0, len(entries))
	if nowPinned {
		reordered = append(reordered, targetID)
		for _, entry := range rest {
			reordered = append(reordered, entry.id)
		}
	} else {
		inserted := false
		for _, entry := range rest {
			if !entry.pinned && !inserted {
				reordered = append(reordered, targetID)
				inserted = true
			}
			reordered = append(reordered, entry.id)
		}
		if !inserted {
			reordered = append(reordered, targetID)
		}
	}
	return saveOrderList(tx, spec.orderKey, reordered)
}

func validOrderInputs(ids []string, pinned map[string]bool, validID func(string) bool) bool {
	if len(ids) == 0 {
		return false
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !validID(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	for id := range pinned {
		if !seen[id] {
			return false
		}
	}
	return true
}

func (s *Store) reorderEntities(spec orderSpec, ids []string, pinned map[string]bool) error {
	if !validOrderInputs(ids, pinned, spec.validID) {
		return ErrConflict
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	entries, err := queryActiveOrderEntries(tx, spec.table)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		if err := saveOrderList(tx, spec.orderKey, []string{}); err != nil {
			return err
		}
		return s.commitEvents(tx)
	}

	activePinned := make(map[string]bool, len(entries))
	for _, entry := range entries {
		activePinned[entry.id] = entry.pinned
	}

	ordered := make([]string, 0, len(entries))
	included := make(map[string]bool, len(entries))
	for _, id := range ids {
		if _, ok := activePinned[id]; ok {
			ordered = append(ordered, id)
			included[id] = true
		}
	}
	if len(ordered) == 0 {
		return ErrConflict
	}
	for _, entry := range entries {
		if !included[entry.id] {
			ordered = append(ordered, entry.id)
		}
	}

	for id, wantPinned := range pinned {
		curPinned, ok := activePinned[id]
		if !ok || curPinned == wantPinned {
			continue
		}
		if _, err := tx.Exec(`UPDATE `+spec.table+` SET pinned=? WHERE id=? AND archived=0`, wantPinned, id); err != nil {
			return err
		}
		activePinned[id] = wantPinned
	}

	finalIDs := make([]string, 0, len(ordered))
	for _, id := range ordered {
		if activePinned[id] {
			finalIDs = append(finalIDs, id)
		}
	}
	for _, id := range ordered {
		if !activePinned[id] {
			finalIDs = append(finalIDs, id)
		}
	}

	if err := saveOrderList(tx, spec.orderKey, finalIDs); err != nil {
		return err
	}
	return s.commitEvents(tx)
}

// ReorderBots persists a custom display order (and optional pinned transitions) for active Bots.
func (s *Store) ReorderBots(ids []string, pinned map[string]bool) ([]Bot, error) {
	if err := s.reorderEntities(botOrderSpec, ids, pinned); err != nil {
		return nil, err
	}
	return s.Bots()
}

// ReorderGroups persists a custom display order (and optional pinned transitions) for active chat groups.
func (s *Store) ReorderGroups(ids []string, pinned map[string]bool) ([]ChatGroup, error) {
	if err := s.reorderEntities(groupOrderSpec, ids, pinned); err != nil {
		return nil, err
	}
	return s.Groups()
}
