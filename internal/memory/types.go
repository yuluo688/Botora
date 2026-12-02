package memory

const (
	ScopeBot    = "bot"
	ScopeGroup  = "group"
	ScopeUser   = "user"
	ScopeGlobal = "global"

	KindFact       = "fact"
	KindPreference = "preference"
	KindEpisodic   = "episodic"
	KindProcedural = "procedural"
	KindLesson     = "lesson"

	TrustTrusted   = "trusted"
	TrustUntrusted = "untrusted"

	SourceAuto       = "auto"
	SourceManual     = "manual"
	SourceTakeover   = "takeover"
	SourceCompaction = "compaction"
	SourceTool       = "tool"
	SourceLegacy     = "legacy"
)

type Memory struct {
	ID             string   `json:"id"`
	BotID          string   `json:"bot_id,omitempty"`
	GroupID        string   `json:"group_id,omitempty"`
	Scope          string   `json:"scope"`
	Kind           string   `json:"kind"`
	Content        string   `json:"content"`
	Summary        string   `json:"summary,omitempty"`
	Keywords       string   `json:"keywords,omitempty"`
	Entities       []string `json:"entities,omitempty"`
	Embedding      []float32 `json:"-"`
	Importance     float64  `json:"importance"`
	Confidence     float64  `json:"confidence"`
	AccessCount    int64    `json:"access_count"`
	SourceType     string   `json:"source_type"`
	SourceTaskID   string   `json:"source_task_id,omitempty"`
	TrustLevel     string   `json:"trust_level"`
	ContentHash    string   `json:"-"`
	Pinned         bool     `json:"pinned"`
	ExpiresAt      int64    `json:"expires_at,omitempty"`
	ArchivedAt     int64    `json:"archived_at,omitempty"`
	CreatedAt      int64    `json:"created_at"`
	UpdatedAt      int64    `json:"updated_at"`
	LastAccessedAt int64    `json:"last_accessed_at"`
	Score          float64  `json:"score,omitempty"`
}

type Link struct {
	SrcID     string  `json:"src_id"`
	DstID     string  `json:"dst_id"`
	Relation  string  `json:"relation"`
	Weight    float64 `json:"weight"`
	CreatedAt int64   `json:"created_at"`
}

type HistoryEntry struct {
	ID         int64  `json:"id"`
	MemoryID   string `json:"memory_id"`
	Event      string `json:"event"`
	OldContent string `json:"old_content,omitempty"`
	NewContent string `json:"new_content,omitempty"`
	Actor      string `json:"actor"`
	Reason     string `json:"reason,omitempty"`
	CreatedAt  int64  `json:"created_at"`
}

type SearchQuery struct {
	Query           string   `json:"query"`
	BotID           string   `json:"bot_id,omitempty"`
	GroupID         string   `json:"group_id,omitempty"`
	Scopes          []string `json:"scopes,omitempty"`
	Kinds           []string `json:"kinds,omitempty"`
	IncludeGlobal   bool     `json:"include_global,omitempty"`
	IncludeArchived bool     `json:"include_archived,omitempty"`
	Limit           int      `json:"limit,omitempty"`
}
