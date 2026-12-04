package httpapi

import (
	"net/http"
	"os"
	"strconv"
	"time"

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
	info, f, err := a.db.OpenChatAttachment(r.PathValue("bot"), r.PathValue("id"))
	a.writeChatAttachmentStream(w, r, info, f, err)
}

func (a *API) chatAttachmentIndexed(w http.ResponseWriter, r *http.Request, _ authInfo) {
	index, err := strconv.Atoi(r.PathValue("index"))
	if err != nil || strconv.Itoa(index) != r.PathValue("index") {
		http.NotFound(w, r)
		return
	}
	info, f, err := a.db.OpenChatAttachmentAt(r.PathValue("bot"), r.PathValue("id"), index)
	a.writeChatAttachmentStream(w, r, info, f, err)
}

func (a *API) writeChatAttachmentStream(w http.ResponseWriter, r *http.Request, info store.AttachmentInfo, f *os.File, err error) {
	if err != nil {
		a.fail(w, r, err, r.PathValue("id"))
		return
	}
	defer f.Close()
	serveInlineOrDownloadStream(w, r, info.Name, "private, no-store", f)
}

func (a *API) publicScreenshot(w http.ResponseWriter, r *http.Request, _ authInfo) {
	id := r.PathValue("id")
	f, _, err := a.db.OpenScreenshot(r.PathValue("bot"), id)
	if err != nil {
		a.fail(w, r, err, id)
		return
	}
	defer f.Close()
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", `attachment; filename="botora-public-page.jpg"`)
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "botora-public-page.jpg", time.Time{}, f)
}
