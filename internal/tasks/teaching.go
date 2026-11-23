package tasks

import (
	"context"
	"errors"
	"fmt"
	"time"

	"bothub/internal/browser"
	"bothub/internal/sites"
	"bothub/internal/store"
)

type lessonPage interface {
	Inspect(context.Context) (browser.PublicView, error)
	Open(context.Context, string) (browser.PublicView, error)
	Scroll(context.Context, bool) (browser.PublicView, error)
	ResetLesson(context.Context) (browser.PublicView, error)
}

type lessonRecording struct {
	view  browser.PublicView
	steps []store.LessonStep
}

type LessonPanel struct {
	Recording bool                 `json:"recording"`
	URL       string               `json:"url,omitempty"`
	Links     []browser.PublicLink `json:"links,omitempty"`
	Steps     []store.LessonStep   `json:"steps,omitempty"`
}

func (s *Service) CanTeach(id string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.active[id]
	return r != nil && r.public != nil
}

// Teaching uses the active human lease. The only possible actions are the same
// scoped public navigation and scrolling primitives used by the read-only bot.
func (s *Service) Teach(ctx context.Context, id, owner, token string, version int, action, target string) (LessonPanel, error) {
	s.mu.Lock()
	r := s.active[id]
	s.mu.Unlock()
	if r == nil {
		return LessonPanel{}, ErrControl
	}
	r.gate.Lock()
	defer r.gate.Unlock()
	s.mu.Lock()
	l := s.lease
	if l == nil || l.r != r || l.owner != owner || l.token != token || l.gen != r.gen || l.conn == nil || l.conn.ctx.Err() != nil || ctx.Err() != nil || r.ctx.Err() != nil || r.t.State != "manual" || r.t.Version != version || r.public == nil {
		s.mu.Unlock()
		return LessonPanel{}, ErrControl
	}
	panel := func() LessonPanel {
		if r.lesson == nil {
			return LessonPanel{}
		}
		return LessonPanel{true, r.lesson.view.URL, r.lesson.view.Links, append([]store.LessonStep(nil), r.lesson.steps...)}
	}
	if action == "status" {
		p := panel()
		s.mu.Unlock()
		return p, nil
	}
	if action == "discard" {
		r.lesson = nil
		s.mu.Unlock()
		return LessonPanel{}, nil
	}
	if action == "save" {
		defer s.mu.Unlock()
		if r.lesson == nil {
			return LessonPanel{}, store.ErrConflict
		}
		if err := s.db.SaveLesson(id, version, r.lesson.steps); err != nil {
			return panel(), err
		}
		r.lesson = nil
		return LessonPanel{}, nil
	}
	tab, current, siteID := r.public, r.lesson, r.t.Site
	switch action {
	case "start", "open", "up", "down":
	default:
		s.mu.Unlock()
		return LessonPanel{}, store.ErrConflict
	}
	if action == "start" {
		saved, err := s.db.Lesson(id)
		if err != nil || len(saved) > 0 || current != nil {
			s.mu.Unlock()
			return LessonPanel{}, store.ErrConflict
		}
	} else if current == nil || len(current.steps) >= store.MaxLessonSteps {
		s.mu.Unlock()
		return LessonPanel{}, store.ErrConflict
	}
	controlCtx := l.conn.ctx
	s.mu.Unlock()
	ctx, stop := context.WithTimeout(ctx, 27*time.Second)
	defer stop()
	stopOnDisconnect := context.AfterFunc(controlCtx, stop)
	defer stopOnDisconnect()
	var next browser.PublicView
	var err error
	if action == "start" {
		site, _ := sites.PublicWeb(siteID)
		next, err = tab.ResetLesson(ctx)
		if err == nil && (next.URL != site.URL || next.ScrollY != 0) {
			err = errors.New("起始页面不符")
		}
	} else {
		step := store.LessonStep{From: current.view.URL, To: current.view.URL, Action: action}
		if action == "open" {
			step.To = target
		}
		next, err = performLessonStep(ctx, tab, step)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lease != l || controlCtx.Err() != nil || ctx.Err() != nil || r.ctx.Err() != nil || r.t.State != "manual" || err != nil {
		r.lesson = nil // An action may have changed the page; don't keep a partial trace.
		if action != "start" && err != nil && ctx.Err() == nil && controlCtx.Err() == nil {
			return LessonPanel{}, fmt.Errorf("%w：%s；未保存本次示教", store.ErrConflict, err)
		}
		return LessonPanel{}, fmt.Errorf("%w：示教动作未核对，未保存本次记录", store.ErrConflict)
	}
	if current == nil {
		r.lesson = &lessonRecording{view: next}
	} else {
		current.steps = append(current.steps, store.LessonStep{From: current.view.URL, To: next.URL, Action: action})
		current.view = next
	}
	return panel(), nil
}

func performLessonStep(ctx context.Context, tab lessonPage, step store.LessonStep) (browser.PublicView, error) {
	before, err := tab.Inspect(ctx)
	if err != nil || before.URL != step.From {
		return browser.PublicView{}, errors.New("起始页面不符")
	}
	var next browser.PublicView
	switch step.Action {
	case "open":
		listed := false
		for _, link := range before.Links {
			if link.URL == step.To {
				listed = true
				break
			}
		}
		if !listed || step.To == step.From {
			return browser.PublicView{}, errors.New("未找到示教中可见的公开链接")
		}
		next, err = tab.Open(ctx, step.To)
	case "up", "down":
		down := step.Action == "down"
		if layout, ok := tab.(interface {
			WaitScrollLayout(context.Context, bool) error
		}); ok {
			if err = layout.WaitScrollLayout(ctx, down); err != nil {
				return browser.PublicView{}, errors.New("页面滚动布局未就绪")
			}
			before, err = tab.Inspect(ctx)
			if err != nil || before.URL != step.From {
				return browser.PublicView{}, errors.New("滚动前页面不符")
			}
		}
		next, err = tab.Scroll(ctx, down)
		if err == nil && (step.Action == "down" && next.ScrollY <= before.ScrollY || step.Action == "up" && next.ScrollY >= before.ScrollY) {
			err = errors.New("页面未按记录方向滚动")
		}
	default:
		err = errors.New("未知的示教动作")
	}
	if err != nil || next.URL != step.To {
		return browser.PublicView{}, errors.New("示教的页面检查未通过")
	}
	return next, nil
}

func (s *Service) replayLesson(r *run, tab lessonPage, initial browser.PublicView, steps []store.LessonStep) {
	ctx, stop := context.WithTimeout(r.ctx, 95*time.Second)
	defer stop()
	view := initial
	for i, step := range steps {
		var next browser.PublicView
		var err error
		if i == 0 && view.ScrollY != 0 {
			err = errors.New("初始滚动位置不符")
		} else {
			next, err = performLessonStep(ctx, tab, step)
		}
		s.mu.Lock()
		if r.ctx.Err() != nil {
			s.interruptOnExit(r)
			s.mu.Unlock()
			return
		}
		if err != nil {
			_ = s.change(r, "failed", fmt.Sprintf("示教复跑停在第 %d 步：%s；未重试", i+1, err))
			s.mu.Unlock()
			return
		}
		_ = s.record(r, "lesson_progress", fmt.Sprintf("第 %d 步已核对 · %s · 滚动位置 %d", i+1, next.URL, next.ScrollY))
		view = next
		s.mu.Unlock()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.ctx.Err() != nil {
		s.interruptOnExit(r)
		return
	}
	s.completeChat(r, fmt.Sprintf("已核对 %d 个公开浏览步骤。最终页面：%s（滚动位置 %d）。未向模型发送页面内容。", len(steps), view.URL, view.ScrollY))
}
