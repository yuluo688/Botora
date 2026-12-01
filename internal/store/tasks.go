package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

const columns = `id,bot_id,goal,state,version,run_id,message,created_at,updated_at,site,tabs,automate,CASE WHEN manual_profile=1 THEN 'profile' WHEN EXISTS(SELECT 1 FROM work_patches WHERE task_id=tasks.id) THEN 'patch' WHEN EXISTS(SELECT 1 FROM lesson_sessions WHERE task_id=tasks.id) THEN 'lesson' WHEN (automate=1 OR client_request_id LIKE 'internal:desktop:%') AND EXISTS(SELECT 1 FROM desktop_notes WHERE task_id=tasks.id) THEN 'desktop' ELSE kind END,COALESCE((SELECT message FROM task_events WHERE task_id=tasks.id AND type='assistant_notice' ORDER BY id DESC LIMIT 1),''),COALESCE((SELECT message FROM task_events WHERE task_id=tasks.id AND type='user_input_prompt' ORDER BY id DESC LIMIT 1),''),COALESCE((SELECT message FROM task_events WHERE task_id=tasks.id AND type='user_input_reply' ORDER BY id DESC LIMIT 1),'')`

func scan(row interface{ Scan(...any) error }) (Task, error) {
	var t Task
	var rawPrompt, rawReceipt string
	err := row.Scan(&t.ID, &t.BotID, &t.Goal, &t.State, &t.Version, &t.RunID, &t.Message, &t.Created, &t.Updated, &t.Site, &t.Tabs, &t.Automate, &t.Kind, &t.Notice, &rawPrompt, &rawReceipt)
	if t.State == "waiting_user" && rawPrompt != "" {
		t.PendingInput = parseUserInputPrompt(rawPrompt)
	}
	if rawReceipt != "" {
		t.InputReceipt = parseUserInputReceipt(rawReceipt)
	}
	return t, err
}

func (s *Store) Task(id string) (Task, error) {
	return scan(s.db.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=?`, id))
}

func (s *Store) TaskCounts() (map[string]int, error) {
	rows, err := s.db.Query(`SELECT state,COUNT(*) FROM tasks GROUP BY state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var state string
		var n int
		if err := rows.Scan(&state, &n); err != nil {
			return nil, err
		}
		out[state] = n
	}
	return out, rows.Err()
}

