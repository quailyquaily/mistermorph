package plugins

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"io"
	"io/fs"
	"math/big"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type zipSpecEntry struct {
	Name    string
	Content string
	Mode    fs.FileMode // optional; 0 means regular file
}

func makeTestZip(t *testing.T, entries []zipSpecEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		hdr := &zip.FileHeader{
			Name:   e.Name,
			Method: zip.Deflate,
		}
		if e.Mode != 0 {
			hdr.SetMode(e.Mode)
		} else if !strings.HasSuffix(e.Name, "/") {
			hdr.SetMode(0o644)
		} else {
			hdr.SetMode(os.ModeDir | 0o755)
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("zip create %q: %v", e.Name, err)
		}
		if !strings.HasSuffix(e.Name, "/") {
			if _, err := w.Write([]byte(e.Content)); err != nil {
				t.Fatalf("zip write %q: %v", e.Name, err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func TestManifestFilesValidationAndLoad(t *testing.T) {
	t.Run("valid files list loads", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, filepath.Join(root, NativeManifest), `{
			"name": "listed",
			"version": "1.0.0",
			"files": ["hooks/hooks.json", "hooks/run.sh", "skills/show/SKILL.md"]
		}`)
		writeFile(t, filepath.Join(root, "hooks", "hooks.json"), `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"true"}]}]}}`)
		writeFile(t, filepath.Join(root, "hooks", "run.sh"), "#!/usr/bin/env bash\necho ok\n")
		writeFile(t, filepath.Join(root, "skills", "show", "SKILL.md"), "---\nname: show\ndescription: Shows.\n---\nHi\n")

		p, err := Load(root, LoadOptions{})
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if p.Name != "listed" || len(p.Skills) != 1 || len(p.Hooks[EventStop]) != 1 {
			t.Fatalf("loaded = %+v", p)
		}
	})

	t.Run("missing listed file fails Load", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, filepath.Join(root, NativeManifest), `{"name":"missing-file","files":["hooks/run.sh"]}`)
		if _, err := Load(root, LoadOptions{}); err == nil || !strings.Contains(err.Error(), "hooks/run.sh") {
			t.Fatalf("Load() error = %v, want missing file error", err)
		}
	})

	t.Run("listed directory fails Load", func(t *testing.T) {
		root := t.TempDir()
		writeFile(t, filepath.Join(root, NativeManifest), `{"name":"dir-entry","files":["hooks"]}`)
		if err := os.MkdirAll(filepath.Join(root, "hooks"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(root, LoadOptions{}); err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Fatalf("Load() error = %v, want regular file error", err)
		}
	})

	t.Run("listed file through symlinked parent outside root fails Load", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlinks require elevated privileges on Windows")
		}
		outside := t.TempDir()
		writeFile(t, filepath.Join(outside, "secret.txt"), "top-secret\n")
		root := t.TempDir()
		writeFile(t, filepath.Join(root, NativeManifest), `{"name":"sym-escape","files":["hooks/secret.txt"]}`)
		if err := os.Symlink(outside, filepath.Join(root, "hooks")); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(root, LoadOptions{}); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("Load() error = %v, want symlink rejection", err)
		}
	})

	t.Run("listed file through symlinked parent inside root fails Load", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlinks require elevated privileges on Windows")
		}
		root := t.TempDir()
		writeFile(t, filepath.Join(root, NativeManifest), `{"name":"sym-inner","files":["hooks/run.sh"]}`)
		writeFile(t, filepath.Join(root, "real", "run.sh"), "#!/bin/sh\necho hi\n")
		if err := os.Symlink(filepath.Join(root, "real"), filepath.Join(root, "hooks")); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(root, LoadOptions{}); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("Load() error = %v, want symlink rejection", err)
		}
	})

	t.Run("listed symlink file fails Load", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlinks require elevated privileges on Windows")
		}
		outside := t.TempDir()
		writeFile(t, filepath.Join(outside, "secret.txt"), "top-secret\n")
		root := t.TempDir()
		writeFile(t, filepath.Join(root, NativeManifest), `{"name":"sym-file","files":["hooks/secret.txt"]}`)
		if err := os.MkdirAll(filepath.Join(root, "hooks"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "hooks", "secret.txt")); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(root, LoadOptions{}); err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Fatalf("Load() error = %v, want regular file error", err)
		}
	})

	badCases := []struct {
		name  string
		files string
	}{
		{"empty entry", `[""]`},
		{"whitespace entry", `["   "]`},
		{"leading space", `[" data.txt"]`},
		{"trailing space", `["data.txt "]`},
		{"dir trailing space", `["hooks /run.sh"]`},
		{"leading slash", `["/etc/passwd"]`},
		{"trailing slash", `["hooks/"]`},
		{"backslash", `["hooks\\run.sh"]`},
		{"dot segment", `["./hooks/run.sh"]`},
		{"dotdot segment", `["../secret.txt"]`},
		{"inner dotdot", `["hooks/../run.sh"]`},
		{"control char newline", `["hooks/run\n.sh"]`},
		{"control char nul", `["hooks/run\u0000.sh"]`},
		{"control char del", `["hooks/run\u007f.sh"]`},
		{"control char c1 start u0080", `["hooks/run\u0080.sh"]`},
		{"control char c1 nel u0085", `["hooks/run\u0085.sh"]`},
		{"control char c1 csi u009b", `["hooks/run\u009b.sh"]`},
		{"control char c1 end u009f", `["hooks/run\u009f.sh"]`},
		{"duplicate path", `["hooks/run.sh","hooks/run.sh"]`},
		{"git dir", `[".git/config"]`},
		{"git uppercase", `[".GIT/HEAD"]`},
		{"non-array", `"hooks/run.sh"`},
	}
	for _, tc := range badCases {
		t.Run("reject "+tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, filepath.Join(root, NativeManifest), `{"name":"bad","files":`+tc.files+`}`)
			if _, err := Load(root, LoadOptions{}); err == nil {
				t.Fatalf("Load() accepted invalid files %s", tc.files)
			}
		})
	}

	t.Run("non-ASCII printable Unicode path loads while C1 control is rejected", func(t *testing.T) {
		if _, err := validateManifestFilePath("hooks/run\u009b.sh"); err == nil || !strings.Contains(err.Error(), "control characters") {
			t.Fatalf("validateManifestFilePath(U+009B) err = %v, want control characters error", err)
		}
		root := t.TempDir()
		writeFile(t, filepath.Join(root, NativeManifest), `{"name":"unicode-ok","files":["docs/日本語.md"]}`)
		writeFile(t, filepath.Join(root, "docs", "日本語.md"), "# Guide\n")
		if _, err := Load(root, LoadOptions{}); err != nil {
			t.Fatalf("Load(printable Unicode path) error = %v", err)
		}
	})
}

