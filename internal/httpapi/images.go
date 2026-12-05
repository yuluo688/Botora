package httpapi

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"time"

	"botora/internal/limits"
	"botora/internal/platform"
	"botora/internal/store"
)

func isBodyTooLargeErr(err error) bool {
	var maxErr *http.MaxBytesError
	return errors.As(err, &maxErr) || errors.Is(err, store.ErrTooLarge)
}

func serveInlineOrDownloadStream(w http.ResponseWriter, r *http.Request, filename, cacheControl string, rs io.ReadSeeker) {
	if r.URL.Query().Get("inline") == "1" {
		if inlineType, _ := inlineMediaContentType(filename); inlineType != "" {
			w.Header().Set("Content-Type", inlineType)
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Cache-Control", cacheControl)
			http.ServeContent(w, r, filename, time.Time{}, rs)
			return
		}
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", cacheControl)
	http.ServeContent(w, r, filename, time.Time{}, rs)
}

func (a *API) saveUploadedImage(w http.ResponseWriter, r *http.Request, info authInfo) {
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
	maxBytes := a.limits().ChatInputImageMaxBytes
	if r.ContentLength > maxBytes {
		a.problem(w, r, 413, "file_too_large", fmt.Sprintf("单张图片不能超过 %s", limits.FormatBytes(maxBytes)), nil)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes+1)
	name := r.URL.Query().Get("name")
	img, err := a.db.SaveUploadedImageFromReader(info.owner, name, mediaType, r.Body, r.ContentLength)
	if err != nil {
		if isBodyTooLargeErr(err) {
			a.problem(w, r, 413, "file_too_large", fmt.Sprintf("单张图片不能超过 %s", limits.FormatBytes(maxBytes)), nil)
			return
		}
		if errors.Is(err, platform.ErrInsufficientDisk) {
			a.problem(w, r, http.StatusInsufficientStorage, "insufficient_storage", err.Error(), nil)
			return
		}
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

func (a *API) uploadChatImage(w http.ResponseWriter, r *http.Request, info authInfo) {
	a.saveUploadedImage(w, r, info)
}

func (a *API) uploadAvatarImage(w http.ResponseWriter, r *http.Request, info authInfo) {
	a.saveUploadedImage(w, r, info)
}

func serveImageInfo(w http.ResponseWriter, r *http.Request, img store.ChatImageInfo, f io.ReadSeeker) {
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": img.Name}))
	}
	w.Header().Set("Content-Type", img.MIMEType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, img.Name, time.Time{}, f)
}

func (a *API) getChatImage(w http.ResponseWriter, r *http.Request, info authInfo) {
	id := r.PathValue("id")
	if !store.ValidMediaID(id) {
		http.NotFound(w, r)
		return
	}
	img, f, err := a.db.OpenChatImage(id, info.owner)
	if err != nil {
		a.fail(w, r, err, id)
		return
	}
	defer f.Close()
	serveImageInfo(w, r, img, f)
}

func (a *API) getAvatarImage(w http.ResponseWriter, r *http.Request, info authInfo) {
	id := r.PathValue("id")
	if !store.ValidMediaID(id) {
		http.NotFound(w, r)
		return
	}
	img, f, err := a.db.OpenAvatarImage(id, info.owner)
	if err != nil {
		a.fail(w, r, err, id)
		return
	}
	defer f.Close()
	serveImageInfo(w, r, img, f)
}
