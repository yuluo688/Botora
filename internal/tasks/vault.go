package tasks

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"botora/internal/appsettings"
	"botora/internal/store"
	"github.com/cloudwego/eino/components/tool"
)

type readVaultEntryInput struct {
	ID   string `json:"id,omitempty" jsonschema_description:"Entry ID from list_vault_entries"`
	Name string `json:"name,omitempty" jsonschema_description:"Exact entry name when ID is unknown"`
}

type writeVaultEntryInput struct {
	ID       string                           `json:"id,omitempty" jsonschema_description:"Existing personal entry ID to update; omit when creating"`
	Revision int                              `json:"revision,omitempty" jsonschema_description:"Current revision when updating an existing entry"`
	Name     string                           `json:"name" jsonschema:"required" jsonschema_description:"Entry title, max 80 chars"`
	Fields   []appsettings.PersonalVaultField `json:"fields" jsonschema:"required" jsonschema_description:"1 to 16 field label/value pairs"`
}

type saveVaultLoginInput struct {
	ID       string  `json:"id,omitempty" jsonschema_description:"Existing login credential ID to update; omit when creating"`
	Revision int     `json:"revision,omitempty" jsonschema_description:"Current revision when updating an existing credential"`
	Name     string  `json:"name" jsonschema:"required" jsonschema_description:"Credential title, max 80 chars"`
	LoginURL string  `json:"login_url" jsonschema:"required" jsonschema_description:"Login page HTTP(S) URL"`
	Username *string `json:"username,omitempty" jsonschema_description:"Optional login username"`
	Password string  `json:"password,omitempty" jsonschema_description:"Login password or input credential ref (required when creating)"`
}

func (a *assistantRun) vaultBackend() *appsettings.Vault {
	if a == nil || a.r == nil || a.r.opt == nil {
		return nil
	}
	if a.r.opt.Vault != nil {
		return a.r.opt.Vault
	}
	return a.r.opt.WebsiteVault.Vault()
}

func (a *assistantRun) websiteVaultBackend() *appsettings.WebsiteVault {
	if a != nil && a.r != nil && a.r.opt != nil && a.r.opt.WebsiteVault != nil {
		return a.r.opt.WebsiteVault
	}
	if v := a.vaultBackend(); v != nil {
		return v.WebsiteVault()
	}
	return nil
}

func (a *assistantRun) appendVaultTools(gen uint64, out []tool.BaseTool) []tool.BaseTool {
	if a.vaultBackend() == nil {
		return out
	}
	out = append(out,
		newGatedMapTool(a, gen, "list_vault_entries",
			"List entries in Botora's encrypted Vault (保管库): personal records (IDs/names) and saved website logins (IDs/names/URLs without passwords).",
			nil, a.listVaultEntries,
		),
		newGatedTool(a, gen, "read_vault_entry",
			"Read one Vault entry by id or exact name. Returns fields for personal records, or metadata without passwords for website logins.",
			a.readVaultEntry,
		),
		newGatedTool(a, gen, "write_vault_entry",
			"Create or update a personal record in Botora's Vault (保管库 -> 个人资料) with name and 1–16 {label,value} fields. Provide id and current revision to update.",
			a.writeVaultEntry,
		),
		newGatedTool(a, gen, "save_vault_login",
			"Create or update a website login credential in Botora's Vault (保管库 -> 登录凭据). Passwords are stored encrypted and never returned by read tools.",
			a.saveVaultLogin,
		),
	)
	return out
}

func (a *assistantRun) visibleWebsiteLogins(ctx context.Context) ([]store.WebsiteLogin, error) {
	items, err := a.s.db.WebsiteLogins(ctx)
	if err != nil {
		return nil, err
	}
	botID := a.r.t.BotID
	out := make([]store.WebsiteLogin, 0, len(items))
	for _, item := range items {
		if item.BotID == "" || item.BotID == botID {
			out = append(out, item)
		}
	}
	return out, nil
}

func (a *assistantRun) listVaultEntries(ctx context.Context, _ map[string]string) (any, error) {
	vault := a.vaultBackend()
	if vault == nil {
		return nil, errors.New("保管库暂不可用")
	}
	personal, err := vault.PersonalVaultEntries(ctx)
	if err != nil {
		return nil, errors.New("无法读取保管库个人资料列表")
	}
	logins, err := a.visibleWebsiteLogins(ctx)
	if err != nil {
		return nil, errors.New("无法读取保管库登录凭据列表")
	}
	a.event("tool_step", "已查看保管库条目列表")
	return map[string]any{
		"personal_entries": personal,
		"login_entries":    logins,
	}, nil
}

func (a *assistantRun) confirmExternalVaultAccess(ctx context.Context, key, title, desc, summary string) (any, bool, error) {
	if !a.isExternalTainted() || a.consumeHostApproval(key, "") {
		return nil, false, nil
	}
	res, err := a.requestActionConfirmation(ctx, key, title, desc, summary)
	return res, true, err
}

