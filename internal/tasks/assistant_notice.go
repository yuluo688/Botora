package tasks

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"botora/internal/i18n"
	"botora/internal/store"
)

var noticeCredential = regexp.MustCompile(`(?i)(?:密码|口令|password|passwd|验证码|动态码|短信码|邮箱码)\s*(?:是|为|is)?\s*[:：=]?\s*["']?([a-z0-9!@#$%^&*_+./=?-]{3,})`)
var noticePhone = regexp.MustCompile(`\b1[3-9][0-9]{9}\b`)

func (a *assistantRun) rememberNoticeSecrets(inputs ...string) {
	if a.noticeSecrets == nil {
		a.noticeSecrets = make(map[string]struct{})
	}
	for _, input := range inputs {
		for _, match := range noticeCredential.FindAllStringSubmatch(input, -1) {
			a.noticeSecrets[match[1]] = struct{}{}
		}
		for _, phone := range noticePhone.FindAllString(input, -1) {
			a.noticeSecrets[phone] = struct{}{}
		}
	}
}

func (a *assistantRun) validateNotice(message string) error {
	if !store.ValidAssistantNotice(message) {
		return errors.New("请用你自己的话提供非空提示，最多 600 字")
	}
	a.rememberGoalSecrets()
	if a.redactOutput(message) != message {
		return errors.New("提示包含已提供的登录信息或验证码，请重新组织文字，不要复述这些内容")
	}
	return nil
}

func (a *assistantRun) rememberGoalSecrets() {
	a.s.mu.Lock()
	goal := a.r.t.Goal
	a.s.mu.Unlock()
	a.rememberNoticeSecrets(a.goal, goal)
}

func (a *assistantRun) outputSecrets() []string {
	secrets := make([]string, 0, len(a.noticeSecrets))
	for secret := range a.noticeSecrets {
		if secret != "" {
			secrets = append(secrets, secret)
		}
	}
	slices.SortFunc(secrets, func(a, b string) int { return len(b) - len(a) })
	return secrets
}

func (a *assistantRun) redactOutput(text string) string {
	loc := i18n.ZhCN
	if a != nil && a.r != nil {
		loc = i18n.FromContext(a.r.localizedContext())
	}
	return redactSecretsLocale(text, a.outputSecrets(), loc)
}

func redactSecrets(text string, secrets []string) string {
	return redactSecretsLocale(text, secrets, i18n.ZhCN)
}

func redactSecretsLocale(text string, secrets []string, loc i18n.Locale) string {
	if text == "" || len(secrets) == 0 {
		return text
	}
	mask := i18n.Tr(loc, "[已隐藏]")
	pairs := make([]string, 0, len(secrets)*2)
	for _, secret := range secrets {
		pairs = append(pairs, secret, mask)
	}
	return strings.NewReplacer(pairs...).Replace(text)
}

func (a *assistantRun) publishNotice(ctx context.Context, message string, waiting bool) error {
	if err := a.validateNotice(message); err != nil {
		return err
	}
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	if ctx.Err() != nil || a.r.ctx.Err() != nil || a.r.t.State != "running" {
		return errFenced
	}
	var t store.Task
	var err error
	if waiting && a.r.workspaceWeb {
		t, err = a.s.db.RecordBrowserHelp(a.r.t.ID, a.r.t.Version, message, store.AssistantCheckpoint{})
	} else {
		t, err = a.s.db.RecordAssistantNotice(a.r.t.ID, a.r.t.Version, message, waiting)
	}
	if err != nil {
		return err
	}
	a.r.t = t
	if t.State != "running" {
		a.s.clearLiveLocked(a.r)
	}
	if waiting && a.r.workspaceWeb {
		a.r.browserCheckpoint = true
	}
	a.lastProgressUnixNano.Store(time.Now().UnixNano())
	if waiting {
		select {
		case a.r.wake <- struct{}{}:
		default:
		}
	}
	return nil
}

func normalizeStepNotice(raw string) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' {
			return -1
		}
		return r
	}, raw)
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return ""
	}
	if runes := []rune(cleaned); len(runes) > 600 {
		return string(runes[:599]) + "…"
	}
	return cleaned
}

func (a *assistantRun) publishStepText(ctx context.Context, raw string) {
	a.r.gate.Lock()
	defer a.r.gate.Unlock()
	a.rememberGoalSecrets()
	if a.redactOutput(raw) != raw {
		return
	}
	msg := normalizeStepNotice(raw)
	if msg == "" || msg == a.lastStepNotice {
		return
	}
	if err := a.publishNotice(ctx, msg, false); err == nil {
		a.lastStepNotice = msg
	}
}
