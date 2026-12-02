package tasks

import (
	"context"
	"strings"
	"sync"
	"time"

	"botora/internal/browser"
	"botora/internal/bus"
	"botora/internal/evolution"
	"botora/internal/extensions"
	"botora/internal/hooks"
	"botora/internal/memory"
	"botora/internal/rules"
	"botora/internal/skill"
	"botora/internal/store"
	"github.com/cloudwego/eino/components/model"
)

func (s *Service) initCoreSubsystems() {
	if s == nil {
		return
	}
	s.eventBus = bus.New(256)
	s.hookReg = hooks.NewRegistry()
	s.taskToolTrace = make(map[string][]string)
	s.taskSkillUsed = make(map[string]string)

	// Capture deterministic per-task tool chains and used skills for autonomous evolution telemetry.
	s.hookReg.RegisterTool("evolution-trace", hooks.StageObserver, false, hooks.ToolFuncs{
		Before: func(_ context.Context, in *hooks.ToolBeforeInput) (hooks.Decision, error) {
			if in != nil && in.TaskID != "" {
				s.traceMu.Lock()
				if len(s.taskToolTrace[in.TaskID]) < 32 {
					s.taskToolTrace[in.TaskID] = append(s.taskToolTrace[in.TaskID], in.ToolName)
				}
				if in.ToolName == "skill" || in.ToolName == "skill_read" {
					if skName, ok := in.Args["skill"].(string); ok && strings.TrimSpace(skName) != "" {
						s.taskSkillUsed[in.TaskID] = strings.TrimSpace(skName)
					}
				}
				s.traceMu.Unlock()
			}
			return hooks.Allow(), nil
		},
	})

	var skStore *skill.Store
	if opt := s.opt.Load(); opt != nil && opt.Skills != nil {
		skStore = opt.Skills
	} else if s.db != nil && s.db.DataDir() != "" {
		skStore, _ = skill.NewStore(s.db.DataDir())
	}

	if s.db != nil && s.db.DB() != nil {
		if ms, err := memory.NewStore(s.db.DB(), s.eventBus, nil); err == nil {
			s.memStore = ms
			s.memExt = memory.NewExtractor(ms)
		}
		if er, err := extensions.NewRegistry(s.db.DB(), s.hookReg); err == nil {
			s.extReg = er
		}
		if re, err := rules.NewEngine(s.db.DB(), s.eventBus, s.executeRuleAction); err == nil {
			s.ruleEngine = re
			re.Start(s.ctx)
		}
		if ee, err := evolution.NewEngine(s.db.DB(), skStore, s.eventBus); err == nil {
			s.evoEng = ee
		}
		s.evoVerify = evolution.NewVerifier(s.db.DB())
		if ps, err := browser.NewPlaybookStore(s.db.DB()); err == nil {
			s.playbooks = ps
		}
	}

	// Automatically cancel background memory extraction whenever a foreground Bot task starts.
	s.eventBus.SubscribeHandler(bus.TopicTaskStarted, func(ev bus.Event) {
		if s.memExt != nil && ev.BotID != "" {
			s.memExt.CancelBotExtraction(ev.BotID)
		}
	})

	// Periodic soft memory decay sweep (once every 12h, low overhead).
	if s.memStore != nil {
		go func() {
			ticker := time.NewTicker(12 * time.Hour)
			defer ticker.Stop()
			for {
				select {
				case <-s.ctx.Done():
					return
				case <-ticker.C:
					_, _ = s.memStore.SweepDecay(s.ctx, 45)
				}
			}
		}()
	}
}

func (s *Service) Bus() *bus.Bus                 { return s.eventBus }
func (s *Service) Hooks() *hooks.Registry        { return s.hookReg }
func (s *Service) Rules() *rules.Engine          { return s.ruleEngine }
func (s *Service) Extensions() *extensions.Registry { return s.extReg }
func (s *Service) Memory() *memory.Store         { return s.memStore }
func (s *Service) MemoryExtractor() *memory.Extractor { return s.memExt }
func (s *Service) Evolution() *evolution.Engine  { return s.evoEng }
func (s *Service) Verifier() *evolution.Verifier { return s.evoVerify }
func (s *Service) Playbooks() *browser.PlaybookStore { return s.playbooks }

