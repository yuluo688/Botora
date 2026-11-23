package e2e_test

import (
	"context"
	"fmt"

	cdpbrowser "github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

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

func setHTTPOnlyCookie(name, value, rawURL string) chromedp.Action[chromedp.Void] {
	return cdpDo(network.SetCookie, network.SetCookieParams{
		Name:     name,
		Value:    value,
		URL:      rawURL,
		HTTPOnly: new(true),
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
