package skill

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"botora/internal/limits"
)

type ContextMode string

const (
	ContextModeFork            ContextMode = "fork"
	ContextModeForkWithContext ContextMode = "fork_with_context"
)

type FrontMatter struct {
	Name        string      `yaml:"name"`
	Description string      `yaml:"description"`
	Context     ContextMode `yaml:"context"`
	Agent       string      `yaml:"agent"`
	Model       string      `yaml:"model"`
}

type Skill struct {
	FrontMatter
	Content       string
	BaseDirectory string
}

type Backend interface {
	List(ctx context.Context) ([]FrontMatter, error)
	Get(ctx context.Context, name string) (Skill, error)
}

var validSkillIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

// Item is the editable and API-serializable representation of one Skill stored in <data_dir>/skills/<id>/SKILL.md.
type Item struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	Enabled       bool   `json:"enabled"`
	Context       string `json:"context,omitempty"`
	Agent         string `json:"agent,omitempty"`
	Model         string `json:"model,omitempty"`
	Content       string `json:"content"`
	BaseDirectory string `json:"base_directory,omitempty"`
	UpdatedAt     string `json:"updated_at,omitempty"`
}

// Store manages SKILL.md files strictly inside Botora's data_dir/skills directory
// and implements eino/adk/middlewares/skill.Backend.
type Store struct {
	mu       sync.RWMutex
	rootDir  string
	maxBytes int64
}

// NewStore returns a Skill store rooted exclusively at <dataDir>/skills using default limits.
func NewStore(dataDir string) (*Store, error) {
	return NewStoreWithLimit(dataDir, limits.Default().SkillMaxBytes)
}

// NewStoreWithLimit returns a Skill store enforcing maxBytes on SKILL.md reads, writes, and installs.
func NewStoreWithLimit(dataDir string, maxBytes int64) (*Store, error) {
	if maxBytes <= 0 {
		maxBytes = limits.Default().SkillMaxBytes
	}
	abs, err := filepath.Abs(strings.TrimSpace(dataDir))
	if err != nil {
		return nil, err
	}
	root := filepath.Join(abs, "skills")
	if err := os.MkdirAll(root, 0755); err != nil {
		return nil, err
	}
	return &Store{rootDir: root, maxBytes: maxBytes}, nil
}

func (s *Store) effectiveMaxBytes() int64 {
	if s != nil && s.maxBytes > 0 {
		return s.maxBytes
	}
	return limits.Default().SkillMaxBytes
}

// ValidID reports whether id is safe for a single directory segment under skills/.
func ValidID(id string) bool {
	return validSkillIDPattern.MatchString(id)
}

func (s *Store) skillFilePath(id string) (dir string, file string, err error) {
	if !ValidID(id) {
		return "", "", errors.New("Skill ID 仅允许字母、数字、点、下划线和连字符，长度 1-64")
	}
	dir = filepath.Join(s.rootDir, id)
	rel, err := filepath.Rel(s.rootDir, dir)
	if err != nil || rel != id {
		return "", "", errors.New("非法的 Skill 路径")
	}
	return dir, filepath.Join(dir, "SKILL.md"), nil
}

type frontMatterDoc struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	Context     string `yaml:"context,omitempty"`
	Agent       string `yaml:"agent,omitempty"`
	Model       string `yaml:"model,omitempty"`
	Enabled     *bool  `yaml:"enabled,omitempty"`
}

// List implements Backend (globally enabled skills only).
func (s *Store) List(_ context.Context) ([]FrontMatter, error) {
	return s.listFrontMatters(nil, false)
}

// Get implements Backend (globally enabled skills only).
func (s *Store) Get(_ context.Context, name string) (Skill, error) {
	return s.getEnabledSkill(nil, false, name)
}

// ForBot returns a skill.Backend scoped strictly to the Bot's allowed skill IDs
// (and still respecting global enabled status).
func (s *Store) ForBot(allowedIDs []string, published ...Item) Backend {
	return &filteredBackend{
		store:     s,
		allowed:   slices.Clone(allowedIDs),
		published: slices.Clone(published),
	}
}

type filteredBackend struct {
	store     *Store
	allowed   []string
	published []Item
}

func (f *filteredBackend) List(_ context.Context) ([]FrontMatter, error) {
	items, err := f.store.listFrontMatters(f.allowed, true)
	if err != nil {
		return nil, err
	}
	for _, published := range f.published {
		items = append(items, toFrontMatter(published))
	}
	return items, nil
}

