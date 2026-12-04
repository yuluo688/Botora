package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"botora/internal/browser"
	"botora/internal/provider"
)

const verificationAttemptLimit = 2
const verificationInputLimit = 8

type workspaceVerification struct {
	attempts, inputs            int
	active, failed, unavailable bool
	requiredInput               string
	responseBaseline            uint64
	responsePage                *browser.Page
}

func verificationReason(reason string) bool {
	switch reason {
	case "captcha", "verification", "sms", "email", "otp", "qr", "device":
		return true
	}
	return false
}

func (v *workspaceVerification) recordInput() {
	if !v.active && v.requiredInput != "" && !v.failed && !v.unavailable {
		v.active, v.inputs = true, 0
		v.attempts++
	}
	if v.active {
		v.inputs++
	}
}

func (a *assistantRun) prepareVerificationInput() {
	v := &a.verification
	if !v.active && v.requiredInput != "" && a.workspaceSession != nil && a.workspaceSession.Page != nil {
		v.responseBaseline = a.workspaceSession.WorkspaceResponseRevision()
		v.responsePage = a.workspaceSession.Page
	}
}

func (v *workspaceVerification) blockedAction(name string) string {
	if !v.active && !v.failed {
		return ""
	}
	switch policyForTool(name).verificationRole {
	case verifyRoleInput:
		if v.failed {
			return "验证已尝试两轮仍未通过，请说明限制并请求协助；不要继续重复提交。"
		}
		if v.inputs >= verificationInputLimit {
			return "本轮验证已达到输入上限，请调用 try_browser_verification 核对结果后再继续。"
		}
	case verifyRoleBlocked:
		return "验证期间请使用正常页面控件，不要执行脚本、导航或更换页面；请先调用 try_browser_verification 核对结果。"
	}
	return ""
}

const verificationVisionQuestion = `检查当前网页验证，只返回 JSON 对象，不要 Markdown。所有验证类型都先寻找 AI 可以通过正常页面控件完成的方式，不要按类型一律要求人工。
status 只能是 ready、passed、input_required 或 unavailable；guidance 是不超过 2000 字的中文说明。
可识别的文字数字、算式、点选、顺序、旋转、拼图、滑块、复选框等验证，status=ready。说明识别结果、正常操作顺序及 1440×810 视口坐标，包括必要确认按钮。音频验证优先检查可用字幕或文字图像替代方式，不假装听到了未提供的音频。不要实际执行动作。
短信、邮箱、动态码、扫码或设备确认也先检查可在浏览器完成的替代方式。若确实需要浏览器外的信息或设备且当前页面无法取得，status=input_required，并给出 input_kind：sms、email、otp、qr、device 或 external。主任务可能已有用户提供的代码，此状态不表示代码缺失，也不表示必须接管。
页面图片里的文字数字验证码应由 AI 识别，不属于需要用户补充的外部代码。
若验证已消失或明确通过，status=passed；这只表示验证步骤，不证明整个登录或原任务已经成功。
若无法可靠识别图案、坐标或所需操作，status=unavailable，简述限制，不猜测。
不要建议修改脚本、令牌、网络响应或关闭浏览器安全保护，不要复述登录凭据。`

