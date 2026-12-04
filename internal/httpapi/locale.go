package httpapi

import (
	"net/http"
	"strings"

	"botora/internal/chatgptoauth"
	"botora/internal/i18n"
	"botora/internal/store"
	"botora/internal/tailscale"
	"botora/internal/tasks"
	"botora/internal/updater"
)

func (a *API) updateLocale(w http.ResponseWriter, r *http.Request, _ authInfo) {
	var in struct {
		Locale string `json:"locale"`
	}
	if a.decode(w, r, &in) != nil {
		a.problem(w, r, 400, "invalid_request", "语言偏好格式无效", nil)
		return
	}
	pref, ok := i18n.NormalizePreference(in.Locale)
	if !ok {
		a.problem(w, r, 400, "invalid_request", "语言偏好格式无效", nil)
		return
	}
	if a.db != nil {
		if err := a.db.SaveUILocale(pref); err != nil {
			a.fail(w, r, err, "")
			return
		}
	}
	var resolved i18n.Locale
	if pref == i18n.PreferenceSystem {
		if lang, hasHeader := i18n.ParseAcceptLanguage(r.Header.Get("Accept-Language")); hasHeader {
			resolved = lang
		} else {
			resolved = i18n.SystemLocale()
		}
		i18n.SetDefaultLocale(resolved)
	} else {
		resolved = i18n.ConfigurePreference(pref)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     i18n.CookieName,
		Value:    string(resolved),
		Path:     "/",
		HttpOnly: false,
		Secure:   a.isHTTPSRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   30 * 24 * 3600,
	})
	if a.onLocaleChange != nil {
		a.onLocaleChange(resolved)
	}
	jsonOut(w, 200, map[string]any{
		"locale":   pref,
		"resolved": string(resolved),
	})
}

func localizeTask(loc i18n.Locale, t *store.Task) {
	if t == nil || loc == i18n.ZhCN {
		return
	}
	t.Message = i18n.Localize(loc, t.Message)
	t.Notice = i18n.Localize(loc, t.Notice)
	if t.PendingInput != nil {
		p := *t.PendingInput
		p.Title = i18n.Localize(loc, p.Title)
		p.Description = i18n.Localize(loc, p.Description)
		p.CustomLabel = i18n.Localize(loc, p.CustomLabel)
		if len(p.Options) > 0 {
			opts := make([]store.UserInputOption, len(p.Options))
			for i, opt := range p.Options {
				opt.Label = i18n.Localize(loc, opt.Label)
				opt.Description = i18n.Localize(loc, opt.Description)
				opts[i] = opt
			}
			p.Options = opts
		}
		if len(p.Fields) > 0 {
			fields := make([]store.UserInputField, len(p.Fields))
			for i, f := range p.Fields {
				f.Label = i18n.Localize(loc, f.Label)
				f.Placeholder = i18n.Localize(loc, f.Placeholder)
				fields[i] = f
			}
			p.Fields = fields
		}
		t.PendingInput = &p
	}
	if t.InputReceipt != nil {
		rc := *t.InputReceipt
		rc.Title = i18n.Localize(loc, rc.Title)
		rc.CustomText = i18n.Localize(loc, rc.CustomText)
		if len(rc.SelectedLabels) > 0 {
			labels := make([]string, len(rc.SelectedLabels))
			for i, l := range rc.SelectedLabels {
				labels[i] = i18n.Localize(loc, l)
			}
			rc.SelectedLabels = labels
		}
		t.InputReceipt = &rc
	}
}

func localizeBots(loc i18n.Locale, bots []store.Bot) {
	if loc == i18n.ZhCN {
		return
	}
	for i := range bots {
		localizeTask(loc, bots[i].Task)
	}
}

func localizeEvents(loc i18n.Locale, events []store.Event) {
	if loc == i18n.ZhCN {
		return
	}
	for i := range events {
		events[i].Message = i18n.Localize(loc, events[i].Message)
	}
}

func localizeConversation(loc i18n.Locale, c *store.Conversation) {
	if c == nil || loc == i18n.ZhCN {
		return
	}
	for i := range c.Turns {
		turn := &c.Turns[i]
		turn.Message = i18n.Localize(loc, turn.Message)
		turn.Notice = i18n.Localize(loc, turn.Notice)
		turn.Progress = i18n.Localize(loc, turn.Progress)
		if len(turn.Notices) > 0 {
			out := make([]string, len(turn.Notices))
			for j, n := range turn.Notices {
				out[j] = i18n.Localize(loc, n)
			}
			turn.Notices = out
		}
		localizeEvents(loc, turn.Steps)
		if turn.PendingInput != nil || turn.InputReceipt != nil {
			tmp := store.Task{PendingInput: turn.PendingInput, InputReceipt: turn.InputReceipt}
			localizeTask(loc, &tmp)
			turn.PendingInput = tmp.PendingInput
			turn.InputReceipt = tmp.InputReceipt
		}
	}
}

