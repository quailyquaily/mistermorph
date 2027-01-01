package consolecmd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/configsettings"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/wecom"
	"github.com/spf13/viper"
)

func TestWeComConsoleRegistrationAndWriteOnlySecret(t *testing.T) {
	got, err := normalizeManagedRuntimeKinds([]string{"wecom", "wechat", "WECOM"})
	if err != nil || !slices.Equal(got, []string{"wecom", "plugin:wechat"}) {
		t.Fatalf("managed channels = %v, %v", got, err)
	}
	view, err := configsettings.View([]byte("wecom:\n  bot_id: fixture\n  bot_secret: placeholder-sensitive-value\n"), configsettings.ConsoleFields())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(view)
	if err != nil || strings.Contains(string(raw), "placeholder-sensitive-value") {
		t.Fatal("Console config view disclosed the Bot Secret")
	}
	if revealableSecretPath("wecom.bot_secret") {
		t.Fatal("Bot Secret can be revealed")
	}
}

func TestWeComConsoleRequiresOwnerAuthentication(t *testing.T) {
	s := &server{}
	w := httptest.NewRecorder()
	s.handleWeCom(w, httptest.NewRequest(http.MethodGet, "/settings/wecom", nil))
	if w.Code != http.StatusForbidden {
		t.Fatalf("unauthenticated owner status code = %d", w.Code)
	}
}

type stubWeComApprovalStore struct {
	created int
	records map[string]guard.ApprovalRecord
}

func (s *stubWeComApprovalStore) Create(_ context.Context, rec guard.ApprovalRecord) (string, error) {
	if s.records == nil {
		s.records = make(map[string]guard.ApprovalRecord)
	}
	s.created++
	id := "wecom-apr-1"
	rec.ID = id
	s.records[id] = rec
	return id, nil
}

func (s *stubWeComApprovalStore) Get(_ context.Context, id string) (guard.ApprovalRecord, bool, error) {
	rec, ok := s.records[id]
	return rec, ok, nil
}

func (s *stubWeComApprovalStore) Resolve(_ context.Context, id string, status guard.ApprovalStatus, actor, comment string) error {
	rec := s.records[id]
	rec.Status = status
	rec.Actor = actor
	rec.Comment = comment
	s.records[id] = rec
	return nil
}

func (s *stubWeComApprovalStore) ConsumeApproved(_ context.Context, id string) (guard.ApprovalRecord, error) {
	return s.records[id], nil
}

func TestWeComGuardAuditSinkAndApprovals(t *testing.T) {
	ctx := context.Background()
	stateDir := t.TempDir()
	auditPath := filepath.Join(t.TempDir(), "wecom_guard_audit.jsonl")

	// Baseline: nil sink writes nothing.
	nilGuard := guard.New(guard.Config{Enabled: true}, nil, nil)
	if _, err := nilGuard.Evaluate(ctx, guard.Meta{RunID: "nil"}, guard.Action{Type: guard.ActionOutputPublish, Content: "hello"}); err != nil {
		t.Fatalf("nil sink Evaluate: %v", err)
	}
	if _, err := os.Stat(auditPath); !os.IsNotExist(err) {
		t.Fatalf("nil sink unexpectedly created audit file: %v", err)
	}

	reader := viper.New()
	reader.Set("file_state_dir", stateDir)
	reader.Set("guard.enabled", true)
	reader.Set("guard.redaction.enabled", true)
	reader.Set("guard.approvals.enabled", true)
	reader.Set("guard.audit.jsonl_path", auditPath)

	approvals := &stubWeComApprovalStore{}
	policy, err := newWeComGuard(reader, approvals)
	if err != nil {
		t.Fatalf("newWeComGuard: %v", err)
	}
	defer func() { _ = policy.Close() }()

	if _, err := policy.Evaluate(ctx, guard.Meta{RunID: "wecom-eval"}, guard.Action{Type: guard.ActionOutputPublish, Content: "hello"}); err != nil {
		t.Fatalf("Evaluate output: %v", err)
	}
	pre, err := policy.Evaluate(ctx, guard.Meta{RunID: "wecom-bash"}, guard.Action{
		Type:       guard.ActionToolCallPre,
		ToolName:   "bash",
		ToolParams: map[string]any{"cmd": "pwd"},
	})
	if err != nil {
		t.Fatalf("Evaluate bash pre: %v", err)
	}
	if pre.Decision != guard.DecisionRequireApproval {
		t.Fatalf("bash decision = %s, want %s", pre.Decision, guard.DecisionRequireApproval)
	}
	aprID, err := policy.RequestApproval(ctx, guard.Meta{RunID: "wecom-bash"}, guard.Action{
		Type:       guard.ActionToolCallPre,
		ToolName:   "bash",
		ToolParams: map[string]any{"cmd": "pwd"},
	}, pre, "Run pwd", nil, nil)
	if err != nil {
		t.Fatalf("RequestApproval: %v", err)
	}
	if approvals.created != 1 || aprID != "wecom-apr-1" {
		t.Fatalf("channel approval store not used: created=%d id=%q", approvals.created, aprID)
	}
	if err := policy.ResolveApproval(ctx, aprID, guard.ApprovalApproved, "console:owner", ""); err != nil {
		t.Fatalf("ResolveApproval: %v", err)
	}
	if err := policy.Close(); err != nil {
		t.Fatalf("policy.Close: %v", err)
	}

	raw, err := os.ReadFile(auditPath)
	if err != nil {
		t.Fatalf("read audit file: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) < 3 {
		t.Fatalf("expected audit records for evaluate, approval request, and resolution; got %d lines:\n%s", len(lines), string(raw))
	}
	var foundOutput, foundBash bool
	for _, line := range lines {
		var ev guard.AuditEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("unmarshal audit record %q: %v", line, err)
		}
		if ev.RunID == "wecom-eval" && ev.ActionType == guard.ActionOutputPublish {
			foundOutput = true
		}
		if ev.ApprovalRequestID == aprID && ev.ApprovalStatus == string(guard.ApprovalApproved) {
			foundBash = true
		}
	}
	if !foundOutput || !foundBash {
		t.Fatalf("missing expected audit events: output=%v bashApproval=%v\n%s", foundOutput, foundBash, string(raw))
	}

	// CheckOutput closure also wires and closes the configured audit sink.
	checkPath := filepath.Join(t.TempDir(), "wecom_check_output.jsonl")
	reader.Set("guard.audit.jsonl_path", checkPath)
	_, cfg := wecomConfigFromReader(reader, true)
	if out, err := cfg.CheckOutput(ctx, "clean text"); err != nil || out != "clean text" {
		t.Fatalf("CheckOutput = %q, %v", out, err)
	}
	checkRaw, err := os.ReadFile(checkPath)
	if err != nil || len(strings.TrimSpace(string(checkRaw))) == 0 {
		t.Fatalf("CheckOutput did not write audit record: err=%v bytes=%d", err, len(checkRaw))
	}

	// Unwritable audit path fails closed when guard is enabled.
	blockingFile := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blockingFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	reader.Set("guard.audit.jsonl_path", filepath.Join(blockingFile, "audit.jsonl"))
	if g, err := newWeComGuard(reader, nil); err == nil {
		_ = g.Close()
		t.Fatal("expected error for unwritable guard.audit.jsonl_path")
	}
}

