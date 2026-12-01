package tasks

import (
	"encoding/json"
	"strings"
	"testing"

	"botora/internal/appsettings"
	"botora/internal/store"
)

func newVaultTestRun(t *testing.T) (*Service, *store.Store, *appsettings.Vault, *assistantRun) {
	t.Helper()
	svc, db, r, a := newHostTestRun(t, store.HostControlOff)
	vaultDir := t.TempDir()
	vault := appsettings.NewVault(db, vaultDir)
	nextOpt := *r.opt
	nextOpt.Vault = &vault
	nextOpt.WebsiteVault = vault.WebsiteVault()
	r.opt = &nextOpt
	return svc, db, &vault, a
}

func TestVaultToolsReadWritePersonalAndLogin(t *testing.T) {
	_, _, vault, a := newVaultTestRun(t)
	tools := testToolsMap(t, a)
	for _, name := range []string{"list_vault_entries", "read_vault_entry", "write_vault_entry", "save_vault_login"} {
		if tools[name] == nil {
			t.Fatalf("missing vault tool %q", name)
		}
	}

	// 1. Create a personal Vault record via AI tool.
	createdRaw, err := tools["write_vault_entry"].InvokableRun(t.Context(), `{"name":"收件资料","fields":[{"label":"姓名","value":"张三"},{"label":"邮箱","value":"alice@example.com"}]}`)
	if err != nil {
		t.Fatalf("write_vault_entry create failed: %v", err)
	}
	var created struct {
		Saved    bool   `json:"saved"`
		Category string `json:"category"`
		ID       string `json:"id"`
		Name     string `json:"name"`
		Revision int    `json:"revision"`
	}
	if err := json.Unmarshal([]byte(createdRaw), &created); err != nil || !created.Saved || created.ID == "" || created.Revision != 1 || created.Name != "收件资料" {
		t.Fatalf("unexpected write_vault_entry create output: %s (%v)", createdRaw, err)
	}

	// 2. Save a website login via AI tool (resolving credential ref and scrubbing password).
	a.rememberInputCredentials(map[string]string{"botora-credential-ref1": "super-secret-pw"})
	loginRaw, err := tools["save_vault_login"].InvokableRun(t.Context(), `{"name":"内网门户","login_url":"https://portal.example/login","username":"alice","password":"botora-credential-ref1"}`)
	if err != nil {
		t.Fatalf("save_vault_login failed: %v", err)
	}
	if strings.Contains(loginRaw, "super-secret-pw") || strings.Contains(loginRaw, "alice") {
		t.Fatalf("save_vault_login echoed credentials: %s", loginRaw)
	}
	var loginSaved struct {
		Saved    bool   `json:"saved"`
		ID       string `json:"id"`
		Revision int    `json:"revision"`
	}
	if err := json.Unmarshal([]byte(loginRaw), &loginSaved); err != nil || !loginSaved.Saved || loginSaved.ID == "" {
		t.Fatalf("unexpected save_vault_login output: %s (%v)", loginRaw, err)
	}

	// 3. List Vault entries.
	listRaw, err := tools["list_vault_entries"].InvokableRun(t.Context(), `{}`)
	if err != nil {
		t.Fatalf("list_vault_entries failed: %v", err)
	}
	if !strings.Contains(listRaw, created.ID) || !strings.Contains(listRaw, "收件资料") || !strings.Contains(listRaw, "内网门户") {
		t.Fatalf("unexpected list_vault_entries output: %s", listRaw)
	}
	if strings.Contains(listRaw, "super-secret-pw") || strings.Contains(listRaw, "alice@example.com") {
		t.Fatalf("list_vault_entries leaked field or secret values: %s", listRaw)
	}

	// 4. Read personal entry by exact name (and id), and verify login read never leaks passwords.
	readByNameRaw, err := tools["read_vault_entry"].InvokableRun(t.Context(), `{"name":"收件资料"}`)
	if err != nil {
		t.Fatalf("read_vault_entry by name failed: %v", err)
	}
	if !strings.Contains(readByNameRaw, "alice@example.com") || !strings.Contains(readByNameRaw, `"untrusted_data":true`) {
		t.Fatalf("unexpected read_vault_entry output: %s", readByNameRaw)
	}

	readLoginRaw, err := tools["read_vault_entry"].InvokableRun(t.Context(), `{"id":"`+loginSaved.ID+`"}`)
	if err != nil {
		t.Fatalf("read_vault_entry on login failed: %v", err)
	}
	if strings.Contains(readLoginRaw, "super-secret-pw") || !strings.Contains(readLoginRaw, "use_saved_login") {
		t.Fatalf("login read output unsafe or missing note: %s", readLoginRaw)
	}

	// 5. Update the personal entry using id + revision, even after read_vault_entry marked local taint.
	if !a.isUntrustedTainted() || a.isExternalTainted() {
		t.Fatalf("expected only local untrusted taint after read_vault_entry: untrusted=%v external=%v", a.isUntrustedTainted(), a.isExternalTainted())
	}
	updatedRaw, err := tools["write_vault_entry"].InvokableRun(t.Context(), `{"id":"`+created.ID+`","revision":1,"name":"收件资料","fields":[{"label":"姓名","value":"张三"},{"label":"邮箱","value":"bob@example.com"}]}`)
	if err != nil {
		t.Fatalf("write_vault_entry update failed: %v", err)
	}
	if !strings.Contains(updatedRaw, `"revision":2`) {
		t.Fatalf("expected revision 2 after update, got: %s", updatedRaw)
	}
	stored, err := vault.PersonalVaultEntry(t.Context(), created.ID)
	if err != nil || len(stored.Fields) != 2 || stored.Fields[1].Value != "bob@example.com" {
		t.Fatalf("persisted entry mismatch: %+v (%v)", stored, err)
	}
}

