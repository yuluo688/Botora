package e2e_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"botora/internal/i18n"
	cdpbrowser "github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

func init() {
	i18n.SetDefaultLocale(i18n.ZhCN)
}

func newZhCNPanel(t *testing.T, alloc context.Context, opts ...chromedp.ContextOption) (context.Context, context.CancelFunc) {
	t.Helper()
	panel, cancel := chromedp.NewContext(alloc, opts...)
	// Pin the frontend UI locale to Simplified Chinese before any page script
	// executes so E2E Chinese UI assertions stay deterministic on English OS runners.
	if err := chromedp.Do(panel, cdpDo(page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{
		Source: `try{if(location.origin&&location.origin!=='null')localStorage.setItem('botora.locale','zh-CN')}catch{}`,
	})); err != nil {
		cancel()
		t.Fatal(err)
	}
	return panel, cancel
}

func cdpDo[P, R any](cmd cdp.Command[P, R], params P) chromedp.Action[chromedp.Void] {
	return chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
		_, err := cdp.Call(ctx, t, cmd, params)
		return err
	})
}

func pollJS(expr string, opts ...chromedp.PollOption) chromedp.Action[chromedp.Void] {
	return chromedp.Poll[chromedp.Void](expr, opts...)
}

func evalVoid(expr string, opts ...chromedp.EvaluateOption) chromedp.Action[chromedp.Void] {
	return chromedp.Evaluate[chromedp.Void](expr, opts...)
}

func setDeviceMetrics(width, height int64, mobile bool) chromedp.Action[chromedp.Void] {
	return cdpDo(emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{
		Width:             width,
		Height:            height,
		DeviceScaleFactor: 1,
		Mobile:            mobile,
	})
}

func allowDownloads(dir string) chromedp.Action[chromedp.Void] {
	return chromedp.Func(func(ctx context.Context, _ *chromedp.Target) error {
		_, err := cdp.Call(ctx, chromedp.FromContext(ctx).Browser, cdpbrowser.SetDownloadBehavior, cdpbrowser.SetDownloadBehaviorParams{
			Behavior:     cdpbrowser.SetDownloadBehaviorBehaviorAllow,
			DownloadPath: dir,
		})
		return err
	})
}

func handleJSDialog(accept bool) chromedp.Action[chromedp.Void] {
	return cdpDo(page.HandleJavaScriptDialog, page.HandleJavaScriptDialogParams{Accept: accept})
}

func clickCanvas(selector string, width, height int, x, y float64) chromedp.Action[chromedp.Void] {
	return chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
		script := fmt.Sprintf(`(() => { const el = document.querySelector(%q); el.scrollIntoView({block:'center'}); const r = el.getBoundingClientRect(); return [r.left+r.width*%f/%d, r.top+r.height*%f/%d] })()`, selector, x, width, y, height)
		pt, err := chromedp.Evaluate[[2]float64](script)(ctx, t)
		if err != nil {
			return err
		}
		_, err = chromedp.MouseClickXY(pt[0], pt[1])(ctx, t)
		return err
	})
}

func writeAssistantOutput(w http.ResponseWriter, item map[string]any) {
	_ = json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": []any{item}})
}