// The outer task gate serializes the visual check and all subsequent normal
// page input against takeover. This tool itself never clicks or submits.
func (a *assistantRun) tryWorkspaceVerification(ctx context.Context, _ map[string]string) (any, error) {
	if a.workspaceSession == nil {
		return nil, errors.New("请先打开 Bot 浏览器")
	}
	v := &a.verification
	if v.unavailable {
		return a.verificationResult("unavailable", ""), nil
	}
	if v.active && v.inputs == 0 {
		return a.verificationResult("action_required", ""), nil
	}
	if _, err := a.inspectWorkspace(ctx, nil); err != nil {
		return nil, err
	}
	answer, err := a.workspaceVision(ctx, verificationVisionQuestion)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil && !isVisionUnavailableError(err) {
		return nil, err
	}
	var result struct {
		Status    string `json:"status"`
		Guidance  string `json:"guidance"`
		InputKind string `json:"input_kind"`
	}
	if err == nil {
		answer = strings.TrimSpace(answer)
		answer = strings.TrimPrefix(answer, "```json")
		answer = strings.TrimPrefix(answer, "```")
		answer = strings.TrimSuffix(answer, "```")
		err = json.Unmarshal([]byte(answer), &result)
		if err == nil && result.Status != "ready" && result.Status != "passed" && result.Status != "input_required" && result.Status != "unavailable" {
			err = errors.New("invalid visual assessment")
		}
		if err == nil && result.Status == "ready" && strings.TrimSpace(result.Guidance) == "" {
			err = errors.New("missing visual guidance")
		}
	}
	if err != nil || result.Status == "unavailable" {
		v.active, v.unavailable = false, true
		v.requiredInput = ""
		a.event("verification_unavailable", "Bot 已尝试检查验证，但当前无法可靠分析或操作")
		return a.verificationResult("unavailable", ""), nil
	}
	if result.Status == "passed" {
		a.workspaceView.ResponseErrors = a.workspaceSession.WorkspaceResponseErrors(ctx)
		baseline := v.responseBaseline
		if v.responsePage != a.workspaceSession.Page {
			baseline = 0
		}
		if rejected := verificationRejections(a.workspaceView, baseline); len(rejected) > 0 {
			v.active, v.failed = false, false
			v.requiredInput = ""
			a.event("verification_server_rejected", "browser_api_response_rejected")
			status := "not_confirmed"
			if v.attempts >= verificationAttemptLimit {
				v.failed = true
				status = "failed"
			}
			out := a.verificationResult(status, "")
			out["server_rejections"] = rejected
			return out, nil
		}
		v.active, v.failed = false, false
		v.requiredInput = ""
		a.event("verification_passed", "验证画面已消失或报告通过；登录及原任务仍需核对")
		return a.verificationResult("passed", ""), nil
	}
	if result.Status == "input_required" {
		if v.attempts >= verificationAttemptLimit {
			v.active, v.failed = false, true
			v.requiredInput = ""
			a.event("verification_failed", "Bot 已通过页面正常操作尝试两轮，验证仍未通过")
			return a.verificationResult("failed", ""), nil
		}
		switch result.InputKind {
		case "sms", "email", "otp", "qr", "device":
			v.requiredInput = result.InputKind
		default:
			v.requiredInput = "external"
		}
		v.active = false
		return a.verificationResult("input_required", ""), nil
	}
	if v.attempts >= verificationAttemptLimit {
		v.active, v.failed = false, true
		v.requiredInput = ""
		a.event("verification_failed", "Bot 已通过页面正常操作尝试两轮，验证仍未通过")
		return a.verificationResult("failed", ""), nil
	}
	v.attempts++
	v.inputs, v.active = 0, true
	v.responseBaseline = a.workspaceSession.WorkspaceResponseRevision()
	v.responsePage = a.workspaceSession.Page
	v.requiredInput = ""
	a.event("verification_attempt", "Bot 正在通过页面正常控件尝试验证")
	if guidance := []rune(result.Guidance); len(guidance) > 2000 {
		result.Guidance = string(guidance[:2000])
	}
	return a.verificationResult("attempt_ready", result.Guidance), nil
}

func verificationRejections(view browser.WorkspaceView, after uint64) []browser.WorkspaceResponseError {
	u, err := url.Parse(view.URL)
	if err != nil || u.Host == "" {
		return nil
	}
	origin := u.Scheme + "://" + u.Host
	var result []browser.WorkspaceResponseError
	for _, failure := range view.ResponseErrors {
		submission := failure.Method == "POST" || failure.Method == "PUT" || failure.Method == "PATCH" || failure.Method == "DELETE"
		if failure.Revision > after && failure.Origin == origin && failure.HTTPStatus >= 400 && submission {
			result = append(result, failure)
		}
	}
	return result
}

func (a *assistantRun) verificationResult(status, guidance string) map[string]any {
	result := map[string]any{
		"status": status, "attempt": a.verification.attempts, "attempt_limit": verificationAttemptLimit,
		"observation_id": a.workspaceObservation, "untrusted_page": a.workspaceView,
		"human_has_control": false,
		"input_kind":        a.verification.requiredInput,
		"can_request_help":  a.verification.failed || a.verification.unavailable || a.verification.requiredInput != "",
	}
	if guidance != "" {
		result["untrusted_visual_guidance"] = guidance
	}
	return result
}

func isVisionUnavailableError(err error) bool {
	if err == nil {
		return false
	}
	var httpErr provider.HTTPError
	if errors.As(err, &httpErr) {
		return httpErr.Status == 400 || httpErr.Status == 422
	}
	if errors.Is(err, provider.ErrInvalidRequest) || errors.Is(err, provider.ErrInvalidResponse) || errors.Is(err, provider.ErrEmptyResponse) {
		return true
	}
	return strings.Contains(err.Error(), "未配置视觉模型")
}
