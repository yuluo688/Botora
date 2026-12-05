package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"math/big"
	"slices"
	"strings"

	"botora/internal/i18n"
)

type BotAppearance struct {
	Color       string `json:"color"`
	Shape       string `json:"shape"`
	Style       string `json:"style"`
	Eyes        string `json:"eyes"`
	FollowState *bool  `json:"followState,omitempty"`
	ImageID     string `json:"imageId,omitempty"`
}

var (
	validBotColors = []string{
		"blue", "sky", "teal", "mint", "lime", "yellow", "orange", "red", "pink",
		"navy", "indigo", "purple", "lavender", "blush", "crimson", "caramel", "sand", "silver",
	}
	validBotShapes = []string{
		"square", "round", "capsule", "triangle", "hexagon", "flower",
		"droplet", "cloud", "diamond", "shield", "cat", "star",
	}
	validBotStyles = []string{"flat", "volume"}
	validBotEyes   = []string{
		"round", "focused", "curious", "sleepy", "surprised", "wink", "sideeye", "playful", "concerned",
	}
)

func DefaultBotAppearance() BotAppearance {
	return BotAppearance{Color: "blue", Shape: "square", Style: "volume", Eyes: "round"}
}

func randomPick(options []string) string {
	n, err := rand.Int(rand.Reader, big.NewInt(int64(len(options))))
	if err != nil {
		return options[0]
	}
	return options[int(n.Int64())]
}

// RandomBotAppearance picks a valid randomized appearance across color, shape, style, and eyes.
func RandomBotAppearance() BotAppearance {
	return BotAppearance{
		Color: randomPick(validBotColors),
		Shape: randomPick(validBotShapes),
		Style: randomPick(validBotStyles),
		Eyes:  randomPick(validBotEyes),
	}
}

func (a BotAppearance) Valid() bool {
	return slices.Contains(validBotColors, a.Color) &&
		slices.Contains(validBotShapes, a.Shape) &&
		slices.Contains(validBotStyles, a.Style) &&
		slices.Contains(validBotEyes, a.Eyes) &&
		(a.ImageID == "" || ValidMediaID(a.ImageID))
}

// GenerateDefaultRole produces a Chinese role description from a Bot name when none is supplied.
func GenerateDefaultRole(name string) string {
	return GenerateDefaultRoleForLocale(name, i18n.ZhCN)
}

// GenerateDefaultRoleForLocale produces a localized role description from a Bot name when none is supplied.
func GenerateDefaultRoleForLocale(name string, loc i18n.Locale) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return i18n.Tr(loc, "通用 AI 助手，协助你解答问题、整理资料并完成日常任务。")
	}
	lower := strings.ToLower(name)
	for _, rule := range []struct {
		keywords []string
		role     string
	}{
		{[]string{"前端", "ui", "界面", "页面", "css", "vue", "react", "frontend"}, "负责前端页面开发、组件设计与交互样式优化，输出清晰可维护的实现方案。"},
		{[]string{"后端", "服务端", "接口", "api", "架构", "数据库", "backend", "server"}, "负责后端服务架构、接口设计、数据建模与性能稳定性优化。"},
		{[]string{"代码", "编程", "开发", "程序", "审查", "review", "code", "dev"}, "负责代码编写、技术方案设计与代码审查，排查缺陷并提升可维护性。"},
		{[]string{"测试", "qa", "质量", "验收", "test"}, "负责测试用例设计、回归验证、边界问题排查与质量评估。"},
		{[]string{"设计", "视觉", "美工", "创意", "design"}, "负责视觉风格构思、界面排版建议与创意设计方案梳理。"},
		{[]string{"文案", "写作", "撰稿", "编辑", "润色", "内容", "write", "copy", "editor"}, "负责文案撰写、结构梳理、语言润色与多风格内容创作。"},
		{[]string{"翻译", "英语", "日语", "外语", "translat"}, "负责多语言准确翻译、地道润色与语境术语核对。"},
		{[]string{"调研", "研究", "情报", "检索", "搜索", "新闻", "早报", "research", "news"}, "负责公开信息检索、资料核对整理与结构化调研总结。"},
		{[]string{"数据", "分析", "统计", "报表", "excel", "data", "analy"}, "负责数据整理分析、指标拆解与清晰可读的结论汇总。"},
		{[]string{"运维", "部署", "服务器", "监控", "devops", "ops"}, "负责服务器配置诊断、部署排查、日志分析与系统稳定性维护。"},
		{[]string{"产品", "策划", "需求", "规划", "product", "pm"}, "负责需求拆解、方案策划、流程梳理与跨角色协作推进。"},
		{[]string{"法务", "合同", "合规", "legal"}, "负责合同条款梳理、合规风险提示与条文要点整理（仅供参考）。"},
		{[]string{"财务", "记账", "报销", "预算", "finance", "account"}, "负责账目分类汇总、预算核算与费用明细整理。"},
	} {
		for _, kw := range rule.keywords {
			if strings.Contains(lower, kw) {
				return i18n.Localize(loc, fmtRoleWithName(name, rule.role))
			}
		}
	}
	return i18n.Localize(loc, "以「"+name+"」为定位的专属 AI 助手，围绕相关主题提供信息梳理、问题解答与任务执行协助。")
}

