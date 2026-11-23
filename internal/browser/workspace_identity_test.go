package browser

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// These fixtures inspect real HTTP requests, before WorkspaceTabs ever attaches
// the popup, and requests made by actual browser worker contexts.
func TestWorkspaceIdentityAcrossPopupAndWorkers(t *testing.T) {
	if os.Getenv("BOTHUB_E2E") != "1" {
		t.Skip("requires Chromium")
	}
	var mu sync.Mutex
	headers := make(map[string]http.Header)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		headers[r.URL.Path] = r.Header.Clone()
		mu.Unlock()
		w.Header().Set("Accept-CH", "Sec-CH-UA-Full-Version-List, Sec-CH-UA-Platform-Version, Sec-CH-UA-Arch, Sec-CH-UA-Bitness")
		switch r.URL.Path {
		case "/worker.js":
			w.Header().Set("Content-Type", "application/javascript")
			fmt.Fprint(w, `onmessage=async()=>{await fetch('/worker-report');postMessage(await navigator.userAgentData.getHighEntropyValues(['fullVersionList','platformVersion','architecture','bitness']))}`)
		case "/shared-worker.js":
			w.Header().Set("Content-Type", "application/javascript")
			fmt.Fprint(w, `onconnect=async(e)=>{await fetch('/shared-report');e.ports[0].postMessage(await navigator.userAgentData.getHighEntropyValues(['fullVersionList','platformVersion','architecture','bitness']))}`)
		case "/sw.js":
			w.Header().Set("Content-Type", "application/javascript")
			fmt.Fprint(w, `oninstall=()=>skipWaiting();onactivate=e=>e.waitUntil(clients.claim());onmessage=async(e)=>{await fetch('/service-report');e.ports[0].postMessage(await navigator.userAgentData.getHighEntropyValues(['fullVersionList','platformVersion','architecture','bitness']))}`)
		case "/frame":
			fmt.Fprint(w, `<script>(async()=>{await fetch('/frame-report');parent.postMessage(await navigator.userAgentData.getHighEntropyValues(['fullVersionList','platformVersion','architecture','bitness']),'*')})()</script>`)
		default:
			fmt.Fprint(w, `<title>Compatibility</title><button onclick="window.open('/popup','_blank')">Popup</button>`)
		}
	}))
	defer site.Close()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "bots", "b1"), 0700); err != nil {
		t.Fatal(err)
	}
	m := New(t.Context(), os.Getenv("BOTHUB_BROWSER_EXECUTABLE"), "unused", time.Second)
	defer m.Close()
	profiles, err := NewDirectWorkspaceProfiles(t.Context(), dir, os.Getenv("BOTHUB_BROWSER_EXECUTABLE"), "unused", m)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	session, err := profiles.OpenWorkspace(t.Context(), "b1", site.URL+"/main")
	if err != nil {
		t.Fatal(err)
	}
	defer session.Finish()
	identity := profiles.identity
	if session.native {
		native, err := session.EvaluateWorkspace(t.Context(), `(async()=>({userAgent:navigator.userAgent,platform:navigator.platform,metadata:await navigator.userAgentData.getHighEntropyValues(['architecture','bitness','model','platformVersion','fullVersionList','wow64','formFactors'])}))()`)
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(native)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &identity); err != nil {
			t.Fatal(err)
		}
	}
	if identity == nil || identity.Metadata == nil || len(identity.Metadata.Brands) == 0 || len(identity.Metadata.FullVersionList) == 0 {
		t.Fatal("missing native browser metadata")
	}
	actual, err := session.EvaluateWorkspace(t.Context(), `({ua:navigator.userAgent,platform:navigator.platform,webdriver:navigator.webdriver,language:navigator.language,languages:navigator.languages,timezone:Intl.DateTimeFormat().resolvedOptions().timeZone,screen:{width:screen.width,height:screen.height,outerWidth,outerHeight,innerWidth,innerHeight}})`)
	if err != nil {
		t.Fatal(err)
	}
	observed := actual.(map[string]any)
	if observed["ua"] != identity.UserAgent || observed["platform"] != identity.Platform || observed["webdriver"] != !session.native {
		t.Fatalf("inconsistent browser: %+v", observed)
	}
	screen := observed["screen"].(map[string]any)
	if screen["width"].(float64) < screen["innerWidth"].(float64) || screen["height"].(float64) < screen["innerHeight"].(float64) || screen["outerWidth"].(float64) < screen["innerWidth"].(float64) {
		t.Fatalf("viewport exceeds native window or screen: %+v", screen)
	}
	if err := session.WorkspaceNavigate(t.Context(), site.URL+"/second"); err != nil {
		t.Fatal(err)
	}
	view, err := session.ObserveWorkspace(t.Context())
	if err != nil || len(view.Elements) != 1 {
		t.Fatal(view, err)
	}
	if err := session.ClickWorkspace(t.Context(), view.Elements[0].X, view.Elements[0].Y); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		_, opened := headers["/popup"]
		mu.Unlock()
		if opened {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("popup never navigated")
		}
		time.Sleep(20 * time.Millisecond)
	}
	result, err := session.EvaluateWorkspace(t.Context(), `(async()=>{
	 const native=await navigator.userAgentData.getHighEntropyValues(['fullVersionList','platformVersion','architecture','bitness']);
	 const worker=new Worker('/worker.js'); const one=new Promise((resolve,reject)=>{worker.onmessage=e=>resolve(e.data);worker.onerror=reject});worker.postMessage('start');
	 const shared=new SharedWorker('/shared-worker.js'); const two=new Promise((resolve,reject)=>{shared.port.onmessage=e=>resolve(e.data);shared.onerror=reject});shared.port.start();
	 const registration=await navigator.serviceWorker.register('/sw.js');await navigator.serviceWorker.ready;
	 const channel=new MessageChannel();const three=new Promise(resolve=>channel.port1.onmessage=e=>resolve(e.data));registration.active.postMessage('start',[channel.port2]);
	 const data=await Promise.race([Promise.all([one,two,three]),new Promise((_,reject)=>setTimeout(()=>reject(Error('worker startup timed out')),5000))]);
	 worker.terminate();shared.port.close();await registration.unregister();return {native,data};
	})()`)
	if err != nil {
		t.Fatal("browser worker compatibility failed", err)
	}
	workers := result.(map[string]any)
	for _, worker := range workers["data"].([]any) {
		if !reflect.DeepEqual(worker, workers["native"]) {
			t.Fatalf("worker/client hints differ: %+v", workers)
		}
	}
	frameURL := strings.Replace(site.URL, "127.0.0.1", "localhost", 1) + "/frame"
	frame, err := session.EvaluateWorkspace(t.Context(), `new Promise((resolve,reject)=>{
	 const f=document.createElement('iframe');const listener=e=>{if(e.source===f.contentWindow){removeEventListener('message',listener);resolve(e.data)}};
	 addEventListener('message',listener);f.src=`+strconv.Quote(frameURL)+`;document.body.append(f);setTimeout(()=>reject(Error('frame startup timed out')),5000)
	})`)
	if err != nil || !reflect.DeepEqual(frame, workers["native"]) {
		t.Fatalf("cross-site iframe metadata differ: %v %v", frame, err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, path := range []string{"/main", "/second", "/popup", "/frame", "/frame-report", "/worker-report", "/shared-report", "/service-report"} {
		h := headers[path]
		worker := path == "/worker-report" || path == "/shared-report" || path == "/service-report"
		if h.Get("User-Agent") != identity.UserAgent || (!worker && (h.Get("Sec-CH-UA") == "" || h.Get("Sec-CH-UA-Platform") != strconv.Quote(identity.Metadata.Platform))) {
			t.Fatalf("browser headers inconsistent at %s: UA=%q hints=%q platform=%q", path, h.Get("User-Agent"), h.Get("Sec-CH-UA"), h.Get("Sec-CH-UA-Platform"))
		}
		if !strings.HasPrefix(h.Get("Accept-Language"), observed["language"].(string)) {
			t.Fatalf("language differs from browser at %s: %s / %v", path, h.Get("Accept-Language"), observed["language"])
		}
		// Native Chrome omits client-hint headers on worker fetches and only
		// sends high-entropy hints after Accept-CH and permissions-policy
		// delegation. This third-party iframe deliberately has no delegation.
		if !worker && path != "/main" && path != "/frame" && path != "/frame-report" {
			for _, brand := range identity.Metadata.FullVersionList {
				if !strings.Contains(h.Get("Sec-CH-UA-Full-Version-List"), strconv.Quote(brand.Version)) {
					t.Fatalf("missing actual full version at %s: %q", path, h.Get("Sec-CH-UA-Full-Version-List"))
				}
			}
		}
	}
	t.Logf("verified %s native identity, initial popup headers, cross-site iframe, three worker types, language, window and screen", identity.UserAgent)
}
