package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
)

const skillDraftPrefix = "skill_draft:"
const skillVersionPrefix = "skill_version:"

var (
	ErrSkillDraftChanged      = errors.New("Skill 草稿已在其他页面修改，请重新读取")
	ErrSkillBindingChanged    = errors.New("Bot 使用的 Skill 版本已变更，请重新读取")
	ErrSkillTargetUnavailable = errors.New("所选 Bot 不存在或已归档")
)

type SkillDraftSource struct {
	BotID  string
	Goal   string
	Result string
}

type SkillExample struct {
	Name     string `json:"name"`
	Input    string `json:"input"`
	Expected string `json:"expected"`
}

type SkillDraftSummary struct {
	TaskID            string `json:"task_id"`
	BotID             string `json:"bot_id"`
	Name              string `json:"name"`
	Revision          int    `json:"revision"`
	LatestVersion     int    `json:"latest_version"`
	PublishedRevision int    `json:"published_revision"`
	UpdatedAt         string `json:"updated_at"`
}

type SkillDraft struct {
	SkillDraftSummary
	Markdown string         `json:"markdown"`
	Examples []SkillExample `json:"examples"`
	Bindings map[string]int `json:"bindings"`
}

type SkillVersionSummary struct {
	Version     int    `json:"version"`
	Name        string `json:"name"`
	PublishedAt string `json:"published_at"`
}

type SkillVersion struct {
	SkillVersionSummary
	TaskID   string         `json:"task_id"`
	Markdown string         `json:"markdown"`
	Examples []SkillExample `json:"examples"`
}

type SkillBinding struct {
	BotID   string `json:"bot_id"`
	Version int    `json:"version"`
}

type skillDraftReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// SkillDraftSource reads the completed task without accessing attachments,
// credentials, tool output, or messages removed from the conversation.
func (s *Store) SkillDraftSource(ctx context.Context, id string) (SkillDraftSource, error) {
	return readSkillDraftSource(ctx, s.db, id)
}

func readSkillDraftSource(ctx context.Context, q skillDraftReader, id string) (SkillDraftSource, error) {
	var source SkillDraftSource
	err := q.QueryRowContext(ctx, `
SELECT t.bot_id, COALESCE(g_input.body, u.body, t.goal),
       COALESCE(g_output.body, a.body, t.message)
FROM tasks t
LEFT JOIN chat_messages u ON u.task_id=t.id AND u.role='user'
LEFT JOIN chat_messages a ON a.task_id=t.id AND a.role='assistant'
LEFT JOIN group_task_links link ON link.task_id=t.id
LEFT JOIN group_runs run ON run.id=link.group_run_id
LEFT JOIN group_messages g_input ON g_input.id=run.trigger_message_id
LEFT JOIN group_messages g_output ON g_output.id=link.group_message_id
WHERE t.id=? AND t.state='succeeded' AND t.client_request_id NOT LIKE 'internal:welcome:%'
  AND COALESCE(u.deleted,0)=0 AND COALESCE(a.deleted,0)=0
  AND COALESCE(g_input.deleted,0)=0 AND COALESCE(g_output.deleted,0)=0`,
		id).Scan(&source.BotID, &source.Goal, &source.Result)
	return source, err
}

func (s *Store) SkillDrafts(ctx context.Context) ([]SkillDraftSummary, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT value FROM settings
		WHERE key GLOB 'skill_draft:*' ORDER BY json_extract(value,'$.updated_at') DESC,key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SkillDraftSummary{}
	for rows.Next() {
		var raw string
		var draft SkillDraftSummary
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &draft); err != nil {
			return nil, err
		}
		out = append(out, draft)
	}
	return out, rows.Err()
}

func (s *Store) SkillDraft(ctx context.Context, id string) (SkillDraft, error) {
	return readSkillDraft(ctx, s.db, id)
}

func readSkillDraft(ctx context.Context, q skillDraftReader, id string) (SkillDraft, error) {
	var draft SkillDraft
	var raw string
	err := q.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, skillDraftPrefix+id).Scan(&raw)
	if err == nil {
		err = json.Unmarshal([]byte(raw), &draft)
	}
	return draft, err
}

