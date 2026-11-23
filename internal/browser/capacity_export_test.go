package browser

import (
	"context"
	"time"

	"github.com/chromedp/chromedp"
)

// RunCapacityActions is only available to tests, not to the service or to model tools.
func (p *Page) RunCapacityActions(ctx context.Context, actions ...chromedp.Action) error {
	return p.run(ctx, 8*time.Second, actions...)
}
