package hooks

import (
	"context"
	"errors"
	"testing"
)

func TestOrderedStagesSecurityBeforeExtension(t *testing.T) {
	reg := NewRegistry()
	var order []string

	unregExt := reg.RegisterTool("ext", StageExtension, false, ToolFuncs{
		Before: func(_ context.Context, in *ToolBeforeInput) (Decision, error) {
			order = append(order, "ext:"+in.ToolName)
			return Allow(), nil
		},
	})
	defer unregExt()

	unregSec := reg.RegisterTool("sec", StageSecurity, true, ToolFuncs{
		Before: func(_ context.Context, in *ToolBeforeInput) (Decision, error) {
			order = append(order, "sec:"+in.ToolName)
			if in.ToolName == "host_exec" && in.TrustLevel == "untrusted" {
				return Deny("不可信来源禁止执行主机命令"), nil
			}
			return Allow(), nil
		},
	})
	defer unregSec()

	dec, err := reg.RunBeforeTool(t.Context(), &ToolBeforeInput{
		ToolName:   "host_exec",
		TrustLevel: "untrusted",
	})
	if err != nil {
		t.Fatal(err)
	}
	if dec.Action != ActionDeny {
		t.Fatalf("got %s, want deny", dec.Action)
	}
	// StageSecurity runs first and short-circuits before StageExtension.
	if len(order) != 1 || order[0] != "sec:host_exec" {
		t.Fatalf("unexpected hook order: %v", order)
	}
}

func TestFailOpenObserverAndArgsOverride(t *testing.T) {
	reg := NewRegistry()
	reg.RegisterTool("rewriter", StagePolicy, true, ToolFuncs{
		Before: func(_ context.Context, _ *ToolBeforeInput) (Decision, error) {
			return Decision{Action: ActionAllow, ArgsOverride: map[string]any{"limit": 20}}, nil
		},
	})
	reg.RegisterTool("buggy-observer", StageObserver, false, ToolFuncs{
		Before: func(_ context.Context, _ *ToolBeforeInput) (Decision, error) {
			return Allow(), errors.New("observer failure")
		},
		After: func(_ context.Context, in *ToolAfterInput) (string, error) {
			panic("observer crash")
		},
	})
	reg.RegisterTool("redactor", StagePolicy, true, ToolFuncs{
		After: func(_ context.Context, in *ToolAfterInput) (string, error) {
			return "[redacted] " + in.Result, nil
		},
	})

	in := &ToolBeforeInput{ToolName: "search", Args: map[string]any{"limit": 999}}
	dec, err := reg.RunBeforeTool(t.Context(), in)
	if err != nil || dec.Action != ActionAllow {
		t.Fatalf("unexpected before outcome: %+v %v", dec, err)
	}
	if in.Args["limit"] != float64(20) {
		t.Fatalf("args override lost: %+v", in.Args)
	}
	out, err := reg.RunAfterTool(t.Context(), &ToolAfterInput{ToolName: "search", Result: "ok"})
	if err != nil || out != "[redacted] ok" {
		t.Fatalf("unexpected after output: %q %v", out, err)
	}
}
