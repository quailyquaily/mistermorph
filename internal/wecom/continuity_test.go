package wecom

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func memoryRevision(t *testing.T, r *Runtime, on bool) string {
	t.Helper()
	v, err := r.View(context.Background())
	if err != nil || v.Memory == nil || v.Memory.Enabled != on || v.Memory.Bot != "fixture-bot" || v.Memory.User != "owner" || v.Memory.Revision == "" {
		t.Fatal("missing or incorrect bound identity", err)
	}
	return v.Memory.Revision
}
func memoryFixture(t *testing.T) *Runtime {
	t.Helper()
	r := webFixture(t)
	r.config.MemoryAvailable = true
	r.config.PrivateReplyTimeout = func(text string) time.Duration {
		if text == "mac help" {
			return 0
		}
		return MaxPrivateInference
	}
	return r
}
func enableMemory(t *testing.T, r *Runtime) {
	t.Helper()
	if err := r.SetMemory(context.Background(), memoryRevision(t, r, false), true); err != nil {
		t.Fatal(err)
	}
}
func TestPrivateMemoryConsent(t *testing.T) {
	ctx := context.Background()
	r := memoryFixture(t)
	b := loadState(t, r.store).Binding.Handle
	off := memoryRevision(t, r, false)
	if r.SetMemory(ctx, "", true) == nil || r.SetMemory(ctx, "stale", true) == nil || r.Control(ctx, "enable_memory", off) == nil {
		t.Fatal("unscoped consent")
	}
	enableMemory(t, r)
	on := memoryRevision(t, r, true)
	if off == on || r.SetMemory(ctx, off, false) == nil || r.initialize(ctx) != nil || memoryRevision(t, r, true) != on || loadState(t, r.store).Binding.Handle != b {
		t.Fatal("changed pairing or lost consent on same-mode restart")
	}
	if r.SetMemory(ctx, on, false) != nil || r.SetMemory(ctx, off, true) == nil || memoryRevision(t, r, false) == off {
		t.Fatal("stale enable replayed")
	}
	enableMemory(t, r)
	if err := r.Control(ctx, "unpair", ""); err != nil {
		t.Fatal(err)
	}
	if v, err := r.View(ctx); err != nil || v.Memory != nil || r.SetMemory(ctx, off, true) == nil {
		t.Fatal("unbound access")
	}
	if err := r.store.bind(ctx, candidate{User: "owner", Bot: "fixture-bot"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if memoryRevision(t, r, false) == off || r.SetMemory(ctx, off, true) == nil {
		t.Fatal("consent carried across pairing")
	}
	enableMemory(t, r)
	r.config.MemoryAvailable = false
	if err := r.initialize(ctx); err != nil || loadState(t, r.store).Binding.memoryConsent != "" {
		t.Fatal("kept consent when disabled")
	}
}

func TestPrivateMemoryLifecycle(t *testing.T) {
	for _, mode := range []string{"normal", "off", "clear", "reconnect", "failed write", "stop", "revoke pending", "mismatch", "generation", "revoke", "expired", "mac help"} {
		t.Run(mode, func(t *testing.T) {
			r := memoryFixture(t)
			ctx := context.Background()
			if mode != "off" {
				enableMemory(t, r)
			}
			n := 0
			r.answer = func(ctx context.Context, q Request) (string, error) {
				n++
				if len(q.History) != 0 || q.Approval != "" {
					t.Error("transcript in action router")
				}
				c, err := r.StartConversation(ctx, q)
				if err != nil {
					return "", err
				}
				wrong := q
				wrong.Text += "x"
				if _, err := r.StartConversation(ctx, wrong); err == nil || r.CheckConversation(ctx, wrong) == nil || r.StartShortcut(ctx, q, func() error { return nil }) == nil {
					t.Error("alteration or Mac grant")
				}
				want := mode != "off" && !(n == 2 && (mode == "revoke pending" || mode == "revoke" || mode == "mac help"))
				if c.Enabled != want || (r.CheckConversation(ctx, q) == nil) != want {
					t.Error("wrong memory access", c.Enabled, want)
				}
				if n == 1 && c.Enabled {
					if len(c.Recent) != 0 || r.StartRelease(ctx, q, MorphRepository, false) != nil || r.StageExchange(ctx, q, "version-sentinel", "notes-sentinel", "") != nil {
						t.Error("could not stage first answer")
					}
				} else if n == 2 && mode == "normal" {
					if len(c.Recent) != 1 || c.Recent[0].Answer != "version-sentinel" || c.Recent[0].Question != "question-sentinel" || c.Recent[0].Changelog != "notes-sentinel" {
						t.Error("didn't inherit exact turn")
					}
				} else if len(c.Recent) != 0 {
					t.Error("unexpected transcript")
				}
				if mode == "mismatch" {
					return "other", nil
				}
				return "version-sentinel", nil
			}
			r.receive(ctx, "session", chatMessage(t, "first", "question-sentinel"))
			r.workers.Wait()
			if len(r.dialog.pairs) != 0 || r.quickReply == nil {
				t.Fatal("committed before write or no reply")
			}
			if mode == "revoke pending" {
				if err := r.SetMemory(ctx, memoryRevision(t, r, true), false); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "stop" {
				if err := r.Control(ctx, "stop", r.owner.id); err != nil {
					t.Fatal(err)
				}
			}
			r.tick(ctx, "session", func(frame) error {
				if mode == "revoke pending" || mode == "stop" {
					t.Error("stale output sent")
				}
				if mode == "failed write" {
					return errors.New("wire")
				}
				return nil
			})
			switch mode {
			case "clear":
				if err := r.Control(ctx, "clear", ""); err != nil {
					t.Fatal(err)
				}
			case "reconnect":
				r.reportConnection(reconnecting)
				r.reportConnection(connected)
				r.generation = "next"
			case "generation":
				r.generation = "different"
			case "revoke":
				if err := r.SetMemory(ctx, memoryRevision(t, r, true), false); err != nil {
					t.Fatal(err)
				}
			case "expired":
				r.dialog.pairs[0].at = time.Now().Add(-25 * time.Hour)
			}
			for _, bad := range []string{"group", "user", "organization", "bot", "quote", "proof"} {
				msg := chatMessage(t, "bad-"+bad, "What changed?")
				switch bad {
				case "group":
					msg.ChatType = "group"
				case "user":
					msg.From.User = "other"
				case "organization":
					org := "other"
					msg.From.Organization = &org
				case "bot":
					msg.Bot = "other"
				case "quote":
					msg.Quote = []byte("{}")
				case "proof":
					msg.Text.Content = "/confirm abcdef"
				}
				r.receive(ctx, r.generation, msg)
				r.workers.Wait()
			}
			if n != 1 {
				t.Fatal("other user or disallowed callback reached model")
			}
			text := "What changed?"
			if mode == "mac help" {
				text = mode
			}
			r.receive(ctx, r.generation, chatMessage(t, "second", text))
			r.workers.Wait()
			if n != 2 {
				t.Fatal("second question missed")
			}
			v, err := r.View(ctx)
			if err != nil {
				t.Fatal(err)
			}
			status, _ := json.Marshal(v)
			data, err := os.ReadFile(r.store.path)
			if err != nil || strings.Contains(string(data), "-sentinel") || strings.Contains(string(status), "-sentinel") || len(loadState(t, r.store).Turns) != 0 {
				t.Error("persisted private payload")
			}
		})
	}
}

func TestPrivateMemoryRevokeDuringInference(t *testing.T) {
	ctx := context.Background()
	r := memoryFixture(t)
	enableMemory(t, r)
	started := make(chan struct{})
	r.answer = func(ctx context.Context, q Request) (string, error) {
		c, err := r.StartConversation(ctx, q)
		if err != nil || !c.Enabled {
			t.Error("not enabled")
		}
		close(started)
		<-ctx.Done()
		return "stale", nil
	}
	r.receive(ctx, "session", chatMessage(t, "first", "hi"))
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("no model")
	}
	if err := r.SetMemory(ctx, memoryRevision(t, r, true), false); err != nil {
		t.Fatal(err)
	}
	r.workers.Wait()
	if r.quickReply != nil || r.owner != nil || len(r.dialog.pairs) > 0 {
		t.Fatal("pending context survived")
	}
}
func TestPrivateDialogBudget(t *testing.T) {
	now := time.Now()
	g := &ownerGrant{memory: "test"}
	d := dialog{consent: g.memory}
	for i := 0; i < 12; i++ {
		d.pairs = append(d.pairs, Exchange{Question: "hello", Answer: "world", at: now})
	}
	recent := d.recent(g, now)
	if len(recent) != 8 {
		t.Fatal("turn limit")
	}
	recent[0].Answer = "tampered"
	if d.recent(g, now)[0].Answer != "world" {
		t.Fatal("aliased history")
	}
	d.pairs[10].Answer = strings.Repeat("文", 9000)
	if len(d.recent(g, now)) != 1 {
		t.Fatal("split or skipped oversized exchange")
	}
}

func TestPrivateMemoryOldReaderAndStaleConsent(t *testing.T) {
	ctx := context.Background()
	r := memoryFixture(t)
	enableMemory(t, r)
	original := loadState(t, r.store).Binding.Handle
	path := r.store.revisionPath + ".memory"
	seal, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, on := range []bool{true, false} {
		if !on {
			if err := r.SetMemory(ctx, memoryRevision(t, r, true), false); err != nil {
				t.Fatal(err)
			}
		}
		data, err := os.ReadFile(r.store.path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(strings.ToLower(string(data)), "memoryconsent") || strings.Contains(string(data), "MemoryRevision") {
			t.Fatal("changed strict format")
		}
		var disk installationState
		dec := json.NewDecoder(strings.NewReader(string(data)))
		dec.DisallowUnknownFields()
		if dec.Decode(&disk) != nil || disk.Binding.Handle != original || disk.Binding.memoryConsent != "" {
			t.Fatal("old reader cannot load pairing")
		}
	}
	if err := os.WriteFile(path, seal, 0600); err != nil {
		t.Fatal(err)
	}
	memoryRevision(t, r, false)
	enableMemory(t, r)
	if err := os.WriteFile(path, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	memoryRevision(t, r, false)
}

func TestMemoryRevocationRemovesSealBeforePairingRestore(t *testing.T) {
	for _, mode := range []string{"revoke", "unpair", "disable", "memories-off", "failed-save"} {
		t.Run(mode, func(t *testing.T) {
			r := memoryFixture(t)
			enableMemory(t, r)
			ctx := context.Background()
			seal := r.store.revisionPath + ".memory"
			if _, err := os.Stat(seal); err != nil {
				t.Fatal(err)
			}
			old := map[string][]byte{}
			for _, path := range []string{r.store.path, r.store.revisionPath} {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				old[path] = data
			}
			var err error
			switch mode {
			case "revoke":
				err = r.SetMemory(ctx, memoryRevision(t, r, true), false)
			case "unpair":
				err = r.Control(ctx, "unpair", "")
			case "disable":
				err = r.store.setEnabled(ctx, false, false)
			case "memories-off":
				r.config.MemoryAvailable = false
				err = r.initialize(ctx)
			case "failed-save":
				r.store.save = func(string, installationState) error { return errors.New("save failed") }
				if !errors.Is(r.SetMemory(ctx, memoryRevision(t, r, true), false), errState) {
					t.Fatal("ambiguous revoke succeeded")
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(seal); !os.IsNotExist(err) {
				t.Fatal("memory consent file survived", err)
			}
			for path, data := range old {
				if err := os.WriteFile(path, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			restored := loadState(t, newStore(filepath.Dir(r.store.path)))
			if restored.Binding == nil || restored.Binding.memoryConsent != "" {
				t.Fatal("old pairing files restored consent or lost pairing")
			}
		})
	}
}

func TestMemoryConsentCleanupDoesNotFollowLinks(t *testing.T) {
	r := memoryFixture(t)
	target := filepath.Join(t.TempDir(), "untouched")
	if err := os.WriteFile(target, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	path := r.store.revisionPath + ".memory"
	if err := os.Symlink(target, path); err != nil {
		t.Skip(err)
	}
	if err := r.store.removeMemoryConsent(); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "keep" {
		t.Fatal("deleted link target")
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := r.store.removeMemoryConsent(); err == nil {
		t.Fatal("expected removal failure")
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		t.Fatal("unexpected directory removal")
	}
}
