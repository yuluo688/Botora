package tools

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/cloudwego/eino/components/tool"
	toolutils "github.com/cloudwego/eino/components/tool/utils"
)

const DefaultMaxOutputBytes = 24 * 1024

// Meta describes execution, discovery, and caching semantics for a registered tool.
type Meta struct {
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	Category       string   `json:"category"`
	ReadOnly       bool     `json:"read_only"`
	Core           bool     `json:"core"`
	Hidden         bool     `json:"hidden"`
	Keywords       []string `json:"keywords,omitempty"`
	MaxOutputBytes int      `json:"max_output_bytes,omitempty"`
}

type Entry struct {
	Meta Meta
	Tool tool.BaseTool
}

type SearchResult struct {
	Name        string  `json:"name"`
	Category    string  `json:"category"`
	Description string  `json:"description"`
	ReadOnly    bool    `json:"read_only"`
	Score       float64 `json:"score"`
	Activated   bool    `json:"activated"`
}

// Registry unifies always-on Core tools with on-demand Discoverable tools (BM25 + Regex)
// and monotonic session-level activation so model tool prefixes remain cache-friendly.
type Registry struct {
	mu           sync.RWMutex
	entries      map[string]Entry
	order        []string
	discovered   map[string]bool
	discoveredAt map[string]int // turn index or remaining TTL when TTL > 0
	turn         int
	index        *bm25Index
	indexDirty   bool
}

func NewRegistry() *Registry {
	return &Registry{
		entries:      make(map[string]Entry),
		discovered:   make(map[string]bool),
		discoveredAt: make(map[string]int),
	}
}

// Register adds or updates a tool in canonical insertion order.
func (r *Registry) Register(t tool.BaseTool, meta Meta) error {
	if r == nil || t == nil {
		return nil
	}
	info, err := t.Info(context.Background())
	if err == nil && info != nil {
		if meta.Name == "" {
			meta.Name = info.Name
		}
		if meta.Description == "" {
			meta.Description = info.Desc
		}
	}
	meta.Name = strings.TrimSpace(meta.Name)
	if meta.Name == "" {
		return fmt.Errorf("tool missing name")
	}
	if meta.MaxOutputBytes <= 0 {
		meta.MaxOutputBytes = DefaultMaxOutputBytes
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.entries[meta.Name]; !exists {
		r.order = append(r.order, meta.Name)
	}
	r.entries[meta.Name] = Entry{Meta: meta, Tool: t}
	r.indexDirty = true
	return nil
}

// RegisterAll registers existing base tools using heuristic metadata when explicit metadata is absent.
func (r *Registry) RegisterAll(baseTools []tool.BaseTool, overrides map[string]Meta) error {
	for _, bt := range baseTools {
		if bt == nil {
			continue
		}
		info, err := bt.Info(context.Background())
		if err != nil || info == nil {
			continue
		}
		meta := DefaultMetaForTool(info.Name, info.Desc)
		if ov, ok := overrides[info.Name]; ok {
			meta = ov
			if meta.Name == "" {
				meta.Name = info.Name
			}
			if meta.Description == "" {
				meta.Description = info.Desc
			}
		}
		if err := r.Register(bt, meta); err != nil {
			return err
		}
	}
	return nil
}

// Lookup returns tool metadata and instance if present.
func (r *Registry) Lookup(name string) (Entry, bool) {
	if r == nil {
		return Entry{}, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.entries[name]
	return e, ok
}

// IsReadOnly reports whether toolName can safely execute in parallel with other read-only tools.
func (r *Registry) IsReadOnly(name string) bool {
	if r == nil {
		return HeuristicReadOnly(name)
	}
	r.mu.RLock()
	e, ok := r.entries[name]
	r.mu.RUnlock()
	if ok {
		return e.Meta.ReadOnly
	}
	return HeuristicReadOnly(name)
}

// Activate makes the named non-core tools visible in ActiveTools for the current session/TTL.
func (r *Registry) Activate(names ...string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var activated []string
	for _, n := range names {
		e, ok := r.entries[n]
		if !ok || e.Meta.Hidden {
			continue
		}
		if !r.discovered[n] {
			r.discovered[n] = true
			r.discoveredAt[n] = r.turn
			activated = append(activated, n)
		} else {
			r.discoveredAt[n] = r.turn
		}
	}
	return activated
}

// AdvanceTurn increments turn counter and optionally expires discoverable tools when TTL > 0.
func (r *Registry) AdvanceTurn(ttl int) {
	if r == nil || ttl <= 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.turn++
	for name, seenTurn := range r.discoveredAt {
		if r.turn-seenTurn > ttl {
			delete(r.discovered, name)
			delete(r.discoveredAt, name)
		}
	}
}

// ActiveTools returns Core + currently activated discoverable tools in stable registration order
// plus an optional included discover tool.
func (r *Registry) ActiveTools(extra ...tool.BaseTool) []tool.BaseTool {
	r.mu.RLock()
	out := make([]tool.BaseTool, 0, len(r.order)+len(extra))
	for _, name := range r.order {
		e := r.entries[name]
		if e.Meta.Hidden {
			continue
		}
		if e.Meta.Core || r.discovered[name] {
			out = append(out, e.Tool)
		}
	}
	r.mu.RUnlock()
	return append(out, extra...)
}

// AllTools returns all non-hidden tools in stable order.
func (r *Registry) AllTools() []tool.BaseTool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]tool.BaseTool, 0, len(r.order))
	for _, name := range r.order {
		e := r.entries[name]
		if !e.Meta.Hidden {
			out = append(out, e.Tool)
		}
	}
	return out
}

