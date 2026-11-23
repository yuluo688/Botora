package browser

import (
	"context"
	"time"

	"github.com/chromedp/chromedp"
)

// RunCapacityActions is only available to tests, not to the service or to model tools.
func (p *Page) RunCapacityActions(ctx context.Context, actions ...chromedp.Action[chromedp.Void]) error {
	return p.run(ctx, 8*time.Second, actions...)
}

// RunCapacity is only available to tests, not to the service or to model tools.
func RunCapacity[T any](ctx context.Context, p *Page, action chromedp.Action[T]) (T, error) {
	return pageRun(ctx, p, 8*time.Second, action)
}
