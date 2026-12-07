package tasks

import (
	"context"
	"strings"

	"botora/internal/agent"
	"botora/internal/browser"
	"botora/internal/i18n"
	"botora/internal/provider"
	"botora/internal/store"
	"github.com/cloudwego/eino/components/model"
)

// SubmitMessage routes interactive chat messages (with optional staged image/file
// IDs) to active runs or queues a new turn.
func (s *Service) SubmitMessage(bot, owner, key, text string, imageIDs, fileIDs []string, modelEnabled bool, directURL string, quotes ...*store.MessageQuote) (store.Task, error) {
	s.mu.Lock()
	if s.db.TaskAdmissionPaused() {
		s.mu.Unlock()
		return store.Task{}, store.ErrUpdateInProgress
	}
	// A standalone scheduling request needs the normal tool-enabled chat path.
	if !s.closing && modelEnabled && len(imageIDs) == 0 && len(fileIDs) == 0 && strings.TrimSpace(text) != "" && !nativeScheduleRequest(text) {
		for _, r := range s.active {
			if r.interjection || r.t.BotID != bot || r.t.Kind != store.KindChat || (r.t.State != "running" && r.t.State != "manual" && r.t.State != "waiting_user") {
				continue
			}
			canInterject, err := s.db.CanInterjectChat(r.t.ID)
			if err != nil {
				s.mu.Unlock()
				return store.Task{}, err
			}
			allowPausedSteer := r.workspaceWeb || r.hostScreenActive || (r.t.PendingInput != nil && !r.t.PendingInput.Confirmation)
			if !canInterject || (r.t.State != "running" && (!allowPausedSteer || r.pendingHostApproval != nil)) {
				continue
			}
			prevPrompt := r.t.PendingInput
			humanControlled := r.t.State == "manual" || (s.lease != nil && s.lease.r == r)
			if r.internalTask {
				resume := r.t.State == "waiting_user" && !humanControlled
				statusMsg := "已注入当前执行的任务"
				if humanControlled {
					statusMsg = "已记录，交还控制权后继续"
				} else if resume {
					statusMsg = "已补充到当前执行的任务"
				}
				t, updated, created, err := s.db.SubmitRecordedInterjection(bot, key, text, r.t, resume, statusMsg, quotes...)
				if err != nil {
					s.mu.Unlock()
					return t, err
				}
				if created {
					if resume {
						r.t = updated
						r.checkpointSaved = false
						if prevPrompt != nil {
							r.pendingSteerNote = supersededInputNotice(prevPrompt.Title)
						}
					}
					if r.t.State == "running" {
						r.gen++
						s.clearLiveLocked(r)
						if r.stepCancel != nil {
							r.stepCancel()
						}
						select {
						case r.wake <- struct{}{}:
						default:
						}
					}
				}
				s.mu.Unlock()
				return t, nil
			}
			if humanControlled {
				t, _, err := s.db.SubmitQueuedSteer(bot, key, text, r.t, r.steerRootID(), quotes...)
				s.mu.Unlock()
				return t, err
			}
			t, _, created, err := s.db.SubmitActiveSteer(bot, key, text, r.t, r.steerRootID(), quotes...)
			if err != nil {
				s.mu.Unlock()
				return t, err
			}
			if created {
				s.adoptSteerTaskLocked(r, t)
				if prevPrompt != nil {
					r.pendingSteerNote = supersededInputNotice(prevPrompt.Title)
				}
				// Fence the old generation before cancelling it. A tool already
				// dispatched may have taken effect, so the next run reobserves.
				r.gen++
				if r.stepCancel != nil {
					r.stepCancel()
				}
				select {
				case r.wake <- struct{}{}:
				default:
				}
			}
			s.mu.Unlock()
			return t, nil
		}
		if r := s.idleControl; r != nil && r.workspaceWeb && r.t.BotID == bot && s.modelForBotLocked(r.opt, bot) != nil {
			t, created, err := s.db.SubmitIdleInterjection(bot, key, text, quotes...)
			if err != nil {
				s.mu.Unlock()
				return t, err
			}
			if created {
				s.startInterjection(t, r.opt, "", "")
			}
			s.mu.Unlock()
			return t, nil
		}
		if t, resumedID, supersededTitle, handled, created, err := s.db.SubmitPersistedWaitingSteer(bot, key, text, quotes...); err != nil {
			s.mu.Unlock()
			return t, err
		} else if handled {
			if created && resumedID != "" && supersededTitle != "" {
				if s.resumedInputs == nil {
					s.resumedInputs = make(map[string]resumedInput)
				}
				s.resumedInputs[resumedID] = resumedInput{text: supersededInputNotice(supersededTitle)}
			}
			s.mu.Unlock()
			return t, nil
		}
	}
	s.mu.Unlock()
	return s.db.SubmitMessage(bot, owner, key, text, imageIDs, fileIDs, modelEnabled, directURL, quotes...)
}

