package tasks

import (
	"strings"

	"botora/internal/agent"
	"botora/internal/browser"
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
		reply, err = agent.RunChat(provider.WithContextBudget(r.ctx), m, conversation, t.Goal)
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
	_ = s.change(r, "failed", modelFailureCtx(r.ctx, err, "回复未能生成；浏览器会话不受影响"))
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
