package tasks

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"botora/internal/agent"
)

type LiveChatTurn struct {
	TaskID string `json:"task_id"`
	Text   string `json:"text,omitempty"`
	Tool   string `json:"tool,omitempty"`
}

type liveChatTurn struct {
	text    strings.Builder
	tool    string
	secrets []string
}

func (a *assistantRun) publishLive(ctx context.Context, gen uint64, output agent.LiveOutput) {
	var secrets []string
	if output.Reset {
		a.r.gate.Lock()
		defer a.r.gate.Unlock()
		for secret := range a.noticeSecrets {
			if secret != "" {
				secrets = append(secrets, secret)
			}
		}
	}
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	if ctx.Err() != nil || a.r.ctx.Err() != nil || a.r.gen != gen || a.r.t.State != "running" {
		return
	}
	if output.Reset || a.r.live == nil {
		a.r.live = &liveChatTurn{secrets: secrets}
	}
	if output.Tool != "" {
		a.r.live.tool = clipHostNotice(output.Tool, 120)
		a.r.live.text.Reset()
	}
	if output.Text != "" {
		const maxLiveBytes = 256 << 10
		if remaining := maxLiveBytes - a.r.live.text.Len(); remaining > 0 {
			chunk := output.Text
			if len(chunk) > remaining {
				for !utf8.RuneStart(chunk[remaining]) {
					remaining--
				}
				chunk = chunk[:remaining]
			}
			a.r.live.text.WriteString(chunk)
		}
	}
	a.lastProgressUnixNano.Store(time.Now().UnixNano())
	a.s.notifyLiveLocked()
}

func (s *Service) clearLive(r *run) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.live != nil {
		r.live = nil
		s.notifyLiveLocked()
	}
}

func (s *Service) notifyLiveLocked() {
	s.liveRevision.Add(1)
	if s.liveSignal != nil {
		close(s.liveSignal)
		s.liveSignal = nil
	}
}

func (s *Service) LiveChatSignal() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.liveSignal == nil {
		s.liveSignal = make(chan struct{})
	}
	return s.liveSignal
}

// LiveChatFeed is transient. Chat messages and task events remain the sources
// of truth for results and history. A snapshot also recovers a missed SSE chunk.
func (s *Service) LiveChatFeed(previous uint64) ([]LiveChatTurn, uint64) {
	if current := s.liveRevision.Load(); current == previous {
		return nil, current
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	turns := make([]LiveChatTurn, 0, len(s.active))
	for _, r := range s.active {
		if r.live != nil && r.t.State == "running" {
			turns = append(turns, LiveChatTurn{r.t.ID, safeLiveText(r.live.text.String(), r.live.secrets), r.live.tool})
		}
	}
	return turns, s.liveRevision.Load()
}

func safeLiveText(text string, secrets []string) string {
	// Hold back a partial match at the tail until the next chunk determines
	// whether it is safe to show. Match against the original, unredacted tail.
	tail := 0
	for _, secret := range secrets {
		for n := min(len(secret)-1, len(text)); n > tail; n-- {
			if strings.HasSuffix(text, secret[:n]) {
				tail = n
				break
			}
		}
	}
	text = text[:len(text)-tail]
	for _, secret := range secrets {
		text = strings.ReplaceAll(text, secret, "[已隐藏]")
	}
	return strings.ToValidUTF8(text, "")
}
