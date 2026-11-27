package tasks

import (
	"context"
	"log/slog"
	"time"

	"botora/internal/agent"
	"botora/internal/store"
	"botora/internal/workspace"
)

func (s *Service) WorkspaceEnabled() bool {
	if s == nil {
		return false
	}
	o := s.opt.Load()
	return o.ProductionModel != nil && o.Workspace != ""
}

func (s *Service) patch(r *run, t store.Task) {
	var hash, diff string
	failure := "工作区补丁未启用"
	if r.opt.ProductionModel != nil && r.opt.Workspace != "" {
		data, err := s.db.WorkPatch(t.ID)
		failure = "无法读取任务指定的文件；未发送到模型"
		if err == nil {
			var original string
			original, hash, err = workspace.Read(r.opt.Workspace, t.BotID, data.Path)
			if err == nil && r.ctx.Err() == nil {
				ctx, cancel := context.WithTimeout(r.ctx, 50*time.Second)
				defer cancel()
				replacement, err := agent.ProposeTextEdit(ctx, r.opt.ProductionModel, data.Path, t.Goal, original)
				if err != nil {
					failure = modelFailure(err, "模型未返回有效补丁；未改动文件")
				} else if diff, err = workspace.Diff(data.Path, original, replacement); err != nil {
					failure = "没有有效修改；未改动文件"
				} else {
					failure = ""
				}
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.ctx.Err() != nil {
		s.interruptOnExit(r)
		return
	}
	if failure != "" {
		_ = s.change(r, "failed", failure)
		return
	}
	updated, err := s.db.CompletePatch(r.t.ID, r.t.Version, hash, diff)
	if err != nil {
		slog.Error("could not persist workspace patch", "task", r.t.ID)
		_ = s.change(r, "interrupted", "补丁未能保存，未写入原文件")
		return
	}
	r.t = updated
}
