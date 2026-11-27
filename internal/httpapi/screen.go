package httpapi

import (
	"mime"
	"net/http"
	"strconv"

	"botora/internal/store"
)

func (a *API) screen(w http.ResponseWriter, r *http.Request, _ authInfo) {
	data, err := a.tasks.Screen(r.Context(), r.PathValue("id"))
	if err != nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	_, _ = w.Write(data)
}

func (a *API) chatAttachment(w http.ResponseWriter, r *http.Request, _ authInfo) {
	file, err := a.db.ChatAttachment(r.PathValue("bot"), r.PathValue("id"))
	a.writeChatAttachment(w, r, file, err)
}

func (a *API) chatAttachmentIndexed(w http.ResponseWriter, r *http.Request, _ authInfo) {
	index, err := strconv.Atoi(r.PathValue("index"))
	if err != nil || strconv.Itoa(index) != r.PathValue("index") {
		http.NotFound(w, r)
		return
	}
	file, err := a.db.ChatAttachmentAt(r.PathValue("bot"), r.PathValue("id"), index)
	a.writeChatAttachment(w, r, file, err)
}

func (a *API) writeChatAttachment(w http.ResponseWriter, r *http.Request, file store.ChatAttachment, err error) {
	if err != nil {
		a.fail(w, r, err, r.PathValue("id"))
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": file.Name}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	_, _ = w.Write(file.Data)
}

func (a *API) publicScreenshot(w http.ResponseWriter, r *http.Request, _ authInfo) {
	id := r.PathValue("id")
	data, err := a.db.ScreenshotJPEG(r.PathValue("bot"), id)
	if err != nil {
		a.fail(w, r, err, id)
		return
	}
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", `attachment; filename="botora-public-page.jpg"`)
	}
	w.Header().Set("Content-Type", "image/jpeg")
	_, _ = w.Write(data)
}
