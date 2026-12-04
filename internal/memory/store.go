package memory

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode"

	"botora/internal/bus"
)

// Embedder optionally computes float32 dense vectors when user configures an embedding backend.
// Memory retrieval still delivers full hybrid CJK+ASCII BM25/entity/decay ranking when nil.
type Embedder func(ctx context.Context, text string) ([]float32, error)

// Store implements structured, FTS5-trigram, associative, decaying long-term memory on SQLite.
type Store struct {
	db       *sql.DB
	eventBus *bus.Bus
	embedder Embedder
	nowFn    func() time.Time
}

func NewStore(db *sql.DB, eventBus *bus.Bus, embedder Embedder) (*Store, error) {
	if db == nil {
		return nil, errors.New("memory store requires SQLite db")
	}
	return &Store{
		db:       db,
		eventBus: eventBus,
		embedder: embedder,
		nowFn:    func() time.Time { return time.Now().UTC() },
	}, nil
}

// Save inserts a deduplicated structured memory, logs ADD history, and links shared entities.
func (s *Store) Save(ctx context.Context, m Memory) (Memory, error) {
	cleaned, _ := ScrubSensitiveText(m.Content)
	if strings.TrimSpace(cleaned) == "" {
		return Memory{}, errors.New("记忆内容不能为空")
	}
	m.Content = cleaned
	if m.Scope == "" {
		m.Scope = ScopeBot
	}
	if m.Kind == "" {
		m.Kind = KindFact
	}
	if m.SourceType == "" {
		m.SourceType = SourceAuto
	}
	if m.TrustLevel == "" {
		m.TrustLevel = TrustTrusted
	}
	if m.Importance <= 0 {
		m.Importance = 0.55
	}
	if m.Importance > 1 {
		m.Importance = 1
	}
	if m.Confidence <= 0 {
		m.Confidence = 0.85
	}
	if m.Confidence > 1 {
		m.Confidence = 1
	}
	if len(m.Entities) == 0 {
		m.Entities = ExtractEntities(m.Content)
	}
	if m.Summary == "" {
		m.Summary = clipRunes(m.Content, 140)
	}
	if m.Keywords == "" && len(m.Entities) > 0 {
		m.Keywords = strings.Join(m.Entities, ",")
	}
	m.ContentHash = ContentHash(m.Content)
	now := s.nowFn().Unix()

	// Exact normalized-content dedup inside the same scope.
	var existingID string
	err := s.db.QueryRowContext(ctx, `
SELECT id FROM memories
WHERE scope=? AND COALESCE(bot_id,'')=? AND COALESCE(group_id,'')=? AND content_hash=? AND archived_at=0
LIMIT 1`,
		m.Scope, m.BotID, m.GroupID, m.ContentHash).Scan(&existingID)
	if err == nil && existingID != "" {
		_, _ = s.db.ExecContext(ctx,
			`UPDATE memories SET last_accessed_at=?, updated_at=?, importance=MAX(importance, ?) WHERE id=?`,
			now, now, m.Importance, existingID)
		return s.Get(ctx, existingID)
	}

	if len(m.Embedding) == 0 && s.embedder != nil {
		if vec, err := s.embedder(ctx, m.Content); err == nil && len(vec) > 0 {
			m.Embedding = vec
		}
	}
	if m.ID == "" {
		var buf [8]byte
		_, _ = rand.Read(buf[:])
		m.ID = "mem-" + hex.EncodeToString(buf[:])
	}
	m.CreatedAt = now
	m.UpdatedAt = now
	m.LastAccessedAt = now

	entBytes, _ := json.Marshal(m.Entities)
	embBytes := encodeVector(m.Embedding)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Memory{}, err
	}
	defer tx.Rollback()

	_, err = tx.ExecContext(ctx, `
INSERT INTO memories(
 id, bot_id, group_id, scope, kind, content, summary, keywords, entities_json,
 embedding, importance, confidence, access_count, source_type, source_task_id,
 trust_level, content_hash, pinned, expires_at, archived_at, created_at, updated_at, last_accessed_at
) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		m.ID, nullIfBlank(m.BotID), nullIfBlank(m.GroupID), m.Scope, m.Kind, m.Content,
		m.Summary, m.Keywords, string(entBytes), embBytes, m.Importance, m.Confidence,
		m.AccessCount, m.SourceType, m.SourceTaskID, m.TrustLevel, m.ContentHash,
		boolToInt(m.Pinned), m.ExpiresAt, 0, m.CreatedAt, m.UpdatedAt, m.LastAccessedAt,
	)
	if err != nil {
		return Memory{}, err
	}
	_, _ = tx.ExecContext(ctx,
		`INSERT INTO memory_history(memory_id, event, old_content, new_content, actor, reason, created_at) VALUES(?,?,?,?,?,?,?)`,
		m.ID, "ADD", "", m.Content, m.SourceType, m.Kind, now)

	if err := tx.Commit(); err != nil {
		return Memory{}, err
	}

	// Best-effort entity graph linking across recent peers inside scope.
	s.autoLinkEntities(ctx, m, now)
	s.publishMemoryEvent(m, "ADD")
	return m, nil
}

func (s *Store) UpdateContent(ctx context.Context, id, newContent, kind, actor, reason string) (Memory, error) {
	cleaned, _ := ScrubSensitiveText(newContent)
	if strings.TrimSpace(cleaned) == "" {
		return Memory{}, errors.New("更新后的记忆内容不能为空")
	}
	cur, err := s.Get(ctx, id)
	if err != nil {
		return Memory{}, err
	}
	if kind == "" {
		kind = cur.Kind
	}
	now := s.nowFn().Unix()
	ents := ExtractEntities(cleaned)
	entBytes, _ := json.Marshal(ents)
	keywords := cur.Keywords
	if len(ents) > 0 {
		keywords = strings.Join(ents, ",")
	}
	var embBytes []byte
	if s.embedder != nil {
		if vec, err := s.embedder(ctx, cleaned); err == nil && len(vec) > 0 {
			embBytes = encodeVector(vec)
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Memory{}, err
	}
	defer tx.Rollback()

	_, err = tx.ExecContext(ctx, `
UPDATE memories SET
 content=?, kind=?, summary=?, keywords=?, entities_json=?,
 content_hash=?, embedding=COALESCE(?, embedding), updated_at=?, last_accessed_at=?
WHERE id=?`,
		cleaned, kind, clipRunes(cleaned, 140), keywords, string(entBytes),
		ContentHash(cleaned), embBytes, now, now, id)
	if err != nil {
		return Memory{}, err
	}
	if actor == "" {
		actor = "system"
	}
	_, _ = tx.ExecContext(ctx,
		`INSERT INTO memory_history(memory_id, event, old_content, new_content, actor, reason, created_at) VALUES(?,?,?,?,?,?,?)`,
		id, "UPDATE", cur.Content, cleaned, actor, reason, now)
	if err := tx.Commit(); err != nil {
		return Memory{}, err
	}

	updated, err := s.Get(ctx, id)
	if err == nil {
		s.publishMemoryEvent(updated, "UPDATE")
	}
	return updated, err
}

func (s *Store) SetPinned(ctx context.Context, id string, pinned bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE memories SET pinned=?, updated_at=? WHERE id=?`,
		boolToInt(pinned), s.nowFn().Unix(), id)
	return err
}

