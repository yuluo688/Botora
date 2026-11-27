package httpapi

import (
	"errors"
	"io"
	"mime"
	"net/http"

	"botora/internal/store"
)

func (a *API) uploadChatImage(w http.ResponseWriter, r *http.Request, info authInfo) {
	ct := r.Header.Get("Content-Type")
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil {
		mediaType = ct
	}
	switch mediaType {
	case "image/jpeg", "image/png", "image/webp":
	default:
		a.problem(w, r, 415, "invalid_type", "仅支持上传 JPEG、PNG 或 WebP 格式图片", nil)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, store.MaxChatInputImageBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			a.problem(w, r, 413, "file_too_large", "单张图片不能超过 4 MiB", nil)
		} else {
			a.problem(w, r, 400, "invalid_upload", "读取图片数据失败", nil)
		}
		return
	}
	name := r.URL.Query().Get("name")
	img, err := a.db.SaveUploadedImage(info.owner, name, mediaType, data)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			a.problem(w, r, 400, "invalid_image", "图片格式损坏或尺寸超出限制", nil)
			return
		}
		a.fail(w, r, err, "")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	jsonOut(w, 201, img)
}

func (a *API) getChatImage(w http.ResponseWriter, r *http.Request, info authInfo) {
	id := r.PathValue("id")
	if len(id) != 48 {
		http.NotFound(w, r)
		return
	}
	img, err := a.db.ChatImage(id, info.owner)
	if err != nil {
		a.fail(w, r, err, id)
		return
	}
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": img.Name}))
	}
	w.Header().Set("Content-Type", img.MIMEType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	_, _ = w.Write(img.Data)
}