// Caller holds s.mu.
func (s *Service) reserveDirectBotLocked(bot string) func() {
	if s.directPending == nil {
		s.directPending = make(map[string]int)
	}
	s.directPending[bot]++
	return func() {
		s.mu.Lock()
		if s.directPending[bot] <= 1 {
			delete(s.directPending, bot)
		} else {
			s.directPending[bot]--
		}
		s.mu.Unlock()
		s.triggerDispatch()
	}
}

// Caller holds s.mu. Returns with s.mu held.
func (s *Service) prepareBotForDirectLocked(ctx context.Context, bot string, allowSteer bool) (*run, error) {
	for {
		if s.closing || ctx.Err() != nil {
			return nil, store.ErrConflict
		}
		if s.db.TaskAdmissionPaused() {
			return nil, store.ErrUpdateInProgress
		}
		if idle := s.idleControl; idle != nil && idle.t.BotID == bot {
			if s.lease != nil && s.lease.r == idle {
				s.revoke()
			}
			idle.cancel()
			closed := idle.closed
			s.mu.Unlock()
			select {
			case <-closed:
			case <-ctx.Done():
				s.mu.Lock()
				return nil, store.ErrConflict
			}
			s.mu.Lock()
			continue
		}
		r := s.activeBot(bot)
		if r == nil {
			return nil, nil
		}
		switch r.t.State {
		case "succeeded", "failed", "cancelled", "interrupted":
			closed := r.closed
			s.mu.Unlock()
			select {
			case <-closed:
			case <-ctx.Done():
				s.mu.Lock()
				return nil, store.ErrConflict
			}
			s.mu.Lock()
			continue
		}
		confirmationPending := r.pendingHostApproval != nil || (r.t.PendingInput != nil && r.t.PendingInput.Confirmation)
		if !allowSteer || r.t.Kind != store.KindChat || r.internalTask || confirmationPending {
			msg := "已由新消息直接打断"
			if confirmationPending {
				msg = "已由新消息直接打断；未确认操作未执行"
			}
			closed := s.forceCancelRunLocked(r, msg)
			s.mu.Unlock()
			select {
			case <-closed:
			case <-ctx.Done():
				s.mu.Lock()
				return nil, store.ErrConflict
			}
			s.mu.Lock()
			continue
		}
		if r.t.State == "manual" || (s.lease != nil && s.lease.r == r) {
			s.mu.Unlock()
			_ = s.forceReleaseRun(r)
			s.mu.Lock()
			continue
		}
		if r.t.State == "pausing" {
			s.mu.Unlock()
			r.gate.Lock()
			s.mu.Lock()
			if r.t.State == "pausing" {
				closed := s.forceCancelRunLocked(r, "已由新消息直接打断")
				r.gate.Unlock()
				s.mu.Unlock()
				select {
				case <-closed:
				case <-ctx.Done():
					s.mu.Lock()
					return nil, store.ErrConflict
				}
				s.mu.Lock()
			} else {
				r.gate.Unlock()
			}
			continue
		}
		if r.t.State == "running" || r.t.State == "waiting_user" {
			return r, nil
		}
		return nil, store.ErrConflict
	}
}