// HiddenCount returns how many non-hidden discoverable tools are dormant pending discovery.
func (r *Registry) DormantCount() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	n := 0
	for _, name := range r.order {
		e := r.entries[name]
		if !e.Meta.Hidden && !e.Meta.Core && !r.discovered[name] {
			n++
		}
	}
	return n
}

// Search discovers matching tools using BM25 or Regex mode and activates hits if autoActivate is true.
func (r *Registry) Search(query, mode string, limit int, autoActivate bool) ([]SearchResult, error) {
	query = strings.TrimSpace(query)
	if limit <= 0 || limit > 20 {
		limit = 8
	}

	r.mu.Lock()
	if r.indexDirty || r.index == nil {
		docs := make([]Document, 0, len(r.order))
		for _, name := range r.order {
			e := r.entries[name]
			if e.Meta.Hidden {
				continue
			}
			text := strings.Join([]string{e.Meta.Name, e.Meta.Category, e.Meta.Description, strings.Join(e.Meta.Keywords, " ")}, " ")
			docs = append(docs, Document{ID: name, Text: text})
		}
		r.index = newBM25Index(docs)
		r.indexDirty = false
	}

	var results []SearchResult
	if strings.EqualFold(strings.TrimSpace(mode), "regex") && query != "" {
		re, err := regexp.Compile("(?i)" + query)
		if err != nil {
			r.mu.Unlock()
			return nil, fmt.Errorf("正则表达式无效: %w", err)
		}
		for _, name := range r.order {
			e := r.entries[name]
			if e.Meta.Hidden {
				continue
			}
			hay := e.Meta.Name + " " + e.Meta.Category + " " + e.Meta.Description + " " + strings.Join(e.Meta.Keywords, " ")
			if re.MatchString(hay) {
				results = append(results, SearchResult{
					Name:        e.Meta.Name,
					Category:    e.Meta.Category,
					Description: e.Meta.Description,
					ReadOnly:    e.Meta.ReadOnly,
					Score:       1.0,
					Activated:   e.Meta.Core || r.discovered[name],
				})
			}
		}
		sort.Slice(results, func(i, j int) bool { return results[i].Name < results[j].Name })
		if len(results) > limit {
			results = results[:limit]
		}
	} else {
		hits := r.index.search(query, limit)
		var topScore float64
		if len(hits) > 0 {
			topScore = hits[0].Score
		}
		for _, h := range hits {
			if topScore > 0 && h.Score < topScore*0.35 {
				continue
			}
			e, ok := r.entries[h.ID]
			if !ok {
				continue
			}
			results = append(results, SearchResult{
				Name:        e.Meta.Name,
				Category:    e.Meta.Category,
				Description: e.Meta.Description,
				ReadOnly:    e.Meta.ReadOnly,
				Score:       h.Score,
				Activated:   e.Meta.Core || r.discovered[e.Meta.Name],
			})
		}
	}

	if autoActivate {
		for i := range results {
			name := results[i].Name
			if !r.discovered[name] {
				r.discovered[name] = true
				r.discoveredAt[name] = r.turn
			}
			results[i].Activated = true
		}
	}
	r.mu.Unlock()
	return results, nil
}

