package browser

import (
	"context"
	"fmt"
	"time"
)

// WaitDOMAndNetworkQuiet waits cleanly up to maxWait for document readiness, double animation-frame layout,
// and short DOM mutation quiescence while tolerating persistent background sockets/OOPIF detaches.
func (p *Page) WaitDOMAndNetworkQuiet(ctx context.Context, maxWait time.Duration) error {
	if p == nil {
		return nil
	}
	if maxWait <= 0 {
		maxWait = 800 * time.Millisecond
	}
	if maxWait > 2500*time.Millisecond {
		maxWait = 2500 * time.Millisecond
	}
	deadlineMs := int(maxWait.Milliseconds())
	script := fmt.Sprintf(`((maxMs) => new Promise((resolve) => {
		const deadline = Date.now() + Math.max(80, maxMs || 800);
		let settled = false;
		const finish = () => { if (!settled) { settled = true; resolve(true); } };
		const timer = setTimeout(finish, Math.max(80, deadline - Date.now()));
		let quietTimer = null;
		let observer = null;
		const kickQuiet = () => {
			if (quietTimer) clearTimeout(quietTimer);
			quietTimer = setTimeout(() => {
				if (observer) observer.disconnect();
				clearTimeout(timer);
				requestAnimationFrame(() => requestAnimationFrame(finish));
			}, 120);
		};
		if (typeof MutationObserver === 'function' && document.documentElement) {
			observer = new MutationObserver(kickQuiet);
			observer.observe(document.documentElement, { childList: true, subtree: true, attributes: true });
		}
		if (document.readyState === 'complete') {
			kickQuiet();
		} else {
			window.addEventListener('load', kickQuiet, { once: true });
			kickQuiet();
		}
	}))(%d)`, deadlineMs)
	_, err := pageRun(ctx, p, maxWait+500*time.Millisecond, evaluateIsolated[bool]("botora-settle", nil, script))
	return err
}
