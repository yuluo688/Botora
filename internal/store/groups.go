package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"botora/internal/botid"
)

type ChatGroup struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Topic         string    `json:"topic"`
	Mode          string    `json:"mode"`
	MaxRounds     int       `json:"max_rounds"`
	AvatarImageID string    `json:"avatar_image_id,omitempty"`
	Pinned        bool      `json:"pinned"`
	Archived      bool      `json:"archived,omitempty"`
	MemberIDs     []string  `json:"member_ids"`
	Members       []Bot     `json:"members,omitempty"`
	Preview       string    `json:"preview,omitempty"`
	LastMessage   string    `json:"last_message_at,omitempty"`
	ActiveRun     *GroupRun `json:"active_run,omitempty"`
	LastRun       *GroupRun `json:"last_run,omitempty"`
}

const groupAvatarPrefix = "group_avatar_v1:"

func groupAvatarKey(groupID string) string {
	return groupAvatarPrefix + groupID
}

type GroupRun struct {
	ID               string `json:"id"`
	GroupID          string `json:"group_id"`
	TriggerMessageID int64  `json:"trigger_message_id"`
	State            string `json:"state"`
	CurrentRound     int    `json:"current_round"`
	MaxRounds        int    `json:"max_rounds"`
	BotReplyCount    int    `json:"bot_reply_count,omitempty"`
	CreatedAt        string `json:"created_at"`
	UpdatedAt        string `json:"updated_at"`
}

type GroupMessage struct {
	ID           int64               `json:"id"`
	GroupID      string              `json:"group_id"`
	SenderType   string              `json:"sender_type"`
	SenderBotID  string              `json:"sender_bot_id,omitempty"`
	TaskID       string              `json:"task_id,omitempty"`
	GroupRunID   string              `json:"group_run_id,omitempty"`
	Round        int                 `json:"round,omitempty"`
	Body         string              `json:"body"`
	Quote        *MessageQuote       `json:"quote,omitempty"`
	State        string              `json:"state"`
	StatusText   string              `json:"status_text,omitempty"`
	Progress     string              `json:"progress,omitempty"`
	Notice       string              `json:"notice,omitempty"`
	Notices      []string            `json:"notices,omitempty"`
	Steps        []Event             `json:"steps,omitempty"`
	InputImages  []ChatImageInfo     `json:"input_images,omitempty"`
	InputFiles   []ChatInputFileInfo `json:"input_files,omitempty"`
	Screenshot   *ScreenshotInfo     `json:"screenshot,omitempty"`
	Attachment   *AttachmentInfo     `json:"attachment,omitempty"`
	Attachments  []AttachmentInfo    `json:"attachments,omitempty"`
	Browse       string              `json:"browse_artifact_url,omitempty"`
	Evidence     string              `json:"browse_evidence,omitempty"`
	Exchanges    []BotExchange       `json:"exchanges,omitempty"`
	PendingInput *UserInputPrompt    `json:"pending_input,omitempty"`
	InputReceipt *UserInputReceipt   `json:"input_receipt,omitempty"`
	CreatedAt    string              `json:"created_at"`
	Deleted      bool                `json:"deleted,omitempty"`
}

type GroupConversation struct {
	ID         string         `json:"id"`
	Group      ChatGroup      `json:"group"`
	Messages   []GroupMessage `json:"messages"`
	NextBefore int64          `json:"next_before,omitempty"`
}

type DequeuedGroupMessage struct {
	Text     string              `json:"text"`
	Mentions []string            `json:"mentions,omitempty"`
	Quote    *MessageQuote       `json:"quote,omitempty"`
	Images   []ChatImageInfo     `json:"images,omitempty"`
	Files    []ChatInputFileInfo `json:"files,omitempty"`
}

type groupQueueMeta struct {
	Mentions []string      `json:"mentions,omitempty"`
	Quote    *MessageQuote `json:"quote,omitempty"`
}

const groupQueueMetaPrefix = "group_queue_meta:"

func groupQueueMetaKey(msgID int64) string {
	return groupQueueMetaPrefix + strconv.FormatInt(msgID, 10)
}

