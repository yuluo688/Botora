package tasks

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"path/filepath"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"botora/internal/agent"
	"botora/internal/browser"
	"botora/internal/bus"
	"botora/internal/i18n"
	"botora/internal/provider"
	"botora/internal/sites"
	"botora/internal/store"
	"botora/internal/workspace"
)

func toAgentQuote(q *store.MessageQuote) *agent.MessageQuote {
	if q == nil || strings.TrimSpace(q.Text) == "" {
		return nil
	}
	return &agent.MessageQuote{
		Text:       q.Text,
		Role:       q.Role,
		SenderName: q.SenderName,
	}
}

func toAgentImages(imgs []store.ChatImage) []agent.ImageInput {
	if len(imgs) == 0 {
		return nil
	}
	out := make([]agent.ImageInput, 0, len(imgs))
	for _, img := range imgs {
		out = append(out, agent.ImageInput{
			MIMEType: img.MIMEType,
			Base64:   base64.StdEncoding.EncodeToString(img.Data),
		})
	}
	return out
}

func (s *Service) groupChatContext(task store.Task, budget int) (agent.Conversation, string, error) {
	info, err := s.db.GroupTaskContext(task, budget)
	if err != nil {
		return agent.Conversation{}, "", err
	}
	members := info.Group.Members
	memberNames := make(map[string]string, len(members))
	var roster strings.Builder
	selfName := task.BotID
	for _, m := range members {
		memberNames[m.ID] = m.Name
		if m.ID == task.BotID {
			selfName = m.Name
		}
		roster.WriteString("- @")
		roster.WriteString(m.Name)
		if m.Role != "" {
			role := m.Role
			if len(members) > 16 {
				role = clipHostNotice(role, 80)
			}
			roster.WriteString("：")
			roster.WriteString(role)
		}
		roster.WriteByte('\n')
	}
	var sys strings.Builder
	fmt.Fprintf(&sys, "你正在群聊「%s」中与管理员及其他 Bot 协作成员对话。\n你的身份：%s（ID: %s）。\n", info.Group.Name, selfName, task.BotID)
	if info.Group.Topic != "" {
		fmt.Fprintf(&sys, "群聊主题：%s\n", info.Group.Topic)
	}
	sys.WriteString("群聊成员列表：\n")
	sys.WriteString(roster.String())
	modeRule := "当前群聊为「自由互聊」模式：在回复中写下 `@成员名称` 时，被 `@` 的成员会优先在群聊中接力回应你。"
	if info.Group.Mode == "mention" {
		modeRule = "当前群聊为「仅 @ 触发」模式：只有你在回复中明确写下 `@成员名称` 时，对应成员才会在群聊中回应你。"
	}
	fmt.Fprintf(&sys, "协作规则：\n1. 直接以你的身份与分工发言，不要在回复开头自加「[名称]：」前缀。\n2. 不要重复其他成员已说过的内容；可以补充、验证、反驳、追问或整合推进。\n3. %s\n4. 需要向某位群成员提问、请求协助或交由其接手时，请直接在回复正文写出 `@成员名称`（前后保留空格或标点，例如 `@成员名称 请……`）并说明具体问题，然后直接发送本轮回复等待对方在群里公开回复；不要替对方作答，也不要在需要等待回复时调用 `end_group_discussion`。\n5. 仅当问题已得到充分解决、且无需任何成员继续回应（回复中未 `@` 其他成员）时，再调用 `end_group_discussion` 工具并给出收尾回复。", modeRule)

	c := agent.Conversation{
		Role:              info.BotRole,
		GroupSystemPrompt: sys.String(),
	}

	l := s.Limits()
	prompt := task.Goal
	hist := info.History
	if len(hist) > 0 && hist[len(hist)-1].ID == info.Run.TriggerMessageID {
		last := hist[len(hist)-1]
		hist = hist[:len(hist)-1]
		c.CurrentQuote = toAgentQuote(last.Quote)
		if strings.TrimSpace(last.Body) != "" {
			prompt = last.Body
		} else {
			prompt = "请查看群聊中的图片、附件与讨论内容回复。"
		}
		if len(last.InputImages) > 0 {
			imgs, err := s.db.GroupMessageImages(last.ID)
			if err == nil {
				c.CurrentImages = toAgentImages(imgs)
			}
		}
		remainingFileText := int(l.AttachmentTextPreviewTotalBytes)
		if len(last.InputFiles) > 0 {
			files, err := s.db.GroupMessageFilePreviews(last.ID, int(l.AttachmentTextPreviewBytes)+utf8.UTFMax)
			if err == nil {
				c.CurrentFiles = toAgentFiles(files, &remainingFileText, l.AttachmentTextPreviewBytes)
			}
		}
	}

	// Attach up to configured max total images across current + recent group turns.
	remainingImages := l.ChatInputImageMaxCount - len(c.CurrentImages)
	remainingHistoryFileText := max(0, int(l.AttachmentTextPreviewTotalBytes)/2)
	turns := make([]agent.ChatTurn, len(hist))
	for i := len(hist) - 1; i >= 0; i-- {
		m := hist[i]
		speaker := "用户"
		isSelf := false
		if m.SenderType == "bot" {
			if name, ok := memberNames[m.SenderBotID]; ok {
				speaker = name
			} else if m.SenderBotID != "" {
				speaker = m.SenderBotID
			} else {
				speaker = "Bot"
			}
			isSelf = m.SenderBotID == task.BotID
		}
		turn := agent.ChatTurn{
			Speaker:       speaker,
			IsSelf:        isSelf,
			Quote:         toAgentQuote(m.Quote),
			State:         m.State,
			Status:        m.StatusText,
			SourceURL:     m.Browse,
			Evidence:      m.Evidence,
			ScreenshotURL: "",
		}
		if isSelf {
			turn.Reply = m.Body
		} else {
			turn.Prompt = m.Body
		}
		if m.Screenshot != nil {
			turn.ScreenshotURL = m.Screenshot.URL
			turn.WorkspaceScreenshot = m.Screenshot.Workspace
		}
		if !isSelf && len(m.InputImages) > 0 && remainingImages > 0 {
			if imgs, err := s.db.GroupMessageImages(m.ID); err == nil && len(imgs) > 0 {
				if len(imgs) > remainingImages {
					imgs = imgs[len(imgs)-remainingImages:]
				}
				turn.Images = toAgentImages(imgs)
				remainingImages -= len(turn.Images)
			}
		}
		if !isSelf && len(m.InputFiles) > 0 {
			if files, err := s.db.GroupMessageFilePreviews(m.ID, min(remainingHistoryFileText, int(l.AttachmentTextPreviewBytes))+utf8.UTFMax); err == nil && len(files) > 0 {
				turn.Files = toAgentFiles(files, &remainingHistoryFileText, l.AttachmentTextPreviewBytes)
			}
		}
		turns[i] = turn
	}
	c.Turns = turns
	return c, prompt, nil
}

