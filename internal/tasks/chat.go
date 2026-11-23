package tasks

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"bothub/internal/agent"
	"bothub/internal/browser"
	"bothub/internal/provider"
	"bothub/internal/sites"
	"bothub/internal/store"
)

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
	if c.Memory, err = s.db.Memory(task.BotID); err != nil {
		return c, 0, err
	}
	if c.Handoff, err = s.db.HandoffSource(task.ID); err != nil {
		return c, 0, err
	}
	for _, turn := range history {
		record := agent.ChatTurn{
			Prompt: turn.Prompt, Reply: turn.Reply, SourceURL: turn.Browse, Evidence: turn.Evidence,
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
	if r.opt.ProductionModel == nil {
		fail("正式模型未配置，未执行；配置后可在对话中重新发送")
		return
	}
	window := modelWindow(r.opt.ProductionModel)
	inputBudget := window - provider.OutputReserve(window)
	historyBudget := min(192<<10, inputBudget*2/3, inputBudget-(9<<10)) - len(task.Goal)
	history, olderBefore, err := s.chatContext(task, historyBudget)
	if err != nil {
		fail("无法读取对话上下文，未调用模型")
		return
	}
	restricted, err := s.db.ChatToolsRestricted(task.ID)
	if err != nil {
		fail("无法读取任务权限，未调用模型")
		return
	}
	interactive, err := s.db.IsInteractiveChat(task.ID)
	if err != nil {
		fail("无法读取任务来源，未调用模型")
		return
	}
	a := &assistantRun{s: s, r: r, runID: task.RunID, goal: task.Goal, allowed: make(map[string]sites.Site), restricted: restricted, interactive: interactive,
		historyBudget: min(32<<10, max(1024, inputBudget/12))}
	a.rememberNoticeSecrets(task.Goal)
	for _, turn := range history.Turns {
		a.rememberNoticeSecrets(turn.Prompt)
	}
	if interactive && !restricted && r.opt.WorkspaceProfiles != nil {
		s.mu.Lock()
		var closed *browser.ProfileSession
		if session := s.idleBrowsers[task.BotID]; session != nil {
			delete(s.idleBrowsers, task.BotID)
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
			<-s.browserSlots
		}
	}
	for _, site := range sites.ExplicitLinks(task.Goal) {
		a.allowed[site.URL] = site
	}
	defer a.close()
	if olderBefore > 0 && interactive && !restricted {
		var incomplete bool
		history.Summary, incomplete = s.summarizeChat(provider.WithContextBudget(r.ctx), task, r.opt.ProductionModel, olderBefore)
		if incomplete && r.ctx.Err() == nil {
			a.event("history_partial", "较早对话未能全部整理；原文仍可查阅")
		}
	}
	lastWorkspaceHandbacks := 0
	initialGenerationSeen := false
	for {
		s.mu.Lock()
		if r.ctx.Err() != nil {
			s.interruptOnExit(r)
			s.mu.Unlock()
			return
		}
		if r.t.State != "running" {
			var pageDone <-chan struct{}
			var deadline <-chan time.Time
			var timer *time.Timer
			if r.page != nil {
				pageDone = r.page.Done()
			}
			login := r.login
			if login != nil {
				if r.t.State == "pausing" {
					pageDone = nil // authorized handback deliberately closes the human browser
				} else {
					timer = time.NewTimer(time.Until(login.expires))
					deadline = timer.C
				}
			}
			s.mu.Unlock()
			lost := false
			select {
			case <-pageDone:
				lost = true
			case <-deadline:
				lost = true
			case <-r.ctx.Done():
			case <-r.wake:
			}
			if timer != nil {
				timer.Stop()
			}
			if lost {
				if login == nil {
					s.mu.Lock()
					changed := r.workspaceWeb && r.page != nil && r.page.Done() != pageDone
					s.mu.Unlock()
					if changed {
						continue
					}
					s.interrupt(r)
					return
				}
				s.mu.Lock()
				if r.t.State == "waiting_user" || r.t.State == "manual" {
					_ = s.change(r, "interrupted", "人工登录页面已关闭或会话到期；未授权继续任务")
					r.cancel()
				}
				s.mu.Unlock()
			}
			continue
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
			a.screenshot = nil
			a.attachment = nil
			a.extraAttachments = nil
			a.savedPages = store.BrowserWorkspace{}
			a.blocked = ""
			if r.login != nil && r.login.view.URL != "" {
				a.loginView = r.login.view
				r.login.view = browser.PublicView{}
				a.gateError = ""
				a.noteText = ""
				conversation.Runtime = "管理员已授权本任务读取指定页面。本次仅可读已核对的指定正文，交付需核对原文摘录。"
			} else if r.workspaceWeb {
				a.workspaceNeedsInspection = true
				conversation.RuntimeAfterGoal = true
				a.workspaceResumeHandback = r.workspaceHandbacks > lastWorkspaceHandbacks
				if a.workspaceResumeHandback {
					a.verification = workspaceVerification{}
				}
				conversation.Runtime = workspaceResumeRuntime(r.workspaceHandbacks, a.workspaceResumeHandback)
				lastWorkspaceHandbacks = r.workspaceHandbacks
			} else if r.page != nil {
				conversation.Runtime = "人工已交还浏览器；之前的网页观察已失效。inspect_public_page 可重新读取人工最后选中的页面。"
			}
		}
		if prompts, err := s.db.InterjectionPrompts(task.ID); err == nil && len(prompts) > 0 {
			var text strings.Builder
			text.WriteString(conversation.Runtime)
			text.WriteString("\n执行期间用户补充了以下消息。结合原任务判断哪些是新要求、哪些只是提问；之前的步骤可能已部分执行，先核对实际状态，不要重复造成副作用，也不要假装已经完成未执行的操作：\n")
			for _, prompt := range prompts {
				a.rememberNoticeSecrets(prompt)
				text.WriteString("- ")
				text.WriteString(prompt)
				text.WriteByte('\n')
			}
			conversation.Runtime = text.String()
		}
		conversation.OlderHistory = a.canReadHistory()
		parent := r.ctx
		if r.login != nil && r.login.grant != nil {
			parent = r.login.grant
		}
		ctx, cancel := context.WithTimeout(parent, assistantTimeout)
		r.stepCancel = cancel
		s.mu.Unlock()
		reply, err := agent.RunAssistant(provider.WithContextBudget(ctx), r.opt.ProductionModel, conversation, task.Goal, a.tools(gen))
		// A model may answer an explicit request to visit a supplied URL from
		// memory without making any tool calls. Give it one bounded opportunity
		// to actually do the work; never retry after any tool call or handover.
		r.gate.Lock()
		s.mu.Lock()
		retryVisit := err == nil && ctx.Err() == nil && gen == 1 && gen == r.gen && r.t.State == "running" && !restricted && s.browser != nil && a.calls == 0 && explicitVisit(task.Goal)
		s.mu.Unlock()
		r.gate.Unlock()
		if retryVisit {
			a.event("action_retry", "模型未执行网页访问，正在重新尝试")
			conversation.Runtime = "用户明确要求访问所给网址。上一次回答未调用工具，不是网页观察；请实际调用 open_public_page 并核对，再调用 deliver_public_result；无法访问时调用 report_blocked。不要凭记忆声称已访问。"
			if interactive && r.opt.WorkspaceProfiles != nil {
				conversation.Runtime = "用户明确要求访问所给网址。上一次回答未调用工具，不是网页观察；请实际调用 open_browser_workspace 并观察页面，无法访问时调用 report_blocked。不要凭记忆声称已访问。"
			}
			reply, err = agent.RunAssistant(provider.WithContextBudget(ctx), r.opt.ProductionModel, conversation, task.Goal, a.tools(gen))
			r.gate.Lock()
			s.mu.Lock()
			if err == nil && ctx.Err() == nil && gen == r.gen && r.t.State == "running" && !a.publicOpenAttempted && a.blocked == "" {
				a.blocked = "未执行网页访问；没有网页操作回执"
				reply = "未能实际打开并核对所给网页，请稍后重试。"
			}
			s.mu.Unlock()
			r.gate.Unlock()
		}
		cancel()
		r.gate.Lock()
		if a.loginRequested && a.loginView.URL == "" && r.ctx.Err() == nil {
			s.mu.Lock()
			r.stepCancel = nil
			s.mu.Unlock()
			openErr := a.openTaskLogin()
			r.gate.Unlock()
			if openErr != nil {
				fail("无法打开临时人工登录会话；未恢复原任务")
				return
			}
			continue
		}
		r.gate.Unlock()
		if s.finishAssistantGeneration(a, gen, reply, err) {
			return
		}
	}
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
	if len(sites.ExplicitLinks(goal)) != 1 {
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

func (s *Service) finishAssistantGeneration(a *assistantRun, gen uint64, reply string, modelErr error) bool {
	r := a.r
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
	if r.login != nil {
		_, sessionErr := s.db.SessionDeadline(r.login.owner)
		if r.login.grant.Err() != nil || sessionErr != nil {
			_ = s.change(r, "interrupted", "本次登录授权已失效；未保存授权交付")
			return true
		}
	}
	blocked := a.blocked
	if blocked == "" {
		blocked = a.gateError
	}
	if modelErr != nil && blocked == "" {
		blocked = modelFailure(modelErr, "模型未返回有效回复；未自动重试")
	}
	if strings.TrimSpace(reply) == "" && blocked == "" {
		blocked = "模型未返回有效回复"
	}
	if chars := []rune(reply); len(chars) > 6000 {
		reply = string(chars[:6000]) + "…"
	}
	var snapshot *store.BrowserWorkspace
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
	if blocked == "" && a.loginView.URL == "" && a.publicOpenAttempted && a.receipt.URL == "" && shot == nil && a.workspaceSession == nil {
		blocked = "网页操作未完成核对，未生成浏览回执"
	}
	if blocked == "" && a.workspaceSession != nil && !a.workspaceObserved {
		blocked = "浏览器已打开，但未能读取页面；无法确认任务完成"
	}
	if blocked != "" {
		attachment = nil
		extras = nil
	}
	if blocked == "" {
		switch {
		case a.receipt.URL != "":
			snapshot = saveablePages(r, a.receipt.URL)
		case shot != nil && !shot.Workspace && !a.reopenAttempted:
			snapshot = saveablePages(r, shot.URL)
		}
	}
	var updated store.Task
	var err error
	if a.loginView.URL != "" {
		if blocked == "" && a.loginDelivery == "" {
			blocked = "未提交可核对的授权页面摘录"
		}
		delivery := a.loginDelivery
		if blocked != "" {
			delivery = ""
		}
		updated, err = s.db.FinishAuthorizedRead(r.t.ID, r.t.Version, delivery, blocked)
	} else {
		files := []*store.ChatAttachment{attachment}
		if attachment != nil {
			files = append(files, extras...)
		}
		updated, err = s.db.FinishAssistant(r.t.ID, r.t.Version, reply, a.receipt, a.noteText, blocked, snapshot, shot, files...)
	}
	if err != nil {
		_ = s.change(r, "interrupted", "未能保存结果；未自动重试")
	} else {
		r.t = updated
	}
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

func modelFailure(err error, fallback string) string {
	var status provider.HTTPError
	switch {
	case errors.As(err, &status):
		return fmt.Sprintf("模型接口返回 HTTP %d；未自动重试", status.Status)
	case errors.Is(err, context.DeadlineExceeded):
		return "模型或网页任务超时；未自动重试"
	case errors.Is(err, provider.ErrConnection):
		return "无法连接模型接口；未自动重试"
	case errors.Is(err, provider.ErrContextBudget):
		return "本轮所需上下文超过模型预算；原记录已保留，未自动重试"
	default:
		return fallback
	}
}
