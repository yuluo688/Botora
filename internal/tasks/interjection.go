package tasks

import (
	"strings"

	"botora/internal/agent"
	"botora/internal/provider"
	"botora/internal/store"
	"github.com/cloudwego/eino/components/model"
)

// SubmitMessage routes interactive chat messages to the currently running task.
func (s *Service) SubmitMessage(bot, key, text string, modelEnabled bool, directURL string) (store.Task, error) {
	return s.SubmitMessageWithImages(bot, "", key, text, nil, modelEnabled, directURL)
}

// SubmitMessageWithImages sends a message with image attachments, preserving
// the original signature for existing callers.
func (s *Service) SubmitMessageWithImages(bot, owner, key, text string, imageIDs []string, modelEnabled bool, directURL string) (store.Task, error) {
	return s.SubmitMessageWithMedia(bot, owner, key, text, imageIDs, nil, modelEnabled, directURL)
}

// SubmitMessageWithMedia sends a message with image and/or non-image file
// attachments, routing plain text follow-ups through active run interjection.
func (s *Service) SubmitMessageWithMedia(bot, owner, key, text string, imageIDs, fileIDs []string, modelEnabled bool, directURL string) (store.Task, error) {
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
			if !canInterject || (r.t.State != "running" && (!r.workspaceWeb || r.pendingHostApproval != nil || r.t.PendingInput != nil)) {
				continue
			}
			// waiting_user is a request for help, not proof that the user has
			// taken control. Fence against a claim still entering the gate too.
			resume := r.t.State == "waiting_user" && r.workspaceWeb && (s.lease == nil || s.lease.r != r)
			var t, parent store.Task
			var created bool
			if resume {
				t, parent, created, err = s.db.SubmitResumingInterjection(bot, key, text, r.t)
			} else {
				t, created, err = s.db.SubmitInterjection(bot, key, text, r.t.ID)
			}
			if err != nil {
				s.mu.Unlock()
				return t, err
			}
			if created {
				if resume {
					r.t = parent
				}
				if r.t.State == "running" {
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
				s.startInterjection(t, r.opt, r.t.ID, r.t.Goal)
			}
			s.mu.Unlock()
			return t, nil
		}
		if r := s.idleControl; r != nil && r.workspaceWeb && r.t.BotID == bot && s.modelForBotLocked(r.opt, bot) != nil {
			t, created, err := s.db.SubmitIdleInterjection(bot, key, text)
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
	}
	s.mu.Unlock()
	return s.db.SubmitMessageWithMedia(bot, owner, key, text, imageIDs, fileIDs, modelEnabled, directURL)
}

func (s *Service) startInterjection(t store.Task, opt *Options, parentID, parentGoal string) {
	m := s.modelForBotLocked(opt, t.BotID)
	r := s.registerRun(t, opt, true)
	go s.replyInterjection(r, t, parentID, parentGoal, m)
}

func (s *Service) replyInterjection(r *run, t store.Task, parentID, parentGoal string, m model.ToolCallingChatModel) {
	defer s.wg.Done()
	defer s.releaseRun(r, t.ID)
	defer r.cancel()
	conversation, _, err := s.chatContextForParent(t, parentID, min(32<<10, modelWindow(m)/2))
	var reply string
	if err == nil {
		conversation.Runtime = s.interjectionRuntime(t.BotID, parentID, parentGoal)
		conversation.RuntimeAfterGoal = true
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
	_ = s.change(r, "failed", modelFailure(err, "插话未能获得回复；原任务和人工接管不受影响"))
}

// Read current ownership immediately before generating the reply, rather than
// preserving a possibly stale flag from the moment the message was submitted.
func (s *Service) interjectionRuntime(bot, parentID, parentGoal string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	runtime := "当前插话回复没有工具，不能声称完成任何操作。回答用户的问题，不复述密码或验证码。浏览器控制权以本条系统状态为准，不要根据历史回复、登录页面或等待人工标记推断用户正在操作。"
	if parentID == "" {
		runtime += " 当前没有正在执行的原任务，你没有浏览器工具，不要声称已安排网页操作。"
		if s.idleControl != nil && s.idleControl.t.BotID == bot {
			runtime += " 空闲浏览器仍处于人工控制状态；如需 Bot 操作，须交还后重新提出操作要求。"
		}
		return runtime
	}
	runtime += " 用户的新消息已交给原任务处理。原任务：" + parentGoal
	r := s.active[parentID]
	if r == nil || r.ctx.Err() != nil {
		return runtime + " 原任务当前已停止执行，不能声称它仍在继续，也不能声称用户正在控制浏览器。"
	}
	if r.t.State == "manual" || r.t.State == "pausing" || (s.lease != nil && s.lease.r == r) {
		return runtime + " 浏览器已进入人工控制或正在移交，Bot 的网页操作须等待交还。这只表示控制权归属，不证明用户此刻正在操作。"
	}
	if r.t.State == "waiting_user" {
		return runtime + " 原任务在等待用户补充信息或接管；用户尚未接管浏览器，无须交还。不要说用户正在操作浏览器。"
	}
	if r.t.State == "running" {
		return runtime + " 浏览器控制权属于 Bot，原任务正在处理新消息。不要要求用户交还浏览器；实际进展以原任务后续的工具结果为准。"
	}
	return runtime + " 原任务当前已停止执行，不能声称它仍在继续，也不能声称用户正在控制浏览器。"
}
