// Package desktop hosts the optional Linux editor in a dedicated rootless OCI
// container. The app protocol carries only text, screen frames and editor input.
package desktop

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image/jpeg"
	"io"
	"math"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"bothub/internal/browser"
)

const MaxNoteBytes = 8192

var imageID = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
var containerName = regexp.MustCompile(`^[a-f0-9]{48}$`)
var errBridge = errors.New("隔离编辑器未返回有效结果")

type Runner struct{ podman, image string }

func New(image string) (*Runner, error) {
	if image == "" {
		return nil, nil
	}
	if runtime.GOOS != "linux" || os.Geteuid() <= 0 {
		return nil, errors.New("桌面编辑器仅支持 Linux 普通用户的本机 rootless Podman")
	}
	if !imageID.MatchString(image) {
		return nil, errors.New("desktop_image 必须是已审阅本地镜像的完整 sha256 ID")
	}
	pod, err := exec.LookPath("podman")
	if err != nil {
		return nil, errors.New("未找到 rootless Podman")
	}
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	rootless, err := exec.CommandContext(ctx, pod, "--remote=false", "info", "--format={{.Host.Security.Rootless}} {{.Host.CgroupVersion}}").Output()
	if err != nil || strings.TrimSpace(string(rootless)) != "true v2" {
		return nil, errors.New("隔离编辑器需要本机 rootless Podman 和 cgroup v2")
	}
	if err = exec.CommandContext(ctx, pod, "--remote=false", "image", "exists", image).Run(); err != nil {
		return nil, errors.New("找不到配置指定的本地桌面镜像")
	}
	return &Runner{podman: pod, image: image}, nil
}

func (r *Runner) Open(ctx context.Context, id, initial string) (*Session, error) {
	if !containerName.MatchString(id) || !ValidNote(initial) {
		return nil, errBridge
	}
	name := "bothub-editor-" + id
	args := []string{"--remote=false", "run", "--rm", "-i", "--pull=never", "--name=" + name,
		"--network=none", "--http-proxy=false", "--read-only", "--read-only-tmpfs=false", "--image-volume=ignore",
		"--tmpfs=/tmp:rw,noexec,nodev,nosuid,size=64m,mode=1777", "--ipc=private", "--shm-size=16m",
		"--cpus=1", "--memory=384m", "--memory-swap=384m", "--pids-limit=48", "--cap-drop=ALL", "--security-opt=no-new-privileges",
		"--user=65532:65532", "--log-driver=none", "--env=HOME=/tmp", "--env=PYTHONUNBUFFERED=1",
		"--entrypoint=/usr/bin/xvfb-run", r.image, "-a", "-s", "-screen 0 520x760x24 -nolisten tcp", "/usr/bin/python3", "-I", "/opt/bothub/editor.py"}
	// No host directories, device passthrough, sockets, credentials, or task
	// strings are included in container arguments. All note data goes via stdin.
	cmd := exec.CommandContext(ctx, r.podman, args...)
	cmd.Stderr = io.Discard
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, errBridge
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		input.Close()
		return nil, errBridge
	}
	if err = cmd.Start(); err != nil {
		input.Close()
		output.Close()
		return nil, errBridge
	}
	s := &Session{cmd: cmd, input: input, output: output, scan: bufio.NewScanner(output), target: id, done: make(chan struct{}), remove: func() {
		c, stop := context.WithTimeout(context.Background(), 8*time.Second)
		defer stop()
		_ = exec.CommandContext(c, r.podman, "--remote=false", "rm", "--force", "--ignore", name).Run()
	}}
	s.scan.Buffer(make([]byte, 32<<10), 512<<10)
	if _, err = s.call(ctx, 12*time.Second, command{Op: "start", Text: initial}); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func ValidNote(s string) bool {
	return len(s) <= MaxNoteBytes && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

type Session struct {
	cmd      *exec.Cmd
	input    io.WriteCloser
	output   io.ReadCloser
	scan     *bufio.Scanner
	mu       sync.Mutex
	once     sync.Once
	target   string
	viewport atomic.Uint64
	done     chan struct{}
	remove   func()
}

type command struct {
	Op    string `json:"op"`
	Text  string `json:"text,omitempty"`
	X     int    `json:"x,omitempty"`
	Y     int    `json:"y,omitempty"`
	Delta int    `json:"delta,omitempty"`
}
type response struct {
	OK   bool   `json:"ok"`
	Text string `json:"text"`
	JPEG string `json:"jpeg"`
}

func (s *Session) Done() <-chan struct{} { return s.done }

func (s *Session) Close() {
	s.once.Do(func() {
		close(s.done)
		_ = s.input.Close()
		_ = s.cmd.Process.Kill()
		// Close the pipe first to unblock any in-progress read.
		_ = s.output.Close()
		_ = s.cmd.Wait()
		s.remove()
	})
}

func (s *Session) call(ctx context.Context, timeout time.Duration, in command) (response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return response{}, err
	}
	if closed(s.done) {
		return response{}, errBridge
	}
	type exchange struct {
		out      response
		received bool
	}
	result := make(chan exchange, 1)
	go func() {
		var ex exchange
		if json.NewEncoder(s.input).Encode(in) == nil && s.scan.Scan() {
			ex.received = json.Unmarshal(s.scan.Bytes(), &ex.out) == nil
		}
		result <- ex
	}()
	// Once sent, finish the exchange even if the viewer disconnects. This
	// prevents a late frame or reply from being read as the next command.
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case ex := <-result:
		if !ex.received {
			s.Close()
		} else if ex.out.OK {
			return ex.out, nil
		}
		return response{}, errBridge
	case <-timer.C:
		s.Close()
		<-result
		return response{}, errBridge
	case <-s.done:
		<-result
		return response{}, errBridge
	}
}

