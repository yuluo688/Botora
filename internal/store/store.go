package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"botora/internal/limits"
)

type signal struct {
	mu sync.Mutex
	ch chan struct{}
}

func (n *signal) wait() <-chan struct{} {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.ch == nil {
		n.ch = make(chan struct{})
	}
	return n.ch
}

func (n *signal) notify() {
	n.mu.Lock()
	if n.ch != nil {
		close(n.ch)
		n.ch = nil
	}
	n.mu.Unlock()
}

type Store struct {
	taskAdmissionPaused atomic.Bool
	sessionMu           sync.Mutex
	sessionWatches      map[string]map[context.Context]context.CancelFunc
	db                  *sql.DB
	rdb                 *sql.DB
	dir                 string
	limits              limits.Limits
	events              signal
	tasks               signal
}

const (
	KindChat       = "chat"
	KindChatBrowse = "chat_browse"
)

type Task struct {
	ID           string            `json:"id"`
	BotID        string            `json:"bot_id"`
	Goal         string            `json:"goal"`
	State        string            `json:"state"`
	Version      int               `json:"version"`
	RunID        string            `json:"run_id,omitempty"`
	Message      string            `json:"message"`
	Notice       string            `json:"notice,omitempty"`
	PendingInput *UserInputPrompt  `json:"pending_input,omitempty"`
	InputReceipt *UserInputReceipt `json:"input_receipt,omitempty"`
	Created      string            `json:"created_at"`
	Updated      string            `json:"updated_at"`
	Site         string            `json:"site,omitempty"`
	Tabs         int               `json:"tabs,omitempty"`
	Automate     bool              `json:"automate,omitempty"`
	Kind         string            `json:"kind"`
}

func (t Task) IsChat() bool {
	return t.Kind == KindChat || t.Kind == KindChatBrowse
}

func (t Task) IsChatOpen() bool { return t.Kind == KindChatBrowse && !t.Automate }

const (
	HostControlStandard = "standard"
	HostControlFull     = "full"
	HostControlOff      = "off"
)

func ValidHostControl(mode string) bool {
	switch strings.TrimSpace(mode) {
	case HostControlStandard, HostControlFull, HostControlOff:
		return true
	default:
		return false
	}
}

func NormalizeHostControl(mode string) string {
	mode = strings.TrimSpace(mode)
	if ValidHostControl(mode) {
		return mode
	}
	return HostControlStandard
}

// ValidReasoningEffort reports whether s is a supported per-Bot reasoning effort value.
func ValidReasoningEffort(s string) bool {
	switch strings.TrimSpace(s) {
	case "", "none", "minimal", "low", "medium", "high", "xhigh", "max":
		return true
	default:
		return false
	}
}

type Bot struct {
	ID              string        `json:"id"`
	Name            string        `json:"name"`
	Role            string        `json:"role"`
	Task            *Task         `json:"task,omitempty"`
	Queued          int           `json:"queued"`
	Preview         string        `json:"preview,omitempty"`
	LastMessage     string        `json:"last_message_at,omitempty"`
	Appearance      BotAppearance `json:"appearance"`
	ModelProviderID string        `json:"model_provider_id,omitempty"`
	ModelID         string        `json:"model_id,omitempty"`
	ReasoningEffort string        `json:"reasoning_effort,omitempty"`
	MCPServers      []string      `json:"mcp_servers,omitempty"`
	Skills          []string      `json:"skills,omitempty"`
	HostControl     string        `json:"host_control,omitempty"`
	Pinned          bool          `json:"pinned"`
	Archived        bool          `json:"archived,omitempty"`
}

type Event struct {
	BotID   string `json:"bot_id,omitempty"`
	GroupID string `json:"group_id,omitempty"`
	ID      int64  `json:"id"`
	TaskID  string `json:"task_id"`
	Type    string `json:"type"`
	Message string `json:"message"`
	Time    string `json:"time"`
}

var ErrConflict = errors.New("任务已变更或状态不允许此操作")
var ErrUpdateInProgress = errors.New("服务正在准备更新，请在重启后重试")

func ID() string {
	var b [24]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func now() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z") }

const dbFilename = "botora.sqlite"

func Open(dir string) (*Store, error) {
	return OpenWithLimits(dir, limits.Default())
}

// OpenReadOnly opens an existing data store without running schema initialization.
func OpenReadOnly(dir string) (*Store, error) {
	file, err := filepath.Abs(filepath.Join(dir, dbFilename))
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(file); err != nil {
		return nil, err
	}
	db, err := openSQLite(file, url.Values{"mode": {"ro"}})
	if err != nil {
		return nil, err
	}
	return &Store{db: db, dir: dir, limits: limits.Default()}, nil
}

// OpenWithLimits opens the SQLite store with explicit capacity limits.
func OpenWithLimits(dir string, l limits.Limits) (*Store, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	file, err := filepath.Abs(filepath.Join(dir, dbFilename))
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_RDONLY, 0600)
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	db, err := openSQLite(file, nil)
	if err != nil {
		return nil, err
	}
	if err := initDB(db, file); err != nil {
		db.Close()
		return nil, err
	}
	if err := ensureGroupIndexes(db); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(`PRAGMA journal_mode=WAL`); err != nil {
		db.Close()
		return nil, err
	}
	rdb, err := openSQLiteReader(file)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, rdb: rdb, dir: dir, limits: l.Normalize()}, nil
}

// Limits returns the active capacity limits configured on the store.
func (s *Store) Limits() limits.Limits {
	if s == nil {
		return limits.Default()
	}
	return s.limits
}

func (s *Store) Close() error {
	if s.rdb != nil {
		return errors.Join(s.rdb.Close(), s.db.Close())
	}
	return s.db.Close()
}

func (s *Store) readDB() *sql.DB {
	if s != nil && s.rdb != nil {
		return s.rdb
	}
	return s.db
}

// DB exposes the underlying SQLite connection for cohesive store sub-modules.
func (s *Store) DB() *sql.DB {
	if s == nil {
		return nil
	}
	return s.db
}

// DataDir returns the store's root data directory.
func (s *Store) DataDir() string {
	if s == nil {
		return ""
	}
	return s.dir
}

// EnsureBotWorkspace returns the Bot's persistent workspace directory, creating it if needed.
func (s *Store) EnsureBotWorkspace(bot string) (string, error) {
	if err := s.BotExists(bot); err != nil {
		return "", err
	}
	dir := filepath.Join(s.dir, "bots", bot, "workspace")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return dir, nil
}

// EventSignal returns a channel closed the next time task_events is updated.
// Callers must obtain the signal before querying Events to avoid lost wakeups.
func (s *Store) EventSignal() <-chan struct{} { return s.events.wait() }

// TaskSignal returns a channel closed when tasks are queued or change state.
// Callers must obtain the signal before claiming work to avoid lost wakeups.
func (s *Store) TaskSignal() <-chan struct{} { return s.tasks.wait() }

func (s *Store) commitEvents(tx *sql.Tx) error {
	if err := tx.Commit(); err != nil {
		return err
	}
	s.events.notify()
	return nil
}

func (s *Store) commitTaskAndEvents(tx *sql.Tx) error {
	if err := tx.Commit(); err != nil {
		return err
	}
	s.events.notify()
	s.tasks.notify()
	return nil
}