func fmtRoleWithName(name, base string) string {
	return "作为「" + name + "」，" + base
}

// DefaultBotWelcome builds the Bot's initial proactive greeting message to the user.
func DefaultBotWelcome(name, role string) string {
	return DefaultBotWelcomeForLocale(name, role, i18n.ZhCN)
}

// DefaultBotWelcomeForLocale builds the Bot's initial proactive greeting message in loc.
func DefaultBotWelcomeForLocale(name, role string, loc i18n.Locale) string {
	name = strings.TrimSpace(name)
	role = strings.TrimSpace(role)
	if name == "" {
		name = i18n.Tr(loc, "新助手")
	}
	if role != "" {
		if loc == i18n.En {
			role = strings.TrimRight(role, "。.") + "."
		} else {
			role = strings.TrimRight(role, "。.") + "。"
		}
		return i18n.Localize(loc, "你好！我是「"+name+"」。"+role+"\n现在已经准备就绪，请问有什么需要我帮你的吗？")
	}
	return i18n.Localize(loc, "你好！我是「"+name+"」，已经准备就绪。请问有什么需要我帮你的吗？")
}
func (a BotAppearance) Normalized() BotAppearance {
	a.ImageID = strings.TrimSpace(a.ImageID)
	if !a.Valid() {
		return DefaultBotAppearance()
	}
	if a.FollowState != nil && *a.FollowState {
		a.FollowState = nil
	}
	return a
}
func appearanceJSON(a BotAppearance) string { b, _ := json.Marshal(a.Normalized()); return string(b) }
func parseAppearance(raw string) BotAppearance {
	var a BotAppearance
	_ = json.Unmarshal([]byte(raw), &a)
	return a.Normalized()
}
func (a BotAppearance) Equal(other BotAppearance) bool {
	return sameAppearance(a, other)
}

func sameAppearance(a, b BotAppearance) bool { return appearanceJSON(a) == appearanceJSON(b) }

func (s *Store) Bot(id string) (Bot, error) {
	return queryBot(s.db, id)
}

type botQuery interface {
	QueryRow(string, ...any) *sql.Row
}

func queryBot(q botQuery, id string) (Bot, error) {
	var b Bot
	var raw, rawMCP, rawSkills string
	err := q.QueryRow(`SELECT id,name,role,appearance,model_provider_id,model_id,reasoning_effort,mcp_servers,skills,host_control,pinned,archived FROM bots WHERE id=?`, id).Scan(&b.ID, &b.Name, &b.Role, &raw, &b.ModelProviderID, &b.ModelID, &b.ReasoningEffort, &rawMCP, &rawSkills, &b.HostControl, &b.Pinned, &b.Archived)
	b.Appearance = parseAppearance(raw)
	b.MCPServers = parseStringList(rawMCP)
	b.Skills = parseStringList(rawSkills)
	b.HostControl = NormalizeHostControl(b.HostControl)
	return b, err
}
func (s *Store) UpdateBotHostControl(id, mode string) (Bot, error) {
	return s.UpdateBotConfig(id, BotConfigUpdate{HostControl: &mode})
}

func (s *Store) UpdateBotModel(id, providerID, modelID string) (Bot, error) {
	return s.UpdateBotConfig(id, BotConfigUpdate{ModelProviderID: &providerID, ModelID: &modelID})
}

func (s *Store) UpdateBotExtensions(id string, mcpServers, skills *[]string) (Bot, error) {
	return s.UpdateBotConfig(id, BotConfigUpdate{MCPServers: mcpServers, Skills: skills})
}

func (s *Store) UpdateBotUI(id string, appearance *BotAppearance, pinned *bool) (Bot, error) {
	return s.UpdateBotConfig(id, BotConfigUpdate{Appearance: appearance, Pinned: pinned})
}

