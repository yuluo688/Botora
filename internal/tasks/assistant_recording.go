package tasks

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"time"
	"unicode"

	"botora/internal/browser"
	"botora/internal/workspace"
)

type browserRecordingStartInput struct {
	MaxWidth  int `json:"max_width,omitempty" jsonschema_description:"可选，最大视频宽度（320 到 1440，默认 1280）"`
	MaxHeight int `json:"max_height,omitempty" jsonschema_description:"可选，最大视频高度（240 到 810，默认 720）"`
	FrameRate int `json:"frame_rate,omitempty" jsonschema_description:"可选，录屏帧率 fps（5 到 30，默认 24）"`
}

type browserRecordingStopInput struct {
	Name   string `json:"name,omitempty" jsonschema_description:"可选，保存的文件名（不含路径，仅 ASCII 字母/数字/连字符/下划线，如 demo.mp4）"`
	Attach *bool  `json:"attach,omitempty" jsonschema_description:"可选，是否随本轮回复附上视频附件（默认 true）"`
}

func sanitizeRecordingFilename(raw string, now time.Time) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed != "" {
		if strings.ContainsAny(trimmed, `/\`) || strings.Contains(trimmed, "..") || strings.ContainsFunc(trimmed, unicode.IsControl) {
			return "", &toolInputError{"文件名只能填写纯名称，不能包含路径或特殊控制字符"}
		}
		lower := strings.ToLower(trimmed)
		for _, ext := range []string{".mp4", ".m4v", ".webm", ".mov"} {
			if strings.HasSuffix(lower, ext) {
				trimmed = trimmed[:len(trimmed)-len(ext)]
				break
			}
		}
	}
	var stem strings.Builder
	lastDash := false
	for _, r := range trimmed {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			stem.WriteRune(r)
			lastDash = false
		} else if !lastDash && stem.Len() > 0 {
			stem.WriteByte('-')
			lastDash = true
		}
	}
	cleanStem := strings.Trim(stem.String(), "-_")
	if len(cleanStem) > 68 {
		cleanStem = strings.Trim(cleanStem[:68], "-_")
	}
	if cleanStem == "" || !workspace.ValidPath("recordings/"+cleanStem+".mp4") {
		cleanStem = "recording-" + now.Format("20060102-150405")
	}
	return cleanStem + ".mp4", nil
}

func (a *assistantRun) saveRecordingToWorkspace(rawName string, r io.Reader, sizeHint int64) (string, string, error) {
	botID := a.r.t.BotID
	if _, err := a.s.db.EnsureBotWorkspace(botID); err != nil {
		return "", "", err
	}
	if err := a.s.db.CreateWorkspaceDirectory(botID, "", "recordings"); err != nil && !errors.Is(err, workspace.ErrFileExists) {
		return "", "", err
	}
	baseName, err := sanitizeRecordingFilename(rawName, time.Now())
	if err != nil {
		return "", "", err
	}
	stem := strings.TrimSuffix(baseName, ".mp4")
	rs, seekable := r.(io.ReadSeeker)
	for idx := 1; idx <= 99; idx++ {
		candidate := baseName
		if idx > 1 {
			candidate = fmt.Sprintf("%s-%d.mp4", stem, idx)
		}
		if idx > 1 && seekable {
			if _, err := rs.Seek(0, io.SeekStart); err != nil {
				return "", "", err
			}
		}
		relPath := "recordings/" + candidate
		uploadErr := a.s.db.UploadWorkspaceFileFromReader(botID, relPath, r, sizeHint)
		if uploadErr == nil {
			return relPath, candidate, nil
		}
		if !errors.Is(uploadErr, workspace.ErrFileExists) {
			return "", "", uploadErr
		}
		if !seekable {
			return "", "", uploadErr
		}
	}
	return "", "", errors.New("工作区 recordings 目录下同名录屏过多，请指定新的文件名")
}

func (a *assistantRun) startBrowserRecording(ctx context.Context, in browserRecordingStartInput) (any, error) {
	if a.workspaceSession == nil {
		return nil, errors.New("请先调用 open_browser_workspace 打开 Bot 浏览器")
	}
	status, err := a.workspaceSession.StartRecording(ctx, browser.RecordingOptions{
		MaxWidth:  in.MaxWidth,
		MaxHeight: in.MaxHeight,
		FrameRate: in.FrameRate,
	})
	if err != nil {
		return nil, err
	}
	if ctx.Err() == nil {
		a.event("browser_action", "已开始录制 Bot 浏览器画面")
	}
	return map[string]any{
		"recording":  true,
		"width":      status.Width,
		"height":     status.Height,
		"frame_rate": status.FrameRate,
		"source_url": status.SourceURL,
		"note":       "操作完成后请调用 stop_browser_recording 保存到工作区并随回复附上视频。",
	}, nil
}

func (a *assistantRun) stopBrowserRecording(ctx context.Context, in browserRecordingStopInput) (any, error) {
	if a.workspaceSession == nil {
		return nil, errors.New("请先打开 Bot 浏览器")
	}
	if _, err := sanitizeRecordingFilename(in.Name, time.Now()); err != nil {
		return nil, err
	}
	res, err := a.workspaceSession.StopRecordingWithLimit(ctx, a.s.Limits().BrowserRecordingMaxBytes)
	if err != nil {
		return nil, err
	}
	defer res.Cleanup()
	rc, size, err := res.Open()
	if err != nil {
		return nil, fmt.Errorf("无法读取录屏临时文件：%w", err)
	}
	defer rc.Close()

	workspacePath, fileName, err := a.saveRecordingToWorkspace(in.Name, rc, size)
	if err != nil {
		return nil, fmt.Errorf("保存录屏到工作区失败：%w", err)
	}
	if ctx.Err() == nil {
		a.event("tool_step", "已保存浏览器录屏 · "+workspacePath)
	}
	wantAttach := in.Attach == nil || *in.Attach
	attached := false
	attachErrMsg := ""
	if wantAttach {
		if _, sErr := rc.Seek(0, io.SeekStart); sErr != nil {
			attachErrMsg = sErr.Error()
		} else if _, aErr := a.appendStagedReplyAttachment(fileName, rc, size); aErr != nil {
			attachErrMsg = aErr.Error()
		} else {
			attached = true
		}
	}
	out := map[string]any{
		"saved":             true,
		"workspace_path":    workspacePath,
		"name":              fileName,
		"mime_type":         res.MIMEType,
		"size":              size,
		"duration_seconds":  math.Round(res.Duration.Seconds()*10) / 10,
		"width":             res.Width,
		"height":            res.Height,
		"source_url":        res.SourceURL,
		"attached_on_reply": attached,
	}
	if attachErrMsg != "" {
		out["attach_error"] = attachErrMsg
	}
	return out, nil
}