func (s *Service) chatContext(task store.Task, budget ...int) (agent.Conversation, int64, error) {
	return s.chatContextForParent(task, "", budget...)
}

func (s *Service) chatContextForParent(task store.Task, parent string, budget ...int) (agent.Conversation, int64, error) {
	var role string
	var history []store.ChatTurn
	var olderBefore int64
	var err error
	if parent != "" && len(budget) == 1 {
		role, history, olderBefore, err = s.db.BudgetedInterjectionContext(task, parent, budget[0])
	} else if len(budget) == 1 {
		role, history, olderBefore, err = s.db.BudgetedChatContext(task, budget[0])
	} else {
		role, history, olderBefore, err = s.db.ChatContext(task)
	}
	if err != nil {
		return agent.Conversation{}, 0, err
	}
	c := agent.Conversation{Role: role, Turns: make([]agent.ChatTurn, 0, len(history))}
	for _, turn := range history {
		record := agent.ChatTurn{
			Prompt: turn.Prompt, Quote: toAgentQuote(turn.Quote), Reply: turn.Reply, SourceURL: turn.Browse, Evidence: turn.Evidence,
			State: turn.State, Status: turn.Message, WorkspaceOpened: turn.WorkspaceOpened,
		}
		if turn.Notice != "" {
			record.Status = turn.Notice
		}
		if turn.Screenshot != nil {
			record.ScreenshotURL = turn.Screenshot.URL
			record.WorkspaceScreenshot = turn.Screenshot.Workspace
		}
		c.Turns = append(c.Turns, record)
	}
	if currentQuote, qErr := s.db.TaskMessageQuote(task.ID); qErr == nil {
		c.CurrentQuote = toAgentQuote(currentQuote)
	}
	l := s.Limits()
	currentImgs, imgErr := s.db.TaskInputImages(task.ID)
	if imgErr == nil && len(currentImgs) > 0 {
		c.CurrentImages = toAgentImages(currentImgs)
	}
	remainingFileText := int(l.AttachmentTextPreviewTotalBytes)
	currentFiles, fileErr := s.db.TaskInputFilePreviews(task.ID, int(l.AttachmentTextPreviewBytes)+utf8.UTFMax)
	if fileErr == nil && len(currentFiles) > 0 {
		c.CurrentFiles = toAgentFiles(currentFiles, &remainingFileText, l.AttachmentTextPreviewBytes)
	}
	remainingImages := l.ChatInputImageMaxCount - len(c.CurrentImages)
	for i := len(history) - 1; i >= 0 && remainingImages > 0; i-- {
		if len(history[i].InputImages) == 0 {
			continue
		}
		imgs, err := s.db.TaskInputImages(history[i].TaskID)
		if err != nil || len(imgs) == 0 {
			continue
		}
		if len(imgs) > remainingImages {
			imgs = imgs[len(imgs)-remainingImages:]
		}
		c.Turns[i].Images = toAgentImages(imgs)
		remainingImages -= len(imgs)
	}
	for i := len(history) - 1; i >= 0; i-- {
		if len(history[i].InputFiles) == 0 {
			continue
		}
		files := make([]store.ChatInputFile, len(history[i].InputFiles))
		for j, info := range history[i].InputFiles {
			files[j].ChatInputFileInfo = info
		}
		if remainingFileText > 0 {
			files, err = s.db.TaskInputFilePreviews(history[i].TaskID, min(remainingFileText, int(l.AttachmentTextPreviewBytes))+utf8.UTFMax)
			if err != nil {
				return c, 0, err
			}
		}
		c.Turns[i].Files = toAgentFiles(files, &remainingFileText, l.AttachmentTextPreviewBytes)
	}
	return c, olderBefore, nil
}

