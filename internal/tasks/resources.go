package tasks

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"

	"botora/internal/host"
)

const (
	taskMemoryReserve     = 24 << 20  // room for prompt/tool data that has yet to be allocated
	browserStartupReserve = 224 << 20 // room for Chromium and its initial renderer processes
)

// Resources shares a sampled host budget between the task dispatcher and every
// Chromium manager. Concurrent starts reserve memory before their allocations
// become visible in the next sample.
type Resources struct {
	mu              sync.Mutex
	sample          func(context.Context) host.Resources
	snapshot        host.Resources
	changed         chan struct{}
	browsersOpening int
	browserStarts   int
	taskClaims      int
	taskStarts      int
}

func NewResources(sample func(context.Context) host.Resources) *Resources {
	return &Resources{sample: sample, changed: make(chan struct{})}
}

func (r *Resources) update(snapshot host.Resources) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.snapshot = snapshot
	r.browserStarts = r.browsersOpening
	r.taskStarts = r.taskClaims
	close(r.changed)
	r.changed = make(chan struct{})
}

func (r *Resources) memoryReserveLocked() uint64 {
	return min(512<<20, max(32<<20, r.snapshot.Memory.TotalBytes/16))
}

func (r *Resources) workersLocked() int {
	if r.snapshot.CPUs <= 0 {
		return 0 // wait for the first sample
	}
	// Remote model calls leave CPUs idle. Admit extra workers on an idle
	// machine, then reduce admissions as measured utilization rises.
	freeCPU := 1 - min(1, max(0, r.snapshot.CPULoad))
	return max(1, int(math.Ceil(r.snapshot.CPUs*4.0*freeCPU)))
}

// browserLaunchLimitLocked decouples heavy Chromium cold starts from the higher
// I/O task concurrency multiplier so 2c2g hosts avoid concurrent spawn spikes
// while multi-core hosts can still parallelize launches.
func (r *Resources) browserLaunchLimitLocked() int {
	if r.snapshot.CPUs <= 0 {
		return 0
	}
	freeCPU := 1 - min(1, max(0, r.snapshot.CPULoad))
	return max(1, min(6, int(r.snapshot.CPUs*0.5*freeCPU)))
}

func (r *Resources) modelLimitLocked() int {
	if r.snapshot.CPUs <= 0 {
		return 8
	}
	return max(8, r.workersLocked()*2)
}

func (r *Resources) NotifyChanged() {
	if r == nil {
		return
	}
	r.mu.Lock()
	close(r.changed)
	r.changed = make(chan struct{})
	r.mu.Unlock()
}

func (r *Resources) taskLimitLocked() int {
	return min(r.workersLocked(), r.memoryWorkerLimitLocked())
}

func (r *Resources) memoryWorkerLimitLocked() int {
	if r.snapshot.Memory.TotalBytes == 0 {
		return math.MaxInt
	}
	needed := r.memoryReserveLocked() + uint64(r.browserStarts)*browserStartupReserve
	free := r.snapshot.Memory.AvailableBytes
	return int((free - min(free, needed)) / taskMemoryReserve)
}

func (r *Resources) reserveTask(active int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if active >= r.workersLocked() || max(active, r.taskStarts) >= r.memoryWorkerLimitLocked() {
		return false
	}
	r.taskClaims++
	r.taskStarts++
	return true
}

func (r *Resources) finishTaskClaim(claimed bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.taskClaims--
	if !claimed {
		r.taskStarts--
	}
}

func (r *Resources) trimIdleBrowsers() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.snapshot.CPUs <= 0 {
		return false
	}
	return r.snapshot.CPULoad >= 0.92 || (r.snapshot.Memory.TotalBytes > 0 &&
		r.snapshot.Memory.AvailableBytes < r.browserMemoryRequiredLocked())
}

func (r *Resources) browserMemoryRequiredLocked() uint64 {
	return r.memoryReserveLocked() + uint64(r.browserStarts+1)*browserStartupReserve + uint64(r.taskStarts)*taskMemoryReserve
}

// AcquireBrowser waits for room for a new process, up to the caller's deadline
// or the startup wait budget. The returned function releases the in-progress
// reservation. A launched process remains charged until a new sample sees it.
func (r *Resources) AcquireBrowser(ctx context.Context) (func(), error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	for ctx.Err() == nil {
		r.mu.Lock()
		workers := r.workersLocked()
		launchLimit := r.browserLaunchLimitLocked()
		available := r.snapshot.Memory.TotalBytes == 0 || r.snapshot.Memory.AvailableBytes >= r.browserMemoryRequiredLocked()
		// Launching Chromium is much more CPU intensive than waiting on
		// an API request. Let each sample account for recent launches.
		if workers > 0 && available && r.browserStarts < launchLimit {
			r.browserStarts++
			r.browsersOpening++
			r.mu.Unlock()
			return sync.OnceFunc(func() {
				r.mu.Lock()
				r.browsersOpening--
				r.mu.Unlock()
			}), nil
		}
		changed := r.changed
		r.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-changed:
		}
	}
	return nil, fmt.Errorf("等待 CPU 与内存资源后仍无法启动浏览器: %w", ctx.Err())
}

func (s *Service) monitorResources() {
	defer s.wg.Done()
	if s.resources.sample == nil {
		return
	}
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for s.ctx.Err() == nil {
		ctx, cancel := context.WithTimeout(s.ctx, 1500*time.Millisecond)
		s.resources.update(s.resources.sample(ctx))
		cancel()
		s.triggerDispatch()
		if s.resources.trimIdleBrowsers() {
			select {
			case s.wakeReclaim <- struct{}{}:
			default:
			}
		}
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (s *Service) reclaimBrowserResources() {
	defer s.wg.Done()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.wakeReclaim:
			if s.resources.trimIdleBrowsers() {
				if s.browser != nil {
					_ = s.browser.TrimIdle()
				}
				for s.resources.trimIdleBrowsers() {
					if !s.trimOneIdleWorkspace() {
						break
					}
				}
			}
		}
	}
}

func (s *Service) trimOneIdleWorkspace() bool {
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return false
	}
	bot, session := s.popOldestIdleWorkspaceLocked("")
	if session == nil {
		s.mu.Unlock()
		return false
	}
	done := s.beginClosingBrowserLocked(bot)
	s.wg.Add(1)
	s.mu.Unlock()
	s.finishIdleSession(bot, session, done)
	return true
}
