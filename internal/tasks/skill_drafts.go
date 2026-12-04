package tasks

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"sort"
	"strings"
	"time"

	"botora/internal/agent"
	"botora/internal/i18n"
	"botora/internal/provider"
	"botora/internal/skill"
	"botora/internal/store"

	"github.com/cloudwego/eino/components/model"
)

var ErrSkillModelUnavailable = errors.New("所选 Bot 未配置可用的对话模型")

type SkillModelError struct{ Message string }

func (e SkillModelError) Error() string { return e.Message }

func (s *Service) skillModel(botID string) (store.Bot, model.ToolCallingChatModel, error) {
	bot, err := s.db.Bot(botID)
	if errors.Is(err, sql.ErrNoRows) || bot.Archived {
		return bot, nil, store.ErrSkillTargetUnavailable
	}
	if err != nil {
		return bot, nil, err
	}
	if opt := s.opt.Load(); opt != nil {
		if m := opt.ModelForBot(bot.ModelProviderID, bot.ModelID); m != nil {
			return bot, m, nil
		}
	}
	return bot, nil, ErrSkillModelUnavailable
}

func (s *Service) DraftSkill(ctx context.Context, taskID string, source store.SkillDraftSource) (string, error) {
	bot, m, err := s.skillModel(source.BotID)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	goal, result := redactSkillSource(source.Goal, source.Result)
	draft, err := agent.GenerateSkillDraft(provider.WithReasoningEffort(provider.WithContextBudget(ctx), bot.ReasoningEffort), m, goal, result)
	if err != nil {
		return "", SkillModelError{modelFailureCtx(ctx, err, "模型未返回可用的 Skill 草稿")}
	}
	markdown, err := skill.DraftMarkdown(skill.Item{
		ID: skill.DraftID(taskID), Name: draft.Name, Description: draft.Description, Content: draft.Content,
	})
	if err != nil {
		return "", SkillModelError{i18n.Tr(i18n.FromContext(ctx), "模型返回的 Skill 草稿格式无效，请重新生成")}
	}
	return markdown, nil
}

func redactSkillSource(goal, result string) (string, string) {
	secrets := map[string]bool{}
	for _, text := range []string{goal, result} {
		for _, match := range noticeCredential.FindAllStringSubmatch(text, -1) {
			secrets[match[1]] = true
		}
		for _, phone := range noticePhone.FindAllString(text, -1) {
			secrets[phone] = true
		}
	}
	if len(secrets) == 0 {
		return goal, result
	}
	values := make([]string, 0, len(secrets))
	for value := range secrets {
		values = append(values, value)
	}
	sort.Slice(values, func(i, j int) bool { return len(values[i]) > len(values[j]) })
	pairs := make([]string, 0, len(values)*2)
	for _, value := range values {
		pairs = append(pairs, value, "[已隐藏]")
	}
	redact := strings.NewReplacer(pairs...)
	return redact.Replace(goal), redact.Replace(result)
}

func (s *Service) RunSkillExample(ctx context.Context, botID, markdown, input string) (string, error) {
	bot, m, err := s.skillModel(botID)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	reply, err := agent.RunSkillExample(provider.WithReasoningEffort(provider.WithContextBudget(ctx), bot.ReasoningEffort), m, bot.Role, markdown, input)
	if err != nil {
		return "", SkillModelError{modelFailureCtx(ctx, err, "模型未返回可用的样例试跑结果")}
	}
	return reply, nil
}

func (s *Service) publishedSkills(ctx context.Context, botID string) []skill.Item {
	versions, err := s.db.SkillVersionsForBot(ctx, botID)
	if err != nil {
		slog.Warn("read published Skills", "bot", botID, "error", err)
		return nil
	}
	out := make([]skill.Item, 0, len(versions))
	for _, version := range versions {
		item, _, err := skill.ParseDraft(version.TaskID, version.Markdown)
		if err != nil {
			slog.Warn("invalid published Skill", "task", version.TaskID, "version", version.Version)
			continue
		}
		// Use a stable name for the Skill tool even when two drafts share a
		// display name or a subsequent version changes its title.
		item.Description = item.Name + " · " + item.Description
		item.Name = item.ID
		out = append(out, item)
	}
	return out
}