// PauseTaskAdmission serializes the idle check with every task insertion.
// Store uses one SQLite connection, so no insertion transaction can cross it.
func (s *Store) PauseTaskAdmission(force bool) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if !force {
		var pending bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks WHERE state IN ('queued','running','pausing','manual'))`).Scan(&pending); err != nil || pending {
			return false, err
		}
	}
	s.taskAdmissionPaused.Store(true)
	return true, nil
}

func (s *Store) TaskAdmissionPaused() bool { return s.taskAdmissionPaused.Load() }

func (s *Store) ResumeTaskAdmission() {
	s.taskAdmissionPaused.Store(false)
	s.tasks.notify()
}

func (s *Store) Bots() ([]Bot, error) {
	bots := make([]Bot, 0, 4)
	indexByID := make(map[string]int, 8)
	rows, err := s.db.Query(`SELECT id,name,role,appearance,model_provider_id,model_id,reasoning_effort,mcp_servers,skills,host_control,pinned FROM bots WHERE archived=0 ORDER BY pinned DESC,length(id),id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var b Bot
		var appearance, rawMCP, rawSkills string
		if err = rows.Scan(&b.ID, &b.Name, &b.Role, &appearance, &b.ModelProviderID, &b.ModelID, &b.ReasoningEffort, &rawMCP, &rawSkills, &b.HostControl, &b.Pinned); err != nil {
			rows.Close()
			return nil, err
		}
		b.Appearance = parseAppearance(appearance)
		b.MCPServers = parseStringList(rawMCP)
		b.Skills = parseStringList(rawSkills)
		b.HostControl = NormalizeHostControl(b.HostControl)
		indexByID[b.ID] = len(bots)
		bots = append(bots, b)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(bots) == 0 {
		return bots, nil
	}

	taskRows, err := s.db.Query(`SELECT ` + columns + ` FROM tasks WHERE id IN (
		SELECT (
			SELECT t.id FROM tasks t WHERE t.bot_id=b.id ORDER BY
				CASE WHEN t.state IN ('running','manual','waiting_user','pausing') THEN 0 WHEN t.state='queued' THEN 1 ELSE 2 END,
				CASE WHEN t.state='queued' THEN t.created_at END ASC, updated_at DESC, t.id LIMIT 1
		) FROM bots b WHERE b.archived=0
	)`)
	if err != nil {
		return nil, err
	}
	for taskRows.Next() {
		t, err := scan(taskRows)
		if err != nil {
			taskRows.Close()
			return nil, err
		}
		if idx, ok := indexByID[t.BotID]; ok {
			bots[idx].Task = &t
		}
	}
	if err = taskRows.Err(); err != nil {
		taskRows.Close()
		return nil, err
	}
	taskRows.Close()

	queueRows, err := s.db.Query(`SELECT bot_id,COUNT(*) FROM tasks WHERE state='queued' GROUP BY bot_id`)
	if err != nil {
		return nil, err
	}
	for queueRows.Next() {
		var botID string
		var queued int
		if err = queueRows.Scan(&botID, &queued); err != nil {
			queueRows.Close()
			return nil, err
		}
		if idx, ok := indexByID[botID]; ok {
			bots[idx].Queued = queued
		}
	}
	if err = queueRows.Err(); err != nil {
		queueRows.Close()
		return nil, err
	}
	queueRows.Close()

	previewRows, err := s.db.Query(`SELECT c.bot_id,CASE WHEN m.body<>'' THEN substr(m.body,1,100) WHEN EXISTS(SELECT 1 FROM chat_input_files WHERE task_id=m.task_id) THEN '[附件]' WHEN EXISTS(SELECT 1 FROM chat_input_images WHERE task_id=m.task_id) THEN '[图片]' ELSE '' END,m.created_at
		FROM conversations c
		JOIN bots b ON b.id=c.bot_id AND b.archived=0
		JOIN chat_messages m ON m.id=(SELECT id FROM chat_messages WHERE conversation_id=c.id AND deleted=0 ORDER BY id DESC LIMIT 1)`)
	if err != nil {
		return nil, err
	}
	for previewRows.Next() {
		var botID, preview, lastMsg string
		if err = previewRows.Scan(&botID, &preview, &lastMsg); err != nil {
			previewRows.Close()
			return nil, err
		}
		if idx, ok := indexByID[botID]; ok {
			bots[idx].Preview = preview
			bots[idx].LastMessage = lastMsg
		}
	}
	if err = previewRows.Err(); err != nil {
		previewRows.Close()
		return nil, err
	}
	previewRows.Close()
	return bots, nil
}

func (s *Store) Submit(botID, key, goal string) (Task, error) {
	return s.submit(key, Task{BotID: botID, Goal: goal, Kind: KindFixture})
}