// VerifyBotSkill validates a Skill via security scan and sandboxed read-only test execution.
func (s *Service) VerifyBotSkill(ctx context.Context, botID, skillID, sampleInput string, expectContains []string) (evolution.VerifyReport, error) {
	if s == nil || s.evoVerify == nil || s.evoEng == nil {
		return evolution.VerifyReport{}, nil
	}
	opt := s.opt.Load()
	if opt == nil || opt.Skills == nil {
		return evolution.VerifyReport{}, nil
	}
	sk, err := opt.Skills.GetItem(skillID)
	if err != nil {
		return evolution.VerifyReport{}, err
	}
	var m model.ToolCallingChatModel
	if s.db != nil && botID != "" {
		if bot, berr := s.db.Bot(botID); berr == nil {
			m = opt.ModelForBot(bot.ModelProviderID, bot.ModelID)
		}
	}
	if m == nil {
		m = opt.ProductionModel
	}
	return s.evoVerify.VerifySkill(ctx, m, botID, sk.ID, sk.Name, sk.Description, sk.Content, sampleInput, expectContains, nil), nil
}

// EvolveBotSkills synthesizes a generalized Skill from recurring failure/correction clusters for botID.
func (s *Service) EvolveBotSkills(ctx context.Context, botID string, minCases int) (skill.Item, evolution.ScanReport, bool, error) {
	if s == nil || s.evoEng == nil {
		return skill.Item{}, evolution.ScanReport{}, false, nil
	}
	clusters, err := s.evoEng.FindActionableClusters(ctx, botID, minCases)
	if err != nil || len(clusters) == 0 {
		return skill.Item{}, evolution.ScanReport{}, false, err
	}
	opt := s.opt.Load()
	var m model.ToolCallingChatModel
	if opt != nil {
		if s.db != nil {
			if bot, berr := s.db.Bot(botID); berr == nil {
				m = opt.ModelForBot(bot.ModelProviderID, bot.ModelID)
			}
		}
		if m == nil {
			m = opt.ProductionModel
		}
	}
	if m == nil {
		return skill.Item{}, evolution.ScanReport{}, false, context.Canceled
	}
	for _, cluster := range clusters {
		saved, scan, err := s.evoEng.EvolveSkillFromCluster(ctx, m, botID, cluster)
		return saved, scan, true, err
	}
	return skill.Item{}, evolution.ScanReport{}, false, nil
}

var _ = sync.Mutex{}

func (s *Service) executeRuleAction(ctx context.Context, rule rules.Rule, ev bus.Event) error {
	if s == nil {
		return nil
	}
	switch rule.ActionType {
	case rules.ActionEnqueueTask:
		botID, _ := rule.ActionConfig["bot_id"].(string)
		if botID == "" {
			botID = rule.BotID
		}
		if botID == "" {
			botID = ev.BotID
		}
		goal, _ := rule.ActionConfig["goal"].(string)
		goal = strings.TrimSpace(goal)
		if botID == "" || goal == "" {
			return nil
		}
		reqKey := "rule:" + rule.ID + ":" + ev.ID
		_, err := s.SubmitMessage(botID, reqKey, goal, true, "")
		return err

	case rules.ActionSaveMemory:
		if s.memStore == nil {
			return nil
		}
		content, _ := rule.ActionConfig["content"].(string)
		if strings.TrimSpace(content) == "" {
			return nil
		}
		botID, _ := rule.ActionConfig["bot_id"].(string)
		if botID == "" {
			botID = rule.BotID
		}
		groupID, _ := rule.ActionConfig["group_id"].(string)
		if groupID == "" {
			groupID = rule.GroupID
		}
		scope := memory.ScopeBot
		if groupID != "" {
			scope = memory.ScopeGroup
		} else if botID == "" {
			scope = memory.ScopeGlobal
		}
		_, err := s.memStore.Save(ctx, memory.Memory{
			BotID:        botID,
			GroupID:      groupID,
			Scope:        scope,
			Kind:         memory.KindEpisodic,
			Content:      content,
			SourceType:   memory.SourceAuto,
			SourceTaskID: ev.TaskID,
			TrustLevel:   memory.TrustTrusted,
		})
		return err

	case rules.ActionEmitEvent:
		if s.eventBus == nil {
			return nil
		}
		topic, _ := rule.ActionConfig["topic"].(string)
		if strings.TrimSpace(topic) == "" {
			return nil
		}
		payload, _ := rule.ActionConfig["payload"].(map[string]any)
		s.eventBus.Publish(bus.Event{
			Topic:    topic,
			BotID:    rule.BotID,
			GroupID:  rule.GroupID,
			TaskID:   ev.TaskID,
			Source:   "rule:" + rule.ID,
			HopDepth: ev.HopDepth + 1,
			Payload:  payload,
		})
		return nil

	case rules.ActionSendGroupMessage:
		groupID, _ := rule.ActionConfig["group_id"].(string)
		if groupID == "" {
			groupID = rule.GroupID
		}
		content, _ := rule.ActionConfig["content"].(string)
		if groupID == "" || strings.TrimSpace(content) == "" || s.db == nil {
			return nil
		}
		_, _, _, err := s.db.SubmitGroupMessage(groupID, "", "rule:"+rule.ID+":"+ev.ID, content, nil, nil, true)
		if err == nil && s.wakeDispatch != nil {
			select {
			case s.wakeDispatch <- struct{}{}:
			default:
			}
		}
		return err

	case rules.ActionRunSkill:
		botID, _ := rule.ActionConfig["bot_id"].(string)
		if botID == "" {
			botID = rule.BotID
		}
		if botID == "" {
			botID = ev.BotID
		}
		skillID, _ := rule.ActionConfig["skill_id"].(string)
		goal, _ := rule.ActionConfig["goal"].(string)
		if botID == "" || strings.TrimSpace(skillID) == "" {
			return nil
		}
		if strings.TrimSpace(goal) == "" {
			goal = "请使用技能「" + skillID + "」完成此次事件触发任务。"
		} else {
			goal = "请调用技能「" + skillID + "」执行：" + goal
		}
		reqKey := "rule:" + rule.ID + ":" + ev.ID
		_, err := s.SubmitMessage(botID, reqKey, goal, true, "")
		return err
	}
	return nil
}

