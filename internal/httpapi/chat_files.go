package httpapi

import (
	"net/http"
	"strings"

	"botora/internal/store"
)

func (a *API) uploadChatFile(w http.ResponseWriter, r *http.Request, info authInfo) {
	data, ok := a.readBoundedBody(w, r, store.MaxChatInputFileBytes, "单个附件不能超过 8 MB", "invalid_file", "读取附件内容失败")
	if !ok {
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
	serveInlineOrDownloadFile(w, r, file.Name, "private, max-age=86400", file.Data)
}