// submit commits the user turn and queued task together. A retry returns the
// original task, even if a worker has already completed the response.
func (s *Store) submit(key string, wanted Task) (Task, error) {
	if strings.HasPrefix(key, "internal:") {
		return Task{}, ErrConflict
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	t, err := s.submitTx(tx, key, wanted)
	if err != nil {
		return t, err
	}
	return t, s.commitTaskAndEvents(tx)
}

func (s *Store) submitTx(tx *sql.Tx, key string, wanted Task) (Task, error) {
	return s.submitTaskCoreTx(tx, key, wanted, true)
}

func (s *Store) submitTaskCoreTx(tx *sql.Tx, key string, wanted Task, insertPrivateChat bool) (Task, error) {
	t, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE client_request_id=?`, key))
	if err == nil {
		if t.BotID != wanted.BotID || t.Goal != wanted.Goal || t.Site != wanted.Site || t.Tabs != wanted.Tabs || t.Kind != wanted.Kind || t.Automate != wanted.Automate {
			return Task{}, ErrConflict
		}
		return t, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Task{}, err
	}
	if s.TaskAdmissionPaused() {
		return Task{}, ErrUpdateInProgress
	}
	var exists int
	if err = tx.QueryRow(`SELECT 1 FROM bots WHERE id=? AND archived=0`, wanted.BotID).Scan(&exists); err != nil {
		return t, err
	}
	t = wanted
	t.ID, t.State, t.Version, t.Message, t.Created = ID(), "queued", 1, "排队等待中", now()
	t.Updated = t.Created
	kind := t.Kind
	if kind == KindProfile {
		kind = KindPreview
	} else if kind == KindPatch || kind == KindDesktop {
		kind = KindChat
	} else if kind == KindLesson {
		kind = KindChatBrowse
	}
	_, err = tx.Exec(`INSERT INTO tasks(id,bot_id,client_request_id,goal,state,version,run_id,message,created_at,updated_at,site,tabs,automate,kind,manual_profile) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, t.ID, t.BotID, key, t.Goal, t.State, t.Version, t.RunID, t.Message, t.Created, t.Updated, t.Site, t.Tabs, t.Automate, kind, t.Kind == KindProfile)
	if err != nil {
		return Task{}, err
	}
	if err = event(tx, t.ID, t.State, t.Message); err != nil {
		return Task{}, err
	}
	if t.IsChat() && insertPrivateChat {
		var thread string
		if err = tx.QueryRow(`SELECT id FROM conversations WHERE bot_id=?`, t.BotID).Scan(&thread); err != nil {
			return Task{}, err
		}
		if _, err = tx.Exec(`INSERT INTO chat_messages(conversation_id,task_id,role,body,created_at) VALUES(?,?,'user',?,?)`, thread, t.ID, t.Goal, t.Created); err != nil {
			return Task{}, err
		}
	}
	return t, nil
}

func (s *Store) Claim(ctx context.Context, botID string) (Task, error) {
	return s.claim(ctx, `bot_id=?`, []any{botID})
}

// ClaimNext picks the oldest eligible task without pinning a worker to a Bot.
// The scheduler supplies Bots whose previous runtime is still being cleaned up.
func (s *Store) ClaimNext(ctx context.Context, busy []string) (Task, error) {
	filter := `1=1`
	args := make([]any, 0, len(busy))
	if len(busy) != 0 {
		filter += ` AND bot_id NOT IN (` + strings.TrimSuffix(strings.Repeat("?,", len(busy)), ",") + `)`
		for _, id := range busy {
			args = append(args, id)
		}
	}
	return s.claim(ctx, filter, args)
}

func (s *Store) claim(ctx context.Context, filter string, args []any) (Task, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	t, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE state='queued' AND `+filter+`
 AND NOT EXISTS (SELECT 1 FROM routine_runs rr WHERE rr.task_id=tasks.id AND rr.retry_at>0)
 AND NOT EXISTS (SELECT 1 FROM tasks other WHERE other.bot_id=tasks.bot_id AND other.state IN ('running','waiting_user','pausing','manual'))
 ORDER BY created_at,id LIMIT 1`, args...))
	if err != nil {
		return t, err
	}
	t.RunID = ID()
	message := "正在准备浏览器页面"
	if t.Kind == KindChatBrowse && t.Site == "" {
		message = "正在查找公开网页"
	} else if t.Kind == KindChat {
		message = "正在思考"
	} else if t.Kind == KindPatch {
		message = "正在读取工作区文件"
	} else if t.Kind == KindDesktop {
		message = "正在准备文本编辑器"
	}
	t, err = transition(tx, t, "running", message)
	if err != nil {
		return t, err
	}
	if t.Kind == KindChat {
		if err := startAssistantJournal(tx, t.ID); err != nil {
			return t, err
		}
	}
	if err := startRoutineRun(tx, t.ID); err != nil {
		return t, err
	}
	return t, s.commitEvents(tx)
}

func (s *Store) Transition(id string, version int, state, message string) (Task, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	t, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=?`, id))
	if err != nil {
		return t, err
	}
	if t.Version != version {
		return t, ErrConflict
	}
	t, err = transition(tx, t, state, message)
	if err != nil {
		return t, err
	}
	if state == "succeeded" || state == "failed" || state == "cancelled" || state == "interrupted" {
		return t, s.commitTaskAndEvents(tx)
	}
	return t, s.commitEvents(tx)
}

