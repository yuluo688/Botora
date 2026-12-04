package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"botora/internal/platform"
	"github.com/chromedp/cdproto"
	cdpbrowser "github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/remote"
)

// Keep the installed browser's own metadata. Inventing versions, operating
// systems, brands, or JavaScript navigator properties creates inconsistencies.
type workspaceIdentity struct {
	UserAgent string                       `json:"userAgent"`
	Platform  string                       `json:"platform"`
	Metadata  *emulation.UserAgentMetadata `json:"metadata"`
}

func workspaceIdentitySource(exe string) (string, error) {
	path, err := platform.BrowserPath(exe)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s:%d:%d", path, info.Size(), info.ModTime().UnixNano()), nil
}

func readWorkspaceIdentity(ctx context.Context, exe, proxy string, config ManagerConfig) (*workspaceIdentity, error) {
	probe := NewWithConfig(ctx, exe, proxy, time.Second, config)
	defer probe.Close()
	root, err := probe.rootContext(ctx)
	if err != nil {
		return nil, err
	}
	defer probe.drop()
	guard, cancel := context.WithTimeout(root, 5*time.Second)
	defer cancel()
	version, err := cdp.Call(guard, chromedp.FromContext(root).Browser, cdpbrowser.GetVersion, cdp.Empty{})
	if err != nil {
		return nil, err
	}
	// chrome://version is local and trustworthy; about:blank cannot expose
	// User-Agent Client Hints. No user profile or website contents are read.
	identity, err := chromedp.Run(guard, func(ctx context.Context, t *chromedp.Target) (workspaceIdentity, error) {
		if _, err := chromedp.Navigate("chrome://version/")(ctx, t); err != nil {
			return workspaceIdentity{}, err
		}
		return chromedp.Evaluate[workspaceIdentity](`(async () => ({
	 platform: navigator.platform,
	 metadata: navigator.userAgentData ? await navigator.userAgentData.getHighEntropyValues([
	  'architecture','bitness','model','platformVersion','fullVersionList','wow64','formFactors'
	 ]) : null
	}))()`, chromedp.EvalAwaitPromise, chromedp.EvalAsValue)(ctx, t)
	})
	if err != nil {
		return nil, fmt.Errorf("browser_identity_unavailable: %w", err)
	}
	identity.UserAgent = strings.ReplaceAll(version.UserAgent, "HeadlessChrome/", "Chrome/")
	return &identity, nil
}

// A separate CDP session configures new pages and workers before they send
// requests. Attaching a popup after navigation is too late for its first load.
// Only this Bot's Chromium process is attached; the endpoint is never exposed.
type workspaceIdentitySession struct {
	ctx      context.Context
	cancel   context.CancelFunc
	conn     *remote.Conn
	identity *workspaceIdentity
	write    sync.Mutex
	mu       sync.Mutex
	next     atomic.Int64
	pending  map[int64]chan *cdproto.Message
	done     chan struct{}
	workers  sync.WaitGroup
	once     sync.Once
}

func startWorkspaceIdentity(ctx context.Context, profile string, identity *workspaceIdentity) (*workspaceIdentitySession, error) {
	active, err := os.ReadFile(filepath.Join(profile, "DevToolsActivePort"))
	if err != nil {
		return nil, errors.New("browser_identity_endpoint_unavailable")
	}
	parts := strings.Fields(string(active))
	if len(parts) != 2 {
		return nil, errors.New("browser_identity_endpoint_invalid")
	}
	port, err := strconv.Atoi(parts[0])
	if err != nil || port < 1 || port > 65535 || !strings.HasPrefix(parts[1], "/devtools/browser/") || strings.ContainsAny(parts[1], "?#\\") {
		return nil, errors.New("browser_identity_endpoint_invalid")
	}
	guard, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	conn, err := remote.DialContext(guard, "ws://127.0.0.1:"+parts[0]+parts[1])
	if err != nil {
		return nil, errors.New("browser_identity_connection_failed")
	}
	lifetime, cancel := context.WithCancel(ctx)
	s := &workspaceIdentitySession{ctx: lifetime, cancel: cancel, conn: conn, identity: identity, pending: make(map[int64]chan *cdproto.Message), done: make(chan struct{})}
	context.AfterFunc(lifetime, func() { _ = conn.Close() })
	go s.read()
	if err := s.call(guard, "", "Target.setAutoAttach", identityAutoAttach()); err != nil {
		s.close()
		return nil, errors.New("browser_identity_auto_attach_failed")
	}
	return s, nil
}

