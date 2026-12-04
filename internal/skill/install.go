package skill

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"botora/internal/limits"
)

var ErrSkillExists = errors.New("Skill ID 已存在，且内容或启用状态不同，请使用另一个 ID")

// FromMarkdown prepares the SKILL.md definition for installation and review using default capacity limits.
func FromMarkdown(id, raw string) (Item, error) {
	return FromMarkdownWithLimit(id, raw, limits.Default().SkillMaxBytes)
}

// FromMarkdownWithLimit prepares the SKILL.md definition with an explicit byte limit.
func FromMarkdownWithLimit(id, raw string, maxBytes int64) (Item, error) {
	if maxBytes <= 0 {
		maxBytes = limits.Default().SkillMaxBytes
	}
	if int64(len(raw)) > maxBytes || !utf8.ValidString(raw) {
		return Item{}, fmt.Errorf("SKILL.md 必须是 UTF-8 文本且不超过 %s", limits.FormatBytes(maxBytes))
	}
	doc, body, err := parseSkillMarkdown(raw)
	if err != nil {
		return Item{}, err
	}
	if strings.TrimSpace(doc.Name) == "" || strings.TrimSpace(body) == "" {
		return Item{}, errors.New("SKILL.md 必须包含 name、description 和技能正文")
	}
	return normalizeItem(Item{
		ID: id, Name: doc.Name, Description: doc.Description, Context: doc.Context,
		Agent: doc.Agent, Model: doc.Model, Content: body, Enabled: true,
	})
}

// SameDefinition ignores metadata from the filesystem when comparing an installed Skill.
func (i Item) SameDefinition(other Item) bool {
	i.BaseDirectory, i.UpdatedAt = "", ""
	other.BaseDirectory, other.UpdatedAt = "", ""
	return i == other
}

// InstallItem binds the supplied definition without overwriting existing files.
// A matching definition can be reused after an interrupted install or by another Bot.
func (s *Store) InstallItem(in Item, bind func(created bool) error) error {
	data, err := renderItem(in)
	if err != nil {
		return err
	}
	if int64(len(data)) > s.effectiveMaxBytes() {
		return fmt.Errorf("生成的 SKILL.md 超过 %s", limits.FormatBytes(s.effectiveMaxBytes()))
	}
	if _, _, err := s.skillFilePath(in.ID); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	root, err := os.OpenRoot(s.rootDir)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Mkdir(in.ID, 0755); errors.Is(err, os.ErrExist) {
		entries, listErr := os.ReadDir(s.rootDir)
		if listErr != nil {
			return listErr
		}
		if !slices.ContainsFunc(entries, func(entry os.DirEntry) bool { return entry.Name() == in.ID && entry.IsDir() }) {
			return ErrSkillExists
		}
		old, err := s.readItemUnlocked(in.ID)
		if err != nil || !old.SameDefinition(in) {
			return ErrSkillExists
		}
		return bind(false)
	} else if err != nil {
		return err
	}
	file := filepath.Join(in.ID, "SKILL.md")
	f, err := root.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return errors.Join(err, root.Remove(in.ID))
	}
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
		return errors.Join(err, root.Remove(file), root.Remove(in.ID))
	}
	if err := bind(true); err != nil {
		return errors.Join(err, root.Remove(file), root.Remove(in.ID))
	}
	return nil
}
