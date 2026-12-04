package store

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	userInputPromptEvent = "user_input_prompt"
	userInputReplyEvent  = "user_input_reply"
)

type UserInputOption struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

type UserInputField struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Type        string `json:"type"` // "text" | "password" | "number"
	Placeholder string `json:"placeholder,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

type UserInputPrompt struct {
	PromptID     string            `json:"prompt_id"`
	Title        string            `json:"title"`
	Description  string            `json:"description,omitempty"`
	MultiSelect  bool              `json:"multi_select,omitempty"`
	AllowCustom  bool              `json:"allow_custom,omitempty"`
	CustomLabel  string            `json:"custom_label,omitempty"`
	Confirmation bool              `json:"confirmation,omitempty"`
	Options      []UserInputOption `json:"options,omitempty"`
	Fields       []UserInputField  `json:"fields,omitempty"`
}

type UserInputSubmission struct {
	PromptID        string            `json:"prompt_id"`
	Skipped         bool              `json:"skipped,omitempty"`
	SelectedOptions []string          `json:"selected_options,omitempty"`
	CustomText      string            `json:"custom_text,omitempty"`
	Values          map[string]string `json:"values,omitempty"`
}

type UserInputReceiptField struct {
	Name   string `json:"name"`
	Label  string `json:"label"`
	Masked bool   `json:"masked,omitempty"`
	Value  string `json:"value,omitempty"`
}

type UserInputReceipt struct {
	PromptID       string                  `json:"prompt_id"`
	Title          string                  `json:"title"`
	Skipped        bool                    `json:"skipped,omitempty"`
	SelectedLabels []string                `json:"selected_labels,omitempty"`
	CustomText     string                  `json:"custom_text,omitempty"`
	Fields         []UserInputReceiptField `json:"fields,omitempty"`
}

func validControlFreeText(s string, maxRunes int, allowNewline bool) bool {
	if utf8.RuneCountInString(s) > maxRunes || !utf8.ValidString(s) {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool {
		if allowNewline && (r == '\n' || r == '\r' || r == '\t') {
			return false
		}
		return unicode.IsControl(r)
	})
}

func NormalizeAndValidateUserInputPrompt(p *UserInputPrompt) bool {
	if p == nil {
		return false
	}
	p.Title = strings.TrimSpace(p.Title)
	p.Description = strings.TrimSpace(p.Description)
	p.CustomLabel = strings.TrimSpace(p.CustomLabel)
	if p.Title == "" || !validControlFreeText(p.Title, 200, false) {
		return false
	}
	if !validControlFreeText(p.Description, 600, true) || !validControlFreeText(p.CustomLabel, 80, false) {
		return false
	}
	if len(p.Options) > 8 || len(p.Fields) > 6 {
		return false
	}
	if len(p.Options) == 0 && len(p.Fields) == 0 && !p.AllowCustom {
		p.AllowCustom = true
	}
	seenOpt := make(map[string]bool, len(p.Options))
	for i := range p.Options {
		p.Options[i].ID = strings.TrimSpace(p.Options[i].ID)
		p.Options[i].Label = strings.TrimSpace(p.Options[i].Label)
		p.Options[i].Description = strings.TrimSpace(p.Options[i].Description)
		if p.Options[i].ID == "" || p.Options[i].Label == "" || !validControlFreeText(p.Options[i].ID, 40, false) || !validControlFreeText(p.Options[i].Label, 120, false) || !validControlFreeText(p.Options[i].Description, 200, false) || seenOpt[p.Options[i].ID] {
			return false
		}
		seenOpt[p.Options[i].ID] = true
	}
	seenField := make(map[string]bool, len(p.Fields))
	for i := range p.Fields {
		p.Fields[i].Name = strings.TrimSpace(p.Fields[i].Name)
		p.Fields[i].Label = strings.TrimSpace(p.Fields[i].Label)
		p.Fields[i].Placeholder = strings.TrimSpace(p.Fields[i].Placeholder)
		if p.Fields[i].Type == "" {
			p.Fields[i].Type = "text"
		}
		if p.Fields[i].Type != "text" && p.Fields[i].Type != "password" && p.Fields[i].Type != "number" {
			return false
		}
		if p.Fields[i].Name == "" || p.Fields[i].Label == "" || !validControlFreeText(p.Fields[i].Name, 40, false) || !validControlFreeText(p.Fields[i].Label, 80, false) || !validControlFreeText(p.Fields[i].Placeholder, 120, false) || seenField[p.Fields[i].Name] {
			return false
		}
		seenField[p.Fields[i].Name] = true
	}
	return true
}

func parseUserInputPrompt(raw string) *UserInputPrompt {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var p UserInputPrompt
	if err := json.Unmarshal([]byte(raw), &p); err != nil || p.PromptID == "" {
		return nil
	}
	return &p
}

func parseUserInputReceipt(raw string) *UserInputReceipt {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var r UserInputReceipt
	if err := json.Unmarshal([]byte(raw), &r); err != nil || r.PromptID == "" {
		return nil
	}
	return &r
}

func buildRedactedReceipt(prompt UserInputPrompt, sub UserInputSubmission) (UserInputReceipt, error) {
	receipt := UserInputReceipt{
		PromptID: prompt.PromptID,
		Title:    prompt.Title,
		Skipped:  sub.Skipped,
	}
	if sub.Skipped {
		return receipt, nil
	}
	optionLabels := make(map[string]string, len(prompt.Options))
	for _, opt := range prompt.Options {
		optionLabels[opt.ID] = opt.Label
	}
	seenSel := map[string]bool{}
	for _, id := range sub.SelectedOptions {
		id = strings.TrimSpace(id)
		label, ok := optionLabels[id]
		if !ok {
			return receipt, ErrConflict
		}
		if !seenSel[id] {
			seenSel[id] = true
			receipt.SelectedLabels = append(receipt.SelectedLabels, label)
		}
	}
	if !prompt.MultiSelect && len(receipt.SelectedLabels) > 1 {
		return receipt, ErrConflict
	}
	custom := strings.TrimSpace(sub.CustomText)
	if custom != "" {
		if !prompt.AllowCustom || !validControlFreeText(custom, 1000, true) {
			return receipt, ErrConflict
		}
		receipt.CustomText = custom
	}
	hasAnswer := len(receipt.SelectedLabels) > 0 || custom != ""
	for _, f := range prompt.Fields {
		val := sub.Values[f.Name]
		if f.Type != "password" {
			val = strings.TrimSpace(val)
		}
		if f.Required && val == "" {
			return receipt, ErrConflict
		}
		if val == "" {
			continue
		}
		if !validControlFreeText(val, 1000, f.Type != "password") {
			return receipt, ErrConflict
		}
		hasAnswer = true
		entry := UserInputReceiptField{Name: f.Name, Label: f.Label}
		if f.Type == "password" {
			entry.Masked = true
			entry.Value = "••••••"
		} else {
			entry.Value = val
		}
		receipt.Fields = append(receipt.Fields, entry)
	}
	if !hasAnswer {
		return receipt, ErrConflict
	}
	return receipt, nil
}

func (s *Store) RequestUserInput(id string, version int, prompt UserInputPrompt) (Task, error) {
	return s.requestUserInput(id, version, prompt, nil)
}

func (s *Store) RequestAssistantInput(id string, version int, prompt UserInputPrompt, checkpoint AssistantCheckpoint) (Task, error) {
	return s.requestUserInput(id, version, prompt, &checkpoint)
}

func (s *Store) requestUserInput(id string, version int, prompt UserInputPrompt, checkpoint *AssistantCheckpoint) (Task, error) {
	if !NormalizeAndValidateUserInputPrompt(&prompt) {
		return Task{}, ErrConflict
	}
	if prompt.PromptID == "" {
		prompt.PromptID = ID()
	}
	encodedPrompt, err := json.Marshal(prompt)
	if err != nil {
		return Task{}, err
	}
	noticeText := prompt.Title
	if runes := []rune(noticeText); len(runes) > 600 {
		noticeText = string(runes[:600])
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	t, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=?`, id))
	if err != nil {
		return t, err
	}
	if t.Kind != KindChat || t.State != "running" || t.Version != version {
		return t, ErrConflict
	}
	if checkpoint != nil {
		checkpoint.PromptID = prompt.PromptID
		if err := saveAssistantWaitCheckpoint(tx, id, *checkpoint); err != nil {
			return t, err
		}
	}
	if err := event(tx, id, assistantNoticeEvent, noticeText); err != nil {
		return t, err
	}
	if err := event(tx, id, userInputPromptEvent, string(encodedPrompt)); err != nil {
		return t, err
	}
	t.Notice = noticeText
	t, err = transition(tx, t, "waiting_user", noticeText)
	if err != nil {
		return t, err
	}
	t.PendingInput = &prompt
	return t, s.commitEvents(tx)
}

