package host

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	maxBackgroundJobs = 16
	bgOutputLimitHead = 8 << 10
	bgOutputLimitTail = 24 << 10
)

type lockedHeadTailBuffer struct {
	mu  sync.Mutex
	buf *headTailBuffer
}

func newLockedHeadTailBuffer() *lockedHeadTailBuffer {
	return &lockedHeadTailBuffer{
		buf: &headTailBuffer{
			headLimit: bgOutputLimitHead,
			tailLimit: bgOutputLimitTail,
		},
	}
}

func (l *lockedHeadTailBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedHeadTailBuffer) render() (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.render()
}

// BgJobStatus summarizes a managed background shell command.
type BgJobStatus struct {
	JobID      string `json:"job_id"`
	Command    string `json:"command"`
	Cwd        string `json:"cwd"`
	Shell      string `json:"shell"`
	PID        int    `json:"pid"`
	Running    bool   `json:"running"`
	ExitCode   int    `json:"exit_code,omitempty"`
	StartedAt  string `json:"started_at"`
	EndedAt    string `json:"ended_at,omitempty"`
	DurationMS int64  `json:"duration_ms"`
	Stdout     string `json:"stdout,omitempty"`
	Stderr     string `json:"stderr,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
}

type bgJob struct {
	id        string
	botID     string
	command   string
	cwd       string
	shell     string
	pid       int
	startedAt time.Time
	cmd       *exec.Cmd
	stdout    *lockedHeadTailBuffer
	stderr    *lockedHeadTailBuffer
	done      chan struct{}
	killTree  func()

	mu       sync.Mutex
	running  bool
	exitCode int
	endedAt  time.Time
}

// BgManager owns long-running background shell jobs started by Bots.
type BgManager struct {
	mu   sync.Mutex
	jobs map[string]*bgJob
}

func NewBgManager() *BgManager {
	return &BgManager{jobs: make(map[string]*bgJob)}
}

func randomJobID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "bg-" + hex.EncodeToString(b[:])
}

// Start launches a shell command asynchronously and tracks its live output.
func (m *BgManager) Start(ctx context.Context, botID, command, cwd string) (BgJobStatus, error) {
	if m == nil {
		return BgJobStatus{}, errors.New("后台进程管理器未初始化")
	}
	if err := ctx.Err(); err != nil {
		return BgJobStatus{}, err
	}
	cmdText := strings.TrimSpace(command)
	if cmdText == "" || hasNulRune(cmdText) {
		return BgJobStatus{}, errors.New("command 不能为空或包含空字节")
	}
	info, err := os.Stat(cwd)
	if err != nil {
		return BgJobStatus{}, err
	}
	if !info.IsDir() {
		return BgJobStatus{}, errors.New("cwd 不是有效目录")
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.runningCountLocked() >= maxBackgroundJobs {
		return BgJobStatus{}, errors.New("运行中的后台任务数量已达上限（16 个），请先停止不再需要的任务")
	}

	job, err := startPlatformBgJob(cmdText, cwd)
	if err != nil {
		return BgJobStatus{}, err
	}

	job.botID = botID
	// Evict oldest completed jobs if map grows large.
	if len(m.jobs) >= maxBackgroundJobs*2 {
		var oldest *bgJob
		for _, old := range m.jobs {
			old.mu.Lock()
			done := !old.running
			old.mu.Unlock()
			if done && (oldest == nil || old.startedAt.Before(oldest.startedAt)) {
				oldest = old
			}
		}
		if oldest != nil {
			delete(m.jobs, oldest.id)
		}
	}
	m.jobs[job.id] = job

	return job.snapshot(true), nil
}

func (m *BgManager) RunningCount() int {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.runningCountLocked()
}

func (m *BgManager) runningCountLocked() int {
	count := 0
	for _, job := range m.jobs {
		job.mu.Lock()
		if job.running {
			count++
		}
		job.mu.Unlock()
	}
	return count
}

// Output returns live output and state for one job, optionally waiting up to 10s.
func (m *BgManager) Output(ctx context.Context, botID, jobID string, waitSeconds int) (BgJobStatus, error) {
	if m == nil {
		return BgJobStatus{}, errors.New("后台进程管理器未初始化")
	}
	jobID = strings.TrimSpace(jobID)
	m.mu.Lock()
	job := m.jobs[jobID]
	m.mu.Unlock()
	if job == nil || job.botID != botID {
		return BgJobStatus{}, errors.New("找不到指定的后台任务：" + jobID)
	}
	if waitSeconds > 0 {
		if waitSeconds > 10 {
			waitSeconds = 10
		}
		timer := time.NewTimer(time.Duration(waitSeconds) * time.Second)
		select {
		case <-job.done:
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return BgJobStatus{}, ctx.Err()
		}
		timer.Stop()
	}
	return job.snapshot(true), nil
}

// List returns summaries of the Bot's tracked background jobs, newest first.
func (m *BgManager) List(botID string) []BgJobStatus {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	jobs := make([]*bgJob, 0, len(m.jobs))
	for _, j := range m.jobs {
		if j.botID == botID {
			jobs = append(jobs, j)
		}
	}
	m.mu.Unlock()

	sort.Slice(jobs, func(i, j int) bool {
		return jobs[i].startedAt.After(jobs[j].startedAt)
	})
	out := make([]BgJobStatus, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, j.snapshot(false))
	}
	return out
}

// Stop terminates one running background job.
func (m *BgManager) Stop(botID, jobID string) (BgJobStatus, error) {
	if m == nil {
		return BgJobStatus{}, errors.New("后台进程管理器未初始化")
	}
	jobID = strings.TrimSpace(jobID)
	m.mu.Lock()
	job := m.jobs[jobID]
	m.mu.Unlock()
	if job == nil || job.botID != botID {
		return BgJobStatus{}, errors.New("找不到指定的后台任务：" + jobID)
	}
	job.terminate()
	return job.snapshot(true), nil
}

// CloseAll terminates every running background job during shutdown.
func (m *BgManager) CloseAll() {
	if m == nil {
		return
	}
	m.mu.Lock()
	jobs := make([]*bgJob, 0, len(m.jobs))
	for _, j := range m.jobs {
		jobs = append(jobs, j)
	}
	m.mu.Unlock()
	for _, j := range jobs {
		j.terminate()
	}
}

func (j *bgJob) terminate() {
	j.mu.Lock()
	running := j.running
	j.mu.Unlock()
	if running {
		if j.killTree != nil {
			j.killTree()
		} else if j.cmd != nil && j.cmd.Process != nil {
			_ = j.cmd.Process.Kill()
		}
	}
	<-j.done
}

func (j *bgJob) snapshot(includeOutput bool) BgJobStatus {
	j.mu.Lock()
	running := j.running
	exitCode := j.exitCode
	ended := j.endedAt
	j.mu.Unlock()

	dur := time.Since(j.startedAt)
	endedStr := ""
	if !running && !ended.IsZero() {
		dur = ended.Sub(j.startedAt)
		endedStr = ended.UTC().Format(time.RFC3339)
	}
	st := BgJobStatus{
		JobID:      j.id,
		Command:    j.command,
		Cwd:        j.cwd,
		Shell:      j.shell,
		PID:        j.pid,
		Running:    running,
		ExitCode:   exitCode,
		StartedAt:  j.startedAt.UTC().Format(time.RFC3339),
		EndedAt:    endedStr,
		DurationMS: dur.Milliseconds(),
	}
	if includeOutput {
		outStr, outTrunc := j.stdout.render()
		errStr, errTrunc := j.stderr.render()
		st.Stdout = outStr
		st.Stderr = errStr
		st.Truncated = outTrunc || errTrunc
	}
	return st
}