// CreateSkillDraft is idempotent for each source task. Recheck eligibility in
// the same transaction so deleting the source while the model runs wins.
func (s *Store) CreateSkillDraft(ctx context.Context, id, name, markdown string) (SkillDraft, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return SkillDraft{}, err
	}
	defer tx.Rollback()
	current, err := readSkillDraft(ctx, tx, id)
	if !errors.Is(err, sql.ErrNoRows) {
		return current, err
	}
	source, err := readSkillDraftSource(ctx, tx, id)
	if err != nil {
		return SkillDraft{}, err
	}
	draft := SkillDraft{
		SkillDraftSummary: SkillDraftSummary{
			TaskID: id, BotID: source.BotID, Name: name, Revision: 1, UpdatedAt: now(),
		},
		Markdown: markdown, Examples: []SkillExample{}, Bindings: map[string]int{},
	}
	raw, err := json.Marshal(draft)
	if err != nil {
		return SkillDraft{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES(?,?)`, skillDraftPrefix+id, string(raw)); err != nil {
		return SkillDraft{}, err
	}
	return draft, tx.Commit()
}

func (s *Store) SaveSkillDraft(ctx context.Context, id string, revision int, name, markdown string, examples []SkillExample) (SkillDraft, error) {
	return s.updateSkillDraft(ctx, id, func(_ *sql.Tx, draft *SkillDraft) error {
		if draft.Revision != revision {
			return ErrSkillDraftChanged
		}
		draft.Name, draft.Markdown, draft.Examples = name, markdown, examples
		draft.Revision++
		return nil
	})
}

func (s *Store) PublishSkillDraft(ctx context.Context, id string, revision int, targets []SkillBinding) (SkillDraft, error) {
	return s.updateSkillDraft(ctx, id, func(tx *sql.Tx, draft *SkillDraft) error {
		if draft.Revision != revision {
			return ErrSkillDraftChanged
		}
		if len(targets) == 0 {
			return ErrSkillTargetUnavailable
		}
		version := draft.LatestVersion
		newVersion := draft.PublishedRevision != revision
		if newVersion {
			version++
		}
		for _, target := range targets {
			if err := changeSkillBinding(ctx, tx, draft, target, version); err != nil {
				return err
			}
		}
		if !newVersion {
			return nil
		}
		release := SkillVersion{
			SkillVersionSummary: SkillVersionSummary{Version: version, Name: draft.Name, PublishedAt: now()},
			TaskID:              id, Markdown: draft.Markdown, Examples: draft.Examples,
		}
		raw, err := json.Marshal(release)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES(?,?)`,
			skillVersionKey(id, version), string(raw)); err != nil {
			return err
		}
		draft.LatestVersion, draft.PublishedRevision = version, revision
		return nil
	})
}

func (s *Store) SetSkillBinding(ctx context.Context, id string, current SkillBinding, version int) (SkillDraft, error) {
	return s.updateSkillDraft(ctx, id, func(tx *sql.Tx, draft *SkillDraft) error {
		if version < 0 || version > draft.LatestVersion {
			return sql.ErrNoRows
		}
		return changeSkillBinding(ctx, tx, draft, current, version)
	})
}

func changeSkillBinding(ctx context.Context, tx *sql.Tx, draft *SkillDraft, current SkillBinding, version int) error {
	var active bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bots WHERE id=? AND archived=0)`, current.BotID).Scan(&active); err != nil {
		return err
	}
	if !active {
		return ErrSkillTargetUnavailable
	}
	if bound := draft.Bindings[current.BotID]; bound != current.Version && bound != version {
		return ErrSkillBindingChanged
	}
	if version == 0 {
		delete(draft.Bindings, current.BotID)
	} else {
		draft.Bindings[current.BotID] = version
	}
	return nil
}

func (s *Store) updateSkillDraft(ctx context.Context, id string, change func(*sql.Tx, *SkillDraft) error) (SkillDraft, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return SkillDraft{}, err
	}
	defer tx.Rollback()
	draft, err := readSkillDraft(ctx, tx, id)
	if err != nil {
		return SkillDraft{}, err
	}
	if err := change(tx, &draft); err != nil {
		return SkillDraft{}, err
	}
	draft.UpdatedAt = now()
	raw, err := json.Marshal(draft)
	if err != nil {
		return SkillDraft{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE settings SET value=? WHERE key=?`, string(raw), skillDraftPrefix+id); err != nil {
		return SkillDraft{}, err
	}
	return draft, tx.Commit()
}

func skillVersionKey(taskID string, version int) string {
	return skillVersionPrefix + taskID + ":" + strconv.Itoa(version)
}

func (s *Store) SkillVersions(ctx context.Context, id string, latest int) ([]SkillVersionSummary, error) {
	prefix := skillVersionPrefix + id + ":"
	rows, err := s.db.QueryContext(ctx, `SELECT json_extract(value,'$.version'),json_extract(value,'$.name'),
		json_extract(value,'$.published_at') FROM settings WHERE substr(key,1,?)=?
		AND json_extract(value,'$.version')<=? ORDER BY 1 DESC`, len(prefix), prefix, latest)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SkillVersionSummary{}
	for rows.Next() {
		var v SkillVersionSummary
		if err := rows.Scan(&v.Version, &v.Name, &v.PublishedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) SkillVersion(ctx context.Context, id string, version int) (SkillVersion, error) {
	var v SkillVersion
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, skillVersionKey(id, version)).Scan(&raw)
	if err == nil {
		err = json.Unmarshal([]byte(raw), &v)
	}
	return v, err
}

func (s *Store) SkillVersionsForBot(ctx context.Context, botID string) ([]SkillVersion, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT v.value FROM settings d
JOIN json_each(CASE WHEN d.key GLOB 'skill_draft:*' THEN d.value ELSE '{}' END,'$.bindings') b ON b.key=?
JOIN settings v ON v.key=? || substr(d.key,?) || ':' || b.value
ORDER BY d.key`, botID, skillVersionPrefix, len(skillDraftPrefix)+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SkillVersion
	for rows.Next() {
		var raw string
		var v SkillVersion
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
