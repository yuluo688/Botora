package browser

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode"
)

type ActionCacheEntry struct {
	ID          string   `json:"id"`
	BotID       string   `json:"bot_id"`
	URLPattern  string   `json:"url_pattern"`
	IntentKey   string   `json:"intent_key"`
	Method      string   `json:"method"`
	Role        string   `json:"role,omitempty"`
	Name        string   `json:"name,omitempty"`
	XPath       string   `json:"xpath,omitempty"`
	CSSSelector string   `json:"css_selector,omitempty"`
	FramePath   []string `json:"frame_path,omitempty"`
	HitCount    int64    `json:"hit_count"`
	HealCount   int64    `json:"heal_count"`
	FailCount   int64    `json:"fail_count"`
	LastUsedAt  int64    `json:"last_used_at"`
	UpdatedAt   int64    `json:"updated_at"`
}

type PlaybookStep struct {
	Method      string `json:"method"` // click | type | navigate | scroll
	IntentKey   string `json:"intent_key"`
	Role        string `json:"role,omitempty"`
	Label       string `json:"label,omitempty"`
	CSSSelector string `json:"css_selector,omitempty"`
	Value       string `json:"value,omitempty"` // omitted for password fields cleanly
	URL         string `json:"url,omitempty"`
}

type Playbook struct {
	ID        string         `json:"id"`
	BotID     string         `json:"bot_id"`
	Name      string         `json:"name"`
	StartURL  string         `json:"start_url"`
	Steps     []PlaybookStep `json:"steps"`
	Source    string         `json:"source"` // takeover | learned | manual
	Runs      int64          `json:"runs"`
	Successes int64          `json:"successes"`
	LastRunAt int64          `json:"last_run_at"`
	CreatedAt int64          `json:"created_at"`
	UpdatedAt int64          `json:"updated_at"`
}

// PlaybookStore persists cached element locators & replayable browser workflows with self-healing.
type PlaybookStore struct {
	db    *sql.DB
	nowFn func() time.Time
}

func NewPlaybookStore(db *sql.DB) (*PlaybookStore, error) {
	if db == nil {
		return nil, errors.New("browser playbook store requires SQLite db")
	}
	return &PlaybookStore{
		db:    db,
		nowFn: func() time.Time { return time.Now().UTC() },
	}, nil
}

// NormalizeURLPattern strips credentials, query parameters, and hash fragments so dynamic session IDs
// do not fragment cached selectors across visits.
func NormalizeURLPattern(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return strings.TrimSpace(rawURL)
	}
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	u.User = nil
	return u.String()
}

func (s *PlaybookStore) UpsertActionCache(ctx context.Context, in ActionCacheEntry) error {
	if in.BotID == "" || strings.TrimSpace(in.IntentKey) == "" {
		return errors.New("action cache requires bot_id and intent_key")
	}
	in.URLPattern = NormalizeURLPattern(in.URLPattern)
	if in.ID == "" {
		var buf [6]byte
		_, _ = rand.Read(buf[:])
		in.ID = "bac-" + hex.EncodeToString(buf[:])
	}
	now := s.nowFn().Unix()
	fpJSON, _ := json.Marshal(in.FramePath)

	_, err := s.db.ExecContext(ctx, `
INSERT INTO browser_action_cache(
 id, bot_id, url_pattern, intent_key, method, role, name, xpath, css_selector, frame_path_json,
 hit_count, heal_count, fail_count, last_used_at, updated_at
) VALUES(?,?,?,?,?,?,?,?,?,?,1,0,0,?,?)
ON CONFLICT(bot_id, url_pattern, intent_key) DO UPDATE SET
 method=excluded.method,
 role=excluded.role,
 name=excluded.name,
 xpath=COALESCE(NULLIF(excluded.xpath,''), xpath),
 css_selector=COALESCE(NULLIF(excluded.css_selector,''), css_selector),
 frame_path_json=excluded.frame_path_json,
 hit_count=hit_count+1,
 last_used_at=excluded.last_used_at,
 updated_at=excluded.updated_at`,
		in.ID, in.BotID, in.URLPattern, in.IntentKey, in.Method, in.Role, in.Name,
		in.XPath, in.CSSSelector, string(fpJSON), now, now)
	return err
}

func (s *PlaybookStore) LookupActionCache(ctx context.Context, botID, pageURL, intentKey string) (ActionCacheEntry, error) {
	pat := NormalizeURLPattern(pageURL)
	var e ActionCacheEntry
	var fpJSON string
	err := s.db.QueryRowContext(ctx, `
SELECT id, bot_id, url_pattern, intent_key, method, role, name, xpath, css_selector, frame_path_json,
 hit_count, heal_count, fail_count, last_used_at, updated_at
FROM browser_action_cache WHERE bot_id=? AND url_pattern=? AND intent_key=?`,
		botID, pat, intentKey).Scan(
		&e.ID, &e.BotID, &e.URLPattern, &e.IntentKey, &e.Method, &e.Role, &e.Name,
		&e.XPath, &e.CSSSelector, &fpJSON, &e.HitCount, &e.HealCount, &e.FailCount, &e.LastUsedAt, &e.UpdatedAt)
	if err == nil {
		_ = json.Unmarshal([]byte(fpJSON), &e.FramePath)
	}
	return e, err
}