func (a *assistantRun) readVaultEntry(ctx context.Context, in readVaultEntryInput) (any, error) {
	vault := a.vaultBackend()
	if vault == nil {
		return nil, errors.New("保管库暂不可用")
	}
	id := strings.TrimSpace(in.ID)
	name := strings.TrimSpace(in.Name)
	if id == "" && name == "" {
		return nil, &toolInputError{"请提供要读取的保管库条目 id 或精确名称 name"}
	}

	if id == "" {
		personal, err := vault.PersonalVaultEntries(ctx)
		if err != nil {
			return nil, errors.New("无法读取保管库列表")
		}
		var personalMatches []appsettings.PersonalVaultSummary
		for _, item := range personal {
			if strings.EqualFold(strings.TrimSpace(item.Name), name) {
				personalMatches = append(personalMatches, item)
			}
		}
		logins, err := a.visibleWebsiteLogins(ctx)
		if err != nil {
			return nil, errors.New("无法读取保管库列表")
		}
		var loginMatches []store.WebsiteLogin
		for _, item := range logins {
			if strings.EqualFold(strings.TrimSpace(item.Name), name) {
				loginMatches = append(loginMatches, item)
			}
		}
		total := len(personalMatches) + len(loginMatches)
		if total == 0 {
			return nil, errors.New("保管库中未找到匹配名称的条目")
		}
		if total > 1 {
			return map[string]any{
				"multiple_matches": true,
				"personal_matches": personalMatches,
				"login_matches":    loginMatches,
				"note":             "存在多个同名条目，请改用具体 id 调用 read_vault_entry",
			}, nil
		}
		if len(personalMatches) == 1 {
			id = personalMatches[0].ID
		} else {
			return loginMetadataResult(loginMatches[0]), nil
		}
	}

	if entry, err := vault.PersonalVaultEntry(ctx, id); err == nil {
		sum := sha256.Sum256([]byte(entry.ID))
		confirmKey := fmt.Sprintf("read_vault:%x", sum)
		desc := fmt.Sprintf("当前任务已读取外部页面或工具数据，为防止间接提示词注入泄露隐私，请确认是否允许读取保管库个人资料「%s」（含 %d 个字段）。",
			clipHostNotice(entry.Name, 60), len(entry.Fields))
		if res, paused, err := a.confirmExternalVaultAccess(ctx, confirmKey, "确认读取保管库「"+clipHostNotice(entry.Name, 40)+"」", desc, "读取保管库「"+clipHostNotice(entry.Name, 40)+"」"); paused {
			return res, err
		}
		a.event("tool_step", "已读取保管库资料 · "+clipHostNotice(entry.Name, 40))
		return map[string]any{
			"category": "personal",
			"id":       entry.ID,
			"name":     entry.Name,
			"revision": entry.Revision,
			"fields":   entry.Fields,
		}, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, errors.New("无法读取保管库个人资料")
	}

	logins, err := a.visibleWebsiteLogins(ctx)
	if err != nil {
		return nil, errors.New("无法读取保管库条目")
	}
	for _, item := range logins {
		if item.ID == id {
			a.event("tool_step", "已查看保管库凭据信息 · "+clipHostNotice(item.Name, 40))
			return loginMetadataResult(item), nil
		}
	}
	return nil, errors.New("保管库条目不存在")
}

func loginMetadataResult(item store.WebsiteLogin) map[string]any {
	return map[string]any{
		"category":  "login",
		"id":        item.ID,
		"name":      item.Name,
		"login_url": item.LoginURL,
		"revision":  item.Revision,
		"note":      "登录凭据账号与密码受加密保护，不会返回原文；请在打开对应登录页后调用 use_saved_login 自动提交登录。",
	}
}