type toolSearchInput struct {
	Query string `json:"query" jsonschema:"description=要搜索的工具名称、功能关键词或正则表达式"`
	Mode  string `json:"mode,omitempty" jsonschema:"description=搜索模式: bm25(默认) 或 regex"`
	Limit int    `json:"limit,omitempty" jsonschema:"description=最多返回结果数量, 默认 6"`
}

// NewSearchTool creates a built-in on-demand tool discovery helper bound to this registry.
func (r *Registry) NewSearchTool() (tool.InvokableTool, error) {
	return toolutils.InferTool(
		"tool_search",
		"按关键词或正则按需搜索并激活未展开的专用工具（如 MCP、宿主机控制、保管库、定时任务等）。激活后下一轮即可直接调用。",
		func(_ context.Context, in toolSearchInput) (string, error) {
			if strings.TrimSpace(in.Query) == "" {
				return `{"error":"query 不能为空"}`, nil
			}
			hits, err := r.Search(in.Query, in.Mode, in.Limit, true)
			if err != nil {
				return fmt.Sprintf(`{"error":%q}`, err.Error()), nil
			}
			raw, _ := json.Marshal(map[string]any{
				"activated_tools": hits,
				"dormant_count":   r.DormantCount(),
			})
			return string(raw), nil
		},
	)
}

// ArchiveToolOutput persists large tool output in SQLite (when available) and returns
// a compact bounded preview with head/tail + archive ID so model context stays lean.
func ArchiveToolOutput(ctx context.Context, db *sql.DB, taskID, convID, toolName, output string, maxBytes int) string {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxOutputBytes
	}
	if len(output) <= maxBytes {
		return output
	}
	var archiveID string
	if db != nil && taskID != "" {
		var buf [6]byte
		_, _ = rand.Read(buf[:])
		archiveID = "arc-" + hex.EncodeToString(buf[:])
		summary := fmt.Sprintf("%s (%d bytes)", toolName, len(output))
		_, err := db.ExecContext(ctx,
			`INSERT INTO tool_output_archives(id, task_id, conversation_id, tool_name, summary, content, byte_size, created_at) VALUES(?,?,?,?,?,?,?,?)`,
			archiveID, taskID, convID, toolName, summary, output, len(output), time.Now().Unix())
		if err != nil {
			archiveID = ""
		}
	}
	headLen := maxBytes / 2
	tailLen := maxBytes / 4
	head := safeUTF8Prefix(output, headLen)
	tail := safeUTF8Suffix(output, tailLen)
	note := fmt.Sprintf("\n\n... [输出过长，共 %d 字节已省略 %d 字节", len(output), len(output)-len(head)-len(tail))
	if archiveID != "" {
		note += fmt.Sprintf("；完整原文已归档至 archive_id=%s，可按需检索", archiveID)
	}
	note += "] ...\n\n"
	return head + note + tail
}

type readArchiveInput struct {
	ArchiveID string `json:"archive_id" jsonschema:"description=tool_output_archives 的归档 ID"`
	Offset    int    `json:"offset,omitempty" jsonschema:"description=起始字节偏移量，请使用上页返回的 next_offset"`
	Limit     int    `json:"limit,omitempty" jsonschema:"description=读取最大字节数, 默认 8192"`
}

