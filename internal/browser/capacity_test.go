package browser_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"bothub/internal/agent"
	"bothub/internal/browser"
	"bothub/internal/config"
	"bothub/internal/fixture"
	"bothub/internal/platform"
	"bothub/internal/provider"
	"bothub/internal/sites"
	"github.com/chromedp/chromedp"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

type capacityCounts struct {
	calls, active, peak, failed, throttled, timeouts atomic.Int32
}

type capacityModel struct {
	model.ToolCallingChatModel
	stats *capacityCounts
}

func (m capacityModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	bound, err := m.ToolCallingChatModel.WithTools(tools)
	if err != nil {
		return nil, err
	}
	return capacityModel{bound, m.stats}, nil
}

func (m capacityModel) enter() func(error) {
	s := m.stats
	s.calls.Add(1)
	n := s.active.Add(1)
	for peak := s.peak.Load(); n > peak; peak = s.peak.Load() {
		if s.peak.CompareAndSwap(peak, n) {
			break
		}
	}
	return func(err error) {
		s.active.Add(-1)
		if err != nil {
			s.failed.Add(1)
		}
		if errors.Is(err, context.DeadlineExceeded) {
			s.timeouts.Add(1)
		}
		var e provider.HTTPError
		if errors.As(err, &e) && e.Status == http.StatusTooManyRequests {
			s.throttled.Add(1)
		}
	}
}

func (m capacityModel) Generate(ctx context.Context, in []*schema.Message, opts ...model.Option) (_ *schema.Message, err error) {
	leave := m.enter()
	defer func() { leave(err) }()
	return m.ToolCallingChatModel.Generate(ctx, in, opts...)
}

func (m capacityModel) Stream(ctx context.Context, in []*schema.Message, opts ...model.Option) (_ *schema.StreamReader[*schema.Message], err error) {
	leave := m.enter()
	defer func() { leave(err) }()
	// The Responses adapter returns after the actual API request finishes.
	return m.ToolCallingChatModel.Stream(ctx, in, opts...)
}

// This service is only a loopback test proxy. It cannot forward a request, use
// real accounts, or send a submission anywhere outside the test process.
type postFixture struct {
	mu     sync.Mutex
	posts  map[string]string
	writes int
}

const testPostHost = "post.bothub.test"

const testPostPage = `<!doctype html><html lang="en"><meta charset="utf-8"><title>Local mock posting workflow</title>
<main style="margin:auto;max-width:440px;font:18px system-ui"><h1>Local mock timeline</h1>
<p id="brief"></p><form><label>Draft <textarea id="draft" maxlength="160" required></textarea></label>
<button type="button" id="check">Preview draft</button><p id="preview"></p>
<button type="submit" id="publish" disabled>Publish to local test only</button></form><p id="result"></p></main>
<script>
const get = id => document.getElementById(id), id = new URLSearchParams(location.search).get('job');
if (!localStorage.getItem('job')) localStorage.setItem('job', id);
get('brief').textContent = 'Write a short fictional announcement in Chinese for a demo numbered ' + id + '. Include the number.';
get('check').onclick = () => { get('preview').textContent = get('draft').value; get('publish').disabled = false; };
document.querySelector('form').onsubmit = async event => {
  event.preventDefault(); get('publish').disabled = true;
  const response = await fetch('/publish?job=' + encodeURIComponent(id), {method:'POST', body:get('draft').value});
  get('result').textContent = response.ok ? await response.text() : 'rejected';
};
</script></html>`

func (f *postFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Host != testPostHost || r.URL.Host != testPostHost || r.URL.Scheme != "http" || r.URL.User != nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	id := r.URL.Query().Get("job")
	n, err := strconv.Atoi(id)
	if err != nil || n < 1 || n > 24 || id != strconv.Itoa(n) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	switch {
	case r.URL.Path == "/" && r.Method == http.MethodGet:
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; form-action 'none'; base-uri 'none'")
		_, _ = io.WriteString(w, testPostPage)
	case r.URL.Path == "/publish" && r.Method == http.MethodPost:
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 640))
		if err != nil || !validDraft(string(data)) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.writes++
		if _, exists := f.posts[id]; exists {
			w.WriteHeader(http.StatusConflict)
			return
		}
		f.posts[id] = string(data)
		_, _ = io.WriteString(w, "accepted-"+id)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func validDraft(s string) bool {
	return utf8.ValidString(s) && strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= 120
}

