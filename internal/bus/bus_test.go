package bus

import (
	"testing"
	"time"
)

func TestBusPatternRoutingHistoryAndNonBlockingDrop(t *testing.T) {
	b := New(4)
	chAll, cancelAll := b.Subscribe("*", 8)
	defer cancelAll()
	chTask, cancelTask := b.Subscribe("task.*", 1)
	defer cancelTask()
	chExact, cancelExact := b.Subscribe(TopicRuleFired, 4)
	defer cancelExact()

	for i := 0; i < 6; i++ {
		b.Publish(Event{
			Topic:  TopicTaskCompleted,
			BotID:  "b1",
			TaskID: "t1",
			Payload: map[string]any{
				"index": i,
			},
		})
	}
	b.Publish(Event{Topic: TopicRuleFired, BotID: "b1"})

	// Slow subscriber chTask (cap=1) must not block Publish and should record drops.
	stats := b.Stats()
	if stats.Published != 7 {
		t.Fatalf("published=%d, want 7", stats.Published)
	}
	if stats.Dropped == 0 {
		t.Fatalf("expected dropped count for saturated slow subscriber, got %+v", stats)
	}

	// Exact subscriber receives only TopicRuleFired.
	select {
	case ev := <-chExact:
		if ev.Topic != TopicRuleFired {
			t.Fatalf("unexpected topic: %s", ev.Topic)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for exact topic")
	}

	// Drain wildcard subscriber.
	countAll := 0
	for len(chAll) > 0 {
		<-chAll
		countAll++
	}
	if countAll != 7 {
		t.Fatalf("wildcard received %d events, want 7", countAll)
	}

	recent := b.Recent(10)
	if len(recent) != 4 || recent[3].Topic != TopicRuleFired {
		t.Fatalf("unexpected recent ring: %+v", recent)
	}
	_ = <-chTask
}

func TestSubscribeHandlerPanicIsolation(t *testing.T) {
	b := New(8)
	done := make(chan string, 1)
	cancelPanic := b.SubscribeHandler("task.*", func(Event) {
		panic("boom")
	})
	defer cancelPanic()
	cancelOK := b.SubscribeHandler("task.*", func(ev Event) {
		done <- ev.TaskID
	})
	defer cancelOK()

	b.Publish(Event{Topic: TopicTaskStarted, TaskID: "safe-task"})
	select {
	case id := <-done:
		if id != "safe-task" {
			t.Fatalf("unexpected task id: %s", id)
		}
	case <-time.After(time.Second):
		t.Fatal("healthy subscriber starved after peer panic")
	}
}