func TestHTTPManifestPreviewInstallAndUpdate(t *testing.T) {
	var mu sync.Mutex
	version := "1.0.0"
	scriptBody := "#!/usr/bin/env bash\necho v1\n"
	missingFile := false
	omitFiles := false
	traversalManifest := false

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		v := version
		sh := scriptBody
		miss := missingFile
		omit := omitFiles
		trav := traversalManifest
		mu.Unlock()

		switch r.URL.Path {
		case "/demo/.morph-plugin/plugin.json":
			w.Header().Set("Content-Type", "application/json")
			switch {
			case omit:
				_, _ = w.Write([]byte(`{"name":"webdemo","version":"1.0.0"}`))
			case trav:
				_, _ = w.Write([]byte(`{"name":"webdemo","version":"1.0.0","files":["../escape.txt"]}`))
			default:
				_, _ = w.Write([]byte(`{"name":"webdemo","version":"` + v + `","files":["hooks/hooks.json","hooks/run.sh","skills/hi/SKILL.md"]}`))
			}
		case "/demo/hooks/hooks.json":
			_, _ = w.Write([]byte(`{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"bash \"${MORPH_PLUGIN_ROOT}/hooks/run.sh\""}]}]}}`))
		case "/demo/hooks/run.sh":
			if miss {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write([]byte(sh))
		case "/demo/skills/hi/SKILL.md":
			_, _ = w.Write([]byte("---\nname: hi\ndescription: Says hi.\n---\nHi\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)

	ctx := context.Background()
	store := NewStore(t.TempDir())

	// 1. Missing "files" returns actionable error.
	mu.Lock()
	omitFiles = true
	mu.Unlock()
	if _, err := store.Preview(ctx, InstallOptions{Source: ts.URL + "/demo", FromPerson: true}); err == nil ||
		!strings.Contains(err.Error(), `"files"`) || !strings.Contains(err.Error(), ".zip") {
		t.Fatalf("Preview(missing files) err = %v, want actionable error", err)
	}
	mu.Lock()
	omitFiles = false
	mu.Unlock()

	// 2. Path traversal in manifest "files" is rejected.
	mu.Lock()
	traversalManifest = true
	mu.Unlock()
	if _, err := store.Preview(ctx, InstallOptions{Source: ts.URL + "/demo/.morph-plugin/plugin.json", FromPerson: true}); err == nil {
		t.Fatal("Preview(traversal manifest) was accepted")
	}
	mu.Lock()
	traversalManifest = false
	mu.Unlock()

	// 3. Missing listed file (HTTP 404) fails cleanly.
	mu.Lock()
	missingFile = true
	mu.Unlock()
	if _, err := store.Preview(ctx, InstallOptions{Source: ts.URL + "/demo/", FromPerson: true}); err == nil || !strings.Contains(err.Error(), "hooks/run.sh") {
		t.Fatalf("Preview(missing listed file) err = %v", err)
	}
	mu.Lock()
	missingFile = false
	mu.Unlock()

	// 4. Preview from direct manifest URL normalizes Source to plugin base URL and computes sha256 commit.
	preview, err := store.Preview(ctx, InstallOptions{Source: ts.URL + "/demo/.morph-plugin/plugin.json", FromPerson: true})
	if err != nil {
		t.Fatalf("Preview(direct manifest URL) error = %v", err)
	}
	if preview.Name != "webdemo" || preview.Version != "1.0.0" || preview.Source.URL != ts.URL+"/demo" {
		t.Fatalf("preview = %+v", preview)
	}
	if !strings.HasPrefix(preview.Source.Commit, "sha256:") || len(preview.Source.Commit) != len("sha256:")+64 {
		t.Fatalf("commit = %q, want sha256:<64 hex>", preview.Source.Commit)
	}
	// Mismatched commit is rejected by InstallPreviewed.
	if _, err := store.InstallPreviewed(PreviewedInstall{
		PreviewID: preview.ID,
		Name:      preview.Name,
		Source:    preview.Source.URL,
		Commit:    "sha256:" + strings.Repeat("0", 64),
	}); err == nil {
		t.Fatal("InstallPreviewed accepted wrong sha256 digest")
	}

	rec, err := store.InstallPreviewed(PreviewedInstall{
		PreviewID: preview.ID,
		Name:      preview.Name,
		Source:    preview.Source.URL,
		Commit:    preview.Source.Commit,
	})
	if err != nil {
		t.Fatalf("InstallPreviewed() error = %v", err)
	}
	if rec.Kind != KindManifest || rec.Linked || rec.Source != ts.URL+"/demo" {
		t.Fatalf("record = %+v", rec)
	}
	if runtime.GOOS != "windows" {
		shInfo, err := os.Stat(filepath.Join(store.Root(rec), "hooks", "run.sh"))
		if err != nil {
			t.Fatal(err)
		}
		if shInfo.Mode().Perm() != 0o700 {
			t.Fatalf("run.sh mode = %o, want 0700", shInfo.Mode().Perm())
		}
		hooksInfo, err := os.Stat(filepath.Join(store.Root(rec), "hooks", "hooks.json"))
		if err != nil {
			t.Fatal(err)
		}
		if hooksInfo.Mode().Perm() != 0o600 {
			t.Fatalf("hooks.json mode = %o, want 0600", hooksInfo.Mode().Perm())
		}
	}

	// Keep data across in-place update.
	dataFile := filepath.Join(store.DataDir("webdemo"), "state.json")
	writeFile(t, dataFile, `{"keep":true}`)
	if err := store.SetEnabled("webdemo", false); err != nil {
		t.Fatal(err)
	}

	// 5. Bump remote files and preview + install update via UpdateName.
	mu.Lock()
	version = "1.1.0"
	scriptBody = "#!/usr/bin/env bash\necho v2\n"
	mu.Unlock()

	updPreview, err := store.Preview(ctx, InstallOptions{UpdateName: "webdemo", FromPerson: true})
	if err != nil {
		t.Fatalf("Preview(UpdateName) error = %v", err)
	}
	if !updPreview.Installed || updPreview.Version != "1.1.0" || updPreview.Source.Commit == preview.Source.Commit {
		t.Fatalf("updPreview = %+v", updPreview)
	}
	updRec, err := store.InstallPreviewed(PreviewedInstall{
		PreviewID:   updPreview.ID,
		Name:        updPreview.Name,
		Source:      updPreview.Source.URL,
		Commit:      updPreview.Source.Commit,
		Replace:     true,
		KeepEnabled: true,
	})
	if err != nil {
		t.Fatalf("InstallPreviewed(update) error = %v", err)
	}
	if updRec.Enabled || updRec.Kind != KindManifest {
		t.Fatalf("updRec = %+v", updRec)
	}

	// 6. Direct Store.Update also refreshes manifest plugin in place.
	mu.Lock()
	version = "1.2.0"
	mu.Unlock()
	if err := store.Update(ctx, "webdemo"); err != nil {
		t.Fatalf("Store.Update() error = %v", err)
	}
	records, err := store.List()
	if err != nil || len(records) != 1 {
		t.Fatalf("List() = %+v, %v", records, err)
	}
	loaded, err := store.Load(records[0])
	if err != nil || loaded.Version != "1.2.0" {
		t.Fatalf("Load() after Update = %+v, %v", loaded, err)
	}
	if got, err := os.ReadFile(dataFile); err != nil || string(got) != `{"keep":true}` {
		t.Fatalf("data after update = %q, %v", got, err)
	}
}

func TestZipLocalRemoteWrapperSafetyAndUpdate(t *testing.T) {
	ctx := context.Background()

	// Helper building a wrapped plugin zip.
	buildWrappedZip := func(ver string) []byte {
		return makeTestZip(t, []zipSpecEntry{
			{Name: "my-plugin-main/"},
			{Name: "my-plugin-main/.morph-plugin/plugin.json", Content: `{"name":"zipdemo","version":"` + ver + `"}`},
			{Name: "my-plugin-main/hooks/hooks.json", Content: `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"bash hooks/check.sh"}]}]}}`},
			{Name: "my-plugin-main/hooks/check.sh", Content: "#!/usr/bin/env bash\necho " + ver + "\n", Mode: 0o644},
			{Name: "my-plugin-main/bin/tool", Content: "#!/bin/sh\necho hi\n", Mode: 0o755},
		})
	}

	t.Run("local zip preview install and update", func(t *testing.T) {
		zipPath := filepath.Join(t.TempDir(), "plugin.zip")
		if err := os.WriteFile(zipPath, buildWrappedZip("1.0.0"), 0o644); err != nil {
			t.Fatal(err)
		}
		store := NewStore(t.TempDir())
		// FromPerson: false rejects local zip.
		if _, err := store.Preview(ctx, InstallOptions{Source: zipPath, FromPerson: false}); err == nil {
			t.Fatal("Preview(local zip, FromPerson=false) was accepted")
		}
		p, err := store.Preview(ctx, InstallOptions{Source: zipPath, FromPerson: true})
		if err != nil {
			t.Fatalf("Preview(local zip) error = %v", err)
		}
		if p.Name != "zipdemo" || p.Version != "1.0.0" || p.Source.Linked || !strings.HasPrefix(p.Source.Commit, "sha256:") {
			t.Fatalf("preview = %+v", p)
		}
		rec, err := store.InstallPreviewed(PreviewedInstall{
			PreviewID: p.ID,
			Name:      p.Name,
			Source:    p.Source.URL,
			Commit:    p.Source.Commit,
		})
		if err != nil {
			t.Fatalf("InstallPreviewed() error = %v", err)
		}
		if rec.Kind != KindZip || rec.Linked {
			t.Fatalf("record = %+v", rec)
		}
		if runtime.GOOS != "windows" {
			if info, err := os.Stat(filepath.Join(store.Root(rec), "hooks", "check.sh")); err != nil || info.Mode().Perm() != 0o700 {
				t.Fatalf("check.sh mode = %v, %v", info, err)
			}
			if info, err := os.Stat(filepath.Join(store.Root(rec), "bin", "tool")); err != nil || info.Mode().Perm() != 0o700 {
				t.Fatalf("bin/tool mode = %v, %v", info, err)
			}
			if info, err := os.Stat(filepath.Join(store.Root(rec), "hooks", "hooks.json")); err != nil || info.Mode().Perm() != 0o600 {
				t.Fatalf("hooks.json mode = %v, %v", info, err)
			}
		}
		// Update local zip in place.
		if err := os.WriteFile(zipPath, buildWrappedZip("1.1.0"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := store.Update(ctx, "zipdemo"); err != nil {
			t.Fatalf("Update(local zip) error = %v", err)
		}
		loaded, err := store.Load(rec)
		if err != nil || loaded.Version != "1.1.0" {
			t.Fatalf("Load() after update = %+v, %v", loaded, err)
		}
	})

	t.Run("remote zip URL by suffix, content-type, and magic bytes + update", func(t *testing.T) {
		var mu sync.Mutex
		currentZip := buildWrappedZip("2.0.0")

		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			payload := currentZip
			mu.Unlock()
			switch r.URL.Path {
			case "/release/zipdemo.zip":
				w.Header().Set("Content-Type", "application/octet-stream")
				_, _ = w.Write(payload)
			case "/download-by-ctype":
				w.Header().Set("Content-Type", "application/zip")
				_, _ = w.Write(payload)
			case "/download-by-magic":
				w.Header().Set("Content-Type", "application/octet-stream")
				_, _ = w.Write(payload)
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(ts.Close)

		for _, u := range []string{ts.URL + "/release/zipdemo.zip", ts.URL + "/download-by-ctype", ts.URL + "/download-by-magic"} {
			store := NewStore(t.TempDir())
			p, err := store.Preview(ctx, InstallOptions{Source: u, FromPerson: true})
			if err != nil {
				t.Fatalf("Preview(%s) error = %v", u, err)
			}
			rec, err := store.InstallPreviewed(PreviewedInstall{
				PreviewID: p.ID,
				Name:      p.Name,
				Source:    p.Source.URL,
				Commit:    p.Source.Commit,
			})
			if err != nil || rec.Kind != KindZip || rec.Source != u {
				t.Fatalf("install(%s) = %+v, %v", u, rec, err)
			}
			mu.Lock()
			currentZip = buildWrappedZip("2.1.0")
			mu.Unlock()
			if err := store.Update(ctx, "zipdemo"); err != nil {
				t.Fatalf("Update(%s) error = %v", u, err)
			}
			loaded, err := store.Load(rec)
			if err != nil || loaded.Version != "2.1.0" {
				t.Fatalf("Load after Update(%s) = %+v, %v", u, loaded, err)
			}
			mu.Lock()
			currentZip = buildWrappedZip("2.0.0")
			mu.Unlock()
		}
	})

	t.Run("root-level plugin zip is not unwrapped", func(t *testing.T) {
		data := makeTestZip(t, []zipSpecEntry{
			{Name: "skills/greet/SKILL.md", Content: "---\nname: greet\ndescription: Hi\n---\nHello\n"},
		})
		store := NewStore(t.TempDir())
		p, err := store.PreviewArchive(ctx, data, "greet-pack.zip")
		if err != nil {
			t.Fatalf("PreviewArchive() error = %v", err)
		}
		if p.Name != "greet-pack" || len(p.Skills) != 1 || p.Skills[0].Name != "greet-pack:greet" {
			t.Fatalf("preview = %+v", p)
		}
	})

	t.Run("zip safety limits", func(t *testing.T) {
		cases := []struct {
			name string
			data []byte
		}{
			{
				name: "zip-slip traversal",
				data: makeTestZip(t, []zipSpecEntry{
					{Name: "../evil.txt", Content: "x"},
				}),
			},
			{
				name: "absolute path",
				data: makeTestZip(t, []zipSpecEntry{
					{Name: "/etc/passwd", Content: "x"},
				}),
			},
			{
				name: "symlink entry",
				data: makeTestZip(t, []zipSpecEntry{
					{Name: "link", Content: "/etc/passwd", Mode: os.ModeSymlink | 0o777},
				}),
			},
			{
				name: "device special file",
				data: makeTestZip(t, []zipSpecEntry{
					{Name: "devnull", Content: "", Mode: os.ModeDevice | os.ModeCharDevice | 0o600},
				}),
			},
			{
				name: "trailing space entry collision",
				data: makeTestZip(t, []zipSpecEntry{
					{Name: "data.txt", Content: "FIRST"},
					{Name: "data.txt ", Content: "SECOND"},
				}),
			},
			{
				name: "leading space entry",
				data: makeTestZip(t, []zipSpecEntry{
					{Name: " data.txt", Content: "x"},
				}),
			},
			{
				name: "duplicate file entry",
				data: makeTestZip(t, []zipSpecEntry{
					{Name: "data.txt", Content: "FIRST"},
					{Name: "data.txt", Content: "SECOND"},
				}),
			},
			{
				name: "c1 control character entry u009b",
				data: makeTestZip(t, []zipSpecEntry{
					{Name: "hooks/run\u009b.sh", Content: "x"},
				}),
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := extractZip(tc.data, t.TempDir()); err == nil {
					t.Fatalf("extractZip(%s) succeeded, want error", tc.name)
				}
			})
		}

		t.Run("internal space in filename is preserved", func(t *testing.T) {
			data := makeTestZip(t, []zipSpecEntry{
				{Name: ".morph-plugin/plugin.json", Content: `{"name":"spaced","files":["assets/my file.txt"]}`},
				{Name: "assets/my file.txt", Content: "ok"},
			})
			out, err := extractZip(data, t.TempDir())
			if err != nil {
				t.Fatalf("extractZip(internal space) error = %v", err)
			}
			if _, err := Load(out, LoadOptions{}); err != nil {
				t.Fatalf("Load(internal space) error = %v", err)
			}
		})

		t.Run("too many entries", func(t *testing.T) {
			entries := make([]zipSpecEntry, 0, maxArchiveEntries+1)
			for i := 0; i < maxArchiveEntries+1; i++ {
				entries = append(entries, zipSpecEntry{Name: filepath.ToSlash(filepath.Join("files", "f"+string(rune('0'+i%10))+"_"+strings.Repeat("a", 1)+"_"+itoa(i)+".txt")), Content: "x"})
			}
			data := makeTestZip(t, entries)
			if _, err := extractZip(data, t.TempDir()); err == nil {
				t.Fatal("extractZip accepted >500 entries")
			}
		})

		t.Run("archive larger than 32 MiB", func(t *testing.T) {
			var buf bytes.Buffer
			zw := zip.NewWriter(&buf)
			mh := &zip.FileHeader{Name: ".morph-plugin/plugin.json", Method: zip.Store}
			mh.SetMode(0o644)
			mw, err := zw.CreateHeader(mh)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := mw.Write([]byte(`{"name":"oversize"}`)); err != nil {
				t.Fatal(err)
			}
			bh := &zip.FileHeader{Name: "payload.bin", Method: zip.Store}
			bh.SetMode(0o644)
			bw, err := zw.CreateHeader(bh)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := bw.Write(make([]byte, maxArchiveBytes)); err != nil {
				t.Fatal(err)
			}
			if err := zw.Close(); err != nil {
				t.Fatal(err)
			}
			bigZip := buf.Bytes()
			if len(bigZip) <= maxArchiveBytes {
				t.Fatalf("test setup error: valid zip size = %d, want > %d", len(bigZip), maxArchiveBytes)
			}
			if _, err := zip.NewReader(bytes.NewReader(bigZip), int64(len(bigZip))); err != nil {
				t.Fatalf("test setup error: generated archive is not a valid zip: %v", err)
			}
			if _, err := extractZip(bigZip, t.TempDir()); err == nil || !strings.Contains(err.Error(), "exceeds maximum size") {
				t.Fatalf("extractZip(>32 MiB valid zip) error = %v, want maximum size error", err)
			}
		})

		t.Run("extracted bytes larger than 64 MiB (zip bomb)", func(t *testing.T) {
			// Highly compressible zero bytes: compresses to ~65 KiB, expands to 65 MiB.
			zeros := strings.Repeat("\x00", (65 << 20))
			bomb := makeTestZip(t, []zipSpecEntry{
				{Name: ".morph-plugin/plugin.json", Content: `{"name":"bomb"}`},
				{Name: "big.bin", Content: zeros},
			})
			if len(bomb) > maxArchiveBytes {
				t.Fatalf("test setup error: compressed bomb size = %d", len(bomb))
			}
			if _, err := extractZip(bomb, t.TempDir()); err == nil {
				t.Fatal("extractZip accepted >64 MiB extracted payload")
			}
		})
	})

	t.Run("local directory named example.zip keeps .zip suffix while archives strip it", func(t *testing.T) {
		parent := t.TempDir()
		localDir := filepath.Join(parent, "example.zip")
		writeFile(t, filepath.Join(localDir, "skills", "hi", "SKILL.md"), "---\nname: hi\ndescription: Hi\n---\nHello\n")

		dirStore := NewStore(t.TempDir())
		dirPreview, err := dirStore.Preview(ctx, InstallOptions{Source: localDir, FromPerson: true})
		if err != nil {
			t.Fatalf("Preview(local dir example.zip) error = %v", err)
		}
		if dirPreview.Name != "example.zip" || !dirPreview.Source.Linked {
			t.Fatalf("Preview(local dir example.zip) = %+v, want Name=\"example.zip\" Linked=true", dirPreview)
		}
		dirRec, err := dirStore.InstallPreviewed(PreviewedInstall{
			PreviewID: dirPreview.ID,
			Name:      dirPreview.Name,
			Source:    dirPreview.Source.URL,
			Commit:    dirPreview.Source.Commit,
		})
		if err != nil {
			t.Fatalf("InstallPreviewed(local dir example.zip) error = %v", err)
		}
		if dirRec.Name != "example.zip" || !dirRec.Linked {
			t.Fatalf("installed dir record = %+v, want Name=\"example.zip\" Linked=true", dirRec)
		}

		// Direct Store.Install on the directory also preserves "example.zip".
		directDirStore := NewStore(t.TempDir())
		directRec, err := directDirStore.Install(ctx, InstallOptions{Source: localDir})
		if err != nil {
			t.Fatalf("Install(local dir example.zip) error = %v", err)
		}
		if directRec.Name != "example.zip" || !directRec.Linked {
			t.Fatalf("direct Install(local dir example.zip) = %+v, want Name=\"example.zip\" Linked=true", directRec)
		}

		// A local .zip archive file with the same name strips the .zip suffix.
		archivePath := filepath.Join(t.TempDir(), "example.zip")
		archiveBytes := makeTestZip(t, []zipSpecEntry{
			{Name: "skills/hi/SKILL.md", Content: "---\nname: hi\ndescription: Hi\n---\nHello\n"},
		})
		if err := os.WriteFile(archivePath, archiveBytes, 0o644); err != nil {
			t.Fatal(err)
		}
		zipStore := NewStore(t.TempDir())
		zipPreview, err := zipStore.Preview(ctx, InstallOptions{Source: archivePath, FromPerson: true})
		if err != nil {
			t.Fatalf("Preview(local file example.zip) error = %v", err)
		}
		if zipPreview.Name != "example" || zipPreview.Source.Linked {
			t.Fatalf("Preview(local file example.zip) = %+v, want Name=\"example\" Linked=false", zipPreview)
		}
	})
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func TestHTTPPreviewArchiveAndUpdateRefusal(t *testing.T) {
	zipData := makeTestZip(t, []zipSpecEntry{
		{Name: "up-main/.morph-plugin/plugin.json", Content: `{"name":"uploaded-demo","version":"0.1.0","description":"Uploaded."}`},
		{Name: "up-main/skills/hi/SKILL.md", Content: "---\nname: hi\ndescription: Hi\n---\nHi\n"},
	})

	stateDir := t.TempDir()
	handler := NewHTTPHandler(HTTPHandlerOptions{StateDir: stateDir})
	routes := handler.Routes()

	// 1. Multipart upload preview.
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", "my-upload.zip")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(zipData); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/settings/plugins/preview-archive", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	routes["/settings/plugins/preview-archive"](rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("multipart preview-archive = %d: %s", rec.Code, rec.Body.String())
	}
	var prevResp struct {
		OK      bool    `json:"ok"`
		Preview Preview `json:"preview"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &prevResp); err != nil {
		t.Fatal(err)
	}
	if !prevResp.OK || prevResp.Preview.Name != "uploaded-demo" || prevResp.Preview.Source.URL != "my-upload.zip" || !strings.HasPrefix(prevResp.Preview.Source.Commit, "sha256:") {
		t.Fatalf("preview = %+v", prevResp.Preview)
	}

	// 2. Raw application/zip upload preview also works.
	rawRec := httptest.NewRecorder()
	rawReq := httptest.NewRequest(http.MethodPost, "/settings/plugins/preview-archive", bytes.NewReader(zipData))
	rawReq.Header.Set("Content-Type", "application/zip")
	routes["/settings/plugins/preview-archive"](rawRec, rawReq)
	if rawRec.Code != http.StatusOK {
		t.Fatalf("raw preview-archive = %d: %s", rawRec.Code, rawRec.Body.String())
	}

	// 3. Install previewed archive.
	installBody, _ := json.Marshal(map[string]any{
		"preview_id": prevResp.Preview.ID,
		"name":       prevResp.Preview.Name,
		"source":     prevResp.Preview.Source.URL,
		"commit":     prevResp.Preview.Source.Commit,
	})
	instRec := httptest.NewRecorder()
	routes["/settings/plugins/install"](instRec, httptest.NewRequest(http.MethodPost, "/settings/plugins/install", bytes.NewReader(installBody)))
	if instRec.Code != http.StatusOK {
		t.Fatalf("install = %d: %s", instRec.Code, instRec.Body.String())
	}
	var listResp struct {
		OK    bool   `json:"ok"`
		Items []View `json:"items"`
	}
	if err := json.Unmarshal(instRec.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Items) != 1 || listResp.Items[0].Kind != KindArchive || listResp.Items[0].Linked {
		t.Fatalf("items = %+v", listResp.Items)
	}

	// 4. Update and preview-update refuse archive cleanly.
	updRec := httptest.NewRecorder()
	routes["/settings/plugins/update"](updRec, httptest.NewRequest(http.MethodPost, "/settings/plugins/update", strings.NewReader(`{"name":"uploaded-demo"}`)))
	if updRec.Code != http.StatusBadRequest || !strings.Contains(updRec.Body.String(), "uploaded archive") {
		t.Fatalf("update archive = %d: %s", updRec.Code, updRec.Body.String())
	}
	updPrevRec := httptest.NewRecorder()
	routes["/settings/plugins/preview"](updPrevRec, httptest.NewRequest(http.MethodPost, "/settings/plugins/preview", strings.NewReader(`{"name":"uploaded-demo"}`)))
	if updPrevRec.Code != http.StatusBadRequest || !strings.Contains(updPrevRec.Body.String(), "uploaded archive") {
		t.Fatalf("preview update archive = %d: %s", updPrevRec.Code, updPrevRec.Body.String())
	}

	// 5. Enable & Remove work identically.
	enRec := httptest.NewRecorder()
	routes["/settings/plugins/enable"](enRec, httptest.NewRequest(http.MethodPost, "/settings/plugins/enable", strings.NewReader(`{"name":"uploaded-demo","enabled":false}`)))
	if enRec.Code != http.StatusOK {
		t.Fatalf("enable = %d: %s", enRec.Code, enRec.Body.String())
	}
	rmRec := httptest.NewRecorder()
	routes["/settings/plugins/remove"](rmRec, httptest.NewRequest(http.MethodPost, "/settings/plugins/remove", strings.NewReader(`{"name":"uploaded-demo"}`)))
	if rmRec.Code != http.StatusOK {
		t.Fatalf("remove = %d: %s", rmRec.Code, rmRec.Body.String())
	}
}

func TestGitHubZipFallbackWhenGitMissing(t *testing.T) {
	if got := githubArchiveURL("o", "r", "release/1.2"); got != "https://github.com/o/r/archive/release/1.2.zip" {
		t.Fatalf("githubArchiveURL(slash ref) = %q, want unescaped slash", got)
	}

	buildGHZip := func(readme string) []byte {
		return makeTestZip(t, []zipSpecEntry{
			{Name: "several-main/README.md", Content: readme},
			{Name: "several-main/plugins/mood/.morph-plugin/plugin.json", Content: `{"name":"daily-mood","version":"1.0.0","hooks":"./hooks.json"}`},
			{Name: "several-main/plugins/mood/hooks.json", Content: `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"echo mood"}]}]}}`},
		})
	}
	ghZip := buildGHZip("Several plugins")
	slashZip := makeTestZip(t, []zipSpecEntry{
		{Name: "r-release-1.2/sub/.morph-plugin/plugin.json", Content: `{"name":"slash-plugin","version":"1.2.0"}`},
		{Name: "r-release-1.2/sub/skills/hi/SKILL.md", Content: "---\nname: hi\ndescription: Hi\n---\nHi\n"},
	})

	var mu sync.Mutex
	var gotArchivePaths []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotArchivePaths = append(gotArchivePaths, r.URL.Path)
		currentGHZip := ghZip
		mu.Unlock()
		switch r.URL.Path {
		case "/acme/several/archive/main.zip":
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(currentGHZip)
		case "/o/r/archive/release/1.2.zip":
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(slashZip)
		case "/ambig/r/archive/release.zip", "/ambig/r/archive/release/1.2.zip":
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(slashZip)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)

	oldLookPath := lookPathGit
	oldGHURL := githubArchiveURL
	lookPathGit = func() (string, error) { return "", exec.ErrNotFound }
	githubArchiveURL = func(owner, repo, ref string) string {
		if ref == "" {
			ref = "HEAD"
		}
		return ts.URL + "/" + url.PathEscape(owner) + "/" + url.PathEscape(repo) + "/archive/" + escapeURLPathSegments(ref) + ".zip"
	}
	t.Cleanup(func() {
		lookPathGit = oldLookPath
		githubArchiveURL = oldGHURL
	})

	t.Run("single segment ref with subdir", func(t *testing.T) {
		stateDir := t.TempDir()
		store := NewStore(stateDir)
		p, err := store.Preview(context.Background(), InstallOptions{
			Source:     "https://github.com/acme/several/tree/main/plugins/mood",
			FromPerson: true,
		})
		if err != nil {
			t.Fatalf("Preview(GitHub fallback) error = %v", err)
		}
		if p.Source.URL != ts.URL+"/acme/several/archive/main.zip" {
			t.Fatalf("preview source = %q, want main.zip", p.Source.URL)
		}
		if p.Name != "daily-mood" || p.Source.Subdir != "plugins/mood" || !strings.HasPrefix(p.Source.Commit, "sha256:") || len(p.Hooks) != 1 {
			t.Fatalf("preview = %+v", p)
		}
		rec, err := store.InstallPreviewed(PreviewedInstall{
			PreviewID: p.ID,
			Name:      p.Name,
			Source:    p.Source.URL,
			Commit:    p.Source.Commit,
		})
		if err != nil {
			t.Fatalf("InstallPreviewed() error = %v", err)
		}
		if rec.Kind != KindZip || rec.Subdir != "plugins/mood" {
			t.Fatalf("record = %+v", rec)
		}
		loaded, err := store.Load(rec)
		if err != nil || loaded.Version != "1.0.0" || len(loaded.Hooks[EventSessionStart]) != 1 {
			t.Fatalf("loaded = %+v, %v", loaded, err)
		}

		// The staged digest must cover every file kept on install (the whole extracted checkout),
		// not just the plugin subdirectory, so editing a sibling file changes the approved commit.
		installedCheckout := filepath.Join(stateDir, DirName, rec.Name)
		wholeDigest, err := stagedDigest(installedCheckout)
		if err != nil {
			t.Fatalf("stagedDigest(installedCheckout) error = %v", err)
		}
		subdirDigest, err := stagedDigest(store.Root(rec))
		if err != nil {
			t.Fatalf("stagedDigest(subdir) error = %v", err)
		}
		if p.Source.Commit != wholeDigest || p.Source.Commit == subdirDigest {
			t.Fatalf("commit = %q, want whole checkout digest %q (not subdir-only %q)", p.Source.Commit, wholeDigest, subdirDigest)
		}

		mu.Lock()
		ghZip = buildGHZip("Several plugins (edited sibling file)")
		mu.Unlock()
		t.Cleanup(func() {
			mu.Lock()
			ghZip = buildGHZip("Several plugins")
			mu.Unlock()
		})

		pEdited, err := store.Preview(context.Background(), InstallOptions{
			Source:     "https://github.com/acme/several/tree/main/plugins/mood",
			FromPerson: true,
		})
		if err != nil {
			t.Fatalf("Preview(after sibling edit) error = %v", err)
		}
		if pEdited.Source.Commit == p.Source.Commit {
			t.Fatalf("editing sibling file outside subdir left commit unchanged (%q)", pEdited.Source.Commit)
		}
	})

	t.Run("branch or tag containing slash resolves exact ref and subdir", func(t *testing.T) {
		store := NewStore(t.TempDir())
		p, err := store.Preview(context.Background(), InstallOptions{
			Source:     "https://github.com/o/r/tree/release/1.2/sub",
			FromPerson: true,
		})
		if err != nil {
			t.Fatalf("Preview(slash ref) error = %v", err)
		}
		if p.Name != "slash-plugin" || p.Version != "1.2.0" || p.Source.Subdir != "sub" || p.Source.URL != ts.URL+"/o/r/archive/release/1.2.zip" {
			t.Fatalf("preview = %+v", p)
		}
		rec, err := store.InstallPreviewed(PreviewedInstall{
			PreviewID: p.ID,
			Name:      p.Name,
			Source:    p.Source.URL,
			Commit:    p.Source.Commit,
		})
		if err != nil {
			t.Fatalf("InstallPreviewed(slash ref) error = %v", err)
		}
		loaded, err := store.Load(rec)
		if err != nil || loaded.Version != "1.2.0" || len(loaded.Skills) != 1 {
			t.Fatalf("loaded = %+v, %v", loaded, err)
		}
	})

	t.Run("ambiguous ref split is refused clearly", func(t *testing.T) {
		store := NewStore(t.TempDir())
		_, err := store.Preview(context.Background(), InstallOptions{
			Source:     "https://github.com/ambig/r/tree/release/1.2/sub",
			FromPerson: true,
		})
		if err == nil || !strings.Contains(err.Error(), "unambiguously") {
			t.Fatalf("Preview(ambiguous ref) error = %v, want ambiguity error", err)
		}
	})
}

func TestSSRFProtection(t *testing.T) {
	blockedIPs := []string{
		"127.0.0.1",
		"127.1.2.3",
		"::1",
		"::ffff:127.0.0.1",
		"10.0.0.1",
		"172.16.0.1",
		"192.168.1.1",
		"::ffff:10.0.0.1",
		"169.254.169.254",
		"fe80::1",
		"100.64.0.1",
		"100.127.255.254",
		"fc00::1",
		"fd12:3456:789a::1",
		"224.0.0.1",
		"ff02::1",
		"0.0.0.0",
		"::",
	}
	for _, raw := range blockedIPs {
		ip := netip.MustParseAddr(raw)
		if !isBlockedSSRFIP(ip) {
			t.Errorf("isBlockedSSRFIP(%s) = false, want true", raw)
		}
	}
	allowedIPs := []string{
		"93.184.216.34",
		"1.1.1.1",
		"8.8.8.8",
		"2606:2800:220:1:248:1893:25c8:1946",
	}
	for _, raw := range allowedIPs {
		ip := netip.MustParseAddr(raw)
		if isBlockedSSRFIP(ip) {
			t.Errorf("isBlockedSSRFIP(%s) = true, want false", raw)
		}
	}

	// End-to-end: TLS server on 127.0.0.1 is blocked when FromPerson is false.
	zipData := makeTestZip(t, []zipSpecEntry{
		{Name: ".morph-plugin/plugin.json", Content: `{"name":"localtest","version":"1.0.0"}`},
	})
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(zipData)
	}))
	t.Cleanup(tlsSrv.Close)

	store := NewStore(t.TempDir())
	ctx := context.Background()
	for _, badURL := range []string{
		strings.Replace(tlsSrv.URL, "https://", "http://", 1) + "/plugin.zip",
		tlsSrv.URL + "/plugin.zip",
		"https://localhost/plugin.zip",
		"https://169.254.169.254/latest/meta-data/plugin.zip",
		"https://10.0.0.1/plugin.zip",
		"https://100.64.0.1/plugin.zip",
		"https://[fd00::1]/plugin.zip",
	} {
		if _, err := store.Preview(ctx, InstallOptions{Source: badURL, FromPerson: false}); err == nil || !isSSRFError(err) {
			t.Errorf("Preview(%q, FromPerson=false) err = %v, want ssrfError", badURL, err)
		}
	}

	// DNS resolving a hostname to a private IP is blocked inside ssrfDialContext.
	oldLookup := lookupNetIP
	lookupNetIP = func(_ context.Context, _, host string) ([]netip.Addr, error) {
		if host == "rebind.example" {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		}
		if host == "cgnat.example" {
			return []netip.Addr{netip.MustParseAddr("100.64.1.5")}, nil
		}
		return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
	}
	t.Cleanup(func() { lookupNetIP = oldLookup })

	for _, host := range []string{"rebind.example", "cgnat.example"} {
		_, err := store.Preview(ctx, InstallOptions{Source: "https://" + host + "/plugin.zip", FromPerson: false})
		if err == nil || !isSSRFError(err) {
			t.Errorf("Preview(%s) err = %v, want ssrfError", host, err)
		}
	}

	// Redirects to http:// or private IP are blocked by CheckRedirect.
	client := newPluginHTTPClient(false)
	redirectTargets := []string{
		"http://public.example/plugin.zip",
		"https://127.0.0.1/plugin.zip",
		"https://169.254.169.254/plugin.zip",
		"https://localhost/plugin.zip",
	}
	for _, target := range redirectTargets {
		req, err := http.NewRequest(http.MethodGet, target, nil)
		if err != nil {
			t.Fatal(err)
		}
		prev, _ := http.NewRequest(http.MethodGet, "https://public.example/start.zip", nil)
		if err := client.CheckRedirect(req, []*http.Request{prev}); err == nil || !isSSRFError(err) {
			t.Errorf("CheckRedirect(%s) = %v, want ssrfError", target, err)
		}
	}

	// Also verify redirect over an actual RoundTrip fails before reaching private target.
	client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "public.example" {
			return &http.Response{
				StatusCode: http.StatusFound,
				Header:     http.Header{"Location": []string{"https://127.0.0.1/internal.zip"}},
				Body:       io.NopCloser(strings.NewReader("")),
				Request:    req,
			}, nil
		}
		t.Fatalf("redirect reached blocked host %s", req.URL.Host)
		return nil, nil
	})
	req, _ := http.NewRequest(http.MethodGet, "https://public.example/start.zip", nil)
	if _, err := client.Do(req); err == nil || !isSSRFError(err) {
		t.Fatalf("Do(redirect to 127.0.0.1) err = %v, want ssrfError", err)
	}
}

func makeTestTLSCertForHost(t *testing.T, host string) (tls.Certificate, string) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: host},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:              []string{host},
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	tlsCert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	caPath := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caPath, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	return tlsCert, caPath
}

func TestSSRFProtectionGitTransport(t *testing.T) {
	ctx := context.Background()

	t.Run("chat-sourced git clone refuses host resolving to private/internal IP before clone seam", func(t *testing.T) {
		oldLookup := lookupNetIP
		oldClone := clonePreview
		lookupNetIP = func(_ context.Context, _, host string) ([]netip.Addr, error) {
			switch host {
			case "rebind.example":
				return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
			case "rfc1918.example":
				return []netip.Addr{netip.MustParseAddr("10.0.0.1")}, nil
			case "linklocal.example":
				return []netip.Addr{netip.MustParseAddr("169.254.169.254")}, nil
			case "cgnat.example":
				return []netip.Addr{netip.MustParseAddr("100.64.0.1")}, nil
			default:
				return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
			}
		}
		cloneCalled := false
		clonePreview = func(_ context.Context, rawURL, _ string) error {
			cloneCalled = true
			t.Errorf("clonePreview should not have been called for blocked URL %q", rawURL)
			return nil
		}
		t.Cleanup(func() {
			lookupNetIP = oldLookup
			clonePreview = oldClone
		})

		store := NewStore(t.TempDir())
		for _, host := range []string{"rebind.example", "rfc1918.example", "linklocal.example", "cgnat.example"} {
			_, err := store.Preview(ctx, InstallOptions{Source: "https://" + host + "/evil.git", FromPerson: false})
			if err == nil || !isSSRFError(err) {
				t.Errorf("Preview(https://%s/evil.git, FromPerson=false) err = %v, want ssrfError", host, err)
			}
		}
		if cloneCalled {
			t.Fatal("clonePreview was invoked for a blocked git host")
		}
	})

	t.Run("real git clone through SSRF proxy blocks DNS rebinding on actual connection", func(t *testing.T) {
		if _, err := exec.LookPath("git"); err != nil {
			t.Skip("git is not installed")
		}
		var lookups atomic.Int32
		oldLookup := lookupNetIP
		lookupNetIP = func(_ context.Context, _, host string) ([]netip.Addr, error) {
			if host == "rebind-git.example" {
				// First lookup (pre-clone check) returns a public IP; second lookup (git's actual CONNECT) rebinds to loopback.
				if lookups.Add(1) == 1 {
					return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
				}
				return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
			}
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		}
		t.Cleanup(func() { lookupNetIP = oldLookup })

		store := NewStore(t.TempDir())
		_, err := store.Preview(ctx, InstallOptions{Source: "https://rebind-git.example/evil.git", FromPerson: false})
		if err == nil || !isSSRFError(err) {
			t.Fatalf("Preview(rebind-git.example) err = %v, want ssrfError", err)
		}
		if lookups.Load() < 2 {
			t.Fatalf("expected at least 2 DNS lookups (pre-clone + proxy CONNECT), got %d", lookups.Load())
		}
	})

	t.Run("real git clone through SSRF proxy blocks redirect hop to private target", func(t *testing.T) {
		if _, err := exec.LookPath("git"); err != nil {
			t.Skip("git is not installed")
		}
		var internalHit atomic.Bool
		internalSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			internalHit.Store(true)
			http.Error(w, "internal reached", http.StatusOK)
		}))
		t.Cleanup(internalSrv.Close)

		var redirectTarget atomic.Value
		cert, caPath := makeTestTLSCertForHost(t, "public-git.example")
		t.Setenv("GIT_SSL_CAINFO", caPath)
		publicSrv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, redirectTarget.Load().(string), http.StatusFound)
		}))
		publicSrv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
		publicSrv.StartTLS()
		t.Cleanup(publicSrv.Close)

		_, pubPort, err := net.SplitHostPort(publicSrv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		_, internalPort, err := net.SplitHostPort(internalSrv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}

		oldLookup := lookupNetIP
		oldRawDial := ssrfRawDialContext
		lookupNetIP = func(_ context.Context, _, host string) ([]netip.Addr, error) {
			switch host {
			case "public-git.example":
				return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
			case "rebind-hop.example":
				return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
			default:
				return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
			}
		}
		ssrfRawDialContext = func(dialer *net.Dialer, dctx context.Context, network, addr string) (net.Conn, error) {
			if addr == net.JoinHostPort("93.184.216.34", pubPort) {
				return dialer.DialContext(dctx, network, publicSrv.Listener.Addr().String())
			}
			return dialer.DialContext(dctx, network, addr)
		}
		t.Cleanup(func() {
			lookupNetIP = oldLookup
			ssrfRawDialContext = oldRawDial
		})

		store := NewStore(t.TempDir())
		for _, hop := range []string{
			"https://127.0.0.1:" + internalPort + "/secret.git/info/refs?service=git-upload-pack",
			"https://rebind-hop.example:" + internalPort + "/secret.git/info/refs?service=git-upload-pack",
		} {
			redirectTarget.Store(hop)
			_, err := store.Preview(ctx, InstallOptions{
				Source:     "https://public-git.example:" + pubPort + "/repo.git",
				FromPerson: false,
			})
			if err == nil || !isSSRFError(err) {
				t.Errorf("Preview(redirect -> %s) err = %v, want ssrfError", hop, err)
			}
		}
		if internalHit.Load() {
			t.Fatal("git clone redirect reached the blocked internal server")
		}
	})

	t.Run("ssrfConnectProxy rejects unauthenticated and non-CONNECT requests", func(t *testing.T) {
		proxy, err := startSSRFConnectProxy(nil)
		if err != nil {
			t.Fatal(err)
		}
		defer proxy.Close()

		// Missing auth -> 407.
		req := httptest.NewRequest(http.MethodConnect, "https://example.com:443", nil)
		req.Host = "example.com:443"
		rec := httptest.NewRecorder()
		proxy.ServeHTTP(rec, req)
		if rec.Code != http.StatusProxyAuthRequired {
			t.Fatalf("unauthenticated CONNECT = %d, want 407", rec.Code)
		}

		// Non-CONNECT plain HTTP with valid auth -> 403 + ssrfError.
		req2 := httptest.NewRequest(http.MethodGet, "http://example.com/repo.git", nil)
		req2.Header.Set("Proxy-Authorization", proxy.auth)
		rec2 := httptest.NewRecorder()
		proxy.ServeHTTP(rec2, req2)
		if rec2.Code != http.StatusForbidden || !isSSRFError(proxy.ssrfErr()) {
			t.Fatalf("non-CONNECT = %d, ssrfErr = %v, want 403 + ssrfError", rec2.Code, proxy.ssrfErr())
		}
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func stubPublicDNS(t *testing.T) {
	t.Helper()
	old := lookupNetIP
	lookupNetIP = func(_ context.Context, _, _ string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
	}
	t.Cleanup(func() { lookupNetIP = old })
}