func TestMockPostFixtureIsLocalAndDoesNotAcceptDuplicates(t *testing.T) {
	f := &postFixture{posts: make(map[string]string)}
	request := func(method, url, body string, status int) {
		t.Helper()
		w := httptest.NewRecorder()
		f.ServeHTTP(w, httptest.NewRequest(method, url, strings.NewReader(body)))
		if w.Code != status {
			t.Fatalf("got HTTP %d, want %d", w.Code, status)
		}
	}
	request("CONNECT", "x.com:443", "", 403)
	request("POST", "https://x.com/publish?job=1", "不应发送", 403)
	request("POST", "http://"+testPostHost+"/publish?job=25", "不支持的任务", 400)
	request("POST", "http://"+testPostHost+"/publish?job=1", "测试草稿 1", 200)
	request("POST", "http://"+testPostHost+"/publish?job=1", "重复草稿 1", 409)
	if len(f.posts) != 1 || f.posts["1"] != "测试草稿 1" || f.writes != 2 {
		t.Fatal("mock publish ledger mismatch")
	}
}

func runMockPost(ctx context.Context, m model.ToolCallingChatModel, p *browser.Page, f *postFixture, id string) (string, error) {
	var mu sync.Mutex
	step := 0
	var draft string
	makeTool := func(name, desc string, want int, params map[string]*schema.ParameterInfo, run func(context.Context, map[string]string) (string, error)) agent.Tool {
		return agent.Tool{Name: name, Description: desc, Params: params, Run: func(c context.Context, raw string) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			if err := c.Err(); err != nil {
				return "", err
			}
			var args map[string]string
			if step != want || json.Unmarshal([]byte(raw), &args) != nil || args == nil || len(args) != len(params) {
				return "", errors.New("unexpected mock tool order or arguments")
			}
			step++ // Do not replay a potentially executed side effect.
			return run(c, args)
		}}
	}
	tools := []tool.BaseTool{
		makeTool("read_mock_brief", "Read the fictional local posting brief. No arguments.", 0, nil, func(c context.Context, _ map[string]string) (string, error) {
			brief, err := browser.RunCapacity(c, p, chromedp.Evaluate[struct{ Job, Brief string }](`({job:localStorage.getItem('job'),brief:document.querySelector('#brief').textContent})`))
			if err != nil {
				return "", err
			}
			if brief.Job != id || brief.Brief == "" {
				return "", errors.New("mock page not isolated")
			}
			return brief.Brief, nil
		}),
		makeTool("preview_mock_draft", "Type one short fictional draft and preview it in the local test browser.", 1, map[string]*schema.ParameterInfo{"draft": {Type: schema.String, Required: true}}, func(c context.Context, args map[string]string) (string, error) {
			draft = args["draft"]
			if !validDraft(draft) || !strings.Contains(draft, id) {
				return "", errors.New("invalid mock draft")
			}
			preview, err := browser.RunCapacity(c, p, func(ctx context.Context, t *chromedp.Target) (string, error) {
				if _, err := chromedp.SendKeys(chromedp.CSS("#draft"), draft)(ctx, t); err != nil {
					return "", err
				}
				if _, err := chromedp.Click(chromedp.CSS("#check"))(ctx, t); err != nil {
					return "", err
				}
				return chromedp.Text(chromedp.CSS("#preview"))(ctx, t)
			})
			if err != nil {
				return "", err
			}
			if preview != draft {
				return "", errors.New("draft does not match local preview")
			}
			return preview, nil
		}),
		makeTool("send_mock_post", "Click publish once on the isolated test page; this is not a real post. No arguments.", 2, nil, func(c context.Context, _ map[string]string) (string, error) {
			receipt, err := browser.RunCapacity(c, p, func(ctx context.Context, t *chromedp.Target) (string, error) {
				if _, err := chromedp.Click(chromedp.CSS("#publish"))(ctx, t); err != nil {
					return "", err
				}
				return chromedp.Poll[string](`document.querySelector('#result').textContent || false`, chromedp.WithPollingTimeout(5*time.Second))(ctx, t)
			})
			if err != nil {
				return "", err
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if receipt != "accepted-"+id || f.posts[id] != draft {
				return "", errors.New("mock submission receipt mismatch")
			}
			return receipt, nil
		}),
	}
	result, err := agent.Execute(ctx, m, tools, "Use exactly one tool each turn. Read the fictional brief, type and preview a draft, then publish once to the local mock site. After the mock accepts it, reply done. Do not use any real accounts or sites.", 6)
	if err != nil {
		return "", err
	}
	mu.Lock()
	defer mu.Unlock()
	f.mu.Lock()
	defer f.mu.Unlock()
	if step != 3 || !validDraft(draft) || f.posts[id] != draft {
		return "", errors.New("no verified local submission")
	}
	return result, nil
}

