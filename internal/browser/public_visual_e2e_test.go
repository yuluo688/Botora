package browser

import (
	"bytes"
	"context"
	"image/jpeg"
	"os"
	"testing"
	"time"

	"bothub/internal/sites"
	"github.com/chromedp/chromedp"
)

func TestPublicDesktopCaptureLive(t *testing.T) {
	address := os.Getenv("BOTHUB_VISUAL_E2E_URL")
	if address == "" {
		t.Skip("set BOTHUB_VISUAL_E2E_URL to an approved public HTTPS page with first-party styles and raster images")
	}
	site, ok := sites.PublicWeb(address)
	if !ok {
		t.Fatal("invalid public HTTPS target")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	m := New(ctx, os.Getenv("BOTHUB_BROWSER_EXECUTABLE"), "", time.Second)
	defer m.Close()
	g, err := m.NewWebGroup(ctx, site)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	p, v, err := g.NewPublicPage(ctx, site)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	view, err := v.Open(ctx, site.URL)
	if err != nil {
		t.Fatal(err)
	}
	shot, err := v.Screenshot(ctx, view.URL)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(shot))
	if err != nil || cfg.Width != PublicWidth || cfg.Height != PublicHeight {
		t.Fatal("unexpected public viewport JPEG", cfg, err)
	}
	var layout struct{ Styles, Images, SiblingImages int }
	if err := p.run(ctx, 2*time.Second, chromedp.Evaluate(`(() => ({
		styles: Array.from(document.styleSheets).filter(s=>s.href?.startsWith('https://')).length,
		images: Array.from(document.images).filter(i=>i.complete && i.naturalWidth > 0 && i.currentSrc.startsWith('https://')).length,
		siblingImages: Array.from(document.images).filter(i=>i.complete && i.naturalWidth > 0 && i.currentSrc.startsWith('https://') && new URL(i.currentSrc).host !== location.host).length
	}))()`, &layout)); err != nil {
		t.Fatal(err)
	}
	t.Logf("%s: %d×%d JPEG (%d bytes), %d remote stylesheets, %d loaded images (%d from first-party sibling hosts)", view.URL, cfg.Width, cfg.Height, len(shot), layout.Styles, layout.Images, layout.SiblingImages)
	if layout.Styles < 1 || layout.Images < 1 {
		t.Fatal("the page did not render any external styles or images")
	}
	if dest := os.Getenv("BOTHUB_VISUAL_E2E_JPEG"); dest != "" {
		if err := os.WriteFile(dest, shot, 0600); err != nil {
			t.Fatal(err)
		}
	}
}
