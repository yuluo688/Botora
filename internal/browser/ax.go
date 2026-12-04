package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/chromedp/cdproto/accessibility"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/chromedp"
)

// AXControl represents a compact semantic interactive node extracted from CDP Accessibility.getFullAXTree.
type AXControl struct {
	AXNodeID      string            `json:"ax_node_id"`
	BackendNodeID cdp.BackendNodeID `json:"backend_node_id,omitempty"`
	FrameID       string            `json:"frame_id,omitempty"`
	Role          string            `json:"role"`
	Name          string            `json:"name"`
	Disabled      bool              `json:"disabled,omitempty"`
	Focusable     bool              `json:"focusable,omitempty"`
}

var interactiveAXRoles = map[string]bool{
	"button":           true,
	"link":             true,
	"textbox":          true,
	"searchbox":        true,
	"combobox":         true,
	"checkbox":         true,
	"radio":            true,
	"switch":           true,
	"tab":              true,
	"menuitem":         true,
	"menuitemcheckbox": true,
	"menuitemradio":    true,
	"option":           true,
	"slider":           true,
	"spinbutton":       true,
	"treeitem":         true,
}

// ExtractInteractiveAXControls filters a raw CDP AXNode slice down to visible, enabled interactive controls
// without copying sensitive form input values into model prompts.
func ExtractInteractiveAXControls(nodes []*accessibility.Node, limit int) []AXControl {
	if limit <= 0 {
		limit = 100
	}
	out := make([]AXControl, 0, min(limit, len(nodes)))
	for _, n := range nodes {
		if n == nil || n.Ignored || n.BackendDOMNodeID == 0 || n.Role == nil {
			continue
		}
		var role string
		if err := json.Unmarshal(n.Role.Value, &role); err != nil {
			roleStr, _ := n.Role.Value.MarshalJSON()
			role = strings.Trim(string(roleStr), `"`)
		}
		role = strings.ToLower(strings.TrimSpace(role))
		if !interactiveAXRoles[role] {
			continue
		}
		disabled, hidden := false, false
		focusable := false
		for _, prop := range n.Properties {
			if prop == nil || prop.Value == nil {
				continue
			}
			switch prop.Name {
			case accessibility.PropertyNameDisabled:
				if string(prop.Value.Value) == "true" {
					disabled = true
				}
			case accessibility.PropertyNameHidden:
				if string(prop.Value.Value) == "true" {
					hidden = true
				}
			case accessibility.PropertyNameFocusable:
				if string(prop.Value.Value) == "true" {
					focusable = true
				}
			}
		}
		if disabled || hidden {
			continue
		}
		var name string
		if n.Name != nil && len(n.Name.Value) > 0 {
			if err := json.Unmarshal(n.Name.Value, &name); err != nil {
				name = strings.Trim(string(n.Name.Value), `"`)
				name = strings.ReplaceAll(name, `\"`, `"`)
			}
		}
		name = strings.TrimSpace(name)
		if len([]rune(name)) > 120 {
			name = string([]rune(name)[:120])
		}
		if name == "" && role != "textbox" && role != "searchbox" && role != "combobox" {
			continue
		}
		out = append(out, AXControl{
			AXNodeID:      string(n.NodeID),
			BackendNodeID: n.BackendDOMNodeID,
			FrameID:       string(n.FrameID),
			Role:          role,
			Name:          name,
			Disabled:      disabled,
			Focusable:     focusable,
		})
		if len(out) >= limit {
			break
		}
	}
	return out
}

// ObserveAXControls retrieves semantic interactive nodes from CDP Accessibility.getFullAXTree
// and formats a compact indented snapshot usable alongside DOM elements.
func (p *Page) ObserveAXControls(ctx context.Context, limit int) ([]AXControl, string, error) {
	if p == nil {
		return nil, "", nil
	}
	res, err := pageRun(ctx, p, 3*time.Second, func(c context.Context, _ *chromedp.Target) ([]*accessibility.Node, error) {
		tree, err := chromedp.Call(c, accessibility.GetFullAXTree, accessibility.GetFullAXTreeParams{})
		if err != nil {
			return nil, err
		}
		return tree.Nodes, nil
	})
	if err != nil {
		return nil, "", err
	}
	controls := ExtractInteractiveAXControls(res, limit)
	var b strings.Builder
	for i, ctrl := range controls {
		fmt.Fprintf(&b, "[ax:%d node=%d] %s %q\n", i+1, ctrl.BackendNodeID, ctrl.Role, ctrl.Name)
	}
	return controls, strings.TrimSpace(b.String()), nil
}

// ResolveBackendNodeCenter scrolls backendID into view if needed and resolves live viewport box coordinates.
func (p *Page) ResolveBackendNodeCenter(ctx context.Context, backendID cdp.BackendNodeID) (float64, float64, error) {
	if p == nil || backendID == 0 {
		return 0, 0, fmt.Errorf("无效的节点句柄")
	}
	type pt struct{ x, y float64 }
	got, err := pageRun(ctx, p, 3*time.Second, func(c context.Context, _ *chromedp.Target) (pt, error) {
		_, _ = chromedp.Call(c, dom.ScrollIntoViewIfNeeded, dom.ScrollIntoViewIfNeededParams{
			BackendNodeID: backendID,
		})
		res, err := chromedp.Call(c, dom.GetBoxModel, dom.GetBoxModelParams{
			BackendNodeID: backendID,
		})
		if err != nil || res.Model == nil || len(res.Model.Border) < 8 {
			return pt{}, fmt.Errorf("无法解析元素位置: %v", err)
		}
		q := res.Model.Border
		cx := (q[0] + q[2] + q[4] + q[6]) / 4.0
		cy := (q[1] + q[3] + q[5] + q[7]) / 4.0
		return pt{x: cx, y: cy}, nil
	})
	return got.x, got.y, err
}

// appendLowMemBrowserFlags configures conservative Chromium memory caps on <=4 GiB
// (including 2C2G) hosts without disabling Chromium OS sandboxing or throttling high-RAM machines.
func appendLowMemBrowserFlags(opts []chromedp.ExecAllocatorOption, hostMemoryBytes uint64) []chromedp.ExecAllocatorOption {
	if hostMemoryBytes > 4<<30 {
		return opts
	}
	opts = append(opts,
		chromedp.Flag("disable-gpu-shader-disk-cache", true),
		chromedp.Flag("renderer-process-limit", "2"),
		chromedp.Flag("js-flags", "--max-old-space-size=256"),
	)
	if runtime.GOOS == "linux" {
		opts = append(opts, chromedp.Flag("disable-dev-shm-usage", true))
	}
	return opts
}