func transition(tx *sql.Tx, t Task, state, message string) (Task, error) {
	if state == "running" && t.State != "running" && t.Notice != "" {
		if err := event(tx, t.ID, assistantNoticeEvent, ""); err != nil {
			return t, err
		}
		t.Notice = ""
	}
	if state != "waiting_user" {
		t.PendingInput = nil
	}
	t.State, t.Message, t.Updated = state, message, now()
	t.Version++
	if _, err := tx.Exec(`UPDATE tasks SET state=?,message=?,updated_at=?,version=?,run_id=? WHERE id=?`, t.State, t.Message, t.Updated, t.Version, t.RunID, t.ID); err != nil {
		return t, err
	}
	if _, err := tx.Exec(`UPDATE group_messages SET state=?,status_text=? WHERE task_id=?`, t.State, t.Message, t.ID); err != nil {
		return t, err
	}
	terminal := state == "succeeded" || state == "failed" || state == "cancelled" || state == "interrupted"
	if terminal {
		exchangeState := "failed"
		if state == "succeeded" {
			exchangeState = "succeeded"
		}
		if _, err := tx.Exec(`UPDATE bot_exchanges SET state=? WHERE delegated_task_id=?`, exchangeState, t.ID); err != nil {
			return t, err
		}
		if _, err := tx.Exec(`DELETE FROM assistant_checkpoints WHERE task_id=?`, t.ID); err != nil {
			return t, err
		}
	}
	if err := event(tx, t.ID, state, message); err != nil {
		return t, err
	}
	if terminal {
		return t, finishRoutineRun(tx, t)
	}
	return t, nil
}

func (s *Store) Recover() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT ` + columns + ` FROM tasks WHERE state IN ('running','waiting_user','pausing','manual')`)
	if err != nil {
		return err
	}
	var interrupted []Task
	for rows.Next() {
		t, e := scan(rows)
		if e != nil {
			rows.Close()
			return e
		}
		interrupted = append(interrupted, t)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	rows.Close()
	for _, t := range interrupted {
		canResume := t.CanResumeOnRestart()
		if t.Kind == KindChat {
			checkpoint, _, err := loadAssistantCheckpoint(tx, t.ID)
			if err != nil {
				return err
			}
			if t.PendingInput != nil && checkpoint.PromptID == t.PendingInput.PromptID {
				continue
			}
			if t.State != "running" && checkpoint.AwaitBrowser {
				if _, err := requeueTask(tx, t, "浏览器连接已断开，任务已排队核对页面状态并继续"); err != nil {
					return err
				}
				continue
			}
			// An already-running task from an older release may have changed
			// external state before the operation journal was introduced.
			canResume = canResume && checkpoint.JournalStarted
		}
		if canResume {
			if _, err := requeueTask(tx, t, "检测到上次执行中断，已排队从检查点继续"); err != nil {
				return err
			}
			continue
		}
		message := "浏览器现场已丢失，最后动作可能未确认；未自动重放"
		if t.Kind == KindChat || t.Kind == KindPatch {
			message = "服务重启，未完成的模型回复未自动重试"
		} else if t.Kind == KindDesktop {
			message = "服务重启，未完成的隔离编辑内容未保存；未自动重试"
		}
		if _, err = transition(tx, t, "interrupted", message); err != nil {
			return err
		}
		if t.Kind == KindChat {
			if err = cancelPendingSteersTx(tx, t.BotID, t.ID, "interrupted", "服务重启；关联的浏览器会话已断开，未自动继续"); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec(`UPDATE group_runs SET state='stopped',pending_bots='[]',updated_at=? WHERE state='running'
		AND NOT EXISTS(SELECT 1 FROM group_task_links l JOIN tasks t ON t.id=l.task_id
			WHERE l.group_run_id=group_runs.id AND t.state IN ('queued','waiting_user'))`, now()); err != nil {
		return err
	}
	if err := recoverPublications(tx); err != nil {
		return err
	}
	return s.commitTaskAndEvents(tx)
}

// Only the chat assistant journals mutations. Patch proposals and public
// browsing can reopen their inputs. An isolated editor or live human session
// has state that cannot be reconstructed securely after process loss.
func (t Task) CanResumeOnRestart() bool {
	return t.State == "running" && (t.Kind == KindChat || t.Kind == KindChatBrowse || t.Kind == KindPatch)
}

func (s *Store) RequeueInterruptedTask(id string, version int) (Task, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	t, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=?`, id))
	if err != nil {
		return t, err
	}
	if t.Version != version || !t.CanResumeOnRestart() {
		return t, ErrConflict
	}
	t, err = requeueTask(tx, t, "服务停止，已排队从检查点继续")
	if err != nil {
		return t, err
	}
	return t, s.commitTaskAndEvents(tx)
}