func (s *Store) Archive(ctx context.Context, id, actor, reason string) error {
	cur, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	now := s.nowFn().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE memories SET archived_at=?, updated_at=? WHERE id=?`, now, now, id); err != nil {
		return err
	}
	if actor == "" {
		actor = "system"
	}
	_, _ = tx.ExecContext(ctx,
		`INSERT INTO memory_history(memory_id, event, old_content, new_content, actor, reason, created_at) VALUES(?,?,?,?,?,?,?)`,
		id, "ARCHIVE", cur.Content, "", actor, reason, now)
	return tx.Commit()
}

func (s *Store) Restore(ctx context.Context, id, actor string) error {
	cur, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	now := s.nowFn().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE memories SET archived_at=0, updated_at=?, last_accessed_at=? WHERE id=?`, now, now, id); err != nil {
		return err
	}
	if actor == "" {
		actor = "system"
	}
	_, _ = tx.ExecContext(ctx,
		`INSERT INTO memory_history(memory_id, event, old_content, new_content, actor, reason, created_at) VALUES(?,?,?,?,?,?,?)`,
		id, "RESTORE", "", cur.Content, actor, "恢复归档记忆", now)
	return tx.Commit()
}

func (s *Store) Delete(ctx context.Context, id, actor, reason string) error {
	cur, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	now := s.nowFn().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM memories WHERE id=?`, id); err != nil {
		return err
	}
	if actor == "" {
		actor = "system"
	}
	_, _ = tx.ExecContext(ctx,
		`INSERT INTO memory_history(memory_id, event, old_content, new_content, actor, reason, created_at) VALUES(?,?,?,?,?,?,?)`,
		id, "DELETE", cur.Content, "", actor, reason, now)
	return tx.Commit()
}

func (s *Store) Get(ctx context.Context, id string) (Memory, error) {
	row := s.db.QueryRowContext(ctx, selectMemoryColumns+` WHERE id=?`, id)
	return scanMemoryRow(row)
}

func (s *Store) List(ctx context.Context, q SearchQuery) ([]Memory, error) {
	limit := q.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	where, args := buildScopeFilter(q, s.nowFn().Unix())
	rows, err := s.db.QueryContext(ctx, selectMemoryColumns+` WHERE `+where+` ORDER BY pinned DESC, updated_at DESC, id ASC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMemoryRows(rows)
}