func (s *Store) SubmitUserInput(id string, version int, sub UserInputSubmission) (Task, UserInputPrompt, UserInputReceipt, error) {
	return s.submitUserInput(id, version, sub, false)
}

func (s *Store) ResumeAssistantInput(id string, version int, sub UserInputSubmission) (Task, UserInputPrompt, UserInputReceipt, error) {
	return s.submitUserInput(id, version, sub, true)
}

func (s *Store) submitUserInput(id string, version int, sub UserInputSubmission, resume bool) (Task, UserInputPrompt, UserInputReceipt, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, UserInputPrompt{}, UserInputReceipt{}, err
	}
	defer tx.Rollback()
	t, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=?`, id))
	if err != nil {
		return t, UserInputPrompt{}, UserInputReceipt{}, err
	}
	if t.State != "waiting_user" || (version != 0 && t.Version != version) || t.PendingInput == nil || t.PendingInput.PromptID != strings.TrimSpace(sub.PromptID) {
		return t, UserInputPrompt{}, UserInputReceipt{}, ErrConflict
	}
	prompt := *t.PendingInput
	receipt, err := buildRedactedReceipt(prompt, sub)
	if err != nil {
		return t, UserInputPrompt{}, UserInputReceipt{}, err
	}
	nextState := "running"
	checkpoint, _, err := loadAssistantCheckpoint(tx, id)
	if err != nil {
		return t, UserInputPrompt{}, UserInputReceipt{}, err
	}
	if resume && checkpoint.PromptID != prompt.PromptID {
		return t, UserInputPrompt{}, UserInputReceipt{}, ErrConflict
	}
	if checkpoint.PromptID == prompt.PromptID {
		checkpoint.Decision = ""
		if !sub.Skipped && len(sub.SelectedOptions) == 1 {
			checkpoint.Decision = sub.SelectedOptions[0]
		}
		if err := saveAssistantCheckpoint(tx, id, checkpoint, resume); err != nil {
			return t, UserInputPrompt{}, UserInputReceipt{}, err
		}
	}
	if resume {
		nextState = "queued"
	}
	encodedReceipt, err := json.Marshal(receipt)
	if err != nil {
		return t, UserInputPrompt{}, UserInputReceipt{}, err
	}
	if err := event(tx, id, userInputPromptEvent, ""); err != nil {
		return t, UserInputPrompt{}, UserInputReceipt{}, err
	}
	if err := event(tx, id, userInputReplyEvent, string(encodedReceipt)); err != nil {
		return t, UserInputPrompt{}, UserInputReceipt{}, err
	}
	stepMsg := "已提交信息并继续任务"
	if sub.Skipped {
		stepMsg = "已跳过输入请求，继续任务"
	}
	t, err = transition(tx, t, nextState, stepMsg)
	if err != nil {
		return t, UserInputPrompt{}, UserInputReceipt{}, err
	}
	t.PendingInput = nil
	t.InputReceipt = &receipt
	return t, prompt, receipt, s.commitTaskAndEvents(tx)
}

func (s *Store) latestTaskInputEventsBatch(taskIDs []string) (map[string]*UserInputPrompt, map[string]*UserInputReceipt, error) {
	placeholders, inArgs := inPlaceholders(taskIDs)
	if placeholders == "" {
		return nil, nil, nil
	}
	args := append([]any{userInputPromptEvent, userInputReplyEvent}, inArgs...)
	rows, err := s.db.Query(`SELECT task_id,type,message FROM (
		SELECT task_id,type,message,ROW_NUMBER() OVER (PARTITION BY task_id, type ORDER BY id DESC) AS rn
		FROM task_events
		WHERE type IN (?,?) AND task_id IN (`+placeholders+`)
	) WHERE rn=1`, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	prompts := make(map[string]*UserInputPrompt)
	receipts := make(map[string]*UserInputReceipt)
	for rows.Next() {
		var taskID, typ, raw string
		if err := rows.Scan(&taskID, &typ, &raw); err != nil {
			return nil, nil, err
		}
		switch typ {
		case userInputPromptEvent:
			if p := parseUserInputPrompt(raw); p != nil {
				prompts[taskID] = p
			}
		case userInputReplyEvent:
			if r := parseUserInputReceipt(raw); r != nil {
				receipts[taskID] = r
			}
		}
	}
	return prompts, receipts, rows.Err()
}