func saveGroupQueueMetaTx(tx *sql.Tx, msgID int64, mentions []string, quote *MessageQuote) error {
	if len(mentions) == 0 && quote == nil {
		return nil
	}
	raw, err := json.Marshal(groupQueueMeta{Mentions: mentions, Quote: quote})
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT OR REPLACE INTO settings(key,value) VALUES(?,?)`, groupQueueMetaKey(msgID), string(raw))
	return err
}

func loadGroupQueueMeta(q interface{ QueryRow(string, ...any) *sql.Row }, msgID int64) (groupQueueMeta, error) {
	var raw string
	err := q.QueryRow(`SELECT value FROM settings WHERE key=?`, groupQueueMetaKey(msgID)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return groupQueueMeta{}, nil
	}
	if err != nil {
		return groupQueueMeta{}, err
	}
	var meta groupQueueMeta
	if err := json.Unmarshal([]byte(raw), &meta); err != nil {
		return groupQueueMeta{}, nil
	}
	if meta.Quote != nil {
		normalized, qErr := NormalizeMessageQuote(meta.Quote)
		if qErr != nil {
			meta.Quote = nil
		} else {
			meta.Quote = normalized
		}
	}
	return meta, nil
}

func deleteGroupQueueMetaTx(tx *sql.Tx, msgID int64) error {
	_, err := tx.Exec(`DELETE FROM settings WHERE key=?`, groupQueueMetaKey(msgID))
	return err
}

type GroupTaskInfo struct {
	Group   ChatGroup
	Run     GroupRun
	History []GroupMessage
	BotRole string
}

func ValidGroupID(id string) bool {
	if len(id) < 2 || len(id) > 12 || !strings.HasPrefix(id, "g") {
		return false
	}
	n, err := strconv.Atoi(id[1:])
	return err == nil && n > 0 && id == fmt.Sprintf("g%d", n)
}

func validGroupFields(name, topic, mode string, maxRounds int, memberIDs []string) error {
	name = strings.TrimSpace(name)
	topic = strings.TrimSpace(topic)
	if name == "" || utf8.RuneCountInString(name) > 40 || strings.ContainsAny(name, "\r\n\x00") {
		return ErrConflict
	}
	if utf8.RuneCountInString(topic) > 500 || strings.ContainsRune(topic, 0) {
		return ErrConflict
	}
	if mode != "discuss" && mode != "mention" {
		return ErrConflict
	}
	if maxRounds < 0 {
		return ErrConflict
	}
	if len(memberIDs) < 2 || len(memberIDs) > 64 {
		return ErrConflict
	}
	seen := make(map[string]bool, len(memberIDs))
	for _, id := range memberIDs {
		if !botid.Valid(id) || seen[id] {
			return ErrConflict
		}
		seen[id] = true
	}
	return nil
}

type GroupCreation struct {
	Key           string
	Name          string
	Topic         string
	Mode          string
	MaxRounds     int
	MemberIDs     []string
	AvatarImageID string
	Owner         string
}

type GroupUpdate struct {
	Name          string
	Topic         string
	Mode          string
	MaxRounds     int
	MemberIDs     []string
	AvatarImageID *string
	Owner         string
}

func setGroupAvatarTx(tx *sql.Tx, owner, groupID, nextID string) ([]string, error) {
	nextID = strings.TrimSpace(nextID)
	if nextID != "" && !ValidMediaID(nextID) {
		return nil, ErrInvalidAvatar
	}
	var prevID string
	err := tx.QueryRow(`SELECT value FROM settings WHERE key=?`, groupAvatarKey(groupID)).Scan(&prevID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	prevID = strings.TrimSpace(prevID)
	staleKeys, err := syncAvatarImageTx(tx, owner, "avatar:group:"+groupID, prevID, nextID)
	if err != nil {
		return nil, err
	}
	if nextID == "" {
		if _, err := tx.Exec(`DELETE FROM settings WHERE key=?`, groupAvatarKey(groupID)); err != nil {
			return nil, err
		}
	} else {
		if _, err := tx.Exec(`INSERT OR REPLACE INTO settings(key,value) VALUES(?,?)`, groupAvatarKey(groupID), nextID); err != nil {
			return nil, err
		}
	}
	return staleKeys, nil
}

func (s *Store) CreateGroup(key, name, topic, mode string, maxRounds int, memberIDs []string) (ChatGroup, error) {
	return s.CreateGroupWithOptions(GroupCreation{
		Key:       key,
		Name:      name,
		Topic:     topic,
		Mode:      mode,
		MaxRounds: maxRounds,
		MemberIDs: memberIDs,
	})
}

func (s *Store) CreateGroupWithOptions(opt GroupCreation) (ChatGroup, error) {
	name := strings.TrimSpace(opt.Name)
	topic := strings.TrimSpace(opt.Topic)
	mode := opt.Mode
	if mode == "" {
		mode = "discuss"
	}
	avatarID := strings.TrimSpace(opt.AvatarImageID)
	if avatarID != "" && !ValidMediaID(avatarID) {
		return ChatGroup{}, ErrInvalidAvatar
	}
	if err := validGroupFields(name, topic, mode, opt.MaxRounds, opt.MemberIDs); err != nil {
		return ChatGroup{}, err
	}
	membersJSONBytes, _ := json.Marshal(opt.MemberIDs)
	membersJSON := string(membersJSONBytes)

	tx, err := s.db.Begin()
	if err != nil {
		return ChatGroup{}, err
	}
	defer tx.Rollback()

	var existingID, savedName, savedTopic, savedMembers string
	err = tx.QueryRow(`SELECT group_id,name,topic,members FROM group_requests WHERE request_id=?`, opt.Key).
		Scan(&existingID, &savedName, &savedTopic, &savedMembers)
	if err == nil {
		if savedName != name || savedTopic != topic || savedMembers != membersJSON {
			return ChatGroup{}, ErrConflict
		}
		g, loadErr := s.loadGroupTx(tx, existingID)
		if loadErr != nil {
			return ChatGroup{}, loadErr
		}
		if g.AvatarImageID != avatarID {
			return ChatGroup{}, ErrConflict
		}
		return g, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return ChatGroup{}, err
	}

	for _, id := range opt.MemberIDs {
		var ok int
		if err := tx.QueryRow(`SELECT 1 FROM bots WHERE id=? AND archived=0`, id).Scan(&ok); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ChatGroup{}, ErrConflict
			}
			return ChatGroup{}, err
		}
	}

	var last int
	if err := tx.QueryRow(`SELECT COALESCE(MAX(CAST(substr(id,2) AS INTEGER)),0) FROM chat_groups`).Scan(&last); err != nil {
		return ChatGroup{}, err
	}
	groupID := fmt.Sprintf("g%d", last+1)
	ts := now()
	if _, err := tx.Exec(`INSERT INTO chat_groups(id,name,topic,mode,max_rounds,pinned,archived,created_at,updated_at) VALUES(?,?,?,?,?,0,0,?,?)`,
		groupID, name, topic, mode, opt.MaxRounds, ts, ts); err != nil {
		return ChatGroup{}, err
	}
	for i, botID := range opt.MemberIDs {
		if _, err := tx.Exec(`INSERT INTO group_members(group_id,bot_id,position,joined_at) VALUES(?,?,?,?)`, groupID, botID, i, ts); err != nil {
			return ChatGroup{}, err
		}
	}
	if avatarID != "" {
		if _, err := setGroupAvatarTx(tx, opt.Owner, groupID, avatarID); err != nil {
			return ChatGroup{}, err
		}
	}
	if _, err := tx.Exec(`INSERT INTO group_requests(group_id,request_id,name,topic,members) VALUES(?,?,?,?,?)`,
		groupID, opt.Key, name, topic, membersJSON); err != nil {
		return ChatGroup{}, err
	}
	g, err := s.loadGroupTx(tx, groupID)
	if err != nil {
		return ChatGroup{}, err
	}
	if err := s.commitEvents(tx); err != nil {
		return ChatGroup{}, err
	}
	return g, nil
}

func (s *Store) UpdateGroup(id, name, topic, mode string, maxRounds int, memberIDs []string) (ChatGroup, error) {
	return s.UpdateGroupWithOptions(id, GroupUpdate{
		Name:      name,
		Topic:     topic,
		Mode:      mode,
		MaxRounds: maxRounds,
		MemberIDs: memberIDs,
	})
}

func (s *Store) UpdateGroupWithOptions(id string, opt GroupUpdate) (ChatGroup, error) {
	if !ValidGroupID(id) {
		return ChatGroup{}, sql.ErrNoRows
	}
	name := strings.TrimSpace(opt.Name)
	topic := strings.TrimSpace(opt.Topic)
	if err := validGroupFields(name, topic, opt.Mode, opt.MaxRounds, opt.MemberIDs); err != nil {
		return ChatGroup{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return ChatGroup{}, err
	}
	defer tx.Rollback()
	var exists int
	if err := tx.QueryRow(`SELECT 1 FROM chat_groups WHERE id=? AND archived=0`, id).Scan(&exists); err != nil {
		return ChatGroup{}, err
	}
	for _, botID := range opt.MemberIDs {
		var ok int
		if err := tx.QueryRow(`SELECT 1 FROM bots WHERE id=? AND archived=0`, botID).Scan(&ok); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ChatGroup{}, ErrConflict
			}
			return ChatGroup{}, err
		}
	}
	ts := now()
	if _, err := tx.Exec(`UPDATE chat_groups SET name=?,topic=?,mode=?,max_rounds=?,updated_at=? WHERE id=?`,
		name, topic, opt.Mode, opt.MaxRounds, ts, id); err != nil {
		return ChatGroup{}, err
	}
	if _, err := tx.Exec(`DELETE FROM group_members WHERE group_id=?`, id); err != nil {
		return ChatGroup{}, err
	}
	for i, botID := range opt.MemberIDs {
		if _, err := tx.Exec(`INSERT INTO group_members(group_id,bot_id,position,joined_at) VALUES(?,?,?,?)`, id, botID, i, ts); err != nil {
			return ChatGroup{}, err
		}
	}
	var staleKeys []string
	if opt.AvatarImageID != nil {
		staleKeys, err = setGroupAvatarTx(tx, opt.Owner, id, *opt.AvatarImageID)
		if err != nil {
			return ChatGroup{}, err
		}
	}
	g, err := s.loadGroupTx(tx, id)
	if err != nil {
		return ChatGroup{}, err
	}
	if err := s.commitEvents(tx); err != nil {
		return ChatGroup{}, err
	}
	s.deleteMediaKeys(staleKeys...)
	return g, nil
}

func (s *Store) UpdateGroupUI(id string, pinned *bool) (ChatGroup, error) {
	return s.UpdateGroupUIConfig(id, "", pinned, nil)
}

func (s *Store) UpdateGroupUIConfig(id, owner string, pinned *bool, avatarImageID *string) (ChatGroup, error) {
	if !ValidGroupID(id) {
		return ChatGroup{}, sql.ErrNoRows
	}
	if pinned == nil && avatarImageID == nil {
		return s.Group(id)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return ChatGroup{}, err
	}
	defer tx.Rollback()
	var prevPinned bool
	if err := tx.QueryRow(`SELECT pinned FROM chat_groups WHERE id=? AND archived=0`, id).Scan(&prevPinned); err != nil {
		return ChatGroup{}, err
	}
	if pinned != nil && *pinned != prevPinned {
		if _, err := tx.Exec(`UPDATE chat_groups SET pinned=? WHERE id=? AND archived=0`, *pinned, id); err != nil {
			return ChatGroup{}, err
		}
		if err := syncPinnedPosition(tx, groupOrderSpec, id, *pinned); err != nil {
			return ChatGroup{}, err
		}
	}
	var staleKeys []string
	if avatarImageID != nil {
		staleKeys, err = setGroupAvatarTx(tx, owner, id, *avatarImageID)
		if err != nil {
			return ChatGroup{}, err
		}
	}
	g, err := s.loadGroupTx(tx, id)
	if err != nil {
		return ChatGroup{}, err
	}
	if err := s.commitEvents(tx); err != nil {
		return ChatGroup{}, err
	}
	s.deleteMediaKeys(staleKeys...)
	return g, nil
}

func (s *Store) ArchiveGroup(id string, archived bool) (ChatGroup, error) {
	if !ValidGroupID(id) {
		return ChatGroup{}, sql.ErrNoRows
	}
	tx, err := s.db.Begin()
	if err != nil {
		return ChatGroup{}, err
	}
	defer tx.Rollback()
	var exists int
	if err := tx.QueryRow(`SELECT 1 FROM chat_groups WHERE id=?`, id).Scan(&exists); err != nil {
		return ChatGroup{}, err
	}
	if archived {
		var busy bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM group_runs WHERE group_id=? AND state='running')`, id).Scan(&busy); err != nil {
			return ChatGroup{}, err
		}
		if busy {
			return ChatGroup{}, ErrConflict
		}
	}
	if _, err := tx.Exec(`UPDATE chat_groups SET archived=?,pinned=CASE WHEN ? THEN 0 ELSE pinned END WHERE id=?`, archived, archived, id); err != nil {
		return ChatGroup{}, err
	}
	g, err := s.loadGroupTx(tx, id)
	if err != nil {
		return ChatGroup{}, err
	}
	if err := s.commitEvents(tx); err != nil {
		return ChatGroup{}, err
	}
	return g, nil
}

