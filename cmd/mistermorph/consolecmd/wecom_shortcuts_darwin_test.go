package consolecmd

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/wecom"
	"github.com/spf13/viper"
	"golang.org/x/sys/unix"
)

func TestWeComShortcutPolicy(t *testing.T) {
	for input, expected := range map[string]string{
		"Hello Morph": "chat", "Can you explain uptime?": "chat", "disk space": "space", "查看 ~/Documents/hello.txt": "check", "uptime": "uptime", "open Calculator": "calculator", "打开日历": "calendar", "open Taobao 123456789012": "taobao", "open https://item.taobao.com/item.htm?id=123456789012": "taobao", "open ~/note.txt": "read", "read ~/a.txt": "read", "list ~/": "list", "open https://example.com": "blocked", "open taobao -1": "blocked", "open taobao 1;echo hi": "blocked", "open Calendar\nopen Calculator": "blocked", "open Taobao https://item.taobao.com/item.htm?id=7&x=z": "blocked", "run something": "blocked", "@Sam hi": "blocked",
	} {
		if got := parseShortcut(input); got.name != expected {
			t.Errorf("%q: got %q", input, got.name)
		}
	}
	args, err := shortcutLaunch(parseShortcut("open taobao 123456789012"))
	if err != nil || len(args) != 3 || args[1] != "/Applications/Google Chrome.app" || args[2] != "https://item.taobao.com/item.htm?id=123456789012" {
		t.Fatal(args, err)
	}
	for _, arg := range []string{"anything", "7?next=x", "https://item.taobao.com/item.htm?id=7", "0", "7\n"} {
		if _, err := shortcutLaunch(weComShortcut{"taobao", arg}); err == nil {
			t.Fatal("invalid target")
		}
	}
	for _, a := range []string{"space", "uptime"} {
		if text, wait, err := startMacShortcut(context.Background(), runtimepaths.Paths{}, weComShortcut{name: a}, nil); err != nil || text == "" || wait != nil {
			t.Fatal(a, err)
		}
	}
	v := viper.New()
	v.Set("file_state_dir", t.TempDir())
	v.Set("file_cache_dir", t.TempDir())
	v.Set("wecom.owner_workspace", t.TempDir())
	for _, flag := range []string{"wecom.confirmed_owner", "wecom.hands_free", "wecom.hands_free_files", "wecom.host_actions", "wecom.freshness_verified", "guard.enabled", "guard.redaction.enabled", "guard.approvals.enabled", "tools.bash.enabled"} {
		v.Set(flag, true)
	}
	v.Set("wecom.verified_proactive_limit", 4096)
	r := prepareWeCom(v, true, nil)
	if !r.HandsFree() || r.HandsFreeMac() || r.HandsFreeFiles() {
		t.Fatal("pilot flag granted host access")
	}
	v.Set("wecom.hands_free_time_verified", true)
	r = prepareWeCom(v, true, nil)
	if !r.HandsFreeMac() || r.HandsFreeFiles() {
		t.Fatal("empty manifest granted file access")
	}
	v.Set("wecom.hands_free_text_shares", []string{strings.Repeat("a", 64) + "  ~/Documents/note.txt"})
	r = prepareWeCom(v, true, nil)
	reg, err := wecomTools(v, runtimepaths.Paths{}, t.TempDir(), r, wecom.Request{})
	if err != nil || !r.HandsFreeFiles() || len(reg.All()) != 0 || r.DelayedDeliveryAvailable() {
		t.Fatal("inherited tool", err)
	}
	if changed, err := wecomChatChanged([]byte("wecom: {confirmed_owner: true}"), []byte("wecom: {confirmed_owner: true, hands_free: true}")); err != nil || !changed {
		t.Fatal("mode was not revoked")
	}
}