func (s *Service) chat(r *run, task store.Task) {
	fail := func(message string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if r.ctx.Err() != nil {
			s.interruptOnExit(r)
		} else {
			_ = s.change(r, "failed", message)
		}
	}
	isGroup, _ := s.db.IsGroupTask(task.ID)
	var groupEndRequested bool
	if isGroup {
		defer func() {
			if err := s.db.AdvanceGroupRun(task.ID, groupEndRequested); err != nil {
				slog.Warn("advance group run failed", "task", task.ID, "error", err)
			}
		}()
	}
	var botMCPIDs, botSkillIDs []string
	var botRole, botEffort string
	hostControl := store.HostControlStandard
	chatModel := r.opt.ProductionModel
	if b, botErr := s.db.Bot(task.BotID); botErr == nil {
		chatModel = r.opt.ModelForBot(b.ModelProviderID, b.ModelID)
		botMCPIDs, botSkillIDs = b.MCPServers, b.Skills
		hostControl = store.NormalizeHostControl(b.HostControl)
		botRole = b.Role
		botEffort = b.ReasoningEffort
	}
	if chatModel == nil {
		fail("对话模型未配置，未执行；请先在「应用设置」中配置模型或为该 Bot 指定模型")
		return
	}
	window := modelWindow(chatModel)
	scheduled, err := s.db.ChatTriggerScheduled(task.ID)
	if err != nil {
		fail("无法读取任务来源，未调用模型")
		return
	}
	inputBudget := window - provider.OutputReserve(window)
	var currentQuoteBytes int
	if q, qErr := s.db.TaskMessageQuote(task.ID); qErr == nil && q != nil {
		currentQuoteBytes = len(q.Text)
	}
	historyBudget := max(0, min(192<<10, inputBudget*2/3, inputBudget-(9<<10))-len(task.Goal)-currentQuoteBytes)
	var history agent.Conversation
	var olderBefore int64
	ancestors, err := s.db.DelegationAncestors(task.ID)
	if err != nil {
		fail("无法读取 Bot 委派关系，未调用模型")
		return
	}
	delegated := len(ancestors) > 0
	promptGoal := task.Goal
	if isGroup {
		history, promptGoal, err = s.groupChatContext(task, historyBudget)
	} else if delegated {
		history.Role = botRole
		history.Runtime = "这是已授权的跨 Bot 委派。执行当前委派目标，将事实和产物交付给原任务。"
	} else {
		history, olderBefore, err = s.chatContext(task, historyBudget)
		if strings.TrimSpace(promptGoal) == "" && (len(history.CurrentImages) > 0 || len(history.CurrentFiles) > 0) {
			promptGoal = "请查看并分析用户上传的图片或附件。"
		}
	}
	if err != nil {
		fail("无法读取对话上下文，未调用模型")
		return
	}
	a := &assistantRun{s: s, r: r, runID: task.RunID, goal: promptGoal, allowed: make(map[string]sites.Site), isGroup: isGroup, isDelegated: delegated,
		botChain:        append(ancestors, task.BotID),
		consultBudget:   new(atomic.Int32),
		historyBudget:   min(32<<10, max(1024, inputBudget/12)),
		botMCPIDs:       botMCPIDs,
		botSkillIDs:     botSkillIDs,
		publishedSkills: s.publishedSkills(r.ctx, task.BotID),
		hostControl:     hostControl,
		chatModel:       chatModel}
	if hasTextFilePreview(history.CurrentFiles) || isGroup {
		a.taintedUntrusted.Store(true)
		a.taintedExternal.Store(true)
	}
	if isGroup {
		defer func() { groupEndRequested = a.groupEndRequested }()
	}
	stagedInputsNote := a.stageCurrentTaskInputs(task, isGroup, len(history.CurrentImages) > 0, len(history.CurrentFiles) > 0)
	a.rememberNoticeSecrets(promptGoal)
	for _, turn := range history.Turns {
		a.rememberNoticeSecrets(turn.Prompt)
	}
	if r.opt.WorkspaceProfiles != nil {
		s.mu.Lock()
		var closed *browser.ProfileSession
		if session := s.takeIdleWorkspaceLocked(task.BotID); session != nil {
			select {
			case <-session.Done():
				closed = session
			default:
				a.workspaceSession = session
				r.workspaceSession = session
				id := store.ID()
				r.pages = []controlPage{{WorkspacePage: WorkspacePage{ID: id, Title: "Bot 浏览器", InteractiveWeb: true, SharedBrowser: true}, page: session.Page}}
				r.page, r.focus, r.assistantWeb, r.workspaceWeb = session.Page, id, true, true
				history.Runtime = "此 Bot 的浏览器页面仍然打开。需要继续前先调用 inspect_browser_workspace；不要重复打开或猜测页面状态。"
			}
		}
		s.mu.Unlock()
		if closed != nil {
			_ = closed.Finish()
			s.decBrowser()
		}
	}
	for _, site := range sites.ExplicitLinks(promptGoal) {
		a.allowed[site.URL] = site
	}
	defer a.close()
	prepareCtx, stopPreparing := a.startWaitHeartbeat(r.localizedContext())
	a.initExtensions(prepareCtx)
	if olderBefore > 0 && !scheduled {
		summaryCtx := context.WithValue(prepareCtx, modelWaitLabelKey{}, "正在等待模型整理较早的对话")
		var incomplete bool
		history.Summary, incomplete = s.summarizeChat(provider.WithContextBudget(summaryCtx), task, chatModel, olderBefore)
		if incomplete && r.ctx.Err() == nil {
			a.event("history_partial", "较早对话未能全部整理；原文仍可查阅")
		}
	}
	stopPreparing()
	if scheduled {
		history.Runtime = "当前是 Botora 定时任务。现在执行任务说明，按实际结果在本对话交付。需要用户信息、操作确认或接管时，使用对应工具保留上文，等待条件满足后继续。\n" + history.Runtime
	}
	checkpoint, resuming, err := s.db.AssistantCheckpoint(task.ID)
	if err != nil {
		fail("无法读取任务的恢复记录")
		return
	}
	if resuming {
		a.restoredActions = make(map[string]store.AssistantActionReceipt, len(checkpoint.Actions)+len(checkpoint.Receipts))
		for key, name := range checkpoint.Actions {
			a.restoredActions[key] = store.AssistantActionReceipt{Tool: name}
		}
		maps.Copy(a.restoredActions, checkpoint.Receipts)
		r.resumedApproval = &checkpoint
		if len(a.restoredActions) > 0 {
			a.taintedUntrusted.Store(true)
		}
		a.inputRuntime = history.Runtime + "\n" + resumeInstructions(checkpoint, task.InputReceipt, r.resumedInput)
		a.rememberInputCredentials(r.resumedInput.credentials)
		r.resumedInput = resumedInput{}
		history.RuntimeAfterGoal, history.Runtime = !isGroup, a.inputRuntime
		if a.workspaceSession != nil {
			a.workspaceNeedsInspection = true
			history.Runtime += "\n浏览器可用，请先调用 inspect_browser_workspace。"
		}
	}
	lastWorkspaceHandbacks := 0
	initialGenerationSeen := false
	stagedTasks := map[string]bool{task.ID: true}
	var extraImages []agent.ImageInput
	var extraFiles []agent.FileInput
	var extraStagedNote string
	var progress agent.AssistantProgress
	for {
		r.gate.Lock()
		s.mu.Lock()
		if r.ctx.Err() != nil {
			s.interruptOnExit(r)
			s.mu.Unlock()
			r.gate.Unlock()
			return
		}
		if r.t.State != "running" {
			var pageDone <-chan struct{}
			if r.page != nil {
				pageDone = r.page.Done()
			}
			s.mu.Unlock()
			r.gate.Unlock()
			lost := false
			select {
			case <-pageDone:
				lost = true
			case <-r.ctx.Done():
			case <-r.wake:
			}
			if lost {
				if r.ctx.Err() != nil {
					s.mu.Lock()
					s.interruptOnExit(r)
					s.mu.Unlock()
					return
				}
				s.mu.Lock()
				changed := r.workspaceWeb && r.page != nil && r.page.Done() != pageDone
				s.mu.Unlock()
				if changed {
					continue
				}
				s.interrupt(r)
				return
			}
			continue
		}
		if !r.internalTask {
			if promoted, ok, err := s.db.PromotePendingSteers(r.t, r.steerRootID()); err != nil {
				slog.Warn("promote pending steers failed", "task", r.t.ID, "error", err)
			} else if ok {
				s.adoptSteerTaskLocked(r, promoted)
			}
		}
		gen := r.gen
		if !initialGenerationSeen {
			if gen == 1 {
				lastWorkspaceHandbacks = r.workspaceHandbacks
			}
			initialGenerationSeen = true
		}
		conversation := history
		a.olderBefore = olderBefore
		a.historyReads = 0
		if gen != 1 {
			if a.workspaceSession != nil && r.page != nil {
				a.workspaceSession.Page = r.page
			}
			// No old coordinates, link IDs or stale evidence survive handover.
			a.resetObservation()
			a.calls = 0
			a.blocked = ""
			if r.hostResumeHandback {
				r.hostResumeHandback = false
				conversation.RuntimeAfterGoal = true
				conversation.Runtime = "人工已交还电脑桌面。根据原任务和已完成的步骤继续。如果只需确认交还，直接回复。只有确实需要观察桌面且符合用户要求时才截屏或调用视觉分析。"
				if r.workspaceWeb {
					a.workspaceNeedsInspection = true
					conversation.Runtime += " 若仍需操作 Bot 浏览器，也请先调用 inspect_browser_workspace。"
				}
			} else if r.workspaceWeb {
				conversation.RuntimeAfterGoal = true
				a.workspaceResumeHandback = r.workspaceHandbacks > lastWorkspaceHandbacks
				conversation.Runtime = workspaceResumeRuntime(r.workspaceHandbacks, a.workspaceResumeHandback)
			} else if r.hostScreenActive {
				conversation.RuntimeAfterGoal = true
				conversation.Runtime = "任务执行已继续，这不表示发生了远端桌面接管或交还。当前控制权属于 Bot，无须等待交还；如果用户表示已在本地操作完成或提出新要求，请先按需观察桌面或窗口状态，再根据实际状态继续。"
			}
			if r.pendingInputResult != "" {
				a.rememberInputCredentials(r.pendingInputCredentials)
				a.inputRuntime = r.pendingInputResult
				r.pendingInputResult = ""
				r.pendingInputCredentials = nil
			}
			if a.inputRuntime != "" && !strings.Contains(conversation.Runtime, a.inputRuntime) {
				conversation.Runtime += "\n" + a.inputRuntime
				conversation.RuntimeAfterGoal = true
			}
			if r.pendingSteerNote != "" {
				if conversation.Runtime != "" {
					conversation.Runtime += "\n"
				}
				conversation.Runtime += r.pendingSteerNote
				conversation.RuntimeAfterGoal = true
				r.pendingSteerNote = ""
			}
			if r.workspaceWeb && r.workspaceHandbacks > lastWorkspaceHandbacks {
				a.workspaceResumeHandback = true
				a.verification = workspaceVerification{}
				lastWorkspaceHandbacks = r.workspaceHandbacks
			}
			if r.workspaceWeb {
				a.workspaceNeedsInspection = true
				conversation.Runtime += "\n浏览器先前的观察已经失效。继续操作前请先调用 inspect_browser_workspace。"
			}
		}
		if items, err := s.db.InterjectionItems(r.steerRootID()); err == nil && len(items) > 0 {
			var text strings.Builder
			text.WriteString(conversation.Runtime)
			text.WriteString("\n执行期间用户补充了以下消息。结合原任务判断哪些是新要求、哪些只是提问；之前的步骤可能已部分执行，先核对实际状态，不要重复造成副作用，也不要假装已经完成未执行的操作：\n")
			for _, item := range items {
				a.rememberNoticeSecrets(item.Prompt)
				for _, site := range sites.ExplicitLinks(item.Prompt) {
					a.allowed[site.URL] = site
				}
				text.WriteString("- ")
				if item.Quote != nil && strings.TrimSpace(item.Quote.Text) != "" {
					compact := strings.Join(strings.Fields(strings.TrimSpace(item.Quote.Text)), " ")
					runes := []rune(compact)
					if len(runes) > 240 {
						compact = string(runes[:240]) + "…"
					}
					fmt.Fprintf(&text, "[引用 %s：%s] ", agent.QuoteSenderLabel(item.Quote.Role, item.Quote.SenderName), compact)
				}
				promptLine := item.Prompt
				if strings.TrimSpace(promptLine) == "" {
					promptLine = "（用户附带了新的图片或文件，请查看当前附件与图片）"
				}
				text.WriteString(promptLine)
				text.WriteByte('\n')
			}
			conversation.Runtime = text.String()
			if !isGroup {
				conversation.RuntimeAfterGoal = true
			}
		}
		conversation.OlderHistory = a.canReadHistory()
		currentTask := r.t
		ctx, cancel := context.WithCancel(r.localizedContext())
		r.stepCancel = cancel
		s.mu.Unlock()
		r.gate.Unlock()
		if !isGroup && !stagedTasks[currentTask.ID] {
			stagedTasks[currentTask.ID] = true
			l := s.Limits()
			imgs, imgErr := s.db.TaskInputImages(currentTask.ID)
			if imgErr == nil && len(imgs) > 0 {
				extraImages = append(extraImages, toAgentImages(imgs)...)
			}
			files, fileErr := s.db.TaskInputFilePreviews(currentTask.ID, int(l.AttachmentTextPreviewBytes)+utf8.UTFMax)
			if fileErr == nil && len(files) > 0 {
				remaining := int(l.AttachmentTextPreviewTotalBytes)
				converted := toAgentFiles(files, &remaining, l.AttachmentTextPreviewBytes)
				extraFiles = append(extraFiles, converted...)
				if hasTextFilePreview(converted) {
					a.taintedUntrusted.Store(true)
					a.taintedExternal.Store(true)
				}
			}
			if note := a.stageCurrentTaskInputs(currentTask, false, len(imgs) > 0, len(files) > 0); note != "" {
				if extraStagedNote != "" {
					extraStagedNote += "\n"
				}
				extraStagedNote += note
			}
		}
		if len(extraImages) > 0 {
			conversation.CurrentImages = append(append([]agent.ImageInput(nil), conversation.CurrentImages...), extraImages...)
		}
		if len(extraFiles) > 0 {
			conversation.CurrentFiles = append(append([]agent.FileInput(nil), conversation.CurrentFiles...), extraFiles...)
		}
		combinedStagedNote := stagedInputsNote
		if extraStagedNote != "" {
			if combinedStagedNote != "" {
				combinedStagedNote += "\n"
			}
			combinedStagedNote += extraStagedNote
		}
		if combinedStagedNote != "" {
			if strings.TrimSpace(conversation.Runtime) != "" {
				conversation.Runtime += "\n" + combinedStagedNote
			} else {
				conversation.Runtime = combinedStagedNote
			}
		}
		if len(a.mcpWarnings) > 0 {
			var warnBuf strings.Builder
			if conversation.Runtime != "" {
				warnBuf.WriteString(conversation.Runtime)
				warnBuf.WriteByte('\n')
			}
			for _, w := range a.mcpWarnings {
				warnBuf.WriteString("- ")
				warnBuf.WriteString(w)
				warnBuf.WriteByte('\n')
			}
			conversation.Runtime = warnBuf.String()
		}
		waitCtx, stopHeartbeat := a.startWaitHeartbeat(ctx)
		runCtx := provider.WithReasoningEffort(provider.WithContextBudget(waitCtx), s.botReasoningEffort(task.BotID, botEffort))
		runCtx = agent.WithStepTextCallback(runCtx, func(text string) {
			a.publishStepText(ctx, text)
		})
		runCtx = agent.WithLiveOutput(runCtx, func(output agent.LiveOutput) {
			a.publishLive(ctx, gen, output)
		})
		reply, err := a.runAssistantTurn(runCtx, gen, conversation, promptGoal, &progress)
		// A model may answer an explicit request to visit a supplied URL from
		// memory without making any tool calls. Give it one bounded opportunity
		// to actually do the work; never retry after any tool call or handover.
		r.gate.Lock()
		s.mu.Lock()
		browserAvailable := r.opt.WorkspaceProfiles != nil
		retryVisit := err == nil && ctx.Err() == nil && gen == 1 && gen == r.gen && r.t.State == "running" && browserAvailable && a.calls == 0 && explicitVisit(promptGoal)
		s.mu.Unlock()
		r.gate.Unlock()
		if retryVisit {
			a.event("action_retry", "模型未执行网页访问，正在重新尝试")
			conversation.Runtime = "用户明确要求访问所给网址。上一次回答未调用工具，不是网页观察；请实际调用 open_browser_workspace 并观察页面，无法访问时调用 report_blocked。不要凭记忆声称已访问。"
			reply, err = a.runAssistantTurn(runCtx, gen, conversation, promptGoal, &progress)
			r.gate.Lock()
			s.mu.Lock()
			if err == nil && ctx.Err() == nil && gen == r.gen && r.t.State == "running" && !a.browserOpenAttempted && a.blocked == "" {
				a.blocked = "未执行网页访问；没有网页操作回执"
				reply = "未能实际打开并核对所给网页，请稍后重试。"
			}
			s.mu.Unlock()
			r.gate.Unlock()
		}
		stopHeartbeat()
		cancel()
		if s.finishAssistantGeneration(a, gen, reply, err) {
			return
		}
	}
}

