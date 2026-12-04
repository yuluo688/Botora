package appsettings

import (
	"context"
	"crypto/cipher"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"botora/internal/store"
)

var ErrPersonalVaultDetails = errors.New("请填写资料名称和至少一个完整字段，每条资料最多保存 16 个字段")

type PersonalVaultField struct {
	Label string `json:"label" jsonschema:"required" jsonschema_description:"Field label, max 40 chars"`
	Value string `json:"value" jsonschema:"required" jsonschema_description:"Field value, max 1024 chars"`
}

type PersonalVaultSummary struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Revision int    `json:"revision"`
}

type PersonalVaultEntry struct {
	PersonalVaultSummary
	Fields []PersonalVaultField `json:"fields"`
}

type personalVaultContent struct {
	Name   string               `json:"name"`
	Fields []PersonalVaultField `json:"fields"`
}

func (v Vault) PersonalVaultEntries(ctx context.Context) ([]PersonalVaultSummary, error) {
	records, err := v.db.PersonalVaultEntries(ctx)
	if err != nil {
		return nil, err
	}
	entries := make([]PersonalVaultSummary, 0, len(records))
	if len(records) == 0 {
		return entries, nil
	}
	gcm, err := v.cipher(false)
	if err != nil {
		return nil, err
	}
	for _, record := range records {
		var title struct {
			Name string `json:"name"`
		}
		if err := openPersonalVaultContent(gcm, record, &title); err != nil {
			return nil, err
		}
		entries = append(entries, PersonalVaultSummary{ID: record.ID, Name: title.Name, Revision: record.Revision})
	}
	return entries, nil
}

func (v Vault) PersonalVaultEntry(ctx context.Context, id string) (PersonalVaultEntry, error) {
	record, err := v.db.PersonalVaultEntry(ctx, id)
	if err != nil {
		return PersonalVaultEntry{}, err
	}
	gcm, err := v.cipher(false)
	if err != nil {
		return PersonalVaultEntry{}, err
	}
	var content personalVaultContent
	if err := openPersonalVaultContent(gcm, record, &content); err != nil {
		return PersonalVaultEntry{}, err
	}
	return PersonalVaultEntry{
		PersonalVaultSummary: PersonalVaultSummary{ID: record.ID, Name: content.Name, Revision: record.Revision},
		Fields:               content.Fields,
	}, nil
}

func (v Vault) SavePersonalVaultEntry(ctx context.Context, entry PersonalVaultEntry) (PersonalVaultSummary, error) {
	entry.Name = strings.TrimSpace(entry.Name)
	if !validPersonalVaultText(entry.Name, 80) || len(entry.Fields) == 0 || len(entry.Fields) > 16 {
		return PersonalVaultSummary{}, ErrPersonalVaultDetails
	}
	fields := slices.Clone(entry.Fields)
	for i, field := range fields {
		field.Label = strings.TrimSpace(field.Label)
		if !validPersonalVaultText(field.Label, 40) || strings.TrimSpace(field.Value) == "" ||
			!utf8.ValidString(field.Value) || utf8.RuneCountInString(field.Value) > 1024 ||
			strings.ContainsFunc(field.Value, func(r rune) bool {
				return unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r'
			}) {
			return PersonalVaultSummary{}, ErrPersonalVaultDetails
		}
		fields[i] = field
	}
	gcm, err := v.cipher(entry.Revision == 0)
	if err != nil {
		return PersonalVaultSummary{}, err
	}
	data, err := json.Marshal(personalVaultContent{Name: entry.Name, Fields: fields})
	if err != nil {
		return PersonalVaultSummary{}, err
	}
	defer clear(data)
	if entry.ID == "" {
		entry.ID = store.ID()
	}
	entry.Revision++
	record := store.SealedPersonalVaultEntry{ID: entry.ID, Revision: entry.Revision}
	record.Ciphertext = gcm.Seal(nil, nil, data, personalVaultAAD(record))
	if err := v.db.SavePersonalVaultEntry(ctx, record); err != nil {
		return PersonalVaultSummary{}, err
	}
	return entry.PersonalVaultSummary, nil
}

func openPersonalVaultContent(gcm cipher.AEAD, record store.SealedPersonalVaultEntry, dst any) error {
	data, err := gcm.Open(nil, nil, record.Ciphertext, personalVaultAAD(record))
	if err != nil {
		return err
	}
	defer clear(data)
	return json.Unmarshal(data, dst)
}

func personalVaultAAD(record store.SealedPersonalVaultEntry) []byte {
	return []byte("botora/personal-vault/v1\x00" + record.ID + "\x00" + strconv.Itoa(record.Revision))
}

func validPersonalVaultText(value string, limit int) bool {
	return value != "" && utf8.ValidString(value) && utf8.RuneCountInString(value) <= limit && !strings.ContainsFunc(value, unicode.IsControl)
}