// MatchOrHealElement resolves an element in liveElements using cached role/label first,
// then self-heals via deterministic fuzzy role + CJK/ASCII label similarity if the DOM shifted.
// When healed, the SQLite action cache is automatically updated.
func (s *PlaybookStore) MatchOrHealElement(
	ctx context.Context,
	botID, pageURL, intentKey string,
	cached ActionCacheEntry,
	liveElements []WorkspaceElement,
) (el WorkspaceElement, healed bool, ok bool) {
	if len(liveElements) == 0 {
		return WorkspaceElement{}, false, false
	}
	// Tier 1: Exact role + exact label deterministic cache hit (0 LLM tokens).
	for _, cand := range liveElements {
		if (cached.Role == "" || strings.EqualFold(cand.Role, cached.Role)) &&
			cached.Name != "" && strings.EqualFold(strings.TrimSpace(cand.Label), strings.TrimSpace(cached.Name)) {
			_, _ = s.db.ExecContext(ctx, `UPDATE browser_action_cache SET hit_count=hit_count+1, last_used_at=? WHERE id=?`,
				s.nowFn().Unix(), cached.ID)
			return cand, false, true
		}
	}

	// Tier 2: Deterministic self-healing similarity score across Role + normalized Name/Intent tokens.
	targetText := cached.Name
	if targetText == "" {
		targetText = intentKey
	}
	bestIdx := -1
	bestScore := 0.0
	for i, cand := range liveElements {
		score := labelSimilarity(targetText, cand.Label)
		if cached.Role != "" && strings.EqualFold(cand.Role, cached.Role) {
			score += 0.25
		}
		if score > bestScore {
			bestScore = score
			bestIdx = i
		}
	}
	if bestIdx >= 0 && bestScore >= 0.52 {
		best := liveElements[bestIdx]
		if cached.ID != "" {
			now := s.nowFn().Unix()
			_, _ = s.db.ExecContext(ctx, `
UPDATE browser_action_cache
SET role=?, name=?, heal_count=heal_count+1, last_used_at=?, updated_at=?
WHERE id=?`, best.Role, best.Label, now, now, cached.ID)
		} else if botID != "" {
			_ = s.UpsertActionCache(ctx, ActionCacheEntry{
				BotID:      botID,
				URLPattern: pageURL,
				IntentKey:  intentKey,
				Method:     "click",
				Role:       best.Role,
				Name:       best.Label,
			})
		}
		return best, true, true
	}

	if cached.ID != "" {
		_, _ = s.db.ExecContext(ctx, `UPDATE browser_action_cache SET fail_count=fail_count+1 WHERE id=?`, cached.ID)
	}
	return WorkspaceElement{}, false, false
}

func (s *PlaybookStore) SavePlaybook(ctx context.Context, p Playbook) (Playbook, error) {
	if p.BotID == "" || strings.TrimSpace(p.Name) == "" {
		return Playbook{}, errors.New("playbook requires bot_id and name")
	}
	if p.Source == "" {
		p.Source = "takeover"
	}
	if p.ID == "" {
		var buf [6]byte
		_, _ = rand.Read(buf[:])
		p.ID = "pb-" + hex.EncodeToString(buf[:])
	}
	now := s.nowFn().Unix()
	if p.CreatedAt == 0 {
		p.CreatedAt = now
	}
	p.UpdatedAt = now
	p.StartURL = NormalizeURLPattern(p.StartURL)
	stepsBytes, _ := json.Marshal(p.Steps)

	_, err := s.db.ExecContext(ctx, `
INSERT INTO browser_playbooks(id, bot_id, name, start_url, steps_json, source, runs, successes, last_run_at, created_at, updated_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET
 name=excluded.name,
 start_url=excluded.start_url,
 steps_json=excluded.steps_json,
 source=excluded.source,
 updated_at=excluded.updated_at`,
		p.ID, p.BotID, p.Name, p.StartURL, string(stepsBytes), p.Source, p.Runs, p.Successes, p.LastRunAt, p.CreatedAt, p.UpdatedAt)
	return p, err
}

func (s *PlaybookStore) ListPlaybooks(ctx context.Context, botID string) ([]Playbook, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT id, bot_id, name, start_url, steps_json, source, runs, successes, last_run_at, created_at, updated_at
FROM browser_playbooks WHERE bot_id=? ORDER BY updated_at DESC, id ASC`, botID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Playbook
	for rows.Next() {
		var p Playbook
		var stepsJSON string
		if err := rows.Scan(&p.ID, &p.BotID, &p.Name, &p.StartURL, &stepsJSON, &p.Source, &p.Runs, &p.Successes, &p.LastRunAt, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(stepsJSON), &p.Steps)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *PlaybookStore) RecordPlaybookRun(ctx context.Context, id string, ok bool) error {
	now := s.nowFn().Unix()
	inc := 0
	if ok {
		inc = 1
	}
	_, err := s.db.ExecContext(ctx, `
UPDATE browser_playbooks SET runs=runs+1, successes=successes+?, last_run_at=?, updated_at=? WHERE id=?`,
		inc, now, now, id)
	return err
}

func labelSimilarity(a, b string) float64 {
	na := normLabelRunes(a)
	nb := normLabelRunes(b)
	if len(na) == 0 || len(nb) == 0 {
		return 0
	}
	sa, sb := string(na), string(nb)
	if sa == sb {
		return 1.0
	}
	if strings.Contains(sb, sa) || strings.Contains(sa, sb) {
		shortLen := float64(min(len(na), len(nb)))
		longLen := float64(max(len(na), len(nb)))
		return 0.65 + 0.30*(shortLen/longLen)
	}
	setA := make(map[rune]bool, len(na))
	for _, r := range na {
		setA[r] = true
	}
	inter := 0
	seenB := make(map[rune]bool, len(nb))
	for _, r := range nb {
		if setA[r] && !seenB[r] {
			inter++
		}
		seenB[r] = true
	}
	union := len(setA) + len(seenB) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

func normLabelRunes(s string) []rune {
	var out []rune
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Han, r) {
			out = append(out, r)
		}
	}
	return out
}
