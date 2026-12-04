package tasks

import (
	"context"
	"errors"
	"sync"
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

	first, err := svc.SubmitMessage("b1", "", "resource-b1-first", "第一个任务", nil, nil, true, "")
	if err != nil {
		t.Fatal(err)
	}
	next, err := svc.SubmitMessage("b1", "", "resource-b1-next", "同一个 Bot 的后续任务", nil, nil, true, "")
	if err != nil {
		t.Fatal(err)
	}
	other, err := svc.SubmitMessage(second.ID, "", "resource-b2-first", "另一 Bot 的任务", nil, nil, true, "")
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

type blockingCountedModel struct {
	entered chan struct{}
	release chan struct{}
}

func (m blockingCountedModel) WithTools([]*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

func (m blockingCountedModel) Generate(ctx context.Context, _ []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	m.entered <- struct{}{}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-m.release:
		return schema.AssistantMessage("ok", nil), nil
	}
}

func (m blockingCountedModel) Stream(ctx context.Context, in []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	msg, err := m.Generate(ctx, in, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{msg}), nil
}

func TestDynamicWorkersModelGateAndBrowserLaunchDecoupling(t *testing.T) {
	resources := NewResources(nil)
	resources.update(resourceSample(2, 0, 1200))
	resources.mu.Lock()
	w2 := resources.workersLocked()
	b2 := resources.browserLaunchLimitLocked()
	m2 := resources.modelLimitLocked()
	resources.mu.Unlock()
	if w2 != 8 || b2 != 1 || m2 != 16 {
		t.Fatalf("unexpected 2c limits: workers=%d browserLaunch=%d model=%d", w2, b2, m2)
	}

	resources.update(host.Resources{CPUs: 16, CPULoad: 0, Memory: host.MemoryStatus{TotalBytes: 32 << 30, AvailableBytes: 24 << 30}})
	resources.mu.Lock()
	w16 := resources.workersLocked()
	b16 := resources.browserLaunchLimitLocked()
	m16 := resources.modelLimitLocked()
	resources.mu.Unlock()
	if w16 != 64 || b16 != 6 || m16 != 128 {
		t.Fatalf("unexpected 16c limits: workers=%d browserLaunch=%d model=%d", w16, b16, m16)
	}

	// Verify modelGate caps concurrent Generate calls under saturated 2c2g (limit=8).
	resources.update(resourceSample(2, 0.99, 1200))
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	inner := blockingCountedModel{entered: make(chan struct{}, 16), release: make(chan struct{})}
	svc := New(t.Context(), db, nil, Options{Resources: resources, ProductionModel: inner})
	defer svc.Close()

	u := svc.Usage()
	if u.ModelLimit != 8 || u.BrowserLimit != 1 {
		t.Fatalf("unexpected usage limits on saturated 2c: %+v", u)
	}

	cm := svc.opt.Load().ProductionModel
	var wg sync.WaitGroup
	errs := make(chan error, 10)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, gerr := cm.Generate(t.Context(), []*schema.Message{schema.UserMessage("hi")})
			errs <- gerr
		}()
	}
	for i := 0; i < 8; i++ {
		select {
		case <-inner.entered:
		case <-time.After(2 * time.Second):
			t.Fatalf("expected 8 calls inside modelGate, timed out at %d", i)
		}
	}
	select {
	case <-inner.entered:
		t.Fatal("9th concurrent model request bypassed modelGate limit")
	case <-time.After(40 * time.Millisecond):
	}
	// Cancel context on a waiter must unblock immediately.
	waitCtx, cancelWait := context.WithTimeout(t.Context(), 20*time.Millisecond)
	_, werr := cm.Generate(waitCtx, []*schema.Message{schema.UserMessage("wait")})
	cancelWait()
	if !errors.Is(werr, context.DeadlineExceeded) {
		t.Fatalf("expected context cancellation while waiting in modelGate, got %v", werr)
	}
	close(inner.release)
	wg.Wait()
	close(errs)
	for gerr := range errs {
		if gerr != nil {
			t.Fatalf("model call failed: %v", gerr)
		}
	}

	// Verify reclaim loop trims multiple idle workspaces under pressure.
	resources.update(resourceSample(2, 0.99, 40))
	evicted1, evicted2 := make(chan struct{}), make(chan struct{})
	svc.incBrowser()
	svc.incBrowser()
	svc.mu.Lock()
	svc.retainIdleWorkspaceLocked("idle-1", &browser.ProfileSession{Finish: func() error { close(evicted1); return nil }})
	svc.retainIdleWorkspaceLocked("idle-2", &browser.ProfileSession{Finish: func() error { close(evicted2); return nil }})
	svc.mu.Unlock()
	select {
	case svc.wakeReclaim <- struct{}{}:
	default:
	}
	for _, ch := range []chan struct{}{evicted1, evicted2} {
		select {
		case <-ch:
		case <-time.After(3 * time.Second):
			t.Fatal("pressure reclaim did not drain all idle workspaces")
		}
	}
}
