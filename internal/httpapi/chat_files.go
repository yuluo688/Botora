package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"botora/internal/limits"
	"botora/internal/platform"
)

func (a *API) uploadChatFile(w http.ResponseWriter, r *http.Request, info authInfo) {
	maxBytes := a.limits().ChatInputFileMaxBytes
	if r.ContentLength > maxBytes {
		a.problem(w, r, 413, "file_too_large", fmt.Sprintf("单个附件不能超过 %s", limits.FormatBytes(maxBytes)), nil)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes+1)
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	fileInfo, err := a.db.SaveUploadedFileFromReader(info.owner, name, r.Header.Get("Content-Type"), r.Body, r.ContentLength)
	if err != nil {
		if isBodyTooLargeErr(err) {
			a.problem(w, r, 413, "file_too_large", fmt.Sprintf("单个附件不能超过 %s", limits.FormatBytes(maxBytes)), nil)
			return
		}
		if errors.Is(err, platform.ErrInsufficientDisk) {
			a.problem(w, r, http.StatusInsufficientStorage, "insufficient_storage", err.Error(), nil)
			return
		}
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
	file, f, err := a.db.OpenChatInputFile(id, info.owner)
	if err != nil {
		a.fail(w, r, err, id)
		return
	}
	defer f.Close()
	serveInlineOrDownloadStream(w, r, file.Name, "private, max-age=86400", f)
}