func (s *Store) Groups() ([]ChatGroup, error) {
	rows, err := s.readDB().Query(`SELECT id FROM chat_groups WHERE archived=0 ORDER BY pinned DESC,length(id),id`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	out := make([]ChatGroup, 0, len(ids))
	for _, id := range ids {
		g, err := s.Group(id)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	savedOrder, err := loadOrderList(s.readDB(), groupOrderKey)
	if err != nil {
		return nil, err
	}
	applyCustomOrder(out, savedOrder, func(g ChatGroup) string { return g.ID }, func(g ChatGroup) bool { return g.Pinned })
	return out, nil
}

func (s *Store) Group(id string) (ChatGroup, error) {
	if !ValidGroupID(id) {
		return ChatGroup{}, sql.ErrNoRows
	}
	tx, err := s.readDB().Begin()
	if err != nil {
		return ChatGroup{}, err
	}
	defer tx.Rollback()
	return s.loadGroupTx(tx, id)
}

func (s *Store) loadGroupTx(q interface {
	QueryRow(string, ...any) *sql.Row
	Query(string, ...any) (*sql.Rows, error)
}, id string) (ChatGroup, error) {
	var g ChatGroup
	err := q.QueryRow(`SELECT id,name,topic,mode,max_rounds,pinned,archived FROM chat_groups WHERE id=?`, id).
		Scan(&g.ID, &g.Name, &g.Topic, &g.Mode, &g.MaxRounds, &g.Pinned, &g.Archived)
	if err != nil {
		return ChatGroup{}, err
	}
	var avatarID string
	if err := q.QueryRow(`SELECT value FROM settings WHERE key=?`, groupAvatarKey(id)).Scan(&avatarID); err == nil && ValidMediaID(avatarID) {
		g.AvatarImageID = avatarID
	}
	mRows, err := q.Query(`SELECT b.id,b.name,b.role,b.appearance,b.model_provider_id,b.model_id,b.reasoning_effort,b.pinned,b.archived
		FROM group_members m JOIN bots b ON b.id=m.bot_id
		WHERE m.group_id=? AND b.archived=0
		ORDER BY m.position ASC, length(b.id), b.id`, id)
	if err != nil {
		return ChatGroup{}, err
	}
	g.MemberIDs = make([]string, 0)
	g.Members = make([]Bot, 0)
	for mRows.Next() {
		var b Bot
		var app string
		if err := mRows.Scan(&b.ID, &b.Name, &b.Role, &app, &b.ModelProviderID, &b.ModelID, &b.ReasoningEffort, &b.Pinned, &b.Archived); err != nil {
			mRows.Close()
			return ChatGroup{}, err
		}
		b.Appearance = parseAppearance(app)
		g.MemberIDs = append(g.MemberIDs, b.ID)
		g.Members = append(g.Members, b)
	}
	if err := mRows.Err(); err != nil {
		mRows.Close()
		return ChatGroup{}, err
	}
	mRows.Close()

	var preview, lastAt string
	err = q.QueryRow(`SELECT substr(body,1,100),created_at FROM group_messages WHERE group_id=? AND deleted=0 AND state<>'queued' AND body<>'' ORDER BY id DESC LIMIT 1`, id).
		Scan(&preview, &lastAt)
	if err == nil {
		g.Preview = preview
		g.LastMessage = lastAt
	}

	var run GroupRun
	err = q.QueryRow(`SELECT id,group_id,trigger_message_id,state,current_round,max_rounds,created_at,updated_at FROM group_runs WHERE group_id=? AND state='running' ORDER BY rowid DESC LIMIT 1`, id).
		Scan(&run.ID, &run.GroupID, &run.TriggerMessageID, &run.State, &run.CurrentRound, &run.MaxRounds, &run.CreatedAt, &run.UpdatedAt)
	if err == nil {
		_ = q.QueryRow(`SELECT COUNT(*) FROM group_messages WHERE group_run_id=? AND sender_type='bot' AND deleted=0`, run.ID).Scan(&run.BotReplyCount)
		g.ActiveRun = &run
		runCopy := run
		g.LastRun = &runCopy
	} else {
		var lastRun GroupRun
		err = q.QueryRow(`SELECT id,group_id,trigger_message_id,state,current_round,max_rounds,created_at,updated_at FROM group_runs WHERE group_id=? ORDER BY rowid DESC LIMIT 1`, id).
			Scan(&lastRun.ID, &lastRun.GroupID, &lastRun.TriggerMessageID, &lastRun.State, &lastRun.CurrentRound, &lastRun.MaxRounds, &lastRun.CreatedAt, &lastRun.UpdatedAt)
		if err == nil {
			_ = q.QueryRow(`SELECT COUNT(*) FROM group_messages WHERE group_run_id=? AND sender_type='bot' AND deleted=0`, lastRun.ID).Scan(&lastRun.BotReplyCount)
			g.LastRun = &lastRun
		}
	}
	return g, nil
}

func (s *Store) GroupConversation(groupID string, before int64) (GroupConversation, error) {
	g, err := s.Group(groupID)
	if err != nil || g.Archived {
		if err == nil {
			err = sql.ErrNoRows
		}
		return GroupConversation{}, err
	}
	const pageSize = 30
	msgs, err := s.queryGroupMessages(groupID, before, pageSize+1)
	if err != nil {
		return GroupConversation{}, err
	}
	var nextBefore int64
	if len(msgs) > pageSize {
		msgs = msgs[1:]
		nextBefore = msgs[0].ID
	}
	return GroupConversation{
		ID:         groupID,
		Group:      g,
		Messages:   msgs,
		NextBefore: nextBefore,
	}, nil
}

func (s *Store) queryGroupMessages(groupID string, before int64, limit int) ([]GroupMessage, error) {
	query := `SELECT m.id,m.group_id,m.sender_type,COALESCE(m.sender_bot_id,''),COALESCE(m.task_id,''),COALESCE(m.group_run_id,''),m.round,m.body,m.state,m.status_text,m.created_at,
		COALESCE(b.observed_url,''),COALESCE(b.evidence,''),
		COALESCE(p.source_url,''),COALESCE(p.width,0),COALESCE(p.height,0),
		EXISTS(SELECT 1 FROM task_events WHERE task_id=m.task_id AND type='workspace_screenshot'),
		EXISTS(SELECT 1 FROM task_events WHERE task_id=m.task_id AND type='host_screenshot'),
		COALESCE(f.name,''),COALESCE(f.size_bytes,0),
		COALESCE((SELECT json_group_array(json_object('name',name,'size',size)) FROM (SELECT name,size_bytes AS size FROM chat_attachments WHERE task_id=m.task_id AND position>0 ORDER BY position)),'[]'),
		CASE WHEN m.state IN ('running','waiting_user','manual','pausing') AND m.task_id IS NOT NULL THEN COALESCE((SELECT message FROM task_events WHERE task_id=m.task_id ORDER BY id DESC LIMIT 1),'') ELSE '' END,
		CASE WHEN m.task_id IS NOT NULL THEN COALESCE((SELECT message FROM task_events WHERE task_id=m.task_id AND type='assistant_notice' ORDER BY id DESC LIMIT 1),'') ELSE '' END
	FROM group_messages m
	LEFT JOIN browse_artifacts b ON b.task_id=m.task_id
	LEFT JOIN public_screenshots p ON p.task_id=m.task_id
	LEFT JOIN chat_attachments f ON f.task_id=m.task_id AND f.position=0
	WHERE m.group_id=? AND m.deleted=0`
	args := []any{groupID}
	if before > 0 {
		query += ` AND m.id<?`
		args = append(args, before)
	}
	query += ` ORDER BY m.id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.readDB().Query(query, args...)
	if err != nil {
		return nil, err
	}
	var out []GroupMessage
	for rows.Next() {
		var m GroupMessage
		var shot ScreenshotInfo
		var attachment AttachmentInfo
		var extraJSON string
		if err := rows.Scan(&m.ID, &m.GroupID, &m.SenderType, &m.SenderBotID, &m.TaskID, &m.GroupRunID, &m.Round, &m.Body, &m.State, &m.StatusText, &m.CreatedAt,
			&m.Browse, &m.Evidence,
			&shot.URL, &shot.Width, &shot.Height, &shot.Workspace, &shot.Host,
			&attachment.Name, &attachment.Size, &extraJSON,
			&m.Progress, &m.Notice); err != nil {
			rows.Close()
			return nil, err
		}
		if shot.URL != "" {
			m.Screenshot = &shot
		}
		if err := applyAttachmentInfo(&m.Attachment, &m.Attachments, attachment, extraJSON); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	slices.Reverse(out)

	msgIDs := make([]int64, len(out))
	userMsgIDs := make([]int64, 0, len(out))
	taskIDs := make([]string, 0, len(out))
	for i := range out {
		msgIDs[i] = out[i].ID
		if out[i].SenderType == "user" {
			userMsgIDs = append(userMsgIDs, out[i].ID)
		}
		if out[i].TaskID != "" {
			taskIDs = append(taskIDs, out[i].TaskID)
		}
	}
	images, err := s.groupMessageImageInfosBatch(msgIDs)
	if err != nil {
		return nil, err
	}
	files, err := s.groupMessageFileInfosBatch(msgIDs)
	if err != nil {
		return nil, err
	}
	quotes, err := s.groupMessageQuotesBatch(userMsgIDs)
	if err != nil {
		return nil, err
	}
	notices, steps, exchanges, err := s.hydrateTaskChatDetails(taskIDs)
	if err != nil {
		return nil, err
	}
	prompts, receipts, err := s.latestTaskInputEventsBatch(taskIDs)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].InputImages = images[out[i].ID]
		out[i].InputFiles = files[out[i].ID]
		if out[i].SenderType == "user" {
			out[i].Quote = quotes[out[i].ID]
			if out[i].Quote == nil && out[i].State == "queued" {
				if meta, mErr := loadGroupQueueMeta(s.readDB(), out[i].ID); mErr == nil {
					out[i].Quote = meta.Quote
				}
			}
		}
		if tid := out[i].TaskID; tid != "" {
			out[i].Notices = notices[tid]
			out[i].Steps = steps[tid]
			if out[i].State == "waiting_user" {
				out[i].PendingInput = prompts[tid]
			}
			out[i].InputReceipt = receipts[tid]
			out[i].Exchanges = exchanges[tid]
		}
	}
	return out, nil
}

func parseMentionsFromText(body string, members []Bot) []string {
	var out []string
	// Restrict word-boundary checks to ASCII identifier chars so email-like
	// tokens (name@bot) and partial ASCII handles (@bot1) stay excluded while
	// natural Chinese phrasing (e.g. 请@研究助手帮我) still matches.
	isASCIIWord := func(r rune) bool {
		return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_'
	}
	body = strings.ToLower(body)
	for start := 0; start < len(body); {
		at := strings.IndexByte(body[start:], '@')
		if at < 0 {
			break
		}
		at += start
		start = at + 1
		prev, _ := utf8.DecodeLastRuneInString(body[:at])
		if at > 0 && isASCIIWord(prev) {
			continue
		}
		var best Bot
		bestLen := 0
		for _, member := range members {
			name := strings.ToLower(member.Name)
			if len(name) <= bestLen || !strings.HasPrefix(body[start:], name) {
				continue
			}
			next, _ := utf8.DecodeRuneInString(body[start+len(name):])
			if !isASCIIWord(next) {
				best, bestLen = member, len(name)
			}
		}
		if bestLen != 0 {
			start += bestLen
			if !slices.Contains(out, best.ID) {
				out = append(out, best.ID)
			}
		}
	}
	return out
}

func mergeTargets(explicit []string, text string, members []Bot) []string {
	memberSet := make(map[string]bool, len(members))
	for _, m := range members {
		memberSet[m.ID] = true
	}
	var targets []string
	for _, id := range explicit {
		if memberSet[id] && !slices.Contains(targets, id) {
			targets = append(targets, id)
		}
	}
	if len(targets) == 0 {
		return parseMentionsFromText(text, members)
	}
	return targets
}

func (s *Store) SubmitGroupMessage(groupID, owner, key, body string, mentions []string, imageIDs []string, modelEnabled bool) (GroupRun, GroupMessage, []string, error) {
	return s.SubmitGroupMessageWithMedia(groupID, owner, key, body, mentions, imageIDs, nil, modelEnabled)
}

func (s *Store) SubmitGroupMessageWithMedia(groupID, owner, key, body string, mentions []string, imageIDs, fileIDs []string, modelEnabled bool, quotes ...*MessageQuote) (GroupRun, GroupMessage, []string, error) {
	run, msg, active, _, err := s.submitGroupMessage(groupID, owner, key, body, mentions, imageIDs, fileIDs, modelEnabled, false, quotes...)
	return run, msg, active, err
}

// QueueGroupMessageWithMedia appends a user message to the group's queue when a
// discussion (or prior queued message) is already active, or starts it right away if idle.
func (s *Store) QueueGroupMessageWithMedia(groupID, owner, key, body string, mentions []string, imageIDs, fileIDs []string, modelEnabled bool, quotes ...*MessageQuote) (GroupRun, GroupMessage, []string, bool, error) {
	return s.submitGroupMessage(groupID, owner, key, body, mentions, imageIDs, fileIDs, modelEnabled, true, quotes...)
}

func (s *Store) submitGroupMessage(groupID, owner, key, body string, mentions []string, imageIDs, fileIDs []string, modelEnabled, queueWhenBusy bool, quotes ...*MessageQuote) (GroupRun, GroupMessage, []string, bool, error) {
	if !modelEnabled {
		return GroupRun{}, GroupMessage{}, nil, false, ErrChatUnavailable
	}
	if !ValidGroupID(groupID) {
		return GroupRun{}, GroupMessage{}, nil, false, sql.ErrNoRows
	}
	if strings.HasPrefix(key, "internal:") {
		return GroupRun{}, GroupMessage{}, nil, false, ErrConflict
	}
	quote, err := optionalMessageQuote(quotes)
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, false, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, false, err
	}
	defer tx.Rollback()

	var existingID int64
	var existingGroupID, existingBody, existingState, existingCreatedAt string
	err = tx.QueryRow(`SELECT id,group_id,body,state,created_at FROM group_messages WHERE client_request_id=?`, key).
		Scan(&existingID, &existingGroupID, &existingBody, &existingState, &existingCreatedAt)
	if err == nil {
		sameImages, imgErr := s.groupMessageImagesEqualTx(tx, existingID, imageIDs)
		if imgErr != nil {
			return GroupRun{}, GroupMessage{}, nil, false, imgErr
		}
		sameFiles, fileErr := s.groupMessageFilesEqualTx(tx, existingID, fileIDs)
		if fileErr != nil {
			return GroupRun{}, GroupMessage{}, nil, false, fileErr
		}
		existingQuote, qErr := groupMessageQuoteTx(tx, existingID)
		if qErr != nil {
			return GroupRun{}, GroupMessage{}, nil, false, qErr
		}
		if existingQuote == nil && existingState == "queued" {
			if meta, mErr := loadGroupQueueMeta(tx, existingID); mErr == nil {
				existingQuote = meta.Quote
			}
		}
		if existingGroupID != groupID || existingBody != body || !sameImages || !sameFiles || !messageQuotesEqual(existingQuote, quote) {
			return GroupRun{}, GroupMessage{}, nil, false, ErrConflict
		}
		var run GroupRun
		_ = tx.QueryRow(`SELECT id,group_id,trigger_message_id,state,current_round,max_rounds,created_at,updated_at FROM group_runs WHERE trigger_message_id=?`, existingID).
			Scan(&run.ID, &run.GroupID, &run.TriggerMessageID, &run.State, &run.CurrentRound, &run.MaxRounds, &run.CreatedAt, &run.UpdatedAt)
		return run, GroupMessage{ID: existingID, GroupID: groupID, SenderType: "user", Body: existingBody, Quote: existingQuote, State: existingState, CreatedAt: existingCreatedAt}, nil, existingState == "queued", nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return GroupRun{}, GroupMessage{}, nil, false, err
	}

	g, err := s.loadGroupTx(tx, groupID)
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, false, err
	}
	if g.Archived || len(g.Members) == 0 {
		return GroupRun{}, GroupMessage{}, nil, false, ErrConflict
	}

	if queueWhenBusy {
		var hasQueued bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM group_messages WHERE group_id=? AND sender_type='user' AND state='queued' AND deleted=0)`, groupID).Scan(&hasQueued); err != nil {
			return GroupRun{}, GroupMessage{}, nil, false, err
		}
		if g.ActiveRun != nil || hasQueued {
			ts := now()
			res, err := tx.Exec(`INSERT INTO group_messages(group_id,client_request_id,sender_type,body,state,status_text,created_at) VALUES(?,?,'user',?,'queued','排队等待中',?)`,
				groupID, key, body, ts)
			if err != nil {
				return GroupRun{}, GroupMessage{}, nil, false, err
			}
			userMsgID, err := res.LastInsertId()
			if err != nil {
				return GroupRun{}, GroupMessage{}, nil, false, err
			}
			imgBytes, err := s.bindImagesToGroupMessageTx(tx, owner, userMsgID, imageIDs)
			if err != nil {
				return GroupRun{}, GroupMessage{}, nil, false, err
			}
			fileBytes, err := s.bindFilesToGroupMessageTx(tx, owner, userMsgID, fileIDs)
			if err != nil {
				return GroupRun{}, GroupMessage{}, nil, false, err
			}
			if imgBytes+fileBytes > s.limits.ChatMessageMaxTotalBytes {
				return GroupRun{}, GroupMessage{}, nil, false, ErrTooLarge
			}
			if err := saveGroupQueueMetaTx(tx, userMsgID, mentions, quote); err != nil {
				return GroupRun{}, GroupMessage{}, nil, false, err
			}
			if err := emitGroupRunChangedTx(tx, groupID); err != nil {
				return GroupRun{}, GroupMessage{}, nil, false, err
			}
			if err := s.commitEvents(tx); err != nil {
				return GroupRun{}, GroupMessage{}, nil, false, err
			}
			var activeRun GroupRun
			if g.ActiveRun != nil {
				activeRun = *g.ActiveRun
			}
			return activeRun, GroupMessage{ID: userMsgID, GroupID: groupID, SenderType: "user", Body: body, Quote: quote, State: "queued", StatusText: "排队等待中", CreatedAt: ts}, nil, true, nil
		}
	}

	// Supersede any existing running group runs and cancel queued tasks from them.
	supersededActive, err := stopGroupRunsTx(tx, groupID)
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, false, err
	}

	ts := now()
	res, err := tx.Exec(`INSERT INTO group_messages(group_id,client_request_id,sender_type,body,state,status_text,created_at) VALUES(?,?,'user',?,'succeeded','',?)`,
		groupID, key, body, ts)
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, false, err
	}
	userMsgID, err := res.LastInsertId()
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, false, err
	}
	imgBytes, err := s.bindImagesToGroupMessageTx(tx, owner, userMsgID, imageIDs)
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, false, err
	}
	fileBytes, err := s.bindFilesToGroupMessageTx(tx, owner, userMsgID, fileIDs)
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, false, err
	}
	if imgBytes+fileBytes > s.limits.ChatMessageMaxTotalBytes {
		return GroupRun{}, GroupMessage{}, nil, false, ErrTooLarge
	}

	run, err := s.startGroupRunForMessageTx(tx, g, userMsgID, body, mentions, quote, ts)
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, false, err
	}
	if err := s.commitTaskAndEvents(tx); err != nil {
		return GroupRun{}, GroupMessage{}, nil, false, err
	}
	return run, GroupMessage{ID: userMsgID, GroupID: groupID, SenderType: "user", Body: body, Quote: quote, State: "succeeded", CreatedAt: ts}, supersededActive, false, nil
}