func identityAutoAttach() target.SetAutoAttachParams {
	return target.SetAutoAttachParams{
		AutoAttach:             true,
		WaitForDebuggerOnStart: true,
		Flatten:                new(true),
		Filter: target.Filter{
			{Type: "page"}, {Type: "iframe"}, {Type: "worker"}, {Type: "shared_worker"}, {Type: "service_worker"}, {Exclude: true},
		},
	}
}

func (s *workspaceIdentitySession) read() {
	defer close(s.done)
	defer s.cancel()
	for {
		var message cdproto.Message
		if err := s.conn.Read(s.ctx, &message); err != nil {
			return
		}
		if message.ID != 0 {
			s.mu.Lock()
			pending := s.pending[message.ID]
			s.mu.Unlock()
			if pending != nil {
				pending <- &message
			}
		} else if message.Method == "Target.attachedToTarget" {
			var event target.EventAttachedToTarget
			if json.Unmarshal(message.Params, &event) == nil && event.TargetInfo != nil {
				s.workers.Add(1)
				go func() { defer s.workers.Done(); s.configure(event) }()
			}
		}
	}
}

func (s *workspaceIdentitySession) call(ctx context.Context, session target.SessionID, method string, params any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	body, err := json.Marshal(params)
	if err != nil {
		return err
	}
	id := s.next.Add(1)
	response := make(chan *cdproto.Message, 1)
	s.mu.Lock()
	s.pending[id] = response
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.pending, id); s.mu.Unlock() }()
	s.write.Lock()
	err = s.conn.Write(ctx, &cdproto.Message{ID: id, SessionID: session, Method: cdproto.MethodType(method), Params: body})
	s.write.Unlock()
	if err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.ctx.Done():
		return s.ctx.Err()
	case reply := <-response:
		if reply.Error != nil {
			return reply.Error
		}
		return nil
	}
}

func (s *workspaceIdentitySession) configure(event target.EventAttachedToTarget) {
	ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer cancel()
	// Always release the native startup pause, including closed/unsupported
	// targets, so a compatibility error cannot strand a login popup or worker.
	defer func() {
		resume, stop := context.WithTimeout(s.ctx, time.Second)
		defer stop()
		if err := s.call(resume, event.SessionID, "Runtime.runIfWaitingForDebugger", struct{}{}); err != nil && s.ctx.Err() == nil {
			// Detaching our session also releases its startup pause.
			detach, stopDetach := context.WithTimeout(s.ctx, time.Second)
			defer stopDetach()
			_ = s.call(detach, "", "Target.detachFromTarget", target.DetachFromTargetParams{SessionID: event.SessionID})
		}
	}()
	params := emulation.SetUserAgentOverrideParams{
		UserAgent:         s.identity.UserAgent,
		Platform:          s.identity.Platform,
		UserAgentMetadata: s.identity.Metadata,
	}
	if err := s.call(ctx, event.SessionID, "Network.setUserAgentOverride", params); err != nil {
		identitySetupError(ctx, "user_agent", event.TargetInfo.Type, err)
	}
	if event.TargetInfo.Type == "page" || event.TargetInfo.Type == "iframe" {
		if err := s.call(ctx, event.SessionID, "Target.setAutoAttach", identityAutoAttach()); err != nil {
			identitySetupError(ctx, "child_targets", event.TargetInfo.Type, err)
		}
	}
}

func identitySetupError(ctx context.Context, phase, kind string, err error) {
	if ctx.Err() != nil {
		return
	}
	var remote *cdproto.Error
	if errors.As(err, &remote) && remote.Code == -32000 {
		return // A target can close or detach while its setup is in flight.
	}
	// Technical diagnostics only, without URLs, raw protocol text, or secrets.
	log.Printf("browser_compatibility_setup_failed phase=%s target=%s", phase, kind)
}

func (s *workspaceIdentitySession) close() {
	s.once.Do(func() {
		s.cancel()
		_ = s.conn.Close()
		<-s.done
		s.workers.Wait()
	})
}
