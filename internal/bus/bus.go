package bus

import (
	"crypto/rand"
	"encoding/hex"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Canonical runtime event topics emitted across Botora subsystems.
const (
	TopicTaskQueued       = "task.queued"
	TopicTaskStarted      = "task.started"
	TopicTaskCompleted    = "task.completed"
	TopicTaskFailed       = "task.failed"
	TopicTaskPaused       = "task.paused"
	TopicTaskInterjected  = "task.interjected"
	TopicTurnAfter        = "turn.after"
	TopicToolBefore       = "tool.before"
	TopicToolAfter        = "tool.after"
	TopicMemoryUpdated    = "memory.updated"
	TopicEvolutionRec     = "evolution.recorded"
	TopicSkillUpdated     = "skill.updated"
	TopicWorkspaceChanged = "workspace.changed"
	TopicBrowserEvent     = "browser.event"
	TopicScheduleTick     = "schedule.tick"
	TopicGroupMessage     = "group.message"
	TopicRuleFired        = "rule.fired"
)

// Event represents an immutable runtime event on the shared event bus.
type Event struct {
	ID         string         `json:"id"`
	Topic      string         `json:"topic"`
	BotID      string         `json:"bot_id,omitempty"`
	GroupID    string         `json:"group_id,omitempty"`
	TaskID     string         `json:"task_id,omitempty"`
	Source     string         `json:"source,omitempty"`
	HopDepth   int            `json:"hop_depth,omitempty"`
	TraceID    string         `json:"trace_id,omitempty"`
	Payload    map[string]any `json:"payload,omitempty"`
	OccurredAt time.Time      `json:"occurred_at"`
}

// Handler consumes an event asynchronously or synchronously inside subscriber bounds.
type Handler func(Event)

// Stats tracks non-blocking bus health for diagnostics and 2C2G profiling.
type Stats struct {
	Published   uint64 `json:"published"`
	Delivered   uint64 `json:"delivered"`
	Dropped     uint64 `json:"dropped"`
	Subscribers int    `json:"subscribers"`
}

type subscription struct {
	id      uint64
	pattern string
	ch      chan Event
	handler Handler
}

// Bus is a lightweight, concurrency-safe in-process pub/sub router with a bounded
// history ring buffer and non-blocking slow-consumer drop protection.
type Bus struct {
	mu      sync.RWMutex
	subs    map[uint64]*subscription
	nextID  atomic.Uint64
	ring    []Event
	ringCap int

	published atomic.Uint64
	delivered atomic.Uint64
	dropped   atomic.Uint64
}

// New creates an EventBus retaining up to historyCap recent events for diagnostics.
func New(historyCap int) *Bus {
	if historyCap <= 0 {
		historyCap = 128
	}
	return &Bus{
		subs:    make(map[uint64]*subscription),
		ring:    make([]Event, 0, historyCap),
		ringCap: historyCap,
	}
}

// Subscribe creates a buffered channel receiving events matching pattern
// ("*" matches all; "prefix.*" matches topic prefixes; otherwise exact match).
func (b *Bus) Subscribe(pattern string, bufSize int) (<-chan Event, func()) {
	if bufSize <= 0 {
		bufSize = 64
	}
	id := b.nextID.Add(1)
	ch := make(chan Event, bufSize)
	sub := &subscription{id: id, pattern: strings.TrimSpace(pattern), ch: ch}
	b.mu.Lock()
	b.subs[id] = sub
	b.mu.Unlock()

	cancel := func() {
		b.mu.Lock()
		_, ok := b.subs[id]
		delete(b.subs, id)
		b.mu.Unlock()
		if ok {
			close(ch)
		}
	}
	return ch, cancel
}

// SubscribeHandler registers a callback invoked asynchronously with panic isolation.
func (b *Bus) SubscribeHandler(pattern string, fn Handler) func() {
	if fn == nil {
		return func() {}
	}
	ch, cancel := b.Subscribe(pattern, 64)
	go func() {
		for ev := range ch {
			func() {
				defer func() { _ = recover() }()
				fn(ev)
			}()
		}
	}()
	return cancel
}

// Publish emits an event to all matching subscribers without blocking core execution.
func (b *Bus) Publish(ev Event) {
	ev = normalizeEvent(ev)
	b.published.Add(1)

	b.mu.Lock()
	if len(b.ring) >= b.ringCap {
		copy(b.ring, b.ring[1:])
		b.ring[len(b.ring)-1] = cloneEvent(ev)
	} else {
		b.ring = append(b.ring, cloneEvent(ev))
	}
	matched := make([]*subscription, 0, len(b.subs))
	for _, sub := range b.subs {
		if matchPattern(sub.pattern, ev.Topic) {
			matched = append(matched, sub)
		}
	}
	b.mu.Unlock()

	for _, sub := range matched {
		if sub.ch == nil {
			continue
		}
		// Hold RLock only long enough to guard against concurrent cancel closing ch.
		b.mu.RLock()
		_, active := b.subs[sub.id]
		if active {
			select {
			case sub.ch <- cloneEvent(ev):
				b.delivered.Add(1)
			default:
				b.dropped.Add(1)
			}
		}
		b.mu.RUnlock()
	}
}

// Recent returns up to limit newest events in chronological order.
func (b *Bus) Recent(limit int) []Event {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if limit <= 0 || limit > len(b.ring) {
		limit = len(b.ring)
	}
	start := len(b.ring) - limit
	out := make([]Event, limit)
	for i := 0; i < limit; i++ {
		out[i] = cloneEvent(b.ring[start+i])
	}
	return out
}

// Stats returns current bus counters.
func (b *Bus) Stats() Stats {
	b.mu.RLock()
	subCount := len(b.subs)
	b.mu.RUnlock()
	return Stats{
		Published:   b.published.Load(),
		Delivered:   b.delivered.Load(),
		Dropped:     b.dropped.Load(),
		Subscribers: subCount,
	}
}

func matchPattern(pattern, topic string) bool {
	if pattern == "" || pattern == "*" {
		return true
	}
	if strings.HasSuffix(pattern, ".*") {
		prefix := strings.TrimSuffix(pattern, "*")
		return strings.HasPrefix(topic, prefix)
	}
	return pattern == topic
}

func normalizeEvent(ev Event) Event {
	if ev.ID == "" {
		var raw [8]byte
		_, _ = rand.Read(raw[:])
		ev.ID = hex.EncodeToString(raw[:])
	}
	if ev.OccurredAt.IsZero() {
		ev.OccurredAt = time.Now().UTC()
	}
	ev.Topic = strings.TrimSpace(ev.Topic)
	return ev
}

func cloneEvent(ev Event) Event {
	if ev.Payload == nil {
		return ev
	}
	cp := make(map[string]any, len(ev.Payload))
	for k, v := range ev.Payload {
		switch tv := v.(type) {
		case []string:
			cp[k] = slices.Clone(tv)
		default:
			cp[k] = v
		}
	}
	ev.Payload = cp
	return ev
}