func (s *Store) startGroupRunForMessageTx(tx *sql.Tx, g ChatGroup, userMsgID int64, body string, mentions []string, quote *MessageQuote, ts string) (GroupRun, error) {
	targets := mergeTargets(mentions, body, g.Members)
	pinSingle := len(targets) == 1
	if len(targets) == 0 {
		for _, m := range g.Members {
			targets = append(targets, m.ID)
		}
	}

	nextBot := targets[0]
	rest := targets[1:]
	pendingJSON, _ := json.Marshal(rest)
	run := GroupRun{
		ID:               ID(),
		GroupID:          g.ID,
		TriggerMessageID: userMsgID,
		State:            "running",
		CurrentRound:     1,
		MaxRounds:        g.MaxRounds,
		CreatedAt:        ts,
		UpdatedAt:        ts,
	}
	if _, err := tx.Exec(`INSERT INTO group_runs(id,group_id,trigger_message_id,state,current_round,max_rounds,pin_single_bot,pending_bots,last_bot_id,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		run.ID, g.ID, userMsgID, run.State, run.CurrentRound, run.MaxRounds, pinSingle, string(pendingJSON), nextBot, ts, ts); err != nil {
		return GroupRun{}, err
	}

	promptGoal := body
	if strings.TrimSpace(promptGoal) == "" {
		promptGoal = "请结合群聊中的图片与讨论内容回复。"
	}
	firstTask, err := s.dispatchGroupBotTx(tx, g.ID, run.ID, 1, 1, nextBot, promptGoal)
	if err != nil {
		return GroupRun{}, err
	}
	if err := saveMessageQuoteTx(tx, firstTask.ID, quote); err != nil {
		return GroupRun{}, err
	}
	return run, nil
}

func emitGroupRunChangedTx(tx *sql.Tx, groupID string) error {
	var taskID string
	err := tx.QueryRow(`SELECT task_id FROM group_task_links WHERE group_id=? ORDER BY group_message_id DESC LIMIT 1`, groupID).Scan(&taskID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return event(tx, taskID, "group_run_changed", "")
}

func reappendGroupMessageTx(tx *sql.Tx, msgID int64, newState, newStatus, newCreatedAt string) (int64, string, groupQueueMeta, error) {
	var groupID string
	var reqKey sql.NullString
	var body, createdAt string
	if err := tx.QueryRow(`SELECT group_id,client_request_id,body,created_at FROM group_messages WHERE id=?`, msgID).
		Scan(&groupID, &reqKey, &body, &createdAt); err != nil {
		return 0, "", groupQueueMeta{}, err
	}
	meta, err := loadGroupQueueMeta(tx, msgID)
	if err != nil {
		return 0, "", groupQueueMeta{}, err
	}
	if err := deleteGroupQueueMetaTx(tx, msgID); err != nil {
		return 0, "", groupQueueMeta{}, err
	}
	if newCreatedAt == "" {
		newCreatedAt = createdAt
	}
	if _, err := tx.Exec(`UPDATE group_messages SET client_request_id=NULL WHERE id=?`, msgID); err != nil {
		return 0, "", groupQueueMeta{}, err
	}
	res, err := tx.Exec(`INSERT INTO group_messages(group_id,client_request_id,sender_type,body,state,status_text,created_at) VALUES(?,?,'user',?,?,?,?)`,
		groupID, reqKey, body, newState, newStatus, newCreatedAt)
	if err != nil {
		return 0, "", groupQueueMeta{}, err
	}
	newID, err := res.LastInsertId()
	if err != nil {
		return 0, "", groupQueueMeta{}, err
	}
	if _, err := tx.Exec(`UPDATE group_message_images SET group_message_id=? WHERE group_message_id=?`, newID, msgID); err != nil {
		return 0, "", groupQueueMeta{}, err
	}
	if _, err := tx.Exec(`UPDATE group_message_files SET group_message_id=? WHERE group_message_id=?`, newID, msgID); err != nil {
		return 0, "", groupQueueMeta{}, err
	}
	if _, err := tx.Exec(`DELETE FROM group_messages WHERE id=?`, msgID); err != nil {
		return 0, "", groupQueueMeta{}, err
	}
	if newState == "queued" {
		if err := saveGroupQueueMetaTx(tx, newID, meta.Mentions, meta.Quote); err != nil {
			return 0, "", groupQueueMeta{}, err
		}
	}
	return newID, body, meta, nil
}

func reorderQueuedGroupMessagesAfterTx(tx *sql.Tx, groupID string, promotedID int64) error {
	rows, err := tx.Query(`SELECT id FROM group_messages
		WHERE group_id=? AND sender_type='user' AND state='queued' AND deleted=0 AND id < ?
		ORDER BY id ASC`, groupID, promotedID)
	if err != nil {
		return err
	}
	var oldIDs []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		oldIDs = append(oldIDs, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, oldID := range oldIDs {
		if _, _, _, err := reappendGroupMessageTx(tx, oldID, "queued", "排队等待中", ""); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) promoteQueuedGroupMessageTx(tx *sql.Tx, g ChatGroup, msgID int64, ts string) (GroupRun, GroupMessage, error) {
	newID, body, meta, err := reappendGroupMessageTx(tx, msgID, "succeeded", "", ts)
	if err != nil {
		return GroupRun{}, GroupMessage{}, err
	}
	if err := reorderQueuedGroupMessagesAfterTx(tx, g.ID, newID); err != nil {
		return GroupRun{}, GroupMessage{}, err
	}
	run, err := s.startGroupRunForMessageTx(tx, g, newID, body, meta.Mentions, meta.Quote, ts)
	if err != nil {
		return GroupRun{}, GroupMessage{}, err
	}
	return run, GroupMessage{
		ID:         newID,
		GroupID:    g.ID,
		SenderType: "user",
		Body:       body,
		Quote:      meta.Quote,
		State:      "succeeded",
		CreatedAt:  ts,
	}, nil
}

func (s *Store) PromoteQueuedGroupMessage(groupID string, msgID int64) (GroupRun, GroupMessage, []string, error) {
	if !ValidGroupID(groupID) {
		return GroupRun{}, GroupMessage{}, nil, sql.ErrNoRows
	}
	tx, err := s.db.Begin()
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, err
	}
	defer tx.Rollback()

	g, err := s.loadGroupTx(tx, groupID)
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, err
	}
	if g.Archived || len(g.Members) == 0 {
		return GroupRun{}, GroupMessage{}, nil, ErrConflict
	}
	var state string
	err = tx.QueryRow(`SELECT state FROM group_messages WHERE id=? AND group_id=? AND sender_type='user' AND deleted=0`, msgID, groupID).Scan(&state)
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, err
	}
	if state != "queued" {
		return GroupRun{}, GroupMessage{}, nil, ErrConflict
	}

	supersededActive, err := stopGroupRunsTx(tx, groupID)
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, err
	}
	ts := now()
	run, msg, err := s.promoteQueuedGroupMessageTx(tx, g, msgID, ts)
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, err
	}
	if err := s.commitTaskAndEvents(tx); err != nil {
		return GroupRun{}, GroupMessage{}, nil, err
	}
	return run, msg, supersededActive, nil
}

func (s *Store) DequeueGroupMessage(groupID string, msgID int64, owner string) (DequeuedGroupMessage, error) {
	if !ValidGroupID(groupID) {
		return DequeuedGroupMessage{}, sql.ErrNoRows
	}
	tx, err := s.db.Begin()
	if err != nil {
		return DequeuedGroupMessage{}, err
	}
	defer tx.Rollback()

	var body, state string
	err = tx.QueryRow(`SELECT body,state FROM group_messages WHERE id=? AND group_id=? AND sender_type='user' AND deleted=0`, msgID, groupID).Scan(&body, &state)
	if err != nil {
		return DequeuedGroupMessage{}, err
	}
	if state != "queued" {
		return DequeuedGroupMessage{}, ErrConflict
	}
	meta, err := loadGroupQueueMeta(tx, msgID)
	if err != nil {
		return DequeuedGroupMessage{}, err
	}
	if err := deleteGroupQueueMetaTx(tx, msgID); err != nil {
		return DequeuedGroupMessage{}, err
	}
	imgs, err := s.reclaimGroupMessageImagesTx(tx, owner, msgID)
	if err != nil {
		return DequeuedGroupMessage{}, err
	}
	files, err := s.reclaimGroupMessageFilesTx(tx, owner, msgID)
	if err != nil {
		return DequeuedGroupMessage{}, err
	}
	if _, err := tx.Exec(`UPDATE group_messages SET deleted=1, state='cancelled', client_request_id=NULL WHERE id=?`, msgID); err != nil {
		return DequeuedGroupMessage{}, err
	}
	if err := emitGroupRunChangedTx(tx, groupID); err != nil {
		return DequeuedGroupMessage{}, err
	}
	if err := s.commitEvents(tx); err != nil {
		return DequeuedGroupMessage{}, err
	}
	return DequeuedGroupMessage{
		Text:     body,
		Mentions: meta.Mentions,
		Quote:    meta.Quote,
		Images:   imgs,
		Files:    files,
	}, nil
}

func (s *Store) DeleteQueuedGroupMessage(groupID string, msgID int64) error {
	if !ValidGroupID(groupID) {
		return sql.ErrNoRows
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var state string
	err = tx.QueryRow(`SELECT state FROM group_messages WHERE id=? AND group_id=? AND sender_type='user' AND deleted=0`, msgID, groupID).Scan(&state)
	if err != nil {
		return err
	}
	if state != "queued" {
		return ErrConflict
	}
	if err := deleteGroupQueueMetaTx(tx, msgID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE group_messages SET deleted=1, state='cancelled', client_request_id=NULL WHERE id=?`, msgID); err != nil {
		return err
	}
	if err := emitGroupRunChangedTx(tx, groupID); err != nil {
		return err
	}
	return s.commitEvents(tx)
}