func (f *filteredBackend) Get(_ context.Context, name string) (Skill, error) {
	for _, item := range f.published {
		if item.Name == name {
			return Skill{FrontMatter: toFrontMatter(item), Content: item.Content}, nil
		}
	}
	return f.store.getEnabledSkill(f.allowed, true, name)
}

func (s *Store) listFrontMatters(allowed []string, filterAllowed bool) ([]FrontMatter, error) {
	if filterAllowed && len(allowed) == 0 {
		return nil, nil
	}
	items, err := s.ListItems()
	if err != nil {
		return nil, err
	}
	out := make([]FrontMatter, 0, len(items))
	for _, it := range items {
		if !it.Enabled || (filterAllowed && !slices.Contains(allowed, it.ID)) {
			continue
		}
		out = append(out, toFrontMatter(it))
	}
	return out, nil
}

func (s *Store) getEnabledSkill(allowed []string, filterAllowed bool, name string) (Skill, error) {
	if filterAllowed && len(allowed) == 0 {
		return Skill{}, fmt.Errorf("skill %q 未启用", name)
	}
	items, err := s.ListItems()
	if err != nil {
		return Skill{}, err
	}
	for _, it := range items {
		if !it.Enabled || (filterAllowed && !slices.Contains(allowed, it.ID)) {
			continue
		}
		if it.Name == name || it.ID == name {
			return Skill{
				FrontMatter:   toFrontMatter(it),
				Content:       it.Content,
				BaseDirectory: it.BaseDirectory,
			}, nil
		}
	}
	return Skill{}, fmt.Errorf("skill %q 不存在或未启用", name)
}

func toFrontMatter(it Item) FrontMatter {
	return FrontMatter{
		Name:        it.Name,
		Description: it.Description,
		Context:     ContextMode(it.Context),
		Agent:       it.Agent,
		Model:       it.Model,
	}
}

// ListItems returns all SKILL.md entries stored in <data_dir>/skills/.
func (s *Store) ListItems() ([]Item, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entries, err := os.ReadDir(s.rootDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []Item{}, nil
		}
		return nil, err
	}
	items := make([]Item, 0, len(entries))
	for _, entry := range entries {
		id := entry.Name()
		if !ValidID(id) || entry.Type()&os.ModeSymlink != 0 || !entry.IsDir() {
			continue
		}
		item, err := s.readItemUnlocked(id)
		if err != nil {
			continue
		}
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].ID < items[j].ID
	})
	return items, nil
}

// GetItem reads a single Skill by directory ID.
func (s *Store) GetItem(id string) (Item, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.readItemUnlocked(id)
}

