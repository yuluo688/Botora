package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	defaultExecTimeout = 30 * time.Second
	maxExecTimeout     = 300 * time.Second
	maxHeadBytes       = 4 << 10
	maxTailBytes       = 12 << 10
)

type ExecRequest struct {
	Command        string
	Cwd            string
	TimeoutSeconds int
}

type ExecResult struct {
	Command    string `json:"command"`
	Cwd        string `json:"cwd"`
	Shell      string `json:"shell"`
	ExitCode   int    `json:"exit_code"`
	DurationMS int64  `json:"duration_ms"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	TimedOut   bool   `json:"timed_out,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
}

var strippedEnvPrefixes = []string{
	"RAINCPA_API_KEY=",
	"BOTORA_MODEL_API_KEY=",
	"BOTORA_X_USER_TOKEN=",
	"BOTORA_GITHUB_EVENT_SECRET=",
	"BOTHUB_MODEL_API_KEY=",
	"BOTHUB_X_USER_TOKEN=",
	"BOTHUB_GITHUB_EVENT_SECRET=",
}

func sanitizedEnv() []string {
	raw := os.Environ()
	out := make([]string, 0, len(raw))
	for _, entry := range raw {
		upper := strings.ToUpper(entry)
		skip := false
		for _, prefix := range strippedEnvPrefixes {
			if strings.HasPrefix(upper, prefix) {
				skip = true
				break
			}
		}
		if !skip {
			out = append(out, entry)
		}
	}
	return out
}

// Exec runs a command on the local host with bounded runtime and output.
func Exec(ctx context.Context, baseWorkspace string, req ExecRequest) (ExecResult, error) {
	cmdText := strings.TrimSpace(req.Command)
	if cmdText == "" {
		return ExecResult{}, errors.New("命令不能为空")
	}
	if strings.ContainsRune(cmdText, 0) {
		return ExecResult{}, errors.New("命令包含非法空字节")
	}
	cwd, err := ResolvePath(baseWorkspace, req.Cwd)
	if err != nil {
		return ExecResult{}, err
	}
	info, err := os.Stat(cwd)
	if err != nil {
		return ExecResult{}, err
	}
	if !info.IsDir() {
		return ExecResult{}, errors.New("cwd 不是有效目录")
	}
	timeout := defaultExecTimeout
	if req.TimeoutSeconds > 0 {
		timeout = time.Duration(req.TimeoutSeconds) * time.Second
		if timeout > maxExecTimeout {
			timeout = maxExecTimeout
		}
	}
	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return execPlatform(execCtx, cmdText, cwd)
}

type headTailBuffer struct {
	headLimit int
	tailLimit int
	head      []byte
	tail      []byte
	tailPos   int
	tailFull  bool
	omitted   int64
}

func newHeadTailBuffer() *headTailBuffer {
	return &headTailBuffer{
		headLimit: maxHeadBytes,
		tailLimit: maxTailBytes,
	}
}

func (b *headTailBuffer) Write(p []byte) (int, error) {
	total := len(p)
	if len(b.head) < b.headLimit {
		need := b.headLimit - len(b.head)
		if len(p) <= need {
			b.head = append(b.head, p...)
			return total, nil
		}
		b.head = append(b.head, p[:need]...)
		p = p[need:]
	}
	if b.tailLimit <= 0 || len(p) == 0 {
		b.omitted += int64(len(p))
		return total, nil
	}
	if len(b.tail) < b.tailLimit && !b.tailFull {
		need := b.tailLimit - len(b.tail)
		if len(p) <= need {
			b.tail = append(b.tail, p...)
			return total, nil
		}
		b.tail = append(b.tail, p[:need]...)
		p = p[need:]
		b.tailFull = true
		b.tailPos = 0
	}
	if len(p) >= b.tailLimit {
		b.omitted += int64(b.tailLimit) + int64(len(p)-b.tailLimit)
		if cap(b.tail) < b.tailLimit {
			b.tail = make([]byte, b.tailLimit)
		} else {
			b.tail = b.tail[:b.tailLimit]
		}
		copy(b.tail, p[len(p)-b.tailLimit:])
		b.tailPos = 0
		b.tailFull = true
		return total, nil
	}
	for _, ch := range p {
		b.tail[b.tailPos] = ch
		b.tailPos = (b.tailPos + 1) % b.tailLimit
	}
	b.omitted += int64(len(p))
	return total, nil
}

func (b *headTailBuffer) render() (string, bool) {
	if b.omitted == 0 {
		combined := make([]byte, 0, len(b.head)+len(b.tail))
		combined = append(combined, b.head...)
		combined = append(combined, b.tail...)
		return decodeChunk(combined, false, false), false
	}
	orderedTail := make([]byte, 0, len(b.tail))
	if b.tailFull {
		orderedTail = append(orderedTail, b.tail[b.tailPos:]...)
		orderedTail = append(orderedTail, b.tail[:b.tailPos]...)
	} else {
		orderedTail = append(orderedTail, b.tail...)
	}
	headText := decodeChunk(b.head, false, true)
	tailText := decodeChunk(orderedTail, true, false)
	return fmt.Sprintf("%s\n...（已省略中间 %d 字节输出）...\n%s", headText, b.omitted, tailText), true
}

func decodeChunk(raw []byte, trimStart, trimEnd bool) string {
	if len(raw) == 0 {
		return ""
	}
	if trimStart {
		// Drop up to 3 leading UTF-8 continuation bytes if ring buffer cut mid-rune.
		for i := 0; i < 3 && len(raw) > 0 && (raw[0]&0xC0) == 0x80; i++ {
			raw = raw[1:]
		}
	}
	if trimEnd {
		for trim := 1; trim <= 3 && trim < len(raw); trim++ {
			if utf8.Valid(raw[:len(raw)-trim]) {
				raw = raw[:len(raw)-trim]
				break
			}
		}
	}
	if utf8.Valid(raw) {
		return strings.TrimRight(string(raw), "\x00")
	}
	decoded := decodePlatformBytes(raw)
	return strings.TrimRight(decoded, "\x00")
}
