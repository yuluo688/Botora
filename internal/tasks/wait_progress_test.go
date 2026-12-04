package tasks

import (
	"context"
	"testing"
	"time"
)

func TestTaskWaitUsesCurrentStepAndIdleTime(t *testing.T) {
	wait := &taskWait{}
	ctx := context.WithValue(t.Context(), taskWaitKey{}, wait)
	start := time.Now()
	finishTool := beginTaskWait(ctx, "正在截取桌面画面供视觉模型分析")
	modelStart := start.Add(32 * time.Second)
	modelCtx := context.WithValue(ctx, modelWaitLabelKey{}, "正在等待视觉模型分析截图")
	finishModel := beginModelWait(modelCtx)
	wait.steps[0].started = start
	wait.steps[1].started = modelStart

	if got := wait.message(modelStart.Add(14*time.Second), start); got != "" {
		t.Fatalf("a new step inherited the previous tool's wait time: %q", got)
	}
	if got := wait.message(modelStart.Add(20*time.Second), modelStart.Add(10*time.Second)); got != "" {
		t.Fatalf("a recent progress event should postpone the wait notice: %q", got)
	}
	if got, want := wait.message(modelStart.Add(20*time.Second), start), "正在等待视觉模型分析截图（本步骤已耗时 20 秒）…"; got != want {
		t.Fatalf("nested model wait = %q, want %q", got, want)
	}
	finishModel()
	if got, want := wait.message(modelStart.Add(20*time.Second), start), "正在截取桌面画面供视觉模型分析（本步骤已耗时 52 秒）…"; got != want {
		t.Fatalf("outer tool wait = %q, want %q", got, want)
	}
	finishTool()
	if got := wait.message(modelStart.Add(time.Minute), start); got != "" {
		t.Fatalf("a completed step still reports as active: %q", got)
	}
}