func (s *Store) dispatchGroupBotTx(tx *sql.Tx, groupID, runID string, round, seq int, botID, goal string) (Task, error) {
	key := fmt.Sprintf("internal:group:%s:%d:%d:%s", runID, round, seq, botID)
	t, err := s.submitTaskCoreTx(tx, key, newChatTask(botID, goal, ""), false)
	if err != nil {
		return Task{}, err
	}
	res, err := tx.Exec(`INSERT INTO group_messages(group_id,sender_type,sender_bot_id,task_id,group_run_id,round,body,state,status_text,created_at) VALUES(?,?,?,?,?,?,?,'queued','等待轮次执行',?)`,
		groupID, "bot", botID, t.ID, runID, round, "", t.Created)
	if err != nil {
		return Task{}, err
	}
	msgID, err := res.LastInsertId()
	if err != nil {
		return Task{}, err
	}
	if _, err := tx.Exec(`INSERT INTO group_task_links(task_id,group_id,group_run_id,group_message_id) VALUES(?,?,?,?)`,
		t.ID, groupID, runID, msgID); err != nil {
		return Task{}, err
	}
	return t, nil
}

func stopGroupRunsTx(tx *sql.Tx, groupID string) ([]string, error) {
	ts := now()
	if _, err := tx.Exec(`UPDATE group_runs SET state='stopped',pending_bots='[]',updated_at=? WHERE group_id=? AND state='running'`, ts, groupID); err != nil {
		return nil, err
	}
	// Cancel queued tasks tied to stopped runs directly in DB.
	rows, err := tx.Query(`SELECT t.id,t.version FROM group_task_links l JOIN tasks t ON t.id=l.task_id WHERE l.group_id=? AND t.state IN ('queued','running','waiting_user','manual','pausing')`, groupID)
	if err != nil {
		return nil, err
	}
	var queued []string
	var activeIDs []string
	for rows.Next() {
		var id string
		var ver int
		if err := rows.Scan(&id, &ver); err != nil {
			rows.Close()
			return nil, err
		}
		queued = append(queued, id)
	}
	rows.Close()
	for _, id := range queued {
		t, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=?`, id))
		if err != nil {
			continue
		}
		if t.State == "queued" {
			if _, err := transition(tx, t, "cancelled", "群聊讨论已停止"); err != nil {
				return nil, err
			}
		} else if t.State == "running" || t.State == "waiting_user" || t.State == "manual" || t.State == "pausing" {
			activeIDs = append(activeIDs, t.ID)
		}
	}
	return activeIDs, nil
}

func (s *Store) StopGroupRun(groupID string) ([]string, error) {
	if !ValidGroupID(groupID) {
		return nil, sql.ErrNoRows
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var exists int
	if err := tx.QueryRow(`SELECT 1 FROM chat_groups WHERE id=? AND archived=0`, groupID).Scan(&exists); err != nil {
		return nil, err
	}
	activeIDs, err := stopGroupRunsTx(tx, groupID)
	if err != nil {
		return nil, err
	}
	if err := s.commitTaskAndEvents(tx); err != nil {
		return nil, err
	}
	return activeIDs, nil
}

func (s *Store) ContinueGroupRun(groupID string, modelEnabled bool) (GroupRun, error) {
	if !modelEnabled {
		return GroupRun{}, ErrChatUnavailable
	}
	if !ValidGroupID(groupID) {
		return GroupRun{}, sql.ErrNoRows
	}
	tx, err := s.db.Begin()
	if err != nil {
		return GroupRun{}, err
	}
	defer tx.Rollback()

	g, err := s.loadGroupTx(tx, groupID)
	if err != nil || g.Archived || len(g.Members) == 0 {
		if err == nil {
			err = ErrConflict
		}
		return GroupRun{}, err
	}
	if g.ActiveRun != nil {
		return *g.ActiveRun, nil
	}

	var lastMsgID int64
	var lastBotID string
	err = tx.QueryRow(`SELECT id,COALESCE(sender_bot_id,'') FROM group_messages WHERE group_id=? AND deleted=0 ORDER BY id DESC LIMIT 1`, groupID).
		Scan(&lastMsgID, &lastBotID)
	if err != nil {
		return GroupRun{}, ErrConflict
	}

	order := make([]string, 0, len(g.Members))
	start := 0
	for i, m := range g.Members {
		if m.ID == lastBotID {
			start = (i + 1) % len(g.Members)
			break
		}
	}
	for i := 0; i < len(g.Members); i++ {
		order = append(order, g.Members[(start+i)%len(g.Members)].ID)
	}
	nextBot := order[0]
	pendingJSON, _ := json.Marshal(order[1:])
	ts := now()
	run := GroupRun{
		ID:               ID(),
		GroupID:          groupID,
		TriggerMessageID: lastMsgID,
		State:            "running",
		CurrentRound:     1,
		MaxRounds:        1,
		CreatedAt:        ts,
		UpdatedAt:        ts,
	}
	if _, err := tx.Exec(`INSERT INTO group_runs(id,group_id,trigger_message_id,state,current_round,max_rounds,pin_single_bot,pending_bots,last_bot_id,created_at,updated_at) VALUES(?,?,?,?,?,?,0,?,?,?,?)`,
		run.ID, groupID, lastMsgID, run.State, run.CurrentRound, run.MaxRounds, string(pendingJSON), nextBot, ts, ts); err != nil {
		return GroupRun{}, err
	}
	if _, err := s.dispatchGroupBotTx(tx, groupID, run.ID, 1, 1, nextBot, "请基于以上群聊讨论继续深入或补充你的观点。"); err != nil {
		return GroupRun{}, err
	}
	if err := s.commitTaskAndEvents(tx); err != nil {
		return GroupRun{}, err
	}
	return run, nil
}

func (s *Store) AdvanceGroupRun(taskID string, endRequested bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var groupID, runID string
	var msgID int64
	err = tx.QueryRow(`SELECT l.group_id,l.group_run_id,l.group_message_id FROM group_task_links l WHERE l.task_id=?
		AND NOT EXISTS (SELECT 1 FROM group_task_links newer WHERE newer.group_run_id=l.group_run_id AND newer.group_message_id>l.group_message_id)`, taskID).
		Scan(&groupID, &runID, &msgID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}

	var runState, pendingRaw, lastBot string
	var currentRound, maxRounds int
	var pinSingle bool
	err = tx.QueryRow(`SELECT state,current_round,max_rounds,pin_single_bot,pending_bots,last_bot_id FROM group_runs WHERE id=?`, runID).
		Scan(&runState, &currentRound, &maxRounds, &pinSingle, &pendingRaw, &lastBot)
	if err != nil || runState != "running" {
		return err
	}

	var taskState, senderBotID, replyBody string
	if err := tx.QueryRow(`SELECT t.state,m.sender_bot_id,m.body FROM tasks t JOIN group_messages m ON m.id=? WHERE t.id=?`, msgID, taskID).
		Scan(&taskState, &senderBotID, &replyBody); err != nil {
		return err
	}
	if taskState == "queued" || taskState == "running" || taskState == "waiting_user" || taskState == "manual" || taskState == "pausing" {
		return nil
	}

	ts := now()
	closeRun := func(state string) error {
		if _, err := tx.Exec(`UPDATE group_runs SET state=?,pending_bots='[]',updated_at=? WHERE id=?`, state, ts, runID); err != nil {
			return err
		}
		if state == "completed" {
			var nextQueuedID int64
			err := tx.QueryRow(`SELECT id FROM group_messages WHERE group_id=? AND sender_type='user' AND state='queued' AND deleted=0 ORDER BY id ASC LIMIT 1`, groupID).Scan(&nextQueuedID)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if err == nil {
				gFresh, gErr := s.loadGroupTx(tx, groupID)
				if gErr == nil && !gFresh.Archived && len(gFresh.Members) > 0 {
					if _, _, pErr := s.promoteQueuedGroupMessageTx(tx, gFresh, nextQueuedID, ts); pErr != nil {
						return pErr
					}
					if err := event(tx, taskID, "group_run_changed", ""); err != nil {
						return err
					}
					return s.commitTaskAndEvents(tx)
				}
			}
		}
		if err := event(tx, taskID, "group_run_changed", ""); err != nil {
			return err
		}
		return s.commitEvents(tx)
	}
	if taskState == "cancelled" || taskState == "interrupted" {
		return closeRun("stopped")
	}

	g, err := s.loadGroupTx(tx, groupID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err != nil || g.Archived || len(g.Members) == 0 {
		return closeRun("completed")
	}

	var pending []string
	_ = json.Unmarshal([]byte(pendingRaw), &pending)

	// Filter pending to active members.
	activeSet := make(map[string]bool, len(g.Members))
	for _, m := range g.Members {
		activeSet[m.ID] = true
	}
	filteredPending := make([]string, 0, len(pending))
	for _, id := range pending {
		if activeSet[id] {
			filteredPending = append(filteredPending, id)
		}
	}
	pending = filteredPending

	if endRequested {
		return closeRun("completed")
	}
	var totalTurns int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM group_messages WHERE group_run_id=? AND sender_type='bot'`, runID).Scan(&totalTurns); err != nil {
		return err
	}

	// Detect explicit @Bot mentions in this bot's reply (excluding self) and
	// prioritize them to respond next in the group chat.
	if taskState == "succeeded" && strings.TrimSpace(replyBody) != "" && (maxRounds == 0 || totalTurns < maxRounds*len(g.Members)) {
		mentioned := parseMentionsFromText(replyBody, g.Members)
		wasEmpty := len(pending) == 0
		prioritized := make([]string, 0, len(mentioned))
		for _, target := range mentioned {
			if target != senderBotID && !slices.Contains(prioritized, target) {
				prioritized = append(prioritized, target)
			}
		}
		if len(prioritized) > 0 {
			rest := make([]string, 0, len(pending))
			for _, id := range pending {
				if !slices.Contains(prioritized, id) {
					rest = append(rest, id)
				}
			}
			pending = append(prioritized, rest...)
			if pinSingle {
				pinSingle = false
			}
			if wasEmpty && (maxRounds == 0 || currentRound < maxRounds) {
				currentRound++
			}
		}
	}

	var nextBot string
	if len(pending) > 0 {
		nextBot = pending[0]
		pending = pending[1:]
	} else if g.Mode == "discuss" && !pinSingle && (maxRounds == 0 || currentRound < maxRounds) && taskState == "succeeded" {
		currentRound++
		start := 0
		for i, m := range g.Members {
			if m.ID == senderBotID {
				start = (i + 1) % len(g.Members)
				break
			}
		}
		roundList := make([]string, 0, len(g.Members))
		for i := 0; i < len(g.Members); i++ {
			roundList = append(roundList, g.Members[(start+i)%len(g.Members)].ID)
		}
		nextBot = roundList[0]
		pending = roundList[1:]
	}

	if nextBot == "" {
		return closeRun("completed")
	}

	nextPendingJSON, _ := json.Marshal(pending)
	if _, err := tx.Exec(`UPDATE group_runs SET current_round=?,pin_single_bot=?,pending_bots=?,last_bot_id=?,updated_at=? WHERE id=?`,
		currentRound, pinSingle, string(nextPendingJSON), nextBot, ts, runID); err != nil {
		return err
	}
	goal := "请查看群聊中成员的最新消息并继续你的回复或协作。"
	if _, err := s.dispatchGroupBotTx(tx, groupID, runID, currentRound, totalTurns+1, nextBot, goal); err != nil {
		return err
	}
	return s.commitTaskAndEvents(tx)
}