func (a *assistantRun) writeVaultEntry(ctx context.Context, in writeVaultEntryInput) (any, error) {
	vault := a.vaultBackend()
	if vault == nil {
		return nil, errors.New("保管库暂不可用")
	}
	id := strings.TrimSpace(in.ID)
	name := strings.TrimSpace(in.Name)
	if id != "" && in.Revision < 1 {
		return nil, &toolInputError{"更新已有保管库条目时请同时提供当前 revision（可先调用 list_vault_entries 或 read_vault_entry 获取）"}
	}
	if id == "" && in.Revision != 0 {
		return nil, &toolInputError{"新建保管库条目时请勿指定 revision；更新请同时提供 id 与 revision"}
	}
	fields := slices.Clone(in.Fields)
	labels := make([]string, 0, len(fields))
	for i, field := range fields {
		fields[i].Label = strings.TrimSpace(field.Label)
		fields[i].Value = a.resolveInputCredential(field.Value)
		if fields[i].Label != "" {
			labels = append(labels, clipHostNotice(fields[i].Label, 24))
		}
	}
	entry := appsettings.PersonalVaultEntry{
		PersonalVaultSummary: appsettings.PersonalVaultSummary{
			ID:       id,
			Name:     name,
			Revision: in.Revision,
		},
		Fields: fields,
	}
	if canonical, err := json.Marshal(entry); err == nil {
		defer clear(canonical)
		sum := sha256.Sum256(canonical)
		confirmKey := fmt.Sprintf("write_vault:%x", sum)
		actionLabel := "新增"
		if id != "" {
			actionLabel = "更新"
		}
		desc := fmt.Sprintf("当前任务已读取外部页面或工具数据，为防止间接提示词注入篡改保管库，请确认是否%s保管库资料：\n名称：%s\n字段：%s",
			actionLabel, clipHostNotice(name, 60), clipHostNotice(strings.Join(labels, "、"), 120))
		if res, paused, err := a.confirmExternalVaultAccess(ctx, confirmKey, "确认写入保管库「"+clipHostNotice(name, 40)+"」", desc, "写入保管库「"+clipHostNotice(name, 40)+"」"); paused {
			return res, err
		}
	}
	saved, err := vault.SavePersonalVaultEntry(ctx, entry)
	if err != nil {
		if errors.Is(err, appsettings.ErrPersonalVaultDetails) {
			return nil, err
		}
		if errors.Is(err, store.ErrConflict) || errors.Is(err, sql.ErrNoRows) {
			return nil, errors.New("保管库条目不存在或版本已变更，请重新读取后再更新")
		}
		return nil, errors.New("无法保存保管库个人资料")
	}
	a.event("tool_step", "已写入保管库资料 · "+clipHostNotice(saved.Name, 40))
	return map[string]any{
		"saved":    true,
		"category": "personal",
		"id":       saved.ID,
		"name":     saved.Name,
		"revision": saved.Revision,
	}, nil
}

func (a *assistantRun) saveVaultLogin(ctx context.Context, in saveVaultLoginInput) (any, error) {
	websiteVault := a.websiteVaultBackend()
	if websiteVault == nil {
		return nil, errors.New("保管库暂不可用")
	}
	id := strings.TrimSpace(in.ID)
	name := strings.TrimSpace(in.Name)
	loginURL := strings.TrimSpace(in.LoginURL)
	if id != "" && in.Revision < 1 {
		return nil, &toolInputError{"更新已有登录凭据时请同时提供当前 revision"}
	}
	if id == "" && in.Revision != 0 {
		return nil, &toolInputError{"新建登录凭据时请勿指定 revision；更新请同时提供 id 与 revision"}
	}
	var username *string
	if in.Username != nil {
		resolvedUser := a.resolveInputCredential(*in.Username)
		username = &resolvedUser
	}
	password := a.resolveInputCredential(in.Password)
	if password != "" {
		if a.noticeSecrets == nil {
			a.noticeSecrets = make(map[string]struct{})
		}
		a.noticeSecrets[password] = struct{}{}
	}
	if canonical, err := json.Marshal(map[string]any{"id": id, "revision": in.Revision, "name": name, "login_url": loginURL, "has_user": username != nil, "has_pass": password != ""}); err == nil {
		sum := sha256.Sum256(canonical)
		confirmKey := fmt.Sprintf("save_vault_login:%x", sum)
		desc := fmt.Sprintf("当前任务已读取外部页面或工具数据，为防止间接提示词注入篡改登录凭据，请确认是否保存保管库登录凭据：\n名称：%s\n登录地址：%s",
			clipHostNotice(name, 60), clipHostNotice(loginURL, 140))
		if res, paused, err := a.confirmExternalVaultAccess(ctx, confirmKey, "确认保存保管库登录凭据「"+clipHostNotice(name, 40)+"」", desc, "保存保管库登录凭据「"+clipHostNotice(name, 40)+"」"); paused {
			return res, err
		}
	}
	saved, err := websiteVault.Save(ctx, store.WebsiteLogin{
		ID:       id,
		Name:     name,
		LoginURL: loginURL,
		Revision: in.Revision,
	}, username, password)
	if err != nil {
		if errors.Is(err, appsettings.ErrWebsiteLoginURL) ||
			errors.Is(err, appsettings.ErrWebsiteLoginDetails) ||
			errors.Is(err, appsettings.ErrWebsiteLoginPasswordRequired) ||
			errors.Is(err, store.ErrWebsiteLoginExists) {
			return nil, err
		}
		if errors.Is(err, store.ErrConflict) || errors.Is(err, sql.ErrNoRows) {
			return nil, errors.New("保管库凭据不存在或版本已变更，请重新读取后再更新")
		}
		return nil, errors.New("无法保存保管库登录凭据")
	}
	a.event("tool_step", "已保存保管库登录凭据 · "+clipHostNotice(saved.Name, 40))
	return map[string]any{
		"saved":     true,
		"category":  "login",
		"id":        saved.ID,
		"name":      saved.Name,
		"login_url": saved.LoginURL,
		"revision":  saved.Revision,
	}, nil
}
