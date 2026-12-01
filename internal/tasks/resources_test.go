package tasks

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/browser"
	"botora/internal/host"
	"botora/internal/store"
	"botora/internal/teststore"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

func resourceSample(cpus, load float64, freeMiB uint64) host.Resources {
	return host.Resources{CPUs: cpus, CPULoad: load, Memory: host.MemoryStatus{
		TotalBytes: 1 << 30, AvailableBytes: freeMiB << 20,
	}}
}

func TestBrowserStartupSharesResourceBudgetAndWaitsForNewMeasurements(t *testing.T) {
	resources := NewResources(nil)
	resources.update(resourceSample(4, 0, 290))
	release, err := resources.AcquireBrowser(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if resources.reserveTask(0) {
		t.Fatal("worker launch did not account for reserved Chromium memory")
	}

	// A new sample must still account for a start that has yet to finish.
	resources.update(resourceSample(4, 0, 300))
	release()
	tight, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	if extra, err := resources.AcquireBrowser(tight); !errors.Is(err, context.DeadlineExceeded) {
		if extra != nil {
			extra()
		}
		t.Fatalf("second launch ran before the sample reflected the first: %v", err)
	}

	resources.update(resourceSample(4, 0, 750))
	extra, err := resources.AcquireBrowser(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	extra()
	if !resources.reserveTask(0) || resources.trimIdleBrowsers() {
		t.Fatal("available memory was not used after the pressure subsided")
	}
	resources.finishTaskClaim(true)
	resources.update(resourceSample(4, 0.99, 750))
	if !resources.reserveTask(0) || resources.reserveTask(1) {
		t.Fatal("CPU saturation did not reduce admissions")
	}
	resources.finishTaskClaim(false)
	resources.update(resourceSample(4, 0, 300))
	if !resources.reserveTask(0) {
		t.Fatal("small task was rejected despite free memory")
	}
	resources.finishTaskClaim(true)
	tight, cancel = context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	if extra, err := resources.AcquireBrowser(tight); !errors.Is(err, context.DeadlineExceeded) {
		if extra != nil {
			extra()
		}
		t.Fatalf("Chromium launch ignored memory reserved by the new task: %v", err)
	}
}

type admissionTestModel struct {
	started chan string
	finish  chan struct{}
}

func (m admissionTestModel) WithTools([]*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

func (m admissionTestModel) Generate(ctx context.Context, in []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	for i := len(in) - 1; i >= 0; i-- {
		if in[i].Role == schema.User {
			m.started <- in[i].Content
			break
		}
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-m.finish:
		return schema.AssistantMessage("已完成", nil), nil
	}
}

func (m admissionTestModel) Stream(ctx context.Context, in []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	msg, err := m.Generate(ctx, in, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{msg}), nil
}

func TestResourceSchedulerWakesQueuedBotsAndReclaimsIdleWorkspace(t *testing.T) {
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	second, err := db.CreateBot("resource-test", "第二个 Bot", "")
	if err != nil {
		t.Fatal(err)
	}
	var snapshot atomic.Pointer[host.Resources]
	low := resourceSample(2, 0.99, 40)
	high := resourceSample(2, 0, 900)
	snapshot.Store(&low)
	resources := NewResources(func(context.Context) host.Resources { return *snapshot.Load() })
	m := admissionTestModel{started: make(chan string, 8), finish: make(chan struct{})}
	svc := New(t.Context(), db, nil, Options{Resources: resources, ProductionModel: m})
	defer svc.Close()

	first, err := svc.SubmitMessage("b1", "resource-b1-first", "第一个任务", true, "")
	if err != nil {
		t.Fatal(err)
	}
	next, err := svc.SubmitMessage("b1", "resource-b1-next", "同一个 Bot 的后续任务", true, "")
	if err != nil {
		t.Fatal(err)
	}
	other, err := svc.SubmitMessage(second.ID, "resource-b2-first", "另一 Bot 的任务", true, "")
	if err != nil {
		t.Fatal(err)
	}
	evicted := make(chan struct{})
	svc.incBrowser()
	svc.mu.Lock()
	svc.retainIdleWorkspaceLocked("idle-test", &browser.ProfileSession{Finish: func() error {
		close(evicted)
		return nil
	}})
	svc.mu.Unlock()
	select {
	case <-evicted:
	case <-time.After(5 * time.Second):
		t.Fatal("memory pressure did not reclaim the idle browser")
	}
	for _, task := range []store.Task{first, next, other} {
		got, err := db.Task(task.ID)
		if err != nil || got.State != "queued" {
			t.Fatalf("task under pressure: %+v %v", got, err)
		}
	}
	snapshot.Store(&high)
	started := map[string]bool{}
	for range 2 {
		select {
		case prompt := <-m.started:
			started[prompt] = true
		case <-time.After(5 * time.Second):
			t.Fatal("idle CPU and available memory did not wake the dispatcher")
		}
	}
	if !started["第一个任务"] || !started["另一 Bot 的任务"] {
		t.Fatalf("expected parallel starts across Bots: %v", started)
	}
	got, err := db.Task(next.ID)
	if err != nil || got.State != "queued" {
		t.Fatalf("the same Bot ran two tasks concurrently: %+v %v", got, err)
	}
	close(m.finish)
	select {
	case prompt := <-m.started:
		if prompt != "同一个 Bot 的后续任务" {
			t.Fatalf("unexpected next admission: %q", prompt)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("finishing a task did not free the Bot and worker slot")
	}
}
