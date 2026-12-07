package tools

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"botora/internal/store"
	toolutils "github.com/cloudwego/eino/components/tool/utils"
)

func TestRegistryDiscoveryBM25AndRegexCJKAndASCII(t *testing.T) {
	reg := NewRegistry()

	tCore, _ := toolutils.InferTool("list_workspace_files", "列出工作区文件", func(context.Context, struct{}) (string, error) { return "[]", nil })
	tMCP, _ := toolutils.InferTool("mcp__github__create_issue", "在 GitHub 仓库创建 Issue 问题单", func(context.Context, struct{}) (string, error) { return "{}", nil })
	tVault, _ := toolutils.InferTool("save_vault_login", "保存网站账号登录凭据到个人保管库", func(context.Context, struct{}) (string, error) { return "{}", nil })

	_ = reg.Register(tCore, DefaultMetaForTool("list_workspace_files", "列出工作区文件"))
	_ = reg.Register(tMCP, DefaultMetaForTool("mcp__github__create_issue", "在 GitHub 仓库创建 Issue 问题单"))
	_ = reg.Register(tVault, DefaultMetaForTool("save_vault_login", "保存网站账号登录凭据到个人保管库"))

	// Initially only Core tools are active; MCP/Vault remain dormant to save tokens.
	if len(reg.ActiveTools()) != 1 {
		t.Fatalf("expected 1 active core tool, got %d", len(reg.ActiveTools()))
	}
	if reg.DormantCount() != 2 {
		t.Fatalf("expected 2 dormant tools, got %d", reg.DormantCount())
	}

	// Search by Chinese keywords activates matching dormant tool.
	hits, err := reg.Search("个人保管库登录", "bm25", 5, true)
	if err != nil || len(hits) == 0 || hits[0].Name != "save_vault_login" {
		t.Fatalf("CJK BM25 search failed: hits=%+v err=%v", hits, err)
	}
	if len(reg.ActiveTools()) != 2 {
		t.Fatalf("expected save_vault_login to activate, active=%d", len(reg.ActiveTools()))
	}

	// Regex search discovers MCP GitHub tool.
	hits, err = reg.Search("github.*issue", "regex", 5, true)
	if err != nil || len(hits) != 1 || hits[0].Name != "mcp__github__create_issue" {
		t.Fatalf("regex search failed: hits=%+v err=%v", hits, err)
	}
	if len(reg.ActiveTools()) != 3 {
		t.Fatalf("expected all 3 active after discovery, active=%d", len(reg.ActiveTools()))
	}
}

func TestArchiveToolOutputAndReadToolArchive(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.CreateBot("Worker", "Worker", ""); err != nil {
		t.Fatal(err)
	}
	task, err := s.SubmitChat("b1", "req-arc", "test", "")
	if err != nil {
		t.Fatal(err)
	}

	big := strings.Repeat("日志第一段数据记录abcdef\n", 400)
	preview := ArchiveToolOutput(t.Context(), s.DB(), task.ID, "", "host_exec", big, 512)
	if len(preview) >= len(big) || !strings.Contains(preview, "archive_id=arc-") {
		t.Fatalf("expected truncated preview with archive_id, got len=%d preview=%q", len(preview), preview)
	}

	// Extract archive_id and read it back cleanly.
	idx := strings.Index(preview, "archive_id=")
	rest := preview[idx+len("archive_id="):]
	id := strings.Split(rest, "，")[0]

	readTool, err := NewReadArchiveTool(s.DB(), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	res, err := readTool.InvokableRun(t.Context(), `{"archive_id":"`+id+`","offset":0,"limit":256}`)
	if err != nil || !strings.Contains(res, "日志第一段数据记录") {
		t.Fatalf("read archive failed: res=%s err=%v", res, err)
	}
	res, err = readTool.InvokableRun(t.Context(), `{"archive_id":"`+id+`","limit":1}`)
	var page struct {
		Content    string `json:"content"`
		NextOffset int    `json:"next_offset"`
	}
	if err != nil || json.Unmarshal([]byte(res), &page) != nil || page.Content != "日" || page.NextOffset != len("日") {
		t.Fatalf("page did not advance across a multibyte rune: %s (%v)", res, err)
	}
	other, err := s.CreateBot("Other", "Other", "")
	if err != nil {
		t.Fatal(err)
	}
	otherTask, err := s.SubmitChat(other.ID, "req-other", "test", "")
	if err != nil {
		t.Fatal(err)
	}
	otherReader, err := NewReadArchiveTool(s.DB(), otherTask.ID)
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := otherReader.InvokableRun(t.Context(), `{"archive_id":"`+id+`"}`)
	if err != nil || !strings.Contains(foreign, "找不到指定的归档输出") {
		t.Fatalf("archive was visible to another Bot: %s (%v)", foreign, err)
	}
	missingRes, err := readTool.InvokableRun(t.Context(), `{"archive_id":"arc-missing"}`)
	if err != nil || !strings.Contains(missingRes, "找不到指定的归档输出") {
		t.Fatalf("expected missing archive message, got %s (%v)", missingRes, err)
	}
	_ = s.Close()
	dbErrRes, err := readTool.InvokableRun(t.Context(), `{"archive_id":"`+id+`"}`)
	if err != nil || !strings.Contains(dbErrRes, "读取归档输出失败") {
		t.Fatalf("expected DB failure message instead of missing archive, got %s (%v)", dbErrRes, err)
	}
}
