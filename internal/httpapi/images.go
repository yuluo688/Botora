package httpapi

import (
	"errors"
	"io"
	"mime"
	"net/http"

	"botora/internal/store"
)

func (a *API) readBoundedBody(w http.ResponseWriter, r *http.Request, maxBytes int64, tooLargeMsg, invalidKind, readErrMsg string) ([]byte, bool) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			a.problem(w, r, 413, "file_too_large", tooLargeMsg, nil)
		} else {
			a.problem(w, r, 400, invalidKind, readErrMsg, nil)
		}
		return nil, false
	}
	return data, true
}

func writeBinaryResponse(w http.ResponseWriter, contentType, cacheControl, attachmentFilename string, data []byte) {
	if attachmentFilename != "" {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": attachmentFilename}))
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", cacheControl)
	_, _ = w.Write(data)
}

func serveInlineOrDownloadFile(w http.ResponseWriter, r *http.Request, filename, cacheControl string, data []byte) {
	if r.URL.Query().Get("inline") == "1" {
		if inlineType := inlineImageContentType(filename); inlineType != "" {
			writeBinaryResponse(w, inlineType, cacheControl, "", data)
			return
		}
	}
	writeBinaryResponse(w, "application/octet-stream", cacheControl, filename, data)
}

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
	data, ok := a.readBoundedBody(w, r, store.MaxChatInputImageBytes, "单张图片不能超过 4 MiB", "invalid_upload", "读取图片数据失败")
	if !ok {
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
	var downloadName string
	if r.URL.Query().Get("download") == "1" {
		downloadName = img.Name
	}
	writeBinaryResponse(w, img.MIMEType, "private, max-age=86400", downloadName, img.Data)
}