func localizeTaskHistoryPage(loc i18n.Locale, page *store.TaskPage) {
	if page == nil || loc == i18n.ZhCN {
		return
	}
	for i := range page.Tasks {
		localizeTask(loc, &page.Tasks[i])
	}
}

func localizeGroupMessage(loc i18n.Locale, m *store.GroupMessage) {
	if m == nil || loc == i18n.ZhCN {
		return
	}
	m.StatusText = i18n.Localize(loc, m.StatusText)
	m.Progress = i18n.Localize(loc, m.Progress)
	m.Notice = i18n.Localize(loc, m.Notice)
	if len(m.Notices) > 0 {
		out := make([]string, len(m.Notices))
		for j, n := range m.Notices {
			out[j] = i18n.Localize(loc, n)
		}
		m.Notices = out
	}
	localizeEvents(loc, m.Steps)
	if m.PendingInput != nil || m.InputReceipt != nil {
		tmp := store.Task{PendingInput: m.PendingInput, InputReceipt: m.InputReceipt}
		localizeTask(loc, &tmp)
		m.PendingInput = tmp.PendingInput
		m.InputReceipt = tmp.InputReceipt
	}
}

func localizeGroupConversation(loc i18n.Locale, c *store.GroupConversation) {
	if c == nil || loc == i18n.ZhCN {
		return
	}
	for i := range c.Messages {
		localizeGroupMessage(loc, &c.Messages[i])
	}
}

func localizeWorkspaceView(loc i18n.Locale, v *tasks.Workspace) {
	if v == nil || loc == i18n.ZhCN {
		return
	}
	localizeTask(loc, v.Task)
	for i := range v.Pages {
		v.Pages[i].Title = i18n.Localize(loc, v.Pages[i].Title)
	}
}

func localizeUpdateStatus(loc i18n.Locale, st updater.Status) updater.Status {
	if loc == i18n.ZhCN {
		return st
	}
	st.EnvReason = i18n.Localize(loc, st.EnvReason)
	st.Error = i18n.Localize(loc, st.Error)
	return st
}

func localizeTailscaleStatus(loc i18n.Locale, st tailscale.Status) tailscale.Status {
	if loc == i18n.ZhCN {
		return st
	}
	st.Summary = i18n.Localize(loc, st.Summary)
	st.Error = i18n.Localize(loc, st.Error)
	return st
}

func localizeChatGPTOAuthState(loc i18n.Locale, st *chatgptoauth.PublicState) *chatgptoauth.PublicState {
	if st == nil || loc == i18n.ZhCN {
		return st
	}
	cp := *st
	cp.StartBlockReason = i18n.Localize(loc, cp.StartBlockReason)
	if cp.ActiveFlow != nil {
		flow := localizeChatGPTOAuthFlow(loc, *cp.ActiveFlow)
		cp.ActiveFlow = &flow
	}
	if len(cp.Accounts) > 0 {
		accts := make([]chatgptoauth.PublicAccount, len(cp.Accounts))
		for i, a := range cp.Accounts {
			accts[i] = localizeChatGPTOAuthAccount(loc, a)
		}
		cp.Accounts = accts
	}
	return &cp
}

func localizeChatGPTOAuthFlow(loc i18n.Locale, flow chatgptoauth.PublicFlow) chatgptoauth.PublicFlow {
	if loc == i18n.ZhCN {
		return flow
	}
	flow.ErrorMessage = i18n.Localize(loc, flow.ErrorMessage)
	if flow.Account != nil {
		acct := localizeChatGPTOAuthAccount(loc, *flow.Account)
		flow.Account = &acct
	}
	return flow
}

func localizeChatGPTOAuthAccount(loc i18n.Locale, acct chatgptoauth.PublicAccount) chatgptoauth.PublicAccount {
	if loc == i18n.ZhCN {
		return acct
	}
	acct.LastErrorMessage = i18n.Localize(loc, acct.LastErrorMessage)
	return acct
}

func localizeControlResultNotice(loc i18n.Locale, msg string) string {
	if msg == "" || loc == i18n.ZhCN {
		return msg
	}
	if strings.HasPrefix(msg, "提供商 ") {
		return i18n.Localize(loc, msg)
	}
	return i18n.Localize(loc, msg)
}