func TestWeComPersonalPreviews(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	paths := runtimepaths.Paths{StateDir: filepath.Join(root, "state"), CacheDir: filepath.Join(root, "cache")}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"state", "cache", "Documents", "Notes", "Library", ".ssh", "notes.app"} {
		must(os.Mkdir(filepath.Join(root, name), 0700))
	}
	for _, name := range []string{"state/a.txt", "cache/a.txt", "Documents/note.txt", "Documents/bank.csv", "Documents/medical.txt", "Documents/ordinary.txt", "Notes/test.md", ".ssh/a.txt", ".env", "Library/file.txt", "notes.app/data.txt", "secret.txt", ".hidden.txt", "notes.pdf", "notes.sh", "binary.txt", "long.txt", "double.txt", "invisible.txt"} {
		body := "example 你好"
		if name == "long.txt" {
			body = strings.Repeat("a", previewBytes+1)
		}
		if name == "binary.txt" {
			body = "abc\x00xyz"
		}
		must(os.WriteFile(filepath.Join(root, name), []byte(body), 0600))
	}
	must(os.Link(filepath.Join(root, "double.txt"), filepath.Join(root, "again.txt")))
	must(unix.Chflags(filepath.Join(root, "invisible.txt"), unix.UF_HIDDEN))
	must(os.Symlink(filepath.Join(root, "Documents"), filepath.Join(root, "alias")))
	must(os.Symlink(filepath.Join(root, "state/a.txt"), filepath.Join(root, "alias.txt")))
	must(unix.Mkfifo(filepath.Join(root, "pipe.txt"), 0600))
	hash := sha256.Sum256([]byte("example 你好"))
	shares := weComShares{"~/Documents/note.txt": hash, "~/Notes/test.md": hash}
	preview := func(verb, rel string) (string, error) {
		return weComPreview(ctx, root, paths, weComShortcut{verb, "~/" + rel}, shares)
	}
	for verb, expect := range map[string]string{"read": "example 你好", "check": "bytes"} {
		if got, err := preview(verb, "Documents/note.txt"); err != nil || !strings.Contains(got, expect) {
			t.Fatalf("%s: %q %v", verb, got, err)
		}
	}
	listing, err := preview("list", "")
	must(err)
	if !strings.Contains(listing, "Notes/") || !strings.Contains(listing, "Documents/") || strings.Contains(listing, "state") || strings.Contains(listing, "cache") || strings.Contains(listing, "alias") || strings.Contains(listing, ".ssh") {
		t.Fatal(listing)
	}
	if names, err := preview("list", "Documents"); err != nil || names != "Shared names (not a live folder):\nnote.txt" {
		t.Fatal("unshared metadata leaked", names, err)
	}
	if got, err := preview("read", "Notes/test.md"); err != nil || !strings.Contains(got, "example 你好") {
		t.Fatal("second folder unavailable")
	}
	for _, rel := range []string{"Documents/bank.csv", "Documents/medical.txt", "Documents/ordinary.txt", "Documents/Note.txt", "Documents/note.txt/..", "Library", "state"} {
		for _, verb := range []string{"list", "check", "read"} {
			if got, err := preview(verb, rel); err == nil || got != "" {
				t.Errorf("%s leaked %s", verb, rel)
			}
		}
	}
	must(os.WriteFile(filepath.Join(root, "Documents/note.txt"), []byte("private record"), 0600))
	for _, verb := range []string{"read", "check"} {
		if got, err := preview(verb, "Documents/note.txt"); err == nil || got != "" {
			t.Error("file changed after approval")
		}
	}
	for _, name := range []string{"../outside", "Documents/../state/a.txt", "cache/a.txt", "state/a.txt", ".ssh/a.txt", ".env", "Library/file.txt", "notes.app/data.txt", "secret.txt", ".hidden.txt", "notes.pdf", "notes.sh", "binary.txt", "long.txt", "double.txt", "again.txt", "alias.txt", "alias/note.txt", "invisible.txt", "pipe.txt", "/Documents/note.txt", "Documents//note.txt"} {
		shares["~/"+name] = hash // Even a matching grant cannot bypass descriptor fences.
		if got, err := preview("read", name); err == nil || got != "" {
			t.Errorf("read %q", name)
		}
	}
}

func TestWeComVersionedShareConfig(t *testing.T) {
	const key = "wecom.hands_free_text_shares"
	digest := strings.Repeat("c", 64)
	line := digest + "  ~/Notes/hello world.txt"
	other := digest + "  ~/Other/notes.md"
	v := viper.New()
	v.Set("wecom.hands_free_files", true)
	for _, value := range []any{line, []string{line, line}, []string{line, "bad"}, []string{digest + "  ~/Documents/*.txt"}, []any{line, 23}, []string{digest + "  ~/Library/notes.txt"}, []string{digest + "  ~/Notes/../n.txt"}, []string{digest + "  ~/notes"}, []string{digest + "  /notes.txt"}, []string{digest + "  ~/notes.txt\n"}, []string{digest + "  ~/"}, []string{strings.Repeat("z", 64) + "  ~/notes.txt"}} {
		v.Set(key, value)
		if shares, id := configuredWeComShares(v); len(shares) > 0 || id != "" {
			t.Fatal("invalid manifest accepted", value)
		}
	}
	v.Set(key, []string{line, other})
	shares, id := configuredWeComShares(v)
	if id == "" || len(shares) != 2 {
		t.Fatal("missing share")
	}
	v.Set(key, []string{other, line})
	if _, id2 := configuredWeComShares(v); id2 != id {
		t.Fatal("order mattered")
	}
	v.Set("wecom.hands_free_files", false)
	if s, id := configuredWeComShares(v); len(s) > 0 || id != "" {
		t.Fatal("disabled files inherited")
	}
	cfg := func(s string) []byte {
		return []byte(fmt.Sprintf("wecom:\n  hands_free_files: true\n  hands_free_text_shares:\n    - %q\n", s))
	}
	for _, next := range []string{other, "", strings.Replace(line, "c", "b", 1)} {
		if changed, err := wecomChatChanged(cfg(line), cfg(next)); err != nil || !changed {
			t.Fatal("manifest change did not revoke", err)
		}
	}
	if changed, err := wecomChatChanged(nil, []byte("wecom: {hands_free_time_verified: true}")); err != nil || !changed {
		t.Fatal("time attestation change did not revoke")
	}
}