func (s *Store) readItemUnlocked(id string) (Item, error) {
	dir, file, err := s.skillFilePath(id)
	if err != nil {
		return Item{}, err
	}
	if info, err := os.Lstat(dir); err != nil {
		return Item{}, err
	} else if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return Item{}, errors.New("Skill 目录无效")
	}
	info, err := os.Lstat(file)
	if err != nil {
		return Item{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > s.effectiveMaxBytes() {
		return Item{}, errors.New("Skill 文件无效")
	}
	rawBytes, err := os.ReadFile(file)
	if err != nil {
		return Item{}, err
	}
	doc, body, err := parseSkillMarkdown(string(rawBytes))
	if err != nil {
		return Item{}, err
	}
	name := strings.TrimSpace(doc.Name)
	if name == "" {
		name = id
	}
	enabled := true
	if doc.Enabled != nil {
		enabled = *doc.Enabled
	}
	return Item{
		ID:            id,
		Name:          name,
		Description:   strings.TrimSpace(doc.Description),
		Enabled:       enabled,
		Context:       strings.TrimSpace(doc.Context),
		Agent:         strings.TrimSpace(doc.Agent),
		Model:         strings.TrimSpace(doc.Model),
		Content:       body,
		BaseDirectory: dir,
		UpdatedAt:     info.ModTime().UTC().Format("2006-01-02T15:04:05Z"),
	}, nil
}

// SaveItem creates or overwrites <data_dir>/skills/<id>/SKILL.md.
func (s *Store) SaveItem(in Item) (Item, error) {
	in, err := normalizeItemWithLimit(in, s.effectiveMaxBytes())
	if err != nil {
		return Item{}, err
	}
	dir, file, err := s.skillFilePath(in.ID)
	if err != nil {
		return Item{}, err
	}
	data, err := renderItem(in)
	if err != nil {
		return Item{}, err
	}
	if int64(len(data)) > s.effectiveMaxBytes() {
		return Item{}, fmt.Errorf("SKILL.md 超过 %s 上限", limits.FormatBytes(s.effectiveMaxBytes()))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(dir, 0755); err != nil {
		return Item{}, err
	}
	if err := os.WriteFile(file, data, 0644); err != nil {
		return Item{}, err
	}
	return s.readItemUnlocked(in.ID)
}

func normalizeItem(in Item) (Item, error) {
	return normalizeItemWithLimit(in, limits.Default().SkillMaxBytes)
}

func normalizeItemWithLimit(in Item, maxBytes int64) (Item, error) {
	if maxBytes <= 0 {
		maxBytes = limits.Default().SkillMaxBytes
	}
	in.ID = strings.TrimSpace(in.ID)
	in.Name = strings.TrimSpace(in.Name)
	if in.ID == "" && ValidID(in.Name) {
		in.ID = in.Name
	}
	if in.Name == "" {
		in.Name = in.ID
	}
	if !ValidID(in.ID) {
		return Item{}, errors.New("Skill ID 仅允许字母、数字、点、下划线和连字符，长度 1-64")
	}
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 80 || strings.ContainsFunc(in.Name, unicode.IsControl) {
		return Item{}, errors.New("Skill 名称无效")
	}
	in.Description = strings.TrimSpace(in.Description)
	if in.Description == "" || utf8.RuneCountInString(in.Description) > 400 || strings.ContainsFunc(in.Description, unicode.IsControl) {
		return Item{}, errors.New("Skill 描述不能为空且不超过 400 个字符")
	}
	in.Context = strings.TrimSpace(in.Context)
	switch in.Context {
	case "", "inline", string(ContextModeFork), string(ContextModeForkWithContext):
	default:
		return Item{}, errors.New("Skill context 仅支持留空（inline）、fork 或 fork_with_context")
	}
	if int64(len(in.Content)) > maxBytes || strings.ContainsRune(in.Content, 0) {
		return Item{}, fmt.Errorf("Skill 正文过长（上限 %s）或包含非法字符", limits.FormatBytes(maxBytes))
	}
	in.Agent, in.Model = strings.TrimSpace(in.Agent), strings.TrimSpace(in.Model)
	in.Content = strings.TrimLeft(strings.ReplaceAll(in.Content, "\r\n", "\n"), "\n")
	if in.Content != "" && !strings.HasSuffix(in.Content, "\n") {
		in.Content += "\n"
	}
	return in, nil
}

func renderItem(in Item) ([]byte, error) {
	doc := frontMatterDoc{
		Name:        in.Name,
		Description: in.Description,
		Context:     in.Context,
		Agent:       in.Agent,
		Model:       in.Model,
	}
	if !in.Enabled {
		disabled := false
		doc.Enabled = &disabled
	}
	fmBytes, err := yaml.Marshal(&doc)
	if err != nil {
		return nil, err
	}
	var out strings.Builder
	out.WriteString("---\n")
	out.Write(fmBytes)
	out.WriteString("---\n\n")
	out.WriteString(in.Content)
	return []byte(out.String()), nil
}

// DeleteItem deletes <data_dir>/skills/<id>.
func (s *Store) DeleteItem(id string) error {
	dir, _, err := s.skillFilePath(strings.TrimSpace(id))
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, statErr := os.Lstat(dir); errors.Is(statErr, os.ErrNotExist) {
		return os.ErrNotExist
	}
	return os.RemoveAll(dir)
}

func parseSkillMarkdown(raw string) (frontMatterDoc, string, error) {
	normalized := strings.ReplaceAll(strings.TrimPrefix(raw, "\uFEFF"), "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return frontMatterDoc{}, "", errors.New("SKILL.md 缺少 YAML frontmatter")
	}
	rest := normalized[len("---\n"):]
	idx := strings.Index(rest, "\n---\n")
	endCut := "\n---\n"
	if idx < 0 {
		if strings.HasSuffix(rest, "\n---") {
			endCut = "\n---"
			idx = len(rest) - len(endCut)
		}
	}
	if idx < 0 {
		return frontMatterDoc{}, "", errors.New("SKILL.md frontmatter 缺少结束分隔符 ---")
	}
	fmRaw := rest[:idx]
	body := strings.TrimPrefix(rest[idx+len(endCut):], "\n")

	var doc frontMatterDoc
	if err := yaml.Unmarshal([]byte(fmRaw), &doc); err != nil {
		return frontMatterDoc{}, "", fmt.Errorf("解析 SKILL.md frontmatter 失败: %w", err)
	}
	return doc, body, nil
}