// Caller holds s.mu.
func (s *Service) finishSteerLocked(ctx context.Context, r *run, t store.Task, prevPrompt *store.UserInputPrompt) {
	if loc := i18n.FromContext(ctx); loc != "" {
		r.locale.Store(new(loc))
	}
	s.adoptSteerTaskLocked(r, t)
	if prevPrompt != nil {
		r.pendingSteerNote = supersededInputNotice(prevPrompt.Title)
	}
	r.gen++
	if r.stepCancel != nil {
		r.stepCancel()
	}
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// SubmitDirectMessage executes a user message immediately regardless of the Bot's
// current state: interrupting running turns, forcing handback/cancellation on
// manual takeover or confirmation cards, and claiming ahead of queued turns.
func (s *Service) SubmitDirectMessage(ctx context.Context, bot, owner, key, text string, imageIDs, fileIDs []string, modelEnabled bool, directURL string, quotes ...*store.MessageQuote) (store.Task, error) {
	if !modelEnabled {
		if directURL == "" || len(imageIDs) > 0 || len(fileIDs) > 0 || (len(quotes) > 0 && quotes[0] != nil) {
			return store.Task{}, store.ErrChatUnavailable
		}
	}
	if existing, found, err := s.db.FindChatMessageByKey(bot, key, text, imageIDs, fileIDs, quotes...); err != nil {
		return store.Task{}, err
	} else if found {
		return existing, nil
	}

	s.mu.Lock()
	releaseReserve := s.reserveDirectBotLocked(bot)
	defer releaseReserve()

	r, err := s.prepareBotForDirectLocked(ctx, bot, modelEnabled)
	if err != nil {
		s.mu.Unlock()
		return store.Task{}, err
	}
	if r != nil {
		prevPrompt := r.t.PendingInput
		t, _, created, err := s.db.SubmitActiveSteerWithMedia(bot, owner, key, text, r.t, r.steerRootID(), imageIDs, fileIDs, quotes...)
		if err != nil {
			s.mu.Unlock()
			return t, err
		}
		if created {
			s.finishSteerLocked(ctx, r, t, prevPrompt)
		}
		s.mu.Unlock()
		return t, nil
	}

	if modelEnabled {
		if t, resumedID, supersededTitle, handled, created, err := s.db.SubmitPersistedWaitingSteerWithMedia(bot, owner, key, text, imageIDs, fileIDs, quotes...); err != nil {
			s.mu.Unlock()
			return t, err
		} else if handled {
			if created && resumedID != "" && supersededTitle != "" {
				if s.resumedInputs == nil {
					s.resumedInputs = make(map[string]resumedInput)
				}
				s.resumedInputs[resumedID] = resumedInput{text: supersededInputNotice(supersededTitle)}
			}
			if resumedID != "" {
				if claimed, claimErr := s.db.ClaimByID(s.ctx, resumedID); claimErr == nil {
					s.launchClaimedRunLocked(i18n.FromContext(ctx), claimed)
					if resumedID == t.ID {
						t = claimed
					}
				}
			}
			s.mu.Unlock()
			return t, nil
		}
	}
	if err := s.db.CancelPersistedWaitingTasks(bot, "已由新消息直接打断；未确认操作未执行"); err != nil {
		s.mu.Unlock()
		return store.Task{}, err
	}
	t, claimedNow, err := s.db.SubmitAndClaimDirect(bot, owner, key, text, imageIDs, fileIDs, modelEnabled, directURL, quotes...)
	if err == nil && claimedNow {
		s.launchClaimedRunLocked(i18n.FromContext(ctx), t)
	}
	s.mu.Unlock()
	return t, err
}

// PromoteQueuedMessage promotes a queued single-Bot message into immediate
// execution using the same direct-send semantics.
func (s *Service) PromoteQueuedMessage(ctx context.Context, bot, taskID string) (store.Task, error) {
	if existing, err := s.db.Task(taskID); err != nil {
		return store.Task{}, err
	} else if existing.BotID != bot || existing.State != "queued" || !existing.IsChat() {
		return store.Task{}, store.ErrConflict
	} else if isGroup, gErr := s.db.IsGroupTask(taskID); gErr != nil {
		return store.Task{}, gErr
	} else if isGroup {
		return store.Task{}, store.ErrConflict
	}

	s.mu.Lock()
	releaseReserve := s.reserveDirectBotLocked(bot)
	defer releaseReserve()

	modelEnabled := s.modelForBotLocked(s.opt.Load(), bot) != nil
	queuedTask, err := s.db.Task(taskID)
	if err != nil {
		s.mu.Unlock()
		return store.Task{}, err
	}
	if queuedTask.BotID != bot || queuedTask.State != "queued" {
		s.mu.Unlock()
		return store.Task{}, store.ErrConflict
	}
	allowSteer := modelEnabled && queuedTask.Kind == store.KindChat

	r, err := s.prepareBotForDirectLocked(ctx, bot, allowSteer)
	if err != nil {
		s.mu.Unlock()
		return store.Task{}, err
	}
	if r != nil {
		prevPrompt := r.t.PendingInput
		t, _, err := s.db.PromoteQueuedToActiveSteer(bot, taskID, r.t, r.steerRootID())
		if err != nil {
			s.mu.Unlock()
			return store.Task{}, err
		}
		s.finishSteerLocked(ctx, r, t, prevPrompt)
		s.mu.Unlock()
		return t, nil
	}
	if err := s.db.CancelPersistedWaitingTasks(bot, "已由新消息直接打断；未确认操作未执行"); err != nil {
		s.mu.Unlock()
		return store.Task{}, err
	}
	claimed, err := s.db.ClaimByID(s.ctx, taskID)
	if err != nil {
		s.mu.Unlock()
		return store.Task{}, err
	}
	s.launchClaimedRunLocked(i18n.FromContext(ctx), claimed)
	s.mu.Unlock()
	return claimed, nil
}

func (s *Service) DequeueChatMessage(bot, taskID, owner string) (store.DequeuedChatMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.db.DequeueChatMessage(bot, taskID, owner)
}

func (s *Service) DeleteQueuedChatMessage(bot, taskID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.db.DeleteQueuedChatMessage(bot, taskID)
}

func (s *Service) SubmitDirectGroupMessage(ctx context.Context, groupID, owner, key, body string, mentions, imageIDs, fileIDs []string, modelEnabled bool, quotes ...*store.MessageQuote) (store.GroupRun, store.GroupMessage, error) {
	run, msg, supersededActive, err := s.db.SubmitGroupMessageWithMedia(groupID, owner, key, body, mentions, imageIDs, fileIDs, modelEnabled, quotes...)
	if err != nil {
		return store.GroupRun{}, store.GroupMessage{}, err
	}
	s.finishGroupDirectStart(ctx, run, supersededActive)
	return run, msg, nil
}

func (s *Service) PromoteQueuedGroupMessage(ctx context.Context, groupID string, msgID int64) (store.GroupRun, store.GroupMessage, error) {
	run, msg, supersededActive, err := s.db.PromoteQueuedGroupMessage(groupID, msgID)
	if err != nil {
		return store.GroupRun{}, store.GroupMessage{}, err
	}
	s.finishGroupDirectStart(ctx, run, supersededActive)
	return run, msg, nil
}

func (s *Service) finishGroupDirectStart(ctx context.Context, run store.GroupRun, supersededActive []string) {
	firstTask, err := s.db.GroupRunFirstTask(run.ID)
	var releaseReserve func()
	if err == nil {
		s.mu.Lock()
		releaseReserve = s.reserveDirectBotLocked(firstTask.BotID)
		s.mu.Unlock()
		defer releaseReserve()
	}

	var closedChans []<-chan struct{}
	for _, taskID := range supersededActive {
		if ch := s.forceCancelByID(taskID, "已由群聊新消息直接打断"); ch != nil {
			closedChans = append(closedChans, ch)
		}
	}
	for _, ch := range closedChans {
		select {
		case <-ch:
		case <-ctx.Done():
			return
		}
	}
	if err != nil {
		s.triggerDispatch()
		return
	}
	s.mu.Lock()
	if idle := s.idleControl; idle != nil && idle.t.BotID == firstTask.BotID {
		if s.lease != nil && s.lease.r == idle {
			s.revoke()
		}
		idle.cancel()
		closed := idle.closed
		s.mu.Unlock()
		select {
		case <-closed:
		case <-ctx.Done():
			return
		}
		s.mu.Lock()
	}
	if s.activeBot(firstTask.BotID) == nil && !s.closing && !s.db.TaskAdmissionPaused() {
		if claimed, err := s.db.ClaimByID(s.ctx, firstTask.ID); err == nil {
			s.launchClaimedRunLocked(i18n.FromContext(ctx), claimed)
		}
	}
	s.mu.Unlock()
}

// RegenerateMessage clears an existing chat turn's assistant output and
// re-queues the same task in place when the Bot is idle.
func (s *Service) RegenerateMessage(bot, taskID string) (store.Task, error) {
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return store.Task{}, store.ErrConflict
	}
	if s.db.TaskAdmissionPaused() {
		s.mu.Unlock()
		return store.Task{}, store.ErrUpdateInProgress
	}
	if s.activeBot(bot) != nil || (s.idleControl != nil && s.idleControl.t.BotID == bot) || (s.lease != nil && s.lease.r != nil && s.lease.r.t.BotID == bot) {
		s.mu.Unlock()
		return store.Task{}, store.ErrConflict
	}
	modelEnabled := s.modelForBotLocked(s.opt.Load(), bot) != nil
	var directURLForGoal func(string) string
	if !modelEnabled && s.ChatOpenEnabled() {
		directURLForGoal = func(goal string) string {
			u, _ := browser.WorkspaceMessageURL(goal)
			return u
		}
	}
	t, err := s.db.RegenerateChatTurn(bot, taskID, modelEnabled, directURLForGoal)
	s.mu.Unlock()
	if err == nil {
		s.triggerDispatch()
	}
	return t, err
}