func (s *Store) GroupRunFirstTask(runID string) (Task, error) {
	return scan(s.readDB().QueryRow(`SELECT `+columns+` FROM tasks WHERE id=(SELECT task_id FROM group_task_links WHERE group_run_id=? ORDER BY group_message_id ASC LIMIT 1)`, runID))
}

func (s *Store) IsGroupTask(taskID string) (bool, error) {
	var ok bool
	err := s.readDB().QueryRow(`SELECT EXISTS(SELECT 1 FROM group_task_links WHERE task_id=?)`, taskID).Scan(&ok)
	return ok, err
}

// GroupRunForTask reads run metadata even after the run has finished.
func (s *Store) GroupRunForTask(taskID string) (GroupRun, int64, error) {
	var run GroupRun
	var messageID int64
	err := s.readDB().QueryRow(`SELECT r.id,l.group_id,r.trigger_message_id,r.state,r.current_round,r.max_rounds,r.created_at,r.updated_at,l.group_message_id
		FROM group_task_links l JOIN group_runs r ON r.id=l.group_run_id WHERE l.task_id=?`, taskID).
		Scan(&run.ID, &run.GroupID, &run.TriggerMessageID, &run.State, &run.CurrentRound, &run.MaxRounds, &run.CreatedAt, &run.UpdatedAt, &messageID)
	return run, messageID, err
}