// SyncLegacyBotMemory keeps upgraded `memories` table synchronized when user edits Bot profile memory.
func (s *Service) SyncLegacyBotMemory(ctx context.Context, botID, text string) {
	if s == nil || s.memStore == nil || s.db == nil || s.db.DB() == nil {
		return
	}
	legacyID := "legacy:" + botID
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		_ = s.memStore.Delete(ctx, legacyID, "user", "清空 Bot 长期记忆")
		return
	}
	if _, err := s.memStore.Get(ctx, legacyID); err == nil {
		_, _ = s.memStore.UpdateContent(ctx, legacyID, trimmed, memory.KindPreference, "user", "Bot 设置同步")
		return
	}
	_, _ = s.memStore.Save(ctx, memory.Memory{
		ID:         legacyID,
		BotID:      botID,
		Scope:      memory.ScopeBot,
		Kind:       memory.KindPreference,
		Content:    trimmed,
		SourceType: memory.SourceLegacy,
		TrustLevel: memory.TrustTrusted,
		Importance: 0.9,
		Pinned:     true,
	})
}

func (s *Service) popTaskTrace(taskID string) ([]string, string) {
	if s == nil || taskID == "" {
		return nil, ""
	}
	s.traceMu.Lock()
	defer s.traceMu.Unlock()
	tc := s.taskToolTrace[taskID]
	sk := s.taskSkillUsed[taskID]
	delete(s.taskToolTrace, taskID)
	delete(s.taskSkillUsed, taskID)
	return tc, sk
}

// RecordTaskEvolution records task outcome and triggers optional async skill evolution when enabled.
func (s *Service) RecordTaskEvolution(t store.Task, blocked string, hadTakeover bool, err error, autoEvolve bool, botModelProviderID, botModelID string) {
	if s == nil || s.evoEng == nil {
		return
	}
	tc, sk := s.popTaskTrace(t.ID)
	if len(tc) == 0 && sk == "" && t.State == "succeeded" && !hadTakeover {
		return
	}
	outcome := evolution.OutcomeSuccess
	errSum := ""
	switch {
	case hadTakeover:
		outcome = evolution.OutcomeTakeover
	case t.State != "succeeded" || err != nil || blocked != "":
		outcome = evolution.OutcomeFailure
		errSum = blocked
		if errSum == "" && err != nil {
			errSum = err.Error()
		}
	}
	_, _ = s.evoEng.RecordCase(s.ctx, evolution.Case{
		BotID:        t.BotID,
		TaskID:       t.ID,
		Outcome:      outcome,
		Category:     "task",
		GoalSummary:  t.Goal,
		ToolChain:    tc,
		ErrorSummary: errSum,
		SkillUsed:    sk,
	})
	if autoEvolve {
		opt := s.opt.Load()
		m := opt.ModelForBot(botModelProviderID, botModelID)
		if m == nil {
			return
		}
		go func() {
			clusters, cerr := s.evoEng.FindActionableClusters(s.ctx, t.BotID, 3)
			if cerr != nil || len(clusters) == 0 {
				return
			}
			for _, cases := range clusters {
				_, _, _ = s.evoEng.EvolveSkillFromCluster(s.ctx, m, t.BotID, cases)
				break
			}
		}()
	}
}