// BotConfigUpdate describes an atomic partial update to an active Bot's configuration.
type BotConfigUpdate struct {
	Name            *string
	Role            *string
	Appearance      *BotAppearance
	Pinned          *bool
	ModelProviderID *string
	ModelID         *string
	ReasoningEffort *string
	MCPServers      *[]string
	Skills          *[]string
	HostControl     *string
	Owner           string
}

// UpdateBotConfig atomically applies any non-nil Bot configuration fields for an active Bot.
func (s *Store) UpdateBotConfig(id string, patch BotConfigUpdate) (Bot, error) {
	if err := validateBotConfig(patch); err != nil {
		return Bot{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Bot{}, err
	}
	defer tx.Rollback()
	var prevPinned bool
	if patch.Pinned != nil {
		if err := tx.QueryRow(`SELECT pinned FROM bots WHERE id=? AND archived=0`, id).Scan(&prevPinned); err != nil {
			return Bot{}, err
		}
	}
	var staleKeys []string
	if patch.Appearance != nil {
		var rawPrev string
		var archived bool
		if err := tx.QueryRow(`SELECT appearance, archived FROM bots WHERE id=?`, id).Scan(&rawPrev, &archived); err != nil {
			return Bot{}, err
		}
		if archived {
			return Bot{}, sql.ErrNoRows
		}
		prevApp := parseAppearance(rawPrev)
		nextApp := patch.Appearance.Normalized()
		staleKeys, err = syncAvatarImageTx(tx, patch.Owner, "avatar:bot:"+id, prevApp.ImageID, nextApp.ImageID)
		if err != nil {
			return Bot{}, err
		}
	}
	if err := applyBotConfig(tx, id, patch); err != nil {
		return Bot{}, err
	}
	if patch.Pinned != nil && *patch.Pinned != prevPinned {
		if err := syncPinnedPosition(tx, botOrderSpec, id, *patch.Pinned); err != nil {
			return Bot{}, err
		}
	}
	b, err := queryBot(tx, id)
	if err != nil {
		return Bot{}, err
	}
	if b.Archived {
		return Bot{}, sql.ErrNoRows
	}
	if err := tx.Commit(); err != nil {
		return Bot{}, err
	}
	s.deleteMediaKeys(staleKeys...)
	return b, nil
}

func validateBotConfig(patch BotConfigUpdate) error {
	if (patch.ModelProviderID != nil) != (patch.ModelID != nil) {
		return ErrConflict
	}
	if patch.ModelProviderID != nil {
		p, m := strings.TrimSpace(*patch.ModelProviderID), strings.TrimSpace(*patch.ModelID)
		if (p == "") != (m == "") {
			return ErrConflict
		}
	}
	if patch.Appearance != nil && !patch.Appearance.Valid() {
		return ErrConflict
	}
	if patch.ReasoningEffort != nil && !ValidReasoningEffort(*patch.ReasoningEffort) {
		return ErrConflict
	}
	if patch.HostControl != nil && !ValidHostControl(*patch.HostControl) {
		return ErrConflict
	}

	return nil
}

func applyBotConfig(tx *sql.Tx, id string, patch BotConfigUpdate) error {
	var sets []string
	var args []any
	if patch.Name != nil {
		sets = append(sets, "name=?")
		args = append(args, strings.TrimSpace(*patch.Name))
	}
	if patch.Role != nil {
		sets = append(sets, "role=?")
		args = append(args, strings.TrimSpace(*patch.Role))
	}
	if patch.Appearance != nil {
		sets = append(sets, "appearance=?")
		args = append(args, appearanceJSON(*patch.Appearance))
	}
	if patch.Pinned != nil {
		sets = append(sets, "pinned=?")
		args = append(args, *patch.Pinned)
	}
	if patch.ModelProviderID != nil && patch.ModelID != nil {
		sets = append(sets, "model_provider_id=?,model_id=?")
		args = append(args, strings.TrimSpace(*patch.ModelProviderID), strings.TrimSpace(*patch.ModelID))
	}
	if patch.ReasoningEffort != nil {
		sets = append(sets, "reasoning_effort=?")
		args = append(args, strings.TrimSpace(*patch.ReasoningEffort))
	}
	if patch.MCPServers != nil {
		sets = append(sets, "mcp_servers=?")
		args = append(args, encodeStringList(*patch.MCPServers))
	}
	if patch.Skills != nil {
		sets = append(sets, "skills=?")
		args = append(args, encodeStringList(*patch.Skills))
	}
	if patch.HostControl != nil {
		sets = append(sets, "host_control=?")
		args = append(args, strings.TrimSpace(*patch.HostControl))
	}
	if len(sets) == 0 {
		return nil
	}
	args = append(args, id)
	res, err := tx.Exec(`UPDATE bots SET `+strings.Join(sets, ",")+` WHERE id=? AND archived=0`, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}

	return nil
}

// BotBusy reports whether an active Bot currently has queued or active tasks.
func (s *Store) BotBusy(id string) (bool, error) {
	var archived, busy bool
	err := s.db.QueryRow(`SELECT b.archived, EXISTS(SELECT 1 FROM tasks t WHERE t.bot_id=b.id AND t.state IN ('queued','running','pausing','waiting_user','manual')) FROM bots b WHERE b.id=?`, id).Scan(&archived, &busy)
	if err != nil {
		return false, err
	}
	if archived {
		return false, sql.ErrNoRows
	}
	return busy, nil
}

// Preserve files and history so removing a Bot can be undone. Active work
// cannot be removed; schedules are paused in the same transaction.
func (s *Store) ArchiveBot(id string, archived bool) (Bot, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Bot{}, err
	}
	defer tx.Rollback()
	var exists int
	if err = tx.QueryRow(`SELECT 1 FROM bots WHERE id=?`, id).Scan(&exists); err != nil {
		return Bot{}, err
	}
	if archived {
		var busy bool
		if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks WHERE bot_id=? AND state IN ('queued','running','pausing','waiting_user','manual'))`, id).Scan(&busy); err != nil {
			return Bot{}, err
		}
		if busy {
			return Bot{}, ErrConflict
		}
		if _, err = tx.Exec(`UPDATE routines SET enabled=0 WHERE bot_id=?`, id); err != nil {
			return Bot{}, err
		}
	}
	if _, err = tx.Exec(`UPDATE bots SET archived=?,pinned=CASE WHEN ? THEN 0 ELSE pinned END WHERE id=?`, archived, archived, id); err != nil {
		return Bot{}, err
	}
	if err = tx.Commit(); err != nil {
		return Bot{}, err
	}
	return s.Bot(id)
}
func (s *Store) ArchivedBots() ([]Bot, error) {
	rows, err := s.db.Query(`SELECT id,name,role,appearance,model_provider_id,model_id,reasoning_effort,mcp_servers,skills,host_control FROM bots WHERE archived=1 ORDER BY length(id),id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Bot{}
	for rows.Next() {
		var b Bot
		var raw, rawMCP, rawSkills string
		if err = rows.Scan(&b.ID, &b.Name, &b.Role, &raw, &b.ModelProviderID, &b.ModelID, &b.ReasoningEffort, &rawMCP, &rawSkills, &b.HostControl); err != nil {
			return nil, err
		}
		b.Appearance = parseAppearance(raw)
		b.MCPServers = parseStringList(rawMCP)
		b.Skills = parseStringList(rawSkills)
		b.HostControl = NormalizeHostControl(b.HostControl)
		b.Archived = true
		list = append(list, b)
	}
	return list, rows.Err()
}