func TestVaultToolsRequireConfirmationWhenExternallyTainted(t *testing.T) {
	svc, db, vault, a := newVaultTestRun(t)
	saved, err := vault.SavePersonalVaultEntry(t.Context(), appsettings.PersonalVaultEntry{
		PersonalVaultSummary: appsettings.PersonalVaultSummary{Name: "敏感备忘"},
		Fields:               []appsettings.PersonalVaultField{{Label: "口令", Value: "vault-only-value"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	a.taintedExternal.Store(true)
	approveAndVerify := func(name, argsJSON string) string {
		t.Helper()
		tools := testToolsMap(t, a)
		out, err := tools[name].InvokableRun(t.Context(), argsJSON)
		if err != nil || !strings.Contains(out, `"waiting_for_user_confirmation":true`) {
			t.Fatalf("%s did not pause for confirmation while externally tainted: out=%s err=%v", name, out, err)
		}
		if name == "read_vault_entry" && strings.Contains(out, "vault-only-value") {
			t.Fatalf("tainted read_vault_entry leaked field value before approval: %s", out)
		}
		cur, err := db.Task(a.r.t.ID)
		if err != nil || cur.State != "waiting_user" || cur.PendingInput == nil {
			t.Fatalf("expected waiting_user confirmation prompt, got %+v err=%v", cur, err)
		}
		if _, err := svc.SubmitTaskInput(a.r.t.ID, cur.Version, store.UserInputSubmission{
			PromptID:        cur.PendingInput.PromptID,
			SelectedOptions: []string{"approve"},
		}); err != nil {
			t.Fatalf("SubmitTaskInput failed: %v", err)
		}
		tools = testToolsMap(t, a)
		out2, err := tools[name].InvokableRun(t.Context(), argsJSON)
		if err != nil || strings.Contains(out2, `"waiting_for_user_confirmation":true`) || strings.Contains(out2, `"error"`) {
			t.Fatalf("%s failed after approval: out=%s err=%v", name, out2, err)
		}
		return out2
	}

	readOut := approveAndVerify("read_vault_entry", `{"id":"`+saved.ID+`"}`)
	if !strings.Contains(readOut, "vault-only-value") {
		t.Fatalf("approved read_vault_entry missing value: %s", readOut)
	}
	writeOut := approveAndVerify("write_vault_entry", `{"name":"外部抓取资料","fields":[{"label":"标题","value":"条目内容"}]}`)
	if !strings.Contains(writeOut, `"saved":true`) {
		t.Fatalf("approved write_vault_entry did not save: %s", writeOut)
	}
}
