package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"path"
	"strings"

	"botora/internal/workspace"
)

func (a *API) readWorkspaceText(w http.ResponseWriter, r *http.Request, _ authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	text, version, err := a.db.ReadWorkspaceText(bot, r.URL.Query().Get("path"))
	if err != nil {
		a.problem(w, r, 404, "text_unavailable", "无法查看：仅支持不超过 32 KiB 的 UTF-8 .txt 或 .md 文件", nil)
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
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF {
		a.problem(w, r, 400, "invalid_request", "编辑内容无效或过大", nil)
		return
	}
	err := a.db.SaveWorkspaceTextCopy(bot, input.Path, input.Version, input.Name, input.Content)
	if errors.Is(err, workspace.ErrTextChanged) || errors.Is(err, workspace.ErrFileExists) {
		a.problem(w, r, 409, "edit_conflict", "原文件已变化或副本名称已存在；未覆盖任何文件", nil)
		return
	}
	if err != nil {
		a.problem(w, r, 400, "invalid_text", "无法保存副本；请检查文件、名称和 32 KiB 限制", nil)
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
	if decode(w, r, &input) != nil {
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
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, workspace.MaxFileDownload))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			a.problem(w, r, 413, "file_too_large", "文件超过 8 MiB", nil)
		} else {
			a.problem(w, r, 400, "invalid_upload", "读取上传内容失败", nil)
		}
		return
	}
	err = a.db.UploadWorkspaceFile(bot, r.URL.Query().Get("path"), data)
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

func (a *API) allWorkspaceFiles(w http.ResponseWriter, r *http.Request, _ authInfo) {
	list, err := a.db.AllWorkspaceFiles()
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	jsonOut(w, 200, list)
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
	data, err := a.db.DownloadWorkspaceFile(bot, filePath)
	if err != nil {
		a.problem(w, r, 404, "file_unavailable", "文件不可用、已变化或超过 8 MiB", nil)
		return
	}
	fileName := workspace.FileName(filePath)
	if r.URL.Query().Get("inline") == "1" {
		if imgType := inlineImageContentType(fileName); imgType != "" {
			w.Header().Set("Content-Type", imgType)
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Cache-Control", "private, no-store")
			_, _ = w.Write(data)
			return
		}
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": fileName}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	_, _ = w.Write(data)
}