func parseStringList(raw string) []string {
	var in []string
	if raw == "" || json.Unmarshal([]byte(raw), &in) != nil {
		return nil
	}
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, item := range in {
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func encodeStringList(in []string) string {
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, item := range in {
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	b, _ := json.Marshal(out)
	return string(b)
}

func (s *Store) DeleteChatMessage(bot, task, role string) error {
	if role != "user" && role != "assistant" {
		return sql.ErrNoRows
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists int
	if err = tx.QueryRow(`SELECT 1 FROM tasks WHERE id=? AND bot_id=?`, task, bot).Scan(&exists); err != nil {
		return err
	}
	var busy bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks WHERE bot_id=? AND state IN ('queued','running','pausing','waiting_user','manual'))`, bot).Scan(&busy); err != nil {
		return err
	}
	if busy {
		return ErrConflict
	}
	res, err := tx.Exec(`UPDATE chat_messages SET deleted=1 WHERE task_id=? AND role=? AND conversation_id=(SELECT id FROM conversations WHERE bot_id=?)`, task, role, bot)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	if role == "assistant" {
		if _, err = tx.Exec(`UPDATE chat_messages SET deleted=1 WHERE task_id=? AND role='user' AND body='' AND EXISTS(SELECT 1 FROM tasks WHERE id=? AND client_request_id LIKE 'internal:welcome:%')`, task, task); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(`DELETE FROM conversation_summaries WHERE conversation_id=(SELECT id FROM conversations WHERE bot_id=?)`, bot); err != nil {
		return err
	}
	return tx.Commit()
}