func (s *Store) History(ctx context.Context, memoryID string, limit int) ([]HistoryEntry, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id, memory_id, event, old_content, new_content, actor, reason, created_at
FROM memory_history WHERE memory_id=? ORDER BY id DESC LIMIT ?`, memoryID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HistoryEntry
	for rows.Next() {
		var h HistoryEntry
		if err := rows.Scan(&h.ID, &h.MemoryID, &h.Event, &h.OldContent, &h.NewContent, &h.Actor, &h.Reason, &h.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *Store) AddLink(ctx context.Context, srcID, dstID, relation string, weight float64) error {
	if srcID == "" || dstID == "" || srcID == dstID {
		return nil
	}
	if relation == "" {
		relation = "related"
	}
	if weight <= 0 {
		weight = 1.0
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO memory_links(src_id, dst_id, relation, weight, created_at) VALUES(?,?,?,?,?)
ON CONFLICT(src_id, dst_id, relation) DO UPDATE SET weight=MAX(weight, excluded.weight)`,
		srcID, dstID, relation, weight, s.nowFn().Unix())
	return err
}

// Search performs hybrid FTS5 trigram BM25 + optional dense cosine + entity/link boost + recency decay ranking.
func (s *Store) Search(ctx context.Context, q SearchQuery) ([]Memory, error) {
	limit := q.Limit
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	now := s.nowFn().Unix()
	queryText := strings.TrimSpace(q.Query)
	if queryText == "" {
		return s.List(ctx, q)
	}

	where, args := buildScopeFilter(q, now)

	// Step 1: Candidate fetch with BM25 (FTS5 trigram for terms >= 3 runes) + substring LIKE fallback.
	type cand struct {
		mem      Memory
		bm25Norm float64
	}
	cands := make(map[string]*cand)

	trigramTerms := extractSearchSubstrings(queryText)
	if len(trigramTerms) > 0 {
		var ftsParts []string
		for _, term := range trigramTerms {
			ftsParts = append(ftsParts, `"`+strings.ReplaceAll(term, `"`, `""`)+`"`)
		}
		ftsMatch := strings.Join(ftsParts, " OR ")
		ftsArgs := append([]any{ftsMatch}, args...)
		ftsArgs = append(ftsArgs, limit*6)
		rows, err := s.db.QueryContext(ctx, `
SELECT m.id, COALESCE(m.bot_id,''), COALESCE(m.group_id,''), m.scope, m.kind,
 m.content, m.summary, m.keywords, m.entities_json, m.embedding,
 m.importance, m.confidence, m.access_count, m.source_type, m.source_task_id,
 m.trust_level, m.content_hash, m.pinned, m.expires_at, m.archived_at,
 m.created_at, m.updated_at, m.last_accessed_at,
 bm25(memories_fts) AS rank
FROM memories_fts f
JOIN memories m ON m.rowid = f.rowid
WHERE memories_fts MATCH ? AND `+where+`
ORDER BY rank ASC LIMIT ?`, ftsArgs...)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var m Memory
				var embBytes []byte
				var entsJSON string
				var pinnedInt int
				var rawBM25 float64
				if rows.Scan(
					&m.ID, &m.BotID, &m.GroupID, &m.Scope, &m.Kind,
					&m.Content, &m.Summary, &m.Keywords, &entsJSON, &embBytes,
					&m.Importance, &m.Confidence, &m.AccessCount, &m.SourceType, &m.SourceTaskID,
					&m.TrustLevel, &m.ContentHash, &pinnedInt, &m.ExpiresAt, &m.ArchivedAt,
					&m.CreatedAt, &m.UpdatedAt, &m.LastAccessedAt,
					&rawBM25,
				) == nil {
					m.Pinned = pinnedInt == 1
					m.Embedding = decodeVector(embBytes)
					_ = json.Unmarshal([]byte(entsJSON), &m.Entities)
					// SQLite FTS5 bm25() returns negative scores where more negative is more relevant.
					pos := -rawBM25
					if pos < 0 {
						pos = 0
					}
					cands[m.ID] = &cand{
						mem:      m,
						bm25Norm: pos / (1.0 + pos),
					}
				}
			}
		}
	}

	// Short term / substring safety fallback (ensures 1-2 rune CJK words always match cleanly).
	if len(cands) < limit*2 {
		likePattern := "%" + queryText + "%"
		if len([]rune(queryText)) > 4 {
			if terms := extractShortFallbackTokens(queryText); len(terms) > 0 {
				likePattern = "%" + terms[0] + "%"
			}
		}
		likeArgs := append([]any{}, args...)
		likeArgs = append(likeArgs, likePattern, likePattern, likePattern, limit*4)
		rows, err := s.db.QueryContext(ctx, selectMemoryColumns+` WHERE `+where+` AND (content LIKE ? OR keywords LIKE ? OR summary LIKE ?) ORDER BY pinned DESC, last_accessed_at DESC LIMIT ?`, likeArgs...)
		if err == nil {
			defer rows.Close()
			if list, err := scanMemoryRows(rows); err == nil {
				for _, m := range list {
					if _, exists := cands[m.ID]; !exists {
						cands[m.ID] = &cand{mem: m, bm25Norm: 0.35}
					}
				}
			}
		}
	}

	// Step 2: Semantic vectors if embedder configured (also load top recent embeddings for pure-semantic match).
	var qVec []float32
	if s.embedder != nil {
		if vec, err := s.embedder(ctx, queryText); err == nil && len(vec) > 0 {
			qVec = vec
			rows, err := s.db.QueryContext(ctx, selectMemoryColumns+` WHERE `+where+` AND embedding IS NOT NULL ORDER BY updated_at DESC LIMIT 80`, args...)
			if err == nil {
				defer rows.Close()
				if list, err := scanMemoryRows(rows); err == nil {
					for _, m := range list {
						if _, exists := cands[m.ID]; !exists {
							cands[m.ID] = &cand{mem: m, bm25Norm: 0}
						}
					}
				}
			}
		}
	}

	// Step 3: Associative graph links & entity boost + final scoring.
	queryEnts := ExtractEntities(queryText)
	queryEntSet := make(map[string]bool, len(queryEnts))
	for _, e := range queryEnts {
		queryEntSet[strings.ToLower(e)] = true
	}

	// Find 1-hop graph neighbors linked from initial strong hits.
	linkedBoost := make(map[string]float64)
	for id, c := range cands {
		if c.bm25Norm < 0.35 {
			continue
		}
		rows, err := s.db.QueryContext(ctx, `SELECT dst_id, weight FROM memory_links WHERE src_id=?`, id)
		if err == nil {
			for rows.Next() {
				var dst string
				var w float64
				if rows.Scan(&dst, &w) == nil {
					if w > linkedBoost[dst] {
						linkedBoost[dst] = w
					}
				}
			}
			rows.Close()
		}
	}
	for dstID, w := range linkedBoost {
		if _, exists := cands[dstID]; !exists {
			if peer, err := s.Get(ctx, dstID); err == nil && peer.ArchivedAt == 0 {
				if q.BotID == "" || peer.BotID == "" || peer.BotID == q.BotID {
					cands[dstID] = &cand{mem: peer, bm25Norm: 0.2 * w}
				}
			}
		}
	}

	scored := make([]Memory, 0, len(cands))
	for _, c := range cands {
		m := c.mem
		sem := 0.0
		if len(qVec) > 0 && len(m.Embedding) > 0 {
			sem = cosineSim(qVec, m.Embedding)
			if sem < 0 {
				sem = 0
			}
		}
		textScore := c.bm25Norm
		if len(qVec) > 0 {
			textScore = 0.55*sem + 0.45*c.bm25Norm
		}

		// Entity match boost + associative link boost.
		entBoost := 0.0
		for _, ent := range m.Entities {
			if queryEntSet[strings.ToLower(ent)] || strings.Contains(strings.ToLower(queryText), strings.ToLower(ent)) {
				entBoost += 0.12
			}
		}
		if entBoost > 0.25 {
			entBoost = 0.25
		}
		linkBonus := linkedBoost[m.ID] * 0.15
		if linkBonus > 0.20 {
			linkBonus = 0.20
		}

		// Exponential recency half-life weighted by pinning/kind.
		ageDays := float64(now-m.LastAccessedAt) / 86400.0
		if ageDays < 0 {
			ageDays = 0
		}
		halfLife := 30.0
		if m.Pinned || m.Kind == KindPreference || m.Kind == KindProcedural {
			halfLife = 120.0
		}
		recency := math.Exp(-math.Ln2 * ageDays / halfLife)

		trustMult := 1.0
		if m.TrustLevel == TrustUntrusted {
			trustMult = 0.68
		}
		pinBoost := 0.0
		if m.Pinned {
			pinBoost = 0.08
		}

		score := (0.60*textScore + 0.20*m.Importance + 0.20*recency + entBoost + linkBonus + pinBoost) * m.Confidence * trustMult
		m.Score = math.Round(score*10000) / 10000
		scored = append(scored, m)
	}

	sort.Slice(scored, func(i, j int) bool {
		if scored[i].Score != scored[j].Score {
			return scored[i].Score > scored[j].Score
		}
		return scored[i].UpdatedAt > scored[j].UpdatedAt
	})
	if len(scored) > limit {
		scored = scored[:limit]
	}

	// Lazily update access telemetry (does not touch FTS indexed columns).
	for _, m := range scored {
		_, _ = s.db.ExecContext(ctx,
			`UPDATE memories SET access_count = access_count + 1, last_accessed_at = ? WHERE id = ?`,
			now, m.ID)
	}
	return scored, nil
}