func safeStagedInputName(name, fallbackExt string, idx int) string {
	base := strings.TrimSpace(filepath.Base(strings.ReplaceAll(name, "\\", "/")))
	base = strings.Map(func(r rune) rune {
		if r < 0x20 || r == '<' || r == '>' || r == ':' || r == '"' || r == '/' || r == '\\' || r == '|' || r == '?' || r == '*' {
			return '_'
		}
		return r
	}, base)
	base = strings.TrimLeft(base, ".")
	if base == "" || base == "." || base == ".." {
		base = fmt.Sprintf("upload-%d%s", idx+1, fallbackExt)
	}
	if filepath.Ext(base) == "" && fallbackExt != "" {
		base += fallbackExt
	}
	return base
}

func extensionForImageMIME(mimeType string) string {
	switch strings.ToLower(strings.TrimSpace(mimeType)) {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	default:
		return ".bin"
	}
}

func (a *assistantRun) stageCurrentTaskInputs(task store.Task, isGroup, hasImages, hasFiles bool) string {
	if !isGroup && !hasImages && !hasFiles {
		return ""
	}
	var imgs []store.ChatImageInfo
	var files []store.ChatInputFileInfo
	if isGroup {
		if run, _, err := a.s.db.GroupRunForTask(task.ID); err == nil && run.TriggerMessageID > 0 {
			imgs, _ = a.s.db.GroupMessageImageInfos(run.TriggerMessageID)
			files, _ = a.s.db.GroupMessageFileInfos(run.TriggerMessageID)
		}
	} else {
		if hasImages {
			imgs, _ = a.s.db.TaskInputImageInfos(task.ID)
		}
		if hasFiles {
			files, _ = a.s.db.TaskInputFileInfos(task.ID)
		}
	}
	if len(imgs) == 0 && len(files) == 0 {
		return ""
	}
	prefix := task.ID
	if len(prefix) > 8 {
		prefix = prefix[:8]
	}
	db, bot := a.s.db, task.BotID
	if err := db.CreateWorkspaceDirectory(bot, "", "inputs"); err != nil && !errors.Is(err, workspace.ErrFileExists) {
		return ""
	}
	if err := db.CreateWorkspaceDirectory(bot, "inputs", prefix); err != nil && !errors.Is(err, workspace.ErrFileExists) {
		return ""
	}
	dir := "inputs/" + prefix + "/"
	used := map[string]bool{}
	stageUnique := func(rawName, ext string, idx int, storageKey string, size int64) string {
		name := safeStagedInputName(rawName, ext, idx)
		stem := strings.TrimSuffix(name, filepath.Ext(name))
		sfx := filepath.Ext(name)
		candidate := name
		for n := 2; used[strings.ToLower(candidate)]; n++ {
			candidate = fmt.Sprintf("%s-%d%s", stem, n, sfx)
		}
		used[strings.ToLower(candidate)] = true
		dst := dir + candidate
		if err := db.StageMediaToWorkspace(bot, dst, storageKey, size); err != nil {
			return ""
		}
		return dst
	}
	var paths []string
	for i, img := range imgs {
		if img.Size == 0 || img.StorageKey == "" {
			continue
		}
		if p := stageUnique(img.Name, extensionForImageMIME(img.MIMEType), i, img.StorageKey, img.Size); p != "" {
			paths = append(paths, p)
		}
	}
	for i, f := range files {
		if f.StorageKey == "" {
			continue
		}
		if p := stageUnique(f.Name, "", i, f.StorageKey, f.Size); p != "" {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		return ""
	}
	return "本轮上传的原始文件已保存到以下工作区相对路径。可用 read_workspace_text 分段读取文本，或用已配置的处理工具访问原始文件。\n- " + strings.Join(paths, "\n- ")
}

// Caller holds Service.mu; a generation can restart due to an interjection
// without any human takeover, including after a prior handback.
func workspaceResumeRuntime(handbacks int, handback bool) string {
	if handback {
		return fmt.Sprintf("人工已在本任务中交还同一浏览器 %d 次；这些接管请求已经完成，不要从头重复原任务中已完成的人工步骤。浏览器页面仍然存在，可能包含人工刚完成的操作。不要重新打开、导航或点击；必须先调用 inspect_browser_workspace 观察当前页面，再根据实际状态继续。仅当观察后发现仍需登录、验证或其他人工操作时，才再次请求人工接管；不要假称已登录。", handbacks)
	}
	return "任务执行已中断并重新开始模型步骤，这不表示发生了人工接管或交还。当前浏览器控制权属于 Bot，用户没有接管，无须等待交还；先前的等待人工请求不代表用户正在操作。浏览器页面仍然存在，之前的观察可能已过期。不要重新打开、导航或点击；必须先调用 inspect_browser_workspace 观察当前页面，再根据实际状态和用户补充继续；若用户已为当前站点提供登录信息，可按正常登录流程使用，不要复述密码。仅当仍缺少必要信息或需要人工验证等操作时再次请求接管。"
}

// Restrict the retry to an unambiguous explicit visit, never just a URL or a
// request not to visit it. It only prompts the model; normal tool URL checks,
// browser isolation, cancellation and authorization remain in force.
func explicitVisit(goal string) bool {
	if nativeScheduleRequest(goal) || len(sites.ExplicitLinks(goal)) != 1 {
		return false
	}
	s := strings.ToLower(goal)
	for _, no := range []string{"不要打开", "不用打开", "不必打开", "无需打开", "不要访问", "不用访问", "不必访问", "无需访问", "不要浏览", "无需浏览", "do not open", "don't open", "do not visit", "don't visit", "without opening"} {
		if strings.Contains(s, no) {
			return false
		}
	}
	for _, action := range []string{"打开", "访问", "浏览", "open ", "visit ", "browse "} {
		if strings.Contains(s, action) {
			return true
		}
	}
	return false
}

func (s *Service) botReasoningEffort(botID, fallback string) string {
	if s != nil && s.db != nil && botID != "" {
		if b, err := s.db.Bot(botID); err == nil {
			return b.ReasoningEffort
		}
	}
	return fallback
}

func (s *Service) finishAssistantGeneration(a *assistantRun, gen uint64, reply string, modelErr error) bool {
	r := a.r
	var (
		updated         store.Task
		redactedReply   string
		redactedBlocked string
		hadTakeover     bool
		saved           bool
	)
	done := func() bool {
		// Wait for a cancelled tool invocation to leave the gate before reading
		// its evidence. Always acquire the locks in the same order as the tools.
		r.gate.Lock()
		defer r.gate.Unlock()
		s.mu.Lock()
		defer s.mu.Unlock()
		r.stepCancel = nil
		if r.ctx.Err() != nil {
			s.interruptOnExit(r)
			return true
		}
		if gen != r.gen || r.t.State != "running" {
			return false
		}
		blocked := a.blocked
		if blocked == "" {
			blocked = a.gateError
		}
		if modelErr != nil && blocked == "" {
			localized := r.localizedContext()
			blocked = modelFailureCtx(localized, modelErr, "模型未返回有效回复")
			if s.retryRoutine(r, modelErr, i18n.Tr(i18n.FromContext(localized), "模型服务暂时不可用。")) {
				return true
			}
		}
		if strings.TrimSpace(reply) == "" && blocked == "" {
			blocked = i18n.Tr(i18n.FromContext(r.localizedContext()), "模型未返回有效回复")
		}
		shot := a.screenshot
		attachment := a.attachment
		extras := a.extraAttachments
		if modelErr != nil || strings.TrimSpace(reply) == "" {
			shot = nil
			attachment = nil
			extras = nil
		}
		if blocked != "" {
			attachment = nil
			extras = nil
		}
		if blocked == "" && a.browserOpenAttempted && shot == nil && a.workspaceSession == nil {
			blocked = "网页操作未完成核对，未生成浏览回执"
		}
		if blocked == "" && a.browserOpenAttempted && a.workspaceSession != nil && !a.workspaceObserved {
			blocked = "浏览器已打开，但未能读取页面；无法确认任务完成"
		}
		if blocked != "" {
			attachment = nil
			extras = nil
		}
		files := []*store.ChatAttachment{attachment}
		if attachment != nil {
			files = append(files, extras...)
		}
		maxTextRedact := s.Limits().BotTextAttachmentMaxBytes
		for i, file := range files {
			if file == nil || len(a.noticeSecrets) == 0 || file.ByteSize() > maxTextRedact {
				continue
			}
			raw := file.Data
			if file.Staged != nil {
				f, openErr := file.Staged.Open()
				if openErr != nil {
					continue
				}
				b, readErr := io.ReadAll(io.LimitReader(f, maxTextRedact+1))
				_ = f.Close()
				if readErr != nil || int64(len(b)) > maxTextRedact {
					continue
				}
				raw = b
			}
			if !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
				continue
			}
			if content := a.redactOutput(string(raw)); content != string(raw) {
				if file.Staged != nil {
					file.Staged.Remove()
				}
				files[i] = &store.ChatAttachment{Name: file.Name, Size: int64(len(content)), Data: []byte(content)}
			}
		}
		redactedReply = a.redactOutput(reply)
		redactedBlocked = a.redactOutput(blocked)
		var err error
		updated, err = s.db.FinishAssistant(r.t.ID, r.t.Version, redactedReply, redactedBlocked, shot, files...)
		if err != nil {
			_ = s.change(r, "interrupted", "未能保存结果；未自动重试")
			return true
		}
		r.t = updated
		s.clearLiveLocked(r)
		hadTakeover = r.workspaceHandbacks > 0
		saved = true
		return true
	}()
	if !saved {
		return done
	}
	// Release r.gate and s.mu before publishing events or recording evolution,
	// because RecordTaskEvolution acquires s.mu to schedule async evolution.
	var groupID string
	if a.isGroup && s.db != nil {
		if run, _, gerr := s.db.GroupRunForTask(updated.ID); gerr == nil {
			groupID = run.GroupID
		}
	}
	if s.eventBus != nil {
		topic := bus.TopicTaskCompleted
		if updated.State != "succeeded" {
			topic = bus.TopicTaskFailed
		}
		s.eventBus.Publish(bus.Event{
			Topic:   topic,
			BotID:   updated.BotID,
			GroupID: groupID,
			TaskID:  updated.ID,
			Source:  "assistant",
			Payload: map[string]any{
				"state":   updated.State,
				"goal":    updated.Goal,
				"message": updated.Message,
				"blocked": redactedBlocked,
			},
		})
	}
	if r.opt.AutoMemoryExtract && updated.State == "succeeded" && s.memExt != nil && strings.TrimSpace(reply) != "" {
		if m := a.botModel(); m != nil {
			s.memExt.ScheduleAsync(s.ctx, m, updated.BotID, groupID, updated.ID, updated.Goal, redactedReply)
		}
	}
	botModelProv, botModelID := "", ""
	if b, berr := s.db.Bot(updated.BotID); berr == nil {
		botModelProv, botModelID = b.ModelProviderID, b.ModelID
	}
	s.RecordTaskEvolution(updated, redactedBlocked, hadTakeover, modelErr, r.opt.AutoEvolution, botModelProv, botModelID)
	return true
}

// Called only with s.mu held after cancellation and (for browsing) generation
// checks. That prevents late model output from overwriting a newer state.
func (s *Service) completeChat(r *run, reply string) {
	t, err := s.db.CompleteChat(r.t.ID, r.t.Version, reply)
	if err != nil {
		slog.Error("could not save chat reply", "task", r.t.ID)
		_ = s.change(r, "interrupted", "未能保存模型结果；未自动重试")
		return
	}
	r.t = t
}
