package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"path"
	"strings"

	"botora/internal/limits"
	"botora/internal/platform"
	"botora/internal/workspace"
)

func (a *API) readWorkspaceText(w http.ResponseWriter, r *http.Request, _ authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	text, version, err := a.db.ReadWorkspaceText(bot, r.URL.Query().Get("path"))
	if err != nil {
		a.problem(w, r, 404, "text_unavailable", fmt.Sprintf("无法查看：仅支持不超过 %s 的 UTF-8 .txt 或 .md 文件", limits.FormatBytes(a.limits().WorkspaceTextEditorMaxBytes)), nil)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	jsonOut(w, 200, map[string]string{"content": text, "version": version})
}

func (a *API) saveWorkspaceTextCopy(w http.ResponseWriter, r *http.Request, _ authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	var input struct {
		Path    string `json:"path"`
		Version string `json:"version"`
		Name    string `json:"name"`
		Content string `json:"content"`
	}
	l := a.limits()
	if err := decodeLimit(w, r, &input, l.WorkspaceEditorJSONMaxBytes()); err != nil {
		if isBodyTooLargeErr(err) {
			a.problem(w, r, http.StatusRequestEntityTooLarge, "file_too_large", fmt.Sprintf("编辑请求体超过 %s 限制", limits.FormatBytes(l.WorkspaceEditorJSONMaxBytes())), nil)
			return
		}
		a.problem(w, r, 400, "invalid_request", "编辑内容无效或过大", nil)
		return
	}
	err := a.db.SaveWorkspaceTextCopy(bot, input.Path, input.Version, input.Name, input.Content)
	if errors.Is(err, workspace.ErrTooLarge) {
		a.problem(w, r, http.StatusRequestEntityTooLarge, "file_too_large", fmt.Sprintf("文本内容超过 %s 限制", limits.FormatBytes(l.WorkspaceTextEditorMaxBytes)), nil)
		return
	}
	if errors.Is(err, workspace.ErrTextChanged) || errors.Is(err, workspace.ErrFileExists) {
		a.problem(w, r, 409, "edit_conflict", "原文件已变化或副本名称已存在；未覆盖任何文件", nil)
		return
	}
	if err != nil {
		a.problem(w, r, 400, "invalid_text", fmt.Sprintf("无法保存副本；请检查文件、名称和 %s 限制", limits.FormatBytes(l.WorkspaceTextEditorMaxBytes)), nil)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	jsonOut(w, 201, map[string]bool{"saved": true})
}

func (a *API) createWorkspaceDirectory(w http.ResponseWriter, r *http.Request, _ authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	var input struct {
		Parent string `json:"parent"`
		Name   string `json:"name"`
	}
	if err := a.decode(w, r, &input); err != nil {
		if isBodyTooLargeErr(err) {
			a.problem(w, r, http.StatusRequestEntityTooLarge, "file_too_large", fmt.Sprintf("请求体超过 %s", limits.FormatBytes(a.limits().StandardJSONMaxBytes)), nil)
			return
		}
		a.problem(w, r, 400, "invalid_request", "请输入有效的目录名称", nil)
		return
	}
	err := a.db.CreateWorkspaceDirectory(bot, input.Parent, input.Name)
	if errors.Is(err, workspace.ErrFileExists) {
		a.problem(w, r, 409, "file_exists", "已有同名文件或目录，不会覆盖", nil)
		return
	}
	if err != nil {
		a.problem(w, r, 400, "invalid_directory", "无法创建目录；请检查当前位置和名称", nil)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	jsonOut(w, 201, map[string]bool{"created": true})
}

func (a *API) uploadWorkspaceFile(w http.ResponseWriter, r *http.Request, _ authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	if r.Header.Get("Content-Type") != "application/octet-stream" {
		a.problem(w, r, 415, "invalid_type", "请上传原始文件内容", nil)
		return
	}
	maxBytes := a.limits().WorkspaceFileMaxBytes
	if r.ContentLength > maxBytes {
		a.problem(w, r, 413, "file_too_large", fmt.Sprintf("文件超过 %s", limits.FormatBytes(maxBytes)), nil)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes+1)
	err := a.db.UploadWorkspaceFileFromReader(bot, r.URL.Query().Get("path"), r.Body, r.ContentLength)
	if isBodyTooLargeErr(err) || errors.Is(err, workspace.ErrTooLarge) {
		a.problem(w, r, 413, "file_too_large", fmt.Sprintf("文件超过 %s", limits.FormatBytes(maxBytes)), nil)
		return
	}
	if errors.Is(err, platform.ErrInsufficientDisk) {
		a.problem(w, r, http.StatusInsufficientStorage, "insufficient_storage", err.Error(), nil)
		return
	}
	if errors.Is(err, workspace.ErrFileExists) {
		a.problem(w, r, 409, "file_exists", "文件已存在，不会覆盖", nil)
		return
	}
	if err != nil {
		a.problem(w, r, 400, "invalid_upload", "无法保存文件；请检查目录、名称及文件系统支持", nil)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	jsonOut(w, 201, map[string]bool{"uploaded": true})
}

func (a *API) allUnifiedFiles(w http.ResponseWriter, r *http.Request, _ authInfo) {
	list, err := a.db.AllUnifiedFiles(r.URL.Query().Get("source_bot"))
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	jsonOut(w, 200, list)
}

func inlineImageContentType(filename string) string {
	switch strings.ToLower(path.Ext(strings.TrimSpace(filename))) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	default:
		return ""
	}
}

func inlineVideoContentType(filename string) string {
	switch strings.ToLower(path.Ext(strings.TrimSpace(filename))) {
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".mov":
		return "video/quicktime"
	case ".ogv":
		return "video/ogg"
	default:
		return ""
	}
}

func inlineMediaContentType(filename string) (contentType string, isVideo bool) {
	if img := inlineImageContentType(filename); img != "" {
		return img, false
	}
	if video := inlineVideoContentType(filename); video != "" {
		return video, true
	}
	return "", false
}

func (a *API) workspaceFiles(w http.ResponseWriter, r *http.Request, _ authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	entries, err := a.db.ListWorkspaceFiles(bot, r.URL.Query().Get("path"))
	if err != nil {
		a.problem(w, r, 400, "invalid_workspace_path", "无法列出该工作区目录", nil)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	jsonOut(w, 200, entries)
}

func (a *API) workspaceFileDownload(w http.ResponseWriter, r *http.Request, _ authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	filePath := r.URL.Query().Get("path")
	f, _, err := a.db.OpenWorkspaceDownloadFile(bot, filePath)
	if err != nil {
		if errors.Is(err, workspace.ErrTooLarge) {
			a.problem(w, r, 413, "file_too_large", fmt.Sprintf("工作区文件超过 %s 限制", limits.FormatBytes(a.limits().WorkspaceFileMaxBytes)), nil)
			return
		}
		a.problem(w, r, 404, "file_unavailable", fmt.Sprintf("文件不可用、已变化或超过 %s", limits.FormatBytes(a.limits().WorkspaceFileMaxBytes)), nil)
		return
	}
	defer f.Close()
	serveInlineOrDownloadStream(w, r, workspace.FileName(filePath), "private, no-store", f)
}
