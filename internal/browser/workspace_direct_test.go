package browser

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/accessibility"
	"github.com/chromedp/cdproto/cdp"
	"github.com/go-json-experiment/json/jsontext"
)

func TestDirectWorkspaceCanOpenLocalHTTP(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("requires Chromium")
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "bots", "b1"), 0700); err != nil {
		t.Fatal(err)
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/download" {
			w.Header().Set("Content-Disposition", `attachment; filename="fixture.txt"`)
			fmt.Fprint(w, "download fixture")
			return
		}
		fmt.Fprint(w, `<title>local fixture</title><p>local page</p><input id="entry" value="old"><input id="upload" type="file"><div style="height:1900px">long page</div>`)
	}))
	defer site.Close()
	manager := New(t.Context(), os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", time.Second)
	defer manager.Close()
	profiles, err := NewDirectWorkspaceProfiles(t.Context(), dir, os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", manager)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	session, err := profiles.OpenWorkspace(t.Context(), "b1", site.URL+"/page?q=1")
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	view, err := session.ObserveWorkspace(t.Context())
	if err != nil || !strings.Contains(view.Text, "local page") {
		t.Fatal(view, err)
	}
	clicked := false
	for _, element := range view.Elements {
		if element.Role == "input:text" {
			if err := session.ClickWorkspace(t.Context(), element.X, element.Y); err != nil {
				t.Fatal(err)
			}
			clicked = true
			break
		}
	}
	if !clicked {
		t.Fatal("editable field was not observed")
	}
	if err := session.KeyWorkspace(t.Context(), "Ctrl+A"); err != nil {
		t.Fatal(err)
	}
	if err := session.TypeWorkspace(t.Context(), "new"); err != nil {
		t.Fatal(err)
	}
	value, err := session.EvaluateWorkspace(t.Context(), `document.querySelector('#entry').value`)
	if err != nil || value != "new" {
		facts, _ := session.EvaluateWorkspace(t.Context(), `({visibility:document.visibilityState,focused:document.hasFocus(),active:document.activeElement.id,start:document.activeElement.selectionStart,end:document.activeElement.selectionEnd})`)
		t.Fatalf("keyboard shortcut failed: %v %v; focus=%v", value, err, facts)
	}
	file := filepath.Join(dir, "upload.txt")
	if err := os.WriteFile(file, []byte("upload fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := session.UploadWorkspace(t.Context(), "#upload", []string{file}); err != nil {
		t.Fatal(err)
	}
	value, err = session.EvaluateWorkspace(t.Context(), `document.querySelector('#upload').files[0].text()`)
	if err != nil || value != "upload fixture" {
		t.Fatalf("upload failed: %v %v", value, err)
	}
	if _, address, err := session.ScreenshotWorkspace(t.Context()); err != nil || address != site.URL+"/page" {
		t.Fatal(address, err)
	}
	data, address, width, height, err := session.ScreenshotFullWorkspace(t.Context())
	if err != nil || len(data) == 0 || address != site.URL+"/page" || width != 1440 || height < 1900 {
		t.Fatalf("full screenshot: %d bytes %s %dx%d %v", len(data), address, width, height, err)
	}
	if err := session.WorkspaceNavigate(t.Context(), site.URL+"/download"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		data, err := os.ReadFile(filepath.Join(session.Downloads, "fixture.txt"))
		if err == nil && string(data) == "download fixture" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("download not saved: %s %v", data, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, item := range session.CompletedDownloads() {
			if item.Completed {
				name, data, err := session.ReadCompletedDownload(item.ID)
				if err != nil || name != "fixture.txt" || string(data) != "download fixture" {
					t.Fatalf("tracked download: %s %q %v", name, data, err)
				}
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("Chromium did not report download completion")
}

func TestVerifyWorkspaceElementHandlesDuplicatesMovedAndOccluded(t *testing.T) {
	// Unit test AX JSON string decoding including \uXXXX escapes and quotes.
	controls := ExtractInteractiveAXControls([]*accessibility.Node{{
		NodeID:           "ax1",
		BackendDOMNodeID: cdp.BackendNodeID(42),
		Role:             &accessibility.Value{Value: jsontext.Value(`"button"`)},
		Name:             &accessibility.Value{Value: jsontext.Value(`"\u67e5\u770b \"A\""`)},
	}}, 10)
	if len(controls) != 1 || controls[0].Name != `查看 "A"` {
		t.Fatalf("AX name decode failed: %+v", controls)
	}

	if os.Getenv("BOTORA_E2E") != "1" {
		return
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "bots", "b1"), 0700); err != nil {
		t.Fatal(err)
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<!doctype html><html><head><title>Duplicates</title></head><body>
			<button id="b1" onclick="document.getElementById('out').textContent='first'">查看</button>
			<div style="margin-top:40px"><button id="b2" onclick="document.getElementById('out').textContent='second'">查看</button></div>
			<button id="mover" onclick="this.style.marginLeft='120px'">移动</button>
			<button id="covered" onclick="document.getElementById('out').textContent='covered'">被遮挡</button>
			<div id="overlay" style="display:none;position:fixed;inset:0;background:rgba(0,0,0,0.5);z-index:999"></div>
			<div id="out">none</div>
		</body></html>`)
	}))
	defer site.Close()
	manager := New(t.Context(), os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", time.Second)
	defer manager.Close()
	profiles, err := NewDirectWorkspaceProfiles(t.Context(), dir, os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", manager)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	session, err := profiles.OpenWorkspace(t.Context(), "b1", site.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	view, err := session.ObserveWorkspace(t.Context())
	if err != nil || len(view.Elements) < 4 {
		t.Fatalf("unexpected elements: %+v %v", view, err)
	}
	var firstLook, secondLook, mover, covered WorkspaceElement
	for _, el := range view.Elements {
		switch el.Label {
		case "查看":
			if firstLook.ID == "" {
				firstLook = el
			} else {
				secondLook = el
			}
		case "移动":
			mover = el
		case "被遮挡":
			covered = el
		}
	}
	if firstLook.ID == "" || secondLook.ID == "" || firstLook.ID == secondLook.ID {
		t.Fatalf("duplicate labels did not preserve distinct IDs: %+v %+v", firstLook, secondLook)
	}
	// Verify and click the second duplicate "查看" button.
	x, y, ok, err := session.VerifyWorkspaceElement(t.Context(), view.URL, secondLook)
	if err != nil || !ok {
		t.Fatalf("second duplicate element failed verification: ok=%v err=%v", ok, err)
	}
	if err := session.ClickWorkspace(t.Context(), x, y); err != nil {
		t.Fatal(err)
	}
	if got, err := session.EvaluateWorkspace(t.Context(), `document.getElementById('out').textContent`); err != nil || got != "second" {
		t.Fatalf("clicked wrong duplicate button: got=%v err=%v", got, err)
	}
	// Verify and click the first duplicate "查看" button.
	x, y, ok, err = session.VerifyWorkspaceElement(t.Context(), view.URL, firstLook)
	if err != nil || !ok {
		t.Fatalf("first duplicate element failed verification: ok=%v err=%v", ok, err)
	}
	if err := session.ClickWorkspace(t.Context(), x, y); err != nil {
		t.Fatal(err)
	}
	if got, err := session.EvaluateWorkspace(t.Context(), `document.getElementById('out').textContent`); err != nil || got != "first" {
		t.Fatalf("clicked wrong first button: got=%v err=%v", got, err)
	}
	// Move #mover > 4px -> VerifyWorkspaceElement must reject stale observation.
	if _, err := session.EvaluateWorkspace(t.Context(), `document.getElementById('mover').click()`); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, err := session.VerifyWorkspaceElement(t.Context(), view.URL, mover); err != nil || ok {
		t.Fatalf("moved element was not rejected: ok=%v err=%v", ok, err)
	}
	// Cover #covered with fixed overlay -> VerifyWorkspaceElement must reject occluded control.
	if _, err := session.EvaluateWorkspace(t.Context(), `document.getElementById('overlay').style.display='block'`); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, err := session.VerifyWorkspaceElement(t.Context(), view.URL, covered); err != nil || ok {
		t.Fatalf("occluded element was not rejected: ok=%v err=%v", ok, err)
	}
}