func TestLiveAutomationCapacity(t *testing.T) {
	path := os.Getenv("BOTHUB_CAPACITY_CONFIG")
	if path == "" {
		t.Skip("set BOTHUB_CAPACITY_CONFIG for a bounded real-model Chromium load test")
	}
	n, err := strconv.Atoi(os.Getenv("BOTHUB_CAPACITY_JOBS"))
	if err != nil || n < 1 || n > 24 {
		t.Fatal("BOTHUB_CAPACITY_JOBS must be 1–24")
	}
	mode := os.Getenv("BOTHUB_CAPACITY_MODE")
	if mode != "mock-post" && mode != "public" {
		t.Fatal("BOTHUB_CAPACITY_MODE must be mock-post or public")
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	key := os.Getenv("RAINCPA_API_KEY")
	t.Setenv("RAINCPA_API_KEY", "")
	m, err := cfg.NewFixtureModel(key)
	if err != nil || m == nil {
		t.Fatal("test requires a real configured model", err)
	}
	stats := &capacityCounts{}
	live := capacityModel{m, stats}
	exe, err := platform.BrowserPath(os.Getenv("BOTHUB_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}
	f := &postFixture{posts: map[string]string{}}
	var site sites.Site
	var proxy string
	if mode == "mock-post" {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		s := &http.Server{Handler: f, ReadHeaderTimeout: 3 * time.Second}
		defer s.Close()
		go s.Serve(l)
		proxy = "http://" + l.Addr().String()
	} else {
		var ok bool
		site, ok = sites.PublicWeb(os.Getenv("BOTHUB_CAPACITY_URL"))
		if !ok {
			t.Fatal("set BOTHUB_CAPACITY_URL to an authorized public HTTPS page")
		}
		var stop func()
		proxy, stop, err = fixture.Start()
		if err != nil {
			t.Fatal(err)
		}
		defer stop()
	}
	ctx, cancel := context.WithTimeout(t.Context(), 110*time.Second)
	defer cancel()
	b := browser.New(ctx, exe, proxy, time.Second)
	defer b.Close()
	type row struct {
		duration time.Duration
		err      error
	}
	rows := make([]row, n)
	var ready, wg sync.WaitGroup
	var opened atomic.Int32
	ready.Add(n)
	goModel := make(chan struct{})
	start := time.Now()
	for i := range rows {
		wg.Go(func() {
			var g *browser.Group
			var e error
			if mode == "public" {
				g, e = b.NewWebGroup(ctx, site)
			} else {
				g, e = b.NewGroup(ctx)
			}
			if e != nil {
				rows[i].err = e
				ready.Done()
				return
			}
			defer g.Close()
			id := strconv.Itoa(i + 1)
			var execute func() (string, error)
			if mode == "mock-post" {
				p, e := g.NewTab(ctx)
				if e != nil {
					rows[i].err = e
					ready.Done()
					return
				}
				defer p.Close()
				rows[i].err = p.RunCapacityActions(ctx, chromedp.Navigate("http://"+testPostHost+"/?job="+id), chromedp.WaitReady(chromedp.CSS("#draft")))
				execute = func() (string, error) { return runMockPost(ctx, live, p, f, id) }
			} else {
				p, tab, e := g.NewPublicPage(ctx, site)
				if e != nil {
					rows[i].err = e
					ready.Done()
					return
				}
				defer p.Close()
				initial, err := tab.Open(ctx, site.URL)
				rows[i].err = err
				execute = func() (string, error) {
					return agent.RunPublicBrowsing(ctx, live, "读取当前公开页面，向下滚动一屏，再简要总结实际看到的一个话题。", initial, func(c context.Context, name, arg string) (browser.PublicView, error) {
						switch name {
						case "inspect_public_page":
							return tab.Inspect(c)
						case "scroll_public_page":
							return tab.Scroll(c, arg == "down")
						default:
							return browser.PublicView{}, errors.New("capacity test only observes and scrolls")
						}
					})
				}
			}
			if rows[i].err == nil {
				opened.Add(1)
			}
			ready.Done()
			if rows[i].err != nil {
				return
			}
			<-goModel
			t0 := time.Now()
			_, rows[i].err = execute()
			rows[i].duration = time.Since(t0)
		})
	}
	ready.Wait()
	setup := time.Since(start)
	close(goModel)
	wg.Wait()
	elapsed := time.Since(start)
	ok, durations := 0, make([]time.Duration, 0, n)
	for i, row := range rows {
		if row.err != nil {
			t.Logf("job %d: %v", i+1, row.err)
			continue
		}
		ok++
		durations = append(durations, row.duration)
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	var p95 time.Duration
	if len(durations) > 0 {
		p95 = durations[(95*len(durations)+99)/100-1]
	}
	t.Logf("CAPACITY mode=%s jobs=%d opened=%d ok=%d calls=%d peak=%d model_failures=%d http_429=%d timeouts=%d mock_http_writes=%d setup_s=%.2f elapsed_s=%.2f p95_s=%.2f", mode, n, opened.Load(), ok, stats.calls.Load(), stats.peak.Load(), stats.failed.Load(), stats.throttled.Load(), stats.timeouts.Load(), f.writes, setup.Seconds(), elapsed.Seconds(), p95.Seconds())
	if ok != n || int(stats.peak.Load()) != n || stats.failed.Load() != 0 || (mode == "mock-post" && f.writes != n) {
		t.Fatalf("automation capacity tier %s %d did not pass", mode, n)
	}
}
