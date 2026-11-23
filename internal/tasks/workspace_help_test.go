package tasks

import (
	"encoding/json"
	"strings"
	"testing"

	"bothub/internal/browser"
	"github.com/cloudwego/eino/components/tool"
)

func TestWorkspaceHelpReportsSpecificReasonWithoutCredentials(t *testing.T) {
	for _, name := range []string{"request_browser_takeover", "request_browser_login"} {
		for _, reason := range []string{"captcha", "verification", "sms", "email", "otp", "qr", "device", "credentials", "confirmation", "other"} {
			t.Run(name+"/"+reason, func(t *testing.T) {
				a := newTestAssistant(t)
				a.s.browser = new(browser.Manager)
				a.r.opt.WorkspaceProfiles = new(browser.Profiles)
				a.interactive = true
				a.workspaceSession = new(browser.ProfileSession)
				a.workspaceObservation, a.workspaceGeneration = "current-page", a.r.gen
				a.r.t.Goal = "登录密码 synthetic-sensitive-pass"
				if verificationReason(reason) {
					a.verification.failed = true
					a.verification.attempts = verificationAttemptLimit
				}
				var request tool.InvokableTool
				for _, base := range a.tools(a.r.gen) {
					info, err := base.Info(t.Context())
					if err != nil {
						t.Fatal(err)
					}
					if info.Name == name {
						request = base.(tool.InvokableTool)
					}
				}
				if request == nil {
					t.Fatal("missing help tool")
				}
				for _, invalid := range []string{`{}`, `{"reason":"credentials"}`, `{"reason":"invalid","message":"我还需要核对当前步骤。"}`, `{"reason":"captcha","message":"synthetic-sensitive-pass"}`} {
					out, err := request.InvokableRun(t.Context(), invalid)
					if err != nil || !strings.Contains(out, `"error"`) || a.r.t.State != "running" || strings.Contains(out, "synthetic-sensitive-pass") {
						t.Fatal("invalid or credential-bearing reason accepted", out, err)
					}
				}
				message := "我核对了当前页面，还需要你协助这一步，标记：" + reason
				args, _ := json.Marshal(map[string]string{"reason": reason, "message": message})
				out, err := request.InvokableRun(t.Context(), string(args))
				if err != nil || !strings.Contains(out, `"reason":"`+reason+`"`) || a.r.t.State != "waiting_user" || a.r.t.Notice != message {
					t.Fatal(out, a.r.t.Notice, err)
				}
				if strings.Contains(out, "synthetic-sensitive-pass") || strings.Contains(a.r.t.Notice, "synthetic-sensitive-pass") {
					t.Fatal("help request echoed credentials")
				}
			})
		}
	}
}

func TestWorkspaceVerificationCannotHandoffBeforeTrying(t *testing.T) {
	a := newTestAssistant(t)
	a.workspaceSession = new(browser.ProfileSession)
	a.workspaceObservation, a.workspaceGeneration = "current", a.r.gen
	for _, reason := range []string{"captcha", "verification", "sms", "email", "otp", "qr", "device"} {
		if _, err := a.requestWorkspaceHelp(t.Context(), reason, "我需要你协助当前步骤。"); err == nil || !strings.Contains(err.Error(), "自动尝试") || a.r.t.State != "running" {
			t.Fatal("verification paused without assessment", reason, err)
		}
	}
	v := workspaceVerification{active: true, attempts: 1}
	for range verificationInputLimit {
		if got := v.blockedAction("pointer_browser_workspace"); got != "" {
			t.Fatal(got)
		}
		v.recordInput()
	}
	if got := v.blockedAction("pointer_browser_workspace"); got == "" {
		t.Fatal("unbounded verification inputs allowed")
	}
	for _, name := range []string{"evaluate_browser_workspace", "open_browser_workspace", "navigate_browser_history"} {
		if got := v.blockedAction(name); got == "" {
			t.Fatal("verification allowed script or navigation", name)
		}
	}
	for _, name := range []string{"try_browser_verification", "inspect_browser_workspace", "request_browser_takeover"} {
		if got := v.blockedAction(name); got != "" {
			t.Fatal("verification recovery tool was blocked", name)
		}
	}
	v.active, v.failed = false, true
	if v.blockedAction("click_browser_workspace") == "" {
		t.Fatal("input continued after verification failed")
	}
}

func TestExternalVerificationRequestsInformationWithoutMandatoryHandoff(t *testing.T) {
	for _, kind := range []string{"sms", "email", "otp", "qr", "device", "external"} {
		t.Run(kind, func(t *testing.T) {
			a := newTestAssistant(t)
			a.workspaceSession = new(browser.ProfileSession)
			a.workspaceObservation, a.workspaceGeneration = "current", a.r.gen
			a.verification.requiredInput = kind
			message := "我需要补充当前步骤的信息，收到后我会继续处理。标记：" + kind
			_, err := a.requestWorkspaceHelp(t.Context(), "verification", message)
			if err != nil || a.r.t.State != "waiting_user" || a.r.t.Notice != message || a.s.lease != nil {
				t.Fatal(a.r.t.Notice, err)
			}
		})
	}
}

func TestExternalCodeInputsUseTheVerificationBudget(t *testing.T) {
	v := workspaceVerification{requiredInput: "sms"}
	if v.attempts != 0 {
		t.Fatal("requesting information consumed an input attempt")
	}
	for range verificationInputLimit {
		if got := v.blockedAction("type_browser_workspace"); got != "" {
			t.Fatal(got)
		}
		v.recordInput()
	}
	if v.attempts != 1 || !v.active || v.blockedAction("type_browser_workspace") == "" {
		t.Fatal("supplied code inputs escaped the verification budget")
	}
}

func TestWorkspaceHelpRequiresCurrentPageObservation(t *testing.T) {
	a := newTestAssistant(t)
	a.workspaceSession = new(browser.ProfileSession)
	for _, observation := range []struct {
		id  string
		gen uint64
	}{{"", a.r.gen}, {"stale", a.r.gen + 1}} {
		a.workspaceObservation, a.workspaceGeneration = observation.id, observation.gen
		_, err := a.requestWorkspaceHelp(t.Context(), "captcha", "我需要你协助当前步骤。")
		if err == nil || !strings.Contains(err.Error(), "重新观察当前页面") || a.r.t.State != "running" {
			t.Fatal("help request used stale page evidence", err)
		}
	}
}
