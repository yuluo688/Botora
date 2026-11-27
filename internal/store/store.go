package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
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
	db     *sql.DB
	dir    string
	events signal
	tasks  signal
}

const (
	KindFixture    = "fixture"
	KindPreview    = "preview"
	KindPublic     = "public"
	KindChat       = "chat"
	KindChatBrowse = "chat_browse"
	KindProfile    = "profile"
	KindPatch      = "patch"
	KindLesson     = "lesson"
	KindDesktop    = "desktop"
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
	return t.Kind == KindChat || t.Kind == KindChatBrowse || t.Kind == KindPatch || (t.Kind == KindDesktop && t.Automate)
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
	MCPServers      []string      `json:"mcp_servers,omitempty"`
	Skills          []string      `json:"skills,omitempty"`
	HostControl     string        `json:"host_control,omitempty"`
	Pinned          bool          `json:"pinned"`
	Archived        bool          `json:"archived,omitempty"`
}

type Event struct {
	ID      int64  `json:"id"`
	TaskID  string `json:"task_id"`
	Type    string `json:"type"`
	Message string `json:"message"`
	Time    string `json:"time"`
}

var ErrConflict = errors.New("任务已变更或状态不允许此操作")
var ErrQueueFull = errors.New("该 Bot 的待办队列已满，请取消或等待现有任务")

func ID() string {
	var b [24]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func now() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z") }

const (
	dbFilename       = "botora.sqlite"
	legacyDBFilename = "bothub.sqlite"
)

func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	if err := migrateLegacyDBFile(dir); err != nil {
		return nil, err
	}
	file := filepath.Join(dir, dbFilename)
	f, err := os.OpenFile(file, os.O_CREATE|os.O_RDONLY, 0600)
	if err != nil {
		return nil, err
	}
	f.Close()
	// Use a URI so Windows drive letters, Unicode, spaces and literal #/% are
	// preserved. The per-connection PRAGMAs also apply if database/sql reconnects.
	name := filepath.ToSlash(file)
	if filepath.VolumeName(file) != "" && !strings.HasPrefix(name, "/") {
		name = "/" + name
	}
	u := url.URL{Scheme: "file", Path: name, RawQuery: url.Values{"_pragma": {"busy_timeout(3000)", "foreign_keys(ON)", "journal_mode(WAL)"}}.Encode()}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := initDB(db, dir); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, dir: dir}, nil
}

// migrateLegacyDBFile renames an existing legacy bothub.sqlite database (and any
// SQLite WAL/SHM/journal sidecars) to botora.sqlite before opening.
func migrateLegacyDBFile(dir string) error {
	target := filepath.Join(dir, dbFilename)
	if _, err := os.Lstat(target); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	legacy := filepath.Join(dir, legacyDBFilename)
	if _, err := os.Lstat(legacy); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if err := os.Rename(legacy, target); err != nil {
		return err
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		oldSidecar := legacy + suffix
		newSidecar := target + suffix
		if _, err := os.Lstat(oldSidecar); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if _, err := os.Lstat(newSidecar); err == nil {
			continue
		}
		if err := os.Rename(oldSidecar, newSidecar); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) Close() error { return s.db.Close() }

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
