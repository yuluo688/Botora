package httpapi

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	"botora/internal/store"
)

func (a *API) uploadChatFile(w http.ResponseWriter, r *http.Request, info authInfo) {
	r.Body = http.MaxBytesReader(w, r.Body, store.MaxChatInputFileBytes+1024)
	data, err := io.ReadAll(io.LimitReader(r.Body, store.MaxChatInputFileBytes+1))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			a.problem(w, r, 413, "file_too_large", "单个附件不能超过 8 MB", nil)
			return
		}
		a.problem(w, r, 400, "invalid_file", "读取附件内容失败", nil)
		return
	}
	if len(data) > store.MaxChatInputFileBytes {
		a.problem(w, r, 413, "file_too_large", "单个附件不能超过 8 MB", nil)
		return
	}
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	fileInfo, err := a.db.SaveUploadedFile(info.owner, name, r.Header.Get("Content-Type"), data)
	if err != nil {
		a.fail(w, r, err, name)
		return
	}
	jsonOut(w, 201, fileInfo)
}

func (a *API) getChatFile(w http.ResponseWriter, r *http.Request, info authInfo) {
	id := r.PathValue("id")
	if len(id) != 48 {
		http.NotFound(w, r)
		return
	}
	file, err := a.db.ChatInputFile(id, info.owner)
	if err != nil {
		a.fail(w, r, err, id)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	if r.URL.Query().Get("inline") == "1" {
		if inlineType := inlineImageContentType(file.Name); inlineType != "" {
			w.Header().Set("Content-Type", inlineType)
			_, _ = w.Write(file.Data)
			return
		}
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": file.Name}))
	_, _ = w.Write(file.Data)
}
