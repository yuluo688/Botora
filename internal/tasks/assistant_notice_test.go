package tasks

import (
	"errors"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/tool"
)

func TestProgressNoticeIsModelOwnedAndFenced(t *testing.T) {
	a := newTestAssistant(t)
	a.goal = "密码: synthetic-pass-713 验证码是 764219"
	var progress tool.InvokableTool
	for _, base := range a.tools(a.r.gen) {
		info, err := base.Info(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if info.Name == "report_task_progress" {
			progress = base.(tool.InvokableTool)
		}
	}
	for _, args := range []string{`{"message":""}`, `{"message":"正在使用 synthetic-pass-713"}`, `{"message":"当前代码是 764219"}`} {
		out, err := progress.InvokableRun(t.Context(), args)
		if err != nil || !strings.Contains(out, `"error"`) || a.r.t.Notice != "" {
			t.Fatal("invalid or sensitive notice published", err)
		}
	}
	const ownWords = "我正在检查页面有没有可直接完成的登录方式。"
	out, err := progress.InvokableRun(t.Context(), `{"message":"`+ownWords+`"}`)
	if err != nil || !strings.Contains(out, `"published":true`) || a.r.t.Notice != ownWords || a.calls != 0 {
		t.Fatal(out, a.r.t.Notice, a.calls, err)
	}
	a.r.gen++
	if _, err := progress.InvokableRun(t.Context(), `{"message":"旧步骤迟到的提示"}`); !errors.Is(err, errFenced) || a.r.t.Notice != ownWords {
		t.Fatal("late generation overwrote the notice", err)
	}
}