func TestDisabledWeComWithBrokenStateDoesNotCrashConsole(t *testing.T) {
	stateDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(stateDir, "wecom.json"), []byte("{not-valid-json"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Disabled channel with malformed leftover wecom.json must stay stopped,
	// never trigger onFatal, and surface the broken state through channel status.
	disabledReader := viper.New()
	disabledReader.Set("file_state_dir", stateDir)
	fatalCh := make(chan error, 1)
	sup := newManagedRuntimeSupervisor(nil, false, false)
	if err := sup.ReloadConfig(disabledReader); err != nil {
		t.Fatalf("ReloadConfig(disabled): %v", err)
	}
	if err := sup.Start(context.Background(), func(err error) { fatalCh <- err }); err != nil {
		t.Fatalf("Start(disabled): %v", err)
	}
	defer sup.Close()

	select {
	case err := <-fatalCh:
		t.Fatalf("disabled WeCom triggered fatal console error: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if sup.active != nil {
		t.Fatal("disabled WeCom started a managed runtime execution")
	}
	srv := &server{cfg: serveConfig{password: "fixture"}, managed: sup}
	w := httptest.NewRecorder()
	srv.handleWeCom(w, httptest.NewRequest(http.MethodGet, "/settings/wecom", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /settings/wecom status = %d, want %d (body=%s)", w.Code, http.StatusServiceUnavailable, w.Body.String())
	}
	if err := srv.applyWeComRevocation(context.Background(), []byte("console:\n  managed_runtimes: []\n"), []byte("console:\n  managed_runtimes: []\n")); err != nil {
		t.Fatalf("applyWeComRevocation on disabled channel failed: %v", err)
	}

	// Enabled channel with the same broken wecom.json still reports fatal init error.
	enabledReader := viper.New()
	enabledReader.Set("file_state_dir", stateDir)
	enabledReader.Set("console.managed_runtimes", []string{"wecom"})
	enabledFatalCh := make(chan error, 1)
	enabledSup := newManagedRuntimeSupervisor(nil, false, false)
	if err := enabledSup.ReloadConfig(enabledReader); err != nil {
		t.Fatalf("ReloadConfig(enabled): %v", err)
	}
	if err := enabledSup.Start(context.Background(), func(err error) { enabledFatalCh <- err }); err != nil {
		t.Fatalf("Start(enabled): %v", err)
	}
	defer enabledSup.Close()

	select {
	case err := <-enabledFatalCh:
		if err == nil {
			t.Fatal("expected non-nil fatal error for enabled broken WeCom")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("enabled WeCom with broken state did not report fatal init error")
	}
}

func TestWeComStandardToolPolicyAndWorkspaceIsolation(t *testing.T) {
	root, workspaceDir := t.TempDir(), t.TempDir()
	child := filepath.Join(root, "child")
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Mkdir(child, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{root, root}, {root, child}, {child, root}, {alias, root}, {alias, child}, {root, filepath.Join(root, "missing")}} {
		if wecomSeparateDirs(pair[0], pair[1]) {
			t.Fatal("overlapping folders accepted", pair)
		}
	}
	if !wecomSeparateDirs(root, workspaceDir) {
		t.Fatal("separate workspace rejected")
	}

	for _, name := range []string{"chat", "empty-workspace", "overlap", "no-guard", "no-approval", "no-shell", "enabled"} {
		t.Run(name, func(t *testing.T) {
			v := viper.New()
			v.Set("file_state_dir", root)
			v.Set("wecom.confirmed_chat", name == "chat")
			v.Set("guard.enabled", name != "no-guard")
			v.Set("guard.approvals.enabled", name != "no-approval")
			v.Set("tools.bash.enabled", name != "no-shell")
			r := prepareWeCom(v, true, nil)
			dir := workspaceDir
			switch name {
			case "empty-workspace":
				dir = ""
			case "overlap":
				dir = root
			}
			reg, err := wecomTools(v, runtimepaths.Paths{StateDir: root}, dir, r, wecom.Request{})
			if err != nil {
				t.Fatal(err)
			}
			if name == "chat" || name == "empty-workspace" || name == "overlap" {
				if len(reg.All()) != 0 {
					t.Fatalf("unexpected tools registered for %s: %d", name, len(reg.All()))
				}
				return
			}
			read, ok := reg.Get("read_file")
			if !ok {
				t.Fatal("missing workspace read_file")
			}
			if _, err := read.Execute(context.Background(), map[string]any{"path": "../other"}); err == nil {
				t.Fatal("read outside workspace succeeded")
			}
			shell, ok := reg.Get("bash")
			if ok != (name == "enabled") {
				t.Fatalf("bash presence = %v, want %v", ok, name == "enabled")
			}
			if !ok {
				return
			}
			scoped := shell.(scopedWeComBash)
			if len(scoped.tool.InjectedEnvVars) != 0 {
				t.Fatal("unexpected injected env vars on WeCom bash")
			}
			if _, err := shell.Execute(context.Background(), map[string]any{"cmd": "pwd"}); err == nil {
				t.Fatal("unapproved command executed")
			}
			if _, err := scoped.ApprovalPreview(context.Background(), map[string]any{"cmd": "pwd", "keep_running": true}); err == nil {
				t.Fatal("unexpected command parameters accepted")
			}
		})
	}
}

// The Console never issues a pairing code: it only checks one that WeCom
// delivered to the sender, and binding needs the candidate that check named.
func TestWeComConsolePairingActionsGrantNothingWithoutChallenge(t *testing.T) {
	root := t.TempDir()
	channel := wecom.NewRuntime(root, wecom.Config{Bot: "fixture-bot", Secret: "placeholder", Enabled: true}, nil)
	srv := &server{cfg: serveConfig{password: "fixture"}, managed: &managedRuntimeSupervisor{wecom: channel}}
	post := func(body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/settings/wecom", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.handleWeCom(w, req)
		return w
	}
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"removed Console-issued code", `{"action":"pair"}`, http.StatusConflict},
		{"code without a request", `{"action":"pair_code","code":"ABCD-EFGH"}`, http.StatusConflict},
		{"empty code", `{"action":"pair_code"}`, http.StatusConflict},
		{"confirmation without a validated code", `{"action":"confirm","candidate":{"id":"x","bot":"fixture-bot","user":"owner","organization":""}}`, http.StatusConflict},
		{"first writer", `{"action":"confirm","candidate":{"bot":"fixture-bot","user":"owner"}}`, http.StatusConflict},
		{"unknown field", `{"action":"pair_code","code":"ABCD-EFGH","owner":true}`, http.StatusBadRequest},
		{"cancel", `{"action":"pair_cancel"}`, http.StatusOK},
	} {
		w := post(tc.body)
		if w.Code != tc.status {
			t.Fatalf("%s: status = %d (%s)", tc.name, w.Code, w.Body.String())
		}
		if body := w.Body.String(); strings.Contains(body, `"code"`) || strings.Contains(body, "candidate") {
			t.Fatalf("%s: response carries pairing material: %s", tc.name, body)
		}
	}
	w := httptest.NewRecorder()
	srv.handleWeCom(w, httptest.NewRequest(http.MethodGet, "/settings/wecom", nil))
	var view wecom.Status
	if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil || w.Code != http.StatusOK || view.Bound || view.Owner != nil || view.Candidate != nil {
		t.Fatalf("status = %d %s", w.Code, w.Body.String())
	}
	if raw, err := os.ReadFile(filepath.Join(root, "wecom.json")); err == nil && strings.Contains(string(raw), "owner") {
		t.Fatalf("pairing actions wrote a binding: %s", raw)
	}
}