func (s *Service) startInterjection(t store.Task, opt *Options, parentID, parentGoal string) {
	m := s.modelForBotLocked(opt, t.BotID)
	r := s.registerRun(t, opt, true)
	go s.replyInterjection(r, t, parentID, parentGoal, m)
}

func (s *Service) replyInterjection(r *run, t store.Task, parentID, parentGoal string, m model.ToolCallingChatModel) {
	defer s.wg.Done()
	defer s.releaseRun(r)
	defer r.cancel()
	conversation, _, err := s.chatContextForParent(t, parentID, min(32<<10, modelWindow(m)/2))
	var reply string
	if err == nil {
		conversation.Runtime = s.interjectionRuntime(t.BotID, parentID, parentGoal)
		reply, err = agent.RunChat(provider.WithContextBudget(r.localizedContext()), m, conversation, t.Goal)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.ctx.Err() != nil {
		s.interruptOnExit(r)
		return
	}
	if err == nil && strings.TrimSpace(reply) != "" {
		s.completeChat(r, reply)
		return
	}
	_ = s.change(r, "failed", modelFailureCtx(r.localizedContext(), err, "回复未能生成；浏览器会话不受影响"))
}

func supersededInputNotice(title string) string {
	return "先前的交互输入卡片「" + title + "」已由用户后续消息替代，无需等待原卡片，请直接根据后续消息继续处理。"
}

// Read current ownership immediately before generating the reply, rather than
// preserving a possibly stale flag from the moment the message was submitted.
func (s *Service) interjectionRuntime(bot, parentID, parentGoal string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	runtime := "当前仅进行纯文字对话，没有浏览器工具，不能声称完成任何网页或系统操作。自然回答用户的问题，不要向用户提及‘没有工具’、‘原任务’等内部机制，也不复述密码或验证码。浏览器控制权以本条系统状态为准，不要根据历史回复或登录页面推断状态。"
	if parentID == "" {
		runtime += " 当前没有正在执行的任务，不要声称已安排网页操作。"
		if s.idleControl != nil && s.idleControl.t.BotID == bot {
			runtime += " 空闲浏览器仍处于人工控制状态；如需 Bot 操作，须交还后重新提出操作要求。"
		}
		return runtime
	}
	runtime += " 用户的新消息已交给当前任务继续处理。目标：" + parentGoal
	r := s.active[parentID]
	if r == nil || r.ctx.Err() != nil {
		return runtime + " 当前任务已停止执行，不能声称它仍在继续。"
	}
	if r.t.State == "manual" || r.t.State == "pausing" || (s.lease != nil && s.lease.r == r) {
		return runtime + " 浏览器已进入人工控制或正在移交，网页操作须等待交还。"
	}
	if r.t.State == "waiting_user" {
		return runtime + " 当前任务在等待用户补充信息；用户尚未接管浏览器，无须交还。"
	}
	if r.t.State == "running" {
		return runtime + " 浏览器控制权属于 Bot，任务正在继续处理新消息。"
	}
	return runtime + " 当前任务已停止执行，不能声称它仍在继续。"
}