// SweepDecay softly archives expired memories and stale low-importance unaccessed episodic records.
func (s *Store) SweepDecay(ctx context.Context, maxEpisodicDays int) (int, error) {
	if maxEpisodicDays <= 0 {
		maxEpisodicDays = 45
	}
	now := s.nowFn().Unix()
	staleCutoff := now - int64(maxEpisodicDays)*86400

	res, err := s.db.ExecContext(ctx, `
UPDATE memories SET archived_at=?, updated_at=?
WHERE archived_at=0 AND pinned=0 AND (
  (expires_at > 0 AND expires_at <= ?) OR
  (kind='episodic' AND importance < 0.45 AND access_count <= 1 AND last_accessed_at < ?)
)`, now, now, now, staleCutoff)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// BuildFrozenSnapshot renders a deterministic, KV-cache-friendly memory context snapshot
// once at session start combining Bot preferences/facts + shared Group memories cleanly.
func (s *Store) BuildFrozenSnapshot(ctx context.Context, botID, groupID, query string, maxItems int) string {
	if s == nil {
		return ""
	}
	if maxItems <= 0 {
		maxItems = 8
	}
	seen := make(map[string]bool)
	var picked []Memory

	// 1. Pinned Bot preferences / instructions first (deterministic order).
	pinnedList, _ := s.List(ctx, SearchQuery{BotID: botID, Scopes: []string{ScopeBot}, Limit: maxItems})
	for _, m := range pinnedList {
		if m.Pinned || m.Kind == KindPreference {
			seen[m.ID] = true
			picked = append(picked, m)
			if len(picked) >= maxItems/2 {
				break
			}
		}
	}

	// 2. Relevant Bot + Global memories matching query (or high-importance fallback).
	if len(picked) < maxItems && strings.TrimSpace(query) != "" {
		hits, _ := s.Search(ctx, SearchQuery{
			Query:         query,
			BotID:         botID,
			IncludeGlobal: true,
			Limit:         maxItems,
		})
		for _, m := range hits {
			if seen[m.ID] {
				continue
			}
			seen[m.ID] = true
			picked = append(picked, m)
			if len(picked) >= maxItems {
				break
			}
		}
	}

	// 3. Shared Group memory if executing inside a multi-bot Group context.
	if groupID != "" && len(picked) < maxItems+2 {
		ghits, _ := s.Search(ctx, SearchQuery{
			Query:   query,
			GroupID: groupID,
			Scopes:  []string{ScopeGroup},
			Limit:   4,
		})
		for _, m := range ghits {
			if seen[m.ID] {
				continue
			}
			seen[m.ID] = true
			picked = append(picked, m)
		}
	}

	if len(picked) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("<memory-context>\n")
	for _, m := range picked {
		tag := m.Kind
		if m.Scope == ScopeGroup {
			tag = "group/" + m.Kind
		}
		if m.TrustLevel == TrustUntrusted {
			tag += ",不可信外部参考"
		}
		fmt.Fprintf(&b, "- [%s] %s\n", tag, m.Content)
	}
	b.WriteString("</memory-context>")
	return b.String()
}

func (s *Store) autoLinkEntities(ctx context.Context, m Memory, now int64) {
	if len(m.Entities) == 0 {
		return
	}
	peers, err := s.List(ctx, SearchQuery{BotID: m.BotID, GroupID: m.GroupID, Scopes: []string{m.Scope}, Limit: 25})
	if err != nil {
		return
	}
	entSet := make(map[string]bool, len(m.Entities))
	for _, e := range m.Entities {
		entSet[strings.ToLower(e)] = true
	}
	for _, p := range peers {
		if p.ID == m.ID {
			continue
		}
		shared := 0
		for _, pe := range p.Entities {
			if entSet[strings.ToLower(pe)] {
				shared++
			}
		}
		if shared > 0 {
			w := math.Min(1.0, 0.5*float64(shared))
			_ = s.AddLink(ctx, m.ID, p.ID, "same_entity", w)
			_ = s.AddLink(ctx, p.ID, m.ID, "same_entity", w)
		}
	}
}

func (s *Store) publishMemoryEvent(m Memory, op string) {
	if s.eventBus == nil {
		return
	}
	s.eventBus.Publish(bus.Event{
		Topic:   bus.TopicMemoryUpdated,
		BotID:   m.BotID,
		GroupID: m.GroupID,
		Source:  "memory",
		Payload: map[string]any{
			"memory_id":   m.ID,
			"op":          op,
			"scope":       m.Scope,
			"kind":        m.Kind,
			"trust_level": m.TrustLevel,
		},
	})
}

const selectMemoryColumns = `
SELECT id, COALESCE(bot_id,''), COALESCE(group_id,''), scope, kind,
 content, summary, keywords, entities_json, embedding,
 importance, confidence, access_count, source_type, source_task_id,
 trust_level, content_hash, pinned, expires_at, archived_at,
 created_at, updated_at, last_accessed_at
FROM memories`

func scanMemoryRow(row *sql.Row) (Memory, error) {
	var m Memory
	var embBytes []byte
	var entsJSON string
	var pinnedInt int
	err := row.Scan(
		&m.ID, &m.BotID, &m.GroupID, &m.Scope, &m.Kind,
		&m.Content, &m.Summary, &m.Keywords, &entsJSON, &embBytes,
		&m.Importance, &m.Confidence, &m.AccessCount, &m.SourceType, &m.SourceTaskID,
		&m.TrustLevel, &m.ContentHash, &pinnedInt, &m.ExpiresAt, &m.ArchivedAt,
		&m.CreatedAt, &m.UpdatedAt, &m.LastAccessedAt,
	)
	if err != nil {
		return Memory{}, err
	}
	m.Pinned = pinnedInt == 1
	m.Embedding = decodeVector(embBytes)
	_ = json.Unmarshal([]byte(entsJSON), &m.Entities)
	return m, nil
}

func scanMemoryRows(rows *sql.Rows) ([]Memory, error) {
	var out []Memory
	for rows.Next() {
		var m Memory
		var embBytes []byte
		var entsJSON string
		var pinnedInt int
		if err := rows.Scan(
			&m.ID, &m.BotID, &m.GroupID, &m.Scope, &m.Kind,
			&m.Content, &m.Summary, &m.Keywords, &entsJSON, &embBytes,
			&m.Importance, &m.Confidence, &m.AccessCount, &m.SourceType, &m.SourceTaskID,
			&m.TrustLevel, &m.ContentHash, &pinnedInt, &m.ExpiresAt, &m.ArchivedAt,
			&m.CreatedAt, &m.UpdatedAt, &m.LastAccessedAt,
		); err != nil {
			return nil, err
		}
		m.Pinned = pinnedInt == 1
		m.Embedding = decodeVector(embBytes)
		_ = json.Unmarshal([]byte(entsJSON), &m.Entities)
		out = append(out, m)
	}
	return out, rows.Err()
}

func buildScopeFilter(q SearchQuery, now int64) (string, []any) {
	var clauses []string
	var args []any

	if !q.IncludeArchived {
		clauses = append(clauses, "archived_at = 0")
	}
	clauses = append(clauses, "(expires_at = 0 OR expires_at > ?)")
	args = append(args, now)

	if len(q.Kinds) > 0 {
		ph := make([]string, len(q.Kinds))
		for i, k := range q.Kinds {
			ph[i] = "?"
			args = append(args, k)
		}
		clauses = append(clauses, "kind IN ("+strings.Join(ph, ",")+")")
	}

	var scopeOrs []string
	var scopeOrArgs []any
	if q.BotID != "" {
		scopeOrs = append(scopeOrs, "(scope='bot' AND bot_id=?)")
		scopeOrArgs = append(scopeOrArgs, q.BotID)
	}
	if q.GroupID != "" {
		scopeOrs = append(scopeOrs, "(scope='group' AND group_id=?)")
		scopeOrArgs = append(scopeOrArgs, q.GroupID)
	}
	if q.IncludeGlobal {
		scopeOrs = append(scopeOrs, "scope='global'")
	}
	if len(q.Scopes) > 0 {
		ph := make([]string, len(q.Scopes))
		for i, sc := range q.Scopes {
			ph[i] = "?"
			args = append(args, sc)
		}
		clauses = append(clauses, "scope IN ("+strings.Join(ph, ",")+")")
	}
	if len(scopeOrs) > 0 {
		clauses = append(clauses, "("+strings.Join(scopeOrs, " OR ")+")")
		args = append(args, scopeOrArgs...)
	}
	return strings.Join(clauses, " AND "), args
}

func extractSearchSubstrings(query string) []string {
	var out []string
	var buf []rune
	flush := func() {
		if len(buf) >= 3 {
			out = append(out, string(buf))
		}
		buf = buf[:0]
	}
	for _, r := range query {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Han, r) {
			buf = append(buf, r)
		} else {
			flush()
		}
	}
	flush()
	if len(out) > 6 {
		out = out[:6]
	}
	return out
}

func extractShortFallbackTokens(query string) []string {
	var out []string
	for _, f := range strings.Fields(query) {
		r := []rune(f)
		if len(r) >= 2 {
			out = append(out, string(r))
		}
	}
	return out
}

func encodeVector(v []float32) []byte {
	if len(v) == 0 {
		return nil
	}
	buf := make([]byte, 4*len(v))
	for i, f := range v {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(f))
	}
	return buf
}

func decodeVector(b []byte) []float32 {
	if len(b) == 0 || len(b)%4 != 0 {
		return nil
	}
	v := make([]float32, len(b)/4)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return v
}

func cosineSim(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		fa, fb := float64(a[i]), float64(b[i])
		dot += fa * fb
		na += fa * fa
		nb += fb * fb
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

func clipRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

func nullIfBlank(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