func NewReadArchiveTool(db *sql.DB, taskID string) (tool.InvokableTool, error) {
	return toolutils.InferTool(
		"read_tool_archive",
		"分页读取本任务中已截断归档的工具输出（传入 archive_id）。",
		func(ctx context.Context, in readArchiveInput) (string, error) {
			if db == nil || taskID == "" {
				return `{"error":"未配置归档存储"}`, nil
			}
			offset := max(0, in.Offset)
			limit := in.Limit
			if limit <= 0 || limit > 16384 {
				limit = 8192
			}
			var total int
			var page, toolName string
			err := db.QueryRowContext(ctx, `SELECT tool_name, byte_size, substr(CAST(content AS BLOB),min(?,byte_size)+1,?)
				FROM tool_output_archives WHERE id=? AND task_id=?`, offset, limit+utf8.UTFMax-1, strings.TrimSpace(in.ArchiveID), taskID).
				Scan(&toolName, &total, &page)
			if err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return `{"error":"找不到指定的归档输出"}`, nil
				}
				b, _ := json.Marshal(map[string]string{"error": "读取归档输出失败: " + err.Error()})
				return string(b), nil
			}
			offset = min(offset, total)
			for len(page) > 0 && !utf8.RuneStart(page[0]) {
				page = page[1:]
				offset++
			}
			content := safeUTF8Prefix(page, limit)
			if content == "" && len(page) > 0 {
				// A byte limit smaller than one rune must still advance the cursor.
				_, n := utf8.DecodeRuneInString(page)
				content = page[:n]
			}
			end := offset + len(content)
			raw, _ := json.Marshal(map[string]any{
				"archive_id":  in.ArchiveID,
				"tool_name":   toolName,
				"total_bytes": total,
				"offset":      offset,
				"next_offset": end,
				"has_more":    end < total,
				"content":     content,
			})
			return string(raw), nil
		},
	)
}

func safeUTF8Prefix(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	for maxBytes > 0 && (s[maxBytes]&0xC0) == 0x80 {
		maxBytes--
	}
	return s[:maxBytes]
}

func safeUTF8Suffix(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	start := len(s) - maxBytes
	for start < len(s) && (s[start]&0xC0) == 0x80 {
		start++
	}
	return s[start:]
}

// HeuristicReadOnly determines if a tool is safe to invoke concurrently with read-only peers.
func HeuristicReadOnly(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch lower {
	case "list_workspace_files", "read_workspace_text", "get_host_status",
		"host_list", "host_glob", "host_grep", "host_read",
		"search_public_web", "open_public_page",
		"inspect_browser_workspace", "capture_browser_workspace", "capture_full_browser_workspace",
		"list_bot_schedules", "list_vault_entries", "read_vault_entry",
		"get_delegated_task", "read_older_conversation", "tool_search", "read_tool_archive",
		"memory_search", "context_grep", "skill", "skill_read":
		return true
	}
	if strings.HasPrefix(lower, "mcp__") {
		for _, tok := range []string{"_read", "_get", "_list", "_search", "_find", "_query", "_fetch"} {
			if strings.Contains(lower, tok) {
				return true
			}
		}
		return false
	}
	return false
}

// DefaultMetaForTool classifies tools cleanly into Core (always bound) vs Discoverable.
func DefaultMetaForTool(name, desc string) Meta {
	lower := strings.ToLower(strings.TrimSpace(name))
	ro := HeuristicReadOnly(lower)
	core := false
	cat := "general"

	switch {
	case strings.HasPrefix(lower, "mcp__"):
		cat = "mcp"
		core = false
	case lower == "use_saved_login":
		cat = "vault"
		core = true
	case strings.Contains(lower, "vault") || strings.Contains(lower, "saved_login"):
		cat = "vault"
		core = false
	case strings.Contains(lower, "schedule"):
		cat = "schedule"
		core = false
	case strings.HasPrefix(lower, "host_"):
		cat = "host"
		// Keep primary file/exec ops core when enabled, discover rare UI desktop helpers.
		core = lower == "host_read" || lower == "host_write" || lower == "host_edit" || lower == "host_list" || lower == "host_grep" || lower == "host_exec"
	case strings.Contains(lower, "browser"):
		cat = "browser"
		core = true
	case strings.Contains(lower, "workspace") || strings.Contains(lower, "public_") || strings.Contains(lower, "web"):
		cat = "workspace"
		core = true
	case strings.HasPrefix(lower, "memory_") || strings.HasPrefix(lower, "context_") || lower == "tool_search" || lower == "skill" || lower == "skill_read" || lower == "read_tool_archive":
		cat = "memory"
		core = true
	case strings.Contains(lower, "bot") || strings.Contains(lower, "delegated"):
		cat = "collab"
		core = true
	default:
		core = true
	}
	return Meta{
		Name:        name,
		Description: desc,
		Category:    cat,
		ReadOnly:    ro,
		Core:        core,
	}
}