func (s *Store) GroupTaskContext(t Task, budget int) (GroupTaskInfo, error) {
	var info GroupTaskInfo
	run, msgID, err := s.GroupRunForTask(t.ID)
	if err != nil {
		return info, err
	}
	g, err := s.Group(run.GroupID)
	if err != nil {
		return info, err
	}
	info.Group, info.Run = g, run
	for _, m := range g.Members {
		if m.ID == t.BotID {
			info.BotRole = m.Role
			break
		}
	}
	if info.BotRole == "" {
		if b, err := s.Bot(t.BotID); err == nil {
			info.BotRole = b.Role
		}
	}
	queryLimit := max(60, len(g.Members)*2)
	all, err := s.queryGroupMessages(run.GroupID, msgID, queryLimit)
	if err != nil {
		return info, err
	}
	kept := make([]GroupMessage, 0, len(all))
	used := 0
	for i := len(all) - 1; i >= 0; i-- {
		m := all[i]
		if m.SenderType == "bot" && m.State != "succeeded" && m.Body == "" {
			continue
		}
		sz := len(m.Body) + len(m.Browse) + len(m.Evidence) + 128
		if m.Quote != nil {
			sz += len(m.Quote.Text) + len(m.Quote.SenderName) + 32
		}
		if used+sz > budget && len(kept) > 0 {
			break
		}
		used += sz
		kept = append(kept, m)
	}
	slices.Reverse(kept)
	info.History = kept
	return info, nil
}

func (s *Store) DeleteGroupMessage(groupID string, msgID int64) error {
	if !ValidGroupID(groupID) {
		return sql.ErrNoRows
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var busy bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM group_runs WHERE group_id=? AND state='running')`, groupID).Scan(&busy); err != nil {
		return err
	}
	if busy {
		return ErrConflict
	}
	res, err := tx.Exec(`UPDATE group_messages SET deleted=1 WHERE id=? AND group_id=?`, msgID, groupID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return s.commitEvents(tx)
}