func requeueTask(tx *sql.Tx, t Task, message string) (Task, error) {
	if t.Kind == KindChat {
		checkpoint, _, err := loadAssistantCheckpoint(tx, t.ID)
		if err != nil {
			return t, err
		}
		if err := saveAssistantCheckpoint(tx, t.ID, checkpoint, true); err != nil {
			return t, err
		}
	}
	t.RunID = ""
	return transition(tx, t, "queued", message)
}

func event(tx *sql.Tx, id, kind, message string) error {
	_, err := tx.Exec(`INSERT INTO task_events(task_id,type,message,time) VALUES(?,?,?,?)`, id, kind, message, now())
	return err
}

func (s *Store) Event(id, kind, message string) error {
	if _, err := s.db.Exec(`INSERT INTO task_events(task_id,type,message,time) VALUES(?,?,?,?)`, id, kind, message, now()); err != nil {
		return err
	}
	s.events.notify()
	return nil
}

func (s *Store) Events(taskID string, after int64) ([]Event, error) {
	var rows *sql.Rows
	var err error
	if taskID != "" {
		rows, err = s.db.Query(`SELECT id,task_id,type,message,time FROM (SELECT * FROM task_events WHERE task_id=? ORDER BY id DESC LIMIT 60) ORDER BY id`, taskID)
	} else {
		rows, err = s.db.Query(`SELECT id,task_id,type,message,time FROM task_events WHERE id>? ORDER BY id LIMIT 100`, after)
	}
	result := make([]Event, 0)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var e Event
		if err = rows.Scan(&e.ID, &e.TaskID, &e.Type, &e.Message, &e.Time); err != nil {
			return nil, err
		}
		result = append(result, e)
	}
	return result, rows.Err()
}

func (s *Store) LatestEventID(ctx context.Context) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(id),0) FROM task_events`).Scan(&id)
	return id, err
}

func (s *Store) StreamEvents(ctx context.Context, after int64) ([]Event, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT e.id,e.task_id,e.type,e.message,e.time,t.bot_id,COALESCE(g.group_id,'')
		FROM task_events e JOIN tasks t ON t.id=e.task_id LEFT JOIN group_task_links g ON g.task_id=t.id
		WHERE e.id>? ORDER BY e.id LIMIT 100`, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.TaskID, &e.Type, &e.Message, &e.Time, &e.BotID, &e.GroupID); err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, rows.Err()
}
