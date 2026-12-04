package store

import (
	"errors"
	"io"
	"net/url"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"botora/internal/workspace"
)

type UnifiedFileItem struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Path        string `json:"path,omitempty"`
	Size        int64  `json:"size"`
	ContentType string `json:"content_type,omitempty"`
	Kind        string `json:"kind"` // "image" | "file"
	Width       int    `json:"width,omitempty"`
	Height      int    `json:"height,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
	PreviewURL  string `json:"preview_url,omitempty"`
	DownloadURL string `json:"download_url"`
	sortOrder   int64
}

func parseSortTimeUnixNano(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UnixNano()
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UnixNano()
	}
	return 0
}

func imageMIMETypeByName(name string) string {
	switch strings.ToLower(path.Ext(strings.TrimSpace(name))) {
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

func videoMIMETypeByName(name string) string {
	switch strings.ToLower(path.Ext(strings.TrimSpace(name))) {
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

func unifiedFilePresentation(name, fallbackMime, downloadURL, querySep string) (kind, mimeType, previewURL string) {
	if imgMime := imageMIMETypeByName(name); imgMime != "" {
		return "image", imgMime, downloadURL + querySep + "inline=1"
	}
	if videoMime := videoMIMETypeByName(name); videoMime != "" {
		return "video", videoMime, downloadURL + querySep + "inline=1"
	}
	return "file", fallbackMime, ""
}

func screenshotDisplayName(sourceURL string) string {
	u, err := url.Parse(strings.TrimSpace(sourceURL))
	if err == nil && u.Hostname() != "" {
		return "网页截图 · " + u.Hostname() + ".jpg"
	}
	return "浏览器截图.jpg"
}

// AllUnifiedFiles aggregates files in chronological order. An optional sourceBot
// filters by the bot's workspace or task without returning attribution metadata.
func (s *Store) AllUnifiedFiles(sourceBot string) ([]UnifiedFileItem, error) {
	items := make([]UnifiedFileItem, 0, 32)
	seen := make(map[string]bool)
	add := func(botID string, item UnifiedFileItem) {
		if item.ID == "" || seen[item.ID] || (sourceBot != "" && sourceBot != botID) {
			return
		}
		seen[item.ID] = true
		item.sortOrder = parseSortTimeUnixNano(item.CreatedAt)
		items = append(items, item)
	}

	// 1. User-sent images in 1-on-1 conversations
	chatImgRows, err := s.db.Query(`SELECT t.bot_id, ci.id, ci.name, ci.mime_type, ci.width, ci.height, ci.size_bytes, COALESCE(NULLIF(u.created_at,''), t.created_at)
 FROM chat_input_images ci
 JOIN tasks t ON t.id = ci.task_id
 JOIN bots b ON b.id = t.bot_id
 LEFT JOIN chat_messages u ON u.task_id = t.id AND u.role = 'user'
 WHERE b.archived = 0 AND COALESCE(u.deleted, 0) = 0`)
	if err != nil {
		return nil, err
	}
	for chatImgRows.Next() {
		var botID, id, name, mimeType, createdAt string
		var width, height int
		var size int64
		if err := chatImgRows.Scan(&botID, &id, &name, &mimeType, &width, &height, &size, &createdAt); err != nil {
			chatImgRows.Close()
			return nil, err
		}
		imgURL := "/api/chat-images/" + url.PathEscape(id)
		add(botID, UnifiedFileItem{
			ID:          "chat-img:" + id,
			Name:        name,
			Size:        size,
			ContentType: mimeType,
			Kind:        "image",
			Width:       width,
			Height:      height,
			CreatedAt:   createdAt,
			PreviewURL:  imgURL,
			DownloadURL: imgURL + "?download=1",
		})
	}
	if err := chatImgRows.Err(); err != nil {
		chatImgRows.Close()
		return nil, err
	}
	chatImgRows.Close()

	// 2. User-sent images in group conversations
	groupImgRows, err := s.db.Query(`SELECT gi.id, gi.name, gi.mime_type, gi.width, gi.height, gi.size_bytes, gm.created_at
 FROM group_message_images gi
 JOIN group_messages gm ON gm.id = gi.group_message_id
 JOIN chat_groups g ON g.id = gm.group_id
 WHERE gm.deleted = 0 AND g.archived = 0`)
	if err != nil {
		return nil, err
	}
	for groupImgRows.Next() {
		var id, name, mimeType, createdAt string
		var width, height int
		var size int64
		if err := groupImgRows.Scan(&id, &name, &mimeType, &width, &height, &size, &createdAt); err != nil {
			groupImgRows.Close()
			return nil, err
		}
		imgURL := "/api/chat-images/" + url.PathEscape(id)
		add("", UnifiedFileItem{
			ID:          "chat-img:" + id,
			Name:        name,
			Size:        size,
			ContentType: mimeType,
			Kind:        "image",
			Width:       width,
			Height:      height,
			CreatedAt:   createdAt,
			PreviewURL:  imgURL,
			DownloadURL: imgURL + "?download=1",
		})
	}
	if err := groupImgRows.Err(); err != nil {
		groupImgRows.Close()
		return nil, err
	}
	groupImgRows.Close()

	// 2b. User-sent general file attachments in 1-on-1 conversations
	chatFileRows, err := s.db.Query(`SELECT t.bot_id, cf.id, cf.name, cf.mime_type, cf.size_bytes, COALESCE(NULLIF(u.created_at,''), t.created_at)
 FROM chat_input_files cf
 JOIN tasks t ON t.id = cf.task_id
 JOIN bots b ON b.id = t.bot_id
 LEFT JOIN chat_messages u ON u.task_id = t.id AND u.role = 'user'
 WHERE b.archived = 0 AND COALESCE(u.deleted, 0) = 0`)
	if err != nil {
		return nil, err
	}
	for chatFileRows.Next() {
		var botID, id, name, mimeType, createdAt string
		var size int64
		if err := chatFileRows.Scan(&botID, &id, &name, &mimeType, &size, &createdAt); err != nil {
			chatFileRows.Close()
			return nil, err
		}
		dl := "/api/chat-files/" + url.PathEscape(id)
		kind, resolvedMime, preview := unifiedFilePresentation(name, mimeType, dl, "?")
		add(botID, UnifiedFileItem{
			ID:          "chat-file:" + id,
			Name:        name,
			Size:        size,
			ContentType: resolvedMime,
			Kind:        kind,
			CreatedAt:   createdAt,
			PreviewURL:  preview,
			DownloadURL: dl,
		})
	}
	if err := chatFileRows.Err(); err != nil {
		chatFileRows.Close()
		return nil, err
	}
	chatFileRows.Close()

	// 2c. User-sent general file attachments in group conversations
	groupFileRows, err := s.db.Query(`SELECT gf.id, gf.name, gf.mime_type, gf.size_bytes, gm.created_at
 FROM group_message_files gf
 JOIN group_messages gm ON gm.id = gf.group_message_id
 JOIN chat_groups g ON g.id = gm.group_id
 WHERE gm.deleted = 0 AND g.archived = 0`)
	if err != nil {
		return nil, err
	}
	for groupFileRows.Next() {
		var id, name, mimeType, createdAt string
		var size int64
		if err := groupFileRows.Scan(&id, &name, &mimeType, &size, &createdAt); err != nil {
			groupFileRows.Close()
			return nil, err
		}
		dl := "/api/chat-files/" + url.PathEscape(id)
		kind, resolvedMime, preview := unifiedFilePresentation(name, mimeType, dl, "?")
		add("", UnifiedFileItem{
			ID:          "chat-file:" + id,
			Name:        name,
			Size:        size,
			ContentType: resolvedMime,
			Kind:        kind,
			CreatedAt:   createdAt,
			PreviewURL:  preview,
			DownloadURL: dl,
		})
	}
	if err := groupFileRows.Err(); err != nil {
		groupFileRows.Close()
		return nil, err
	}
	groupFileRows.Close()

	// 3. Bot attachments (single & group chats)
	attRows, err := s.db.Query(`SELECT t.bot_id, t.id, a.position, a.name, a.size_bytes, COALESCE(NULLIF(am.created_at,''), NULLIF(gm.created_at,''), NULLIF(t.updated_at,''), t.created_at)
 FROM chat_attachments a
 JOIN tasks t ON t.id = a.task_id
 JOIN bots b ON b.id = t.bot_id
 LEFT JOIN chat_messages am ON am.task_id = t.id AND am.role = 'assistant'
 LEFT JOIN group_messages gm ON gm.task_id = t.id
 WHERE b.archived = 0 AND (a.position = 0 AND t.state IN ('succeeded','failed') OR a.position > 0 AND t.state = 'succeeded') AND COALESCE(am.deleted,0) = 0 AND COALESCE(gm.deleted,0) = 0`)
	if err != nil {
		return nil, err
	}
	for attRows.Next() {
		var botID, taskID, name, createdAt string
		var pos int
		var size int64
		if err := attRows.Scan(&botID, &taskID, &pos, &name, &size, &createdAt); err != nil {
			attRows.Close()
			return nil, err
		}
		dl := "/api/bots/" + url.PathEscape(botID) + "/tasks/" + url.PathEscape(taskID) + "/attachment"
		if pos > 0 {
			dl = "/api/bots/" + url.PathEscape(botID) + "/tasks/" + url.PathEscape(taskID) + "/attachments/" + url.PathEscape(strconvItoa(pos))
		}
		kind, mimeType, preview := unifiedFilePresentation(name, "", dl, "?")
		add(botID, UnifiedFileItem{
			ID:          "att:" + taskID + ":" + strconvItoa(pos),
			Name:        name,
			Size:        size,
			ContentType: mimeType,
			Kind:        kind,
			CreatedAt:   createdAt,
			PreviewURL:  preview,
			DownloadURL: dl,
		})
	}
	if err := attRows.Err(); err != nil {
		attRows.Close()
		return nil, err
	}
	attRows.Close()

	// 4. Bot screenshots
	shotRows, err := s.db.Query(`SELECT t.bot_id, t.id, p.source_url, p.width, p.height, p.size_bytes, COALESCE(NULLIF(am.created_at,''), NULLIF(gm.created_at,''), NULLIF(t.updated_at,''), t.created_at)
 FROM public_screenshots p
 JOIN tasks t ON t.id = p.task_id
 JOIN bots b ON b.id = t.bot_id
 LEFT JOIN chat_messages am ON am.task_id = t.id AND am.role = 'assistant'
 LEFT JOIN group_messages gm ON gm.task_id = t.id
 WHERE b.archived = 0 AND t.state IN ('succeeded','failed') AND COALESCE(am.deleted,0) = 0 AND COALESCE(gm.deleted,0) = 0`)
	if err != nil {
		return nil, err
	}
	for shotRows.Next() {
		var botID, taskID, sourceURL, createdAt string
		var width, height int
		var size int64
		if err := shotRows.Scan(&botID, &taskID, &sourceURL, &width, &height, &size, &createdAt); err != nil {
			shotRows.Close()
			return nil, err
		}
		shotURL := "/api/bots/" + url.PathEscape(botID) + "/tasks/" + url.PathEscape(taskID) + "/screenshot"
		add(botID, UnifiedFileItem{
			ID:          "shot:" + taskID,
			Name:        screenshotDisplayName(sourceURL),
			Size:        size,
			ContentType: "image/jpeg",
			Kind:        "image",
			Width:       width,
			Height:      height,
			CreatedAt:   createdAt,
			PreviewURL:  shotURL,
			DownloadURL: shotURL + "?download=1",
		})
	}
	if err := shotRows.Err(); err != nil {
		shotRows.Close()
		return nil, err
	}
	shotRows.Close()

	// 6. Regular files inside active bots' workspaces
	bots, err := s.Bots()
	if err != nil {
		return nil, err
	}
	for _, b := range bots {
		if sourceBot != "" && sourceBot != b.ID {
			continue
		}
		entries := workspace.ListAllFiles(s.dir, b.ID)
		for _, entry := range entries {
			if entry.Directory {
				continue
			}
			dl := "/api/bots/" + url.PathEscape(b.ID) + "/files/download?path=" + url.QueryEscape(entry.Path)
			kind, mimeType, preview := unifiedFilePresentation(entry.Name, "", dl, "&")
			add(b.ID, UnifiedFileItem{
				ID:          "ws:" + b.ID + ":" + entry.Path,
				Name:        entry.Name,
				Path:        entry.Path,
				Size:        entry.Size,
				ContentType: mimeType,
				Kind:        kind,
				CreatedAt:   entry.UpdatedAt,
				PreviewURL:  preview,
				DownloadURL: dl,
			})
		}
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].sortOrder != items[j].sortOrder {
			return items[i].sortOrder > items[j].sortOrder
		}
		if items[i].Name != items[j].Name {
			return items[i].Name < items[j].Name
		}
		return items[i].ID < items[j].ID
	})
	return items, nil
}

func strconvItoa(n int) string {
	if n == 0 {
		return "0"
	}
	if n < 0 {
		return "-" + strconvItoa(-n)
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func (s *Store) ListWorkspaceFiles(bot, path string) ([]workspace.Entry, error) {
	if err := s.BotExists(bot); err != nil {
		return nil, err
	}
	return workspace.ListFiles(s.dir, bot, path)
}

func (s *Store) OpenWorkspaceDownloadFile(bot, path string) (*os.File, os.FileInfo, error) {
	if err := s.BotExists(bot); err != nil {
		return nil, nil, err
	}
	return workspace.OpenDownloadFile(s.dir, bot, path, s.limits.WorkspaceFileMaxBytes)
}

func (s *Store) DownloadWorkspaceFile(bot, path string) ([]byte, error) {
	if err := s.BotExists(bot); err != nil {
		return nil, err
	}
	return workspace.DownloadFileWithLimit(s.dir, bot, path, s.limits.WorkspaceFileMaxBytes)
}

func (s *Store) UploadWorkspaceFileFromReader(bot, path string, r io.Reader, sizeHint int64) error {
	if err := s.BotExists(bot); err != nil {
		return err
	}
	return workspace.UploadFileFromReader(s.dir, bot, path, r, sizeHint, s.limits.WorkspaceFileMaxBytes)
}

func (s *Store) UploadWorkspaceFile(bot, path string, data []byte) error {
	if err := s.BotExists(bot); err != nil {
		return err
	}
	return workspace.UploadFileWithLimit(s.dir, bot, path, data, s.limits.WorkspaceFileMaxBytes)
}

// StageMediaToWorkspace copies stored media into bot workspace without full-file RAM buffering, deduplicating identical existing files.
func (s *Store) StageMediaToWorkspace(bot, dst, storageKey string, sizeHint int64) error {
	f, err := s.openMedia(storageKey)
	if err != nil {
		return err
	}
	defer f.Close()
	err = s.UploadWorkspaceFileFromReader(bot, dst, f, sizeHint)
	if !errors.Is(err, workspace.ErrFileExists) {
		return err
	}
	if _, seekErr := f.Seek(0, io.SeekStart); seekErr != nil {
		return err
	}
	same, eqErr := workspace.StreamFilesEqual(s.dir, bot, dst, f, s.limits.WorkspaceFileMaxBytes)
	if eqErr == nil && same {
		return nil
	}
	return err
}

func (s *Store) CreateWorkspaceDirectory(bot, parent, name string) error {
	if err := s.BotExists(bot); err != nil {
		return err
	}
	return workspace.CreateDirectory(s.dir, bot, parent, name)
}

func (s *Store) ReadWorkspaceText(bot, path string) (string, string, error) {
	if err := s.BotExists(bot); err != nil {
		return "", "", err
	}
	return workspace.ReadEditorTextWithLimit(s.dir, bot, path, s.limits.WorkspaceTextEditorMaxBytes)
}

func (s *Store) ReadWorkspaceTextChunk(bot, path string, offsetBytes int64) (content string, totalSize, nextOffset int64, hasMore bool, err error) {
	if err := s.BotExists(bot); err != nil {
		return "", 0, 0, false, err
	}
	return workspace.ReadTextChunk(s.dir, bot, path, offsetBytes, s.limits.WorkspaceToolReadMaxBytes, s.limits.WorkspaceFileMaxBytes)
}

func (s *Store) SaveWorkspaceTextCopy(bot, path, version, name, content string) error {
	if err := s.BotExists(bot); err != nil {
		return err
	}
	return workspace.SaveEditorCopyWithLimit(s.dir, bot, path, version, name, content, s.limits.WorkspaceTextEditorMaxBytes, s.limits.WorkspaceFileMaxBytes)
}