func (s *Session) Read(ctx context.Context) (string, error) {
	out, err := s.call(ctx, 2*time.Second, command{Op: "read"})
	if err != nil || !ValidNote(out.Text) {
		return "", errBridge
	}
	return out.Text, nil
}

// Replace updates only the private editor text buffer, never a host file.
func (s *Session) Replace(ctx context.Context, text string) error {
	if !ValidNote(text) {
		return errBridge
	}
	_, err := s.call(ctx, 2*time.Second, command{Op: "start", Text: text})
	return err
}

type Cast struct {
	Frames   chan *browser.Frame
	done     chan struct{}
	cancel   context.CancelFunc
	latest   atomic.Uint64
	viewport uint64
}

func (c *Cast) Done() <-chan struct{} { return c.done }
func (c *Cast) Stop()                 { c.cancel(); <-c.done }

func (s *Session) Start(ctx context.Context) *Cast {
	c, stop := context.WithCancel(ctx)
	cast := &Cast{Frames: make(chan *browser.Frame, 1), done: make(chan struct{}), cancel: stop, viewport: s.viewport.Add(1)}
	go func() {
		defer close(cast.done)
		for c.Err() == nil {
			out, err := s.call(c, 2*time.Second, command{Op: "frame"})
			if err != nil {
				return
			}
			cfg, err := jpeg.DecodeConfig(base64.NewDecoder(base64.StdEncoding, strings.NewReader(out.JPEG)))
			if err != nil || cfg.Width != browser.Width || cfg.Height != browser.Height {
				return
			}
			f := &browser.Frame{ID: cast.latest.Add(1), Navigation: 1, Viewport: cast.viewport, Target: s.target, Width: cfg.Width, Height: cfg.Height, CSSWidth: cfg.Width, CSSHeight: cfg.Height, JPEG: out.JPEG}
			select {
			case <-cast.Frames:
			default:
			}
			cast.Frames <- f
			select {
			case <-c.Done():
				return
			case <-s.done:
				return
			case <-time.After(150 * time.Millisecond):
			}
		}
	}()
	return cast
}

func (s *Session) Apply(ctx context.Context, cast *Cast, in browser.Input) error {
	if in.Kind == "cancel" || in.Kind == "down" || in.Kind == "move" {
		return nil
	}
	if ctx.Err() != nil || closed(cast.done) || in.Target != s.target || in.FrameID == 0 || in.FrameID > cast.latest.Load() || in.Navigation != 1 || in.Viewport != cast.viewport || in.X < 0 || in.X >= browser.Width || in.Y < 0 || in.Y >= browser.Height || math.IsNaN(in.X) || math.IsNaN(in.Y) || math.IsNaN(in.Delta) || in.Delta < -1200 || in.Delta > 1200 || len(in.Text) > 512 || !ValidNote(in.Text) {
		return errBridge
	}
	cmd := command{X: int(in.X), Y: int(in.Y)}
	switch in.Kind {
	case "up", "tap":
		cmd.Op = "focus"
	case "scroll":
		cmd.Op, cmd.Delta = "scroll", int(in.Delta)
	case "text":
		cmd.Op, cmd.Text = "insert", in.Text
	case "enter":
		cmd.Op, cmd.Text = "insert", "\n"
	case "backspace":
		cmd.Op = "backspace"
	default:
		return errBridge
	}
	_, err := s.call(ctx, 2*time.Second, cmd)
	return err
}

func closed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}
