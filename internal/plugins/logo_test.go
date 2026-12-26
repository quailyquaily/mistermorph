package plugins

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func makeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeTestJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h)), &jpeg.Options{Quality: 50}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// makeTestStaticWebP builds a minimal valid static VP8L WebP image with the given dimensions.
func makeTestStaticWebP(w, h int) []byte {
	var vp8l [6]byte
	vp8l[0] = 0x2f // VP8L signature
	packed := uint32(w-1) | (uint32(h-1) << 14)
	binary.LittleEndian.PutUint32(vp8l[1:5], packed)
	vp8l[5] = 0x00 // padding byte for even chunk size

	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(4+8+len(vp8l)))
	buf.WriteString("WEBP")
	buf.WriteString("VP8L")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(vp8l)))
	buf.Write(vp8l[:])
	return buf.Bytes()
}

// makeTestAnimatedWebP builds a WebP file with a VP8X chunk carrying the animation flag (0x02).
func makeTestAnimatedWebP(w, h int) []byte {
	var vp8x [10]byte
	vp8x[0] = 0x02 // animation bit
	wm := uint32(w - 1)
	hm := uint32(h - 1)
	vp8x[4], vp8x[5], vp8x[6] = byte(wm), byte(wm>>8), byte(wm>>16)
	vp8x[7], vp8x[8], vp8x[9] = byte(hm), byte(hm>>8), byte(hm>>16)

	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(4+8+len(vp8x)))
	buf.WriteString("WEBP")
	buf.WriteString("VP8X")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(vp8x)))
	buf.Write(vp8x[:])
	return buf.Bytes()
}

// makeTestAPNG inserts a valid acTL chunk right before the first IDAT chunk of a PNG.
func makeTestAPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	base := makeTestPNG(t, w, h)
	idatIdx := bytes.Index(base, []byte("IDAT"))
	if idatIdx < 4 {
		t.Fatal("missing IDAT chunk")
	}
	insertAt := idatIdx - 4
	var actl bytes.Buffer
	_ = binary.Write(&actl, binary.BigEndian, uint32(8))
	actl.WriteString("acTL")
	var payload [8]byte
	binary.BigEndian.PutUint32(payload[0:4], 2) // num_frames
	binary.BigEndian.PutUint32(payload[4:8], 0) // num_plays
	actl.Write(payload[:])
	crc := crc32.ChecksumIEEE(append([]byte("acTL"), payload[:]...))
	_ = binary.Write(&actl, binary.BigEndian, crc)

	out := make([]byte, 0, len(base)+actl.Len())
	out = append(out, base[:insertAt]...)
	out = append(out, actl.Bytes()...)
	out = append(out, base[insertAt:]...)
	return out
}

func makeLogoPluginDir(t *testing.T, manifestJSON string, files map[string][]byte) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "logo-plugin")
	writeFile(t, filepath.Join(root, NativeManifest), manifestJSON)
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestLogoValidFormatsDimensionsHashAndSources(t *testing.T) {
	cases := []struct {
		name     string
		rel      string
		wantMIME string
		data     []byte
	}{
		{name: "png 256", rel: "logo.png", wantMIME: "image/png", data: makeTestPNG(t, 256, 256)},
		{name: "png 512 nested", rel: "assets/brand/logo.png", wantMIME: "image/png", data: makeTestPNG(t, 512, 512)},
		{name: "png 2048", rel: "logo.PNG", wantMIME: "image/png", data: makeTestPNG(t, 2048, 2048)},
		{name: "webp 256", rel: "logo.webp", wantMIME: "image/webp", data: makeTestStaticWebP(256, 256)},
		{name: "webp 2048", rel: "assets/icon.WEBP", wantMIME: "image/webp", data: makeTestStaticWebP(2048, 2048)},
		{name: "jpg 256", rel: "logo.jpg", wantMIME: "image/jpeg", data: makeTestJPEG(t, 256, 256)},
		{name: "jpeg 512", rel: "logo.jpeg", wantMIME: "image/jpeg", data: makeTestJPEG(t, 512, 512)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			manifest := `{"name":"demo","logo":` + mustJSONLogo(tc.rel) + `,"files":[` + mustJSONLogo(tc.rel) + `]}`
			root := makeLogoPluginDir(t, manifest, map[string][]byte{tc.rel: tc.data})

			p, err := Load(root, LoadOptions{})
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			wantSum := sha256.Sum256(tc.data)
			wantHash := hex.EncodeToString(wantSum[:8])
			if p.Logo != tc.rel {
				t.Fatalf("Logo = %q, want %q", p.Logo, tc.rel)
			}
			if p.LogoMIME != tc.wantMIME {
				t.Fatalf("LogoMIME = %q, want %q", p.LogoMIME, tc.wantMIME)
			}
			if p.LogoHash != wantHash {
				t.Fatalf("LogoHash = %q, want %q", p.LogoHash, wantHash)
			}
			if p.LogoProblem != "" {
				t.Fatalf("LogoProblem = %q, want empty", p.LogoProblem)
			}
			wantFile := filepath.Join(root, filepath.FromSlash(tc.rel))
			if p.LogoFile != wantFile {
				t.Fatalf("LogoFile = %q, want %q", p.LogoFile, wantFile)
			}
			if !slices.Contains(p.sources, p.LogoFile) {
				t.Fatalf("sources does not include LogoFile %q: %v", p.LogoFile, p.sources)
			}
			// Reloading produces the exact same deterministic hash.
			p2, err := Load(root, LoadOptions{})
			if err != nil {
				t.Fatalf("second Load: %v", err)
			}
			if p2.LogoHash != p.LogoHash {
				t.Fatalf("non-deterministic hash: %q vs %q", p2.LogoHash, p.LogoHash)
			}
			report := Validate(root)
			if !report.OK() {
				t.Fatalf("Validate problems = %v", report.Problems)
			}
		})
	}
}

func TestLogoAbsentDoesNotAutoScanAndClaudeManifestIgnoresLogo(t *testing.T) {
	t.Run("native absent logo does not auto-scan", func(t *testing.T) {
		root := makeLogoPluginDir(t, `{"name":"nologo"}`, map[string][]byte{
			"logo.png": makeTestPNG(t, 256, 256),
		})
		p, err := Load(root, LoadOptions{})
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if p.Logo != "" || p.LogoFile != "" || p.LogoMIME != "" || p.LogoHash != "" || p.LogoProblem != "" {
			t.Fatalf("unexpected logo fields when absent: %+v", p)
		}
	})

	t.Run("claude manifest ignores logo", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "claude-plugin")
		writeFile(t, filepath.Join(root, ".claude-plugin", "plugin.json"), `{"name":"claudedemo","logo":"logo.png"}`)
		if err := os.WriteFile(filepath.Join(root, "logo.png"), makeTestPNG(t, 256, 256), 0o644); err != nil {
			t.Fatal(err)
		}
		p, err := Load(root, LoadOptions{})
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if p.Native {
			t.Fatal("expected Native=false")
		}
		if p.Logo != "" || p.LogoFile != "" || p.LogoMIME != "" || p.LogoHash != "" || p.LogoProblem != "" {
			t.Fatalf("claude manifest must ignore logo, got: %q / %q / %q", p.Logo, p.LogoHash, p.LogoProblem)
		}
	})
}

func TestLogoRejectionsDegradeOnLoadAndFailValidate(t *testing.T) {
	png256 := makeTestPNG(t, 256, 256)
	jpg256 := makeTestJPEG(t, 256, 256)
	oversized := make([]byte, maxLogoBytes+1)
	copy(oversized, png256)

	cases := []struct {
		name    string
		logo    string
		files   map[string][]byte
		setup   func(t *testing.T, root string)
		wantSub string
	}{
		{
			name:    "svg rejected",
			logo:    "logo.svg",
			files:   map[string][]byte{"logo.svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="256" height="256"/>`)},
			wantSub: "SVG",
		},
		{
			name:    "gif rejected",
			logo:    "logo.gif",
			files:   map[string][]byte{"logo.gif": []byte("GIF89a")},
			wantSub: "unsupported logo format",
		},
		{
			name:    "apng rejected",
			logo:    "logo.png",
			files:   map[string][]byte{"logo.png": makeTestAPNG(t, 256, 256)},
			wantSub: "animated PNG",
		},
		{
			name:    "animated webp rejected",
			logo:    "logo.webp",
			files:   map[string][]byte{"logo.webp": makeTestAnimatedWebP(256, 256)},
			wantSub: "animated WebP",
		},
		{
			name:    "non-square png rejected",
			logo:    "logo.png",
			files:   map[string][]byte{"logo.png": makeTestPNG(t, 256, 512)},
			wantSub: "square",
		},
		{
			name:    "non-square jpg rejected",
			logo:    "logo.jpg",
			files:   map[string][]byte{"logo.jpg": makeTestJPEG(t, 512, 256)},
			wantSub: "square",
		},
		{
			name:    "below 256 rejected",
			logo:    "logo.png",
			files:   map[string][]byte{"logo.png": makeTestPNG(t, 255, 255)},
			wantSub: "256x256",
		},
		{
			name:    "above 2048 rejected",
			logo:    "logo.png",
			files:   map[string][]byte{"logo.png": makeTestPNG(t, 2049, 2049)},
			wantSub: "2048x2048",
		},
		{
			name:    "exceeds 2 MiB rejected",
			logo:    "logo.png",
			files:   map[string][]byte{"logo.png": oversized},
			wantSub: "2 MiB",
		},
		{
			name:    "empty file rejected",
			logo:    "logo.png",
			files:   map[string][]byte{"logo.png": {}},
			wantSub: "empty",
		},
		{
			name:    "magic mismatch png ext jpeg bytes",
			logo:    "logo.png",
			files:   map[string][]byte{"logo.png": jpg256},
			wantSub: "valid PNG",
		},
		{
			name:    "magic mismatch webp ext png bytes",
			logo:    "logo.webp",
			files:   map[string][]byte{"logo.webp": png256},
			wantSub: "valid WebP",
		},
		{
			name:    "magic mismatch jpg ext png bytes",
			logo:    "logo.jpg",
			files:   map[string][]byte{"logo.jpg": png256},
			wantSub: "valid JPEG",
		},
		{
			name:    "missing file",
			logo:    "missing.png",
			wantSub: "does not exist",
		},
		{
			name: "directory path",
			logo: "assets.png",
			setup: func(t *testing.T, root string) {
				if err := os.MkdirAll(filepath.Join(root, "assets.png"), 0o755); err != nil {
					t.Fatal(err)
				}
			},
			wantSub: "not a regular file",
		},
		{
			name:    "path traversal rejected",
			logo:    "../logo.png",
			wantSub: "..",
		},
		{
			name:    "absolute path rejected",
			logo:    "/tmp/logo.png",
			wantSub: "relative",
		},
		{
			name:    "http url rejected",
			logo:    "https://example.com/logo.png",
			wantSub: "not a URL",
		},
		{
			name:    "data url rejected",
			logo:    "data:image/png;base64,iVBORw0KGgo=",
			wantSub: "not a URL",
		},
		{
			name: "symlink file rejected",
			logo: "logo.png",
			setup: func(t *testing.T, root string) {
				if runtime.GOOS == "windows" {
					t.Skip("symlinks require privileges on windows")
				}
				outside := filepath.Join(t.TempDir(), "outside.png")
				if err := os.WriteFile(outside, png256, 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, filepath.Join(root, "logo.png")); err != nil {
					t.Fatal(err)
				}
			},
			wantSub: "symlink",
		},
		{
			name: "symlink parent dir rejected",
			logo: "linkdir/logo.png",
			setup: func(t *testing.T, root string) {
				if runtime.GOOS == "windows" {
					t.Skip("symlinks require privileges on windows")
				}
				outsideDir := t.TempDir()
				if err := os.WriteFile(filepath.Join(outsideDir, "logo.png"), png256, 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outsideDir, filepath.Join(root, "linkdir")); err != nil {
					t.Fatal(err)
				}
			},
			wantSub: "symlink",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			manifest := `{"name":"demo","logo":` + mustJSONLogo(tc.logo) + `}`
			root := makeLogoPluginDir(t, manifest, tc.files)
			if tc.setup != nil {
				tc.setup(t, root)
			}
			// Degrade cleanly: Load succeeds without failing the plugin.
			p, err := Load(root, LoadOptions{})
			if err != nil {
				t.Fatalf("Load should degrade, got error: %v", err)
			}
			if p.Logo != "" || p.LogoFile != "" || p.LogoMIME != "" || p.LogoHash != "" {
				t.Fatalf("degraded logo left fields populated: Logo=%q File=%q MIME=%q Hash=%q", p.Logo, p.LogoFile, p.LogoMIME, p.LogoHash)
			}
			if p.LogoProblem == "" || !strings.Contains(p.LogoProblem, tc.wantSub) {
				t.Fatalf("LogoProblem = %q, want substring %q", p.LogoProblem, tc.wantSub)
			}
			// Validate must report the logo problem (non-OK).
			report := Validate(root)
			if report.OK() {
				t.Fatalf("Validate unexpectedly OK for %s", tc.name)
			}
			found := false
			for _, prob := range report.Problems {
				if strings.HasPrefix(prob, "logo:") && strings.Contains(prob, tc.wantSub) {
					found = true
				}
			}
			if !found {
				t.Fatalf("Validate problems = %v, want logo problem containing %q", report.Problems, tc.wantSub)
			}
		})
	}
}

func TestValidateRejectsLogoMissingFromDeclaredFiles(t *testing.T) {
	root := makeLogoPluginDir(t, `{
		"name": "demo",
		"logo": "logo.png",
		"files": ["skills/hi/SKILL.md"]
	}`, map[string][]byte{
		"logo.png":           makeTestPNG(t, 256, 256),
		"skills/hi/SKILL.md": []byte("---\nname: hi\ndescription: Hi\n---\nHi\n"),
	})

	// Load succeeds (logo exists on disk, files list is valid).
	p, err := Load(root, LoadOptions{})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if p.Logo != "logo.png" || p.LogoProblem != "" {
		t.Fatalf("unexpected load state: Logo=%q Problem=%q", p.Logo, p.LogoProblem)
	}
	// Validate reports problem because "files" is declared and omits "logo.png".
	report := Validate(root)
	if report.OK() {
		t.Fatal("Validate should fail when files is declared and omits logo")
	}
	if !slices.ContainsFunc(report.Problems, func(s string) bool {
		return strings.Contains(s, "logo.png") && strings.Contains(s, "files")
	}) {
		t.Fatalf("problems = %v, want logo-missing-from-files problem", report.Problems)
	}
}

func TestHTTPLogoEndpointInstalledPreviewAndCaching(t *testing.T) {
	pngBytes := makeTestPNG(t, 256, 256)
	pngSum := sha256.Sum256(pngBytes)
	wantHash := hex.EncodeToString(pngSum[:8])
	wantETag := `"` + wantHash + `"`

	// Plugin with valid logo.
	withLogoDir := makeLogoPluginDir(t, `{"name":"withlogo","title":"With Logo","logo":"logo.png"}`, map[string][]byte{
		"logo.png": pngBytes,
	})
	// Plugin with no logo.
	noLogoDir := makeLogoPluginDir(t, `{"name":"nologo"}`, map[string][]byte{
		"skills/hi/SKILL.md": []byte("---\nname: hi\ndescription: Hi\n---\nHi\n"),
	})
	// Plugin with degraded logo.
	badLogoDir := makeLogoPluginDir(t, `{"name":"badlogo","logo":"logo.svg"}`, map[string][]byte{
		"logo.svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`),
	})

	stateDir := t.TempDir()
	h := NewHTTPHandler(HTTPHandlerOptions{StateDir: stateDir})
	routes := h.Routes()
	logoHandler := routes["/plugins/logo"]
	if logoHandler == nil {
		t.Fatal("/plugins/logo route not registered")
	}

	// 1) Preview with valid logo -> Preview JSON carries logo & logo_hash; GET /plugins/logo?preview_id=... works.
	prevBody, _ := json.Marshal(map[string]string{"source": withLogoDir})
	prevRec := httptest.NewRecorder()
	routes["/settings/plugins/preview"](prevRec, httptest.NewRequest(http.MethodPost, "/settings/plugins/preview", bytes.NewReader(prevBody)))
	if prevRec.Code != http.StatusOK {
		t.Fatalf("preview = %d: %s", prevRec.Code, prevRec.Body.String())
	}
	var prevResp struct {
		OK      bool    `json:"ok"`
		Preview Preview `json:"preview"`
	}
	if err := json.Unmarshal(prevRec.Body.Bytes(), &prevResp); err != nil {
		t.Fatal(err)
	}
	if prevResp.Preview.Logo != "logo.png" || prevResp.Preview.LogoHash != wantHash || prevResp.Preview.LogoProblem != "" {
		t.Fatalf("preview logo fields = %+v", prevResp.Preview)
	}
	// Never inline base64 in preview JSON.
	if strings.Contains(prevRec.Body.String(), "data:image/") {
		t.Fatalf("preview response must not inline base64: %s", prevRec.Body.String())
	}

	// Fetch preview logo with matching v -> immutable cache.
	rec := httptest.NewRecorder()
	logoHandler(rec, httptest.NewRequest(http.MethodGet, "/plugins/logo?preview_id="+prevResp.Preview.ID+"&v="+wantHash, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET preview logo = %d: %s", rec.Code, rec.Body.String())
	}
	assertLogoHeaders(t, rec.Header(), "image/png", wantETag, "private, max-age=31536000, immutable")
	if !bytes.Equal(rec.Body.Bytes(), pngBytes) {
		t.Fatalf("preview logo bytes mismatch (got %d bytes, want %d)", rec.Body.Len(), len(pngBytes))
	}

	// Install the previewed plugin (consuming the preview).
	instBody, _ := json.Marshal(map[string]any{
		"preview_id": prevResp.Preview.ID,
		"name":       prevResp.Preview.Name,
		"source":     prevResp.Preview.Source.URL,
		"commit":     prevResp.Preview.Source.Commit,
	})
	instRec := httptest.NewRecorder()
	routes["/settings/plugins/install"](instRec, httptest.NewRequest(http.MethodPost, "/settings/plugins/install", bytes.NewReader(instBody)))
	if instRec.Code != http.StatusOK {
		t.Fatalf("install = %d: %s", instRec.Code, instRec.Body.String())
	}

	// Consumed preview_id now returns 404.
	rec = httptest.NewRecorder()
	logoHandler(rec, httptest.NewRequest(http.MethodGet, "/plugins/logo?preview_id="+prevResp.Preview.ID, nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("consumed preview_id = %d, want 404", rec.Code)
	}

	// Install nologo and badlogo too.
	if _, err := h.store.Install(context.Background(), InstallOptions{Source: noLogoDir, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.Install(context.Background(), InstallOptions{Source: badLogoDir, FromPerson: true}); err != nil {
		t.Fatal(err)
	}

	// Check GET /settings/plugins View metadata.
	listRec := httptest.NewRecorder()
	routes["/settings/plugins"](listRec, httptest.NewRequest(http.MethodGet, "/settings/plugins", nil))
	if listRec.Code != http.StatusOK {
		t.Fatalf("list = %d: %s", listRec.Code, listRec.Body.String())
	}
	if strings.Contains(listRec.Body.String(), "data:image/") {
		t.Fatalf("list response must not inline base64: %s", listRec.Body.String())
	}
	var listResp struct {
		Items []View `json:"items"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	byName := map[string]View{}
	for _, it := range listResp.Items {
		byName[it.Name] = it
	}
	if byName["withlogo"].Logo != "logo.png" || byName["withlogo"].LogoHash != wantHash || byName["withlogo"].LogoProblem != "" {
		t.Fatalf("withlogo view = %+v", byName["withlogo"])
	}
	if byName["badlogo"].Logo != "" || byName["badlogo"].LogoHash != "" || !strings.Contains(byName["badlogo"].LogoProblem, "SVG") {
		t.Fatalf("badlogo view = %+v", byName["badlogo"])
	}

	// 2) Installed enabled plugin: without v -> Cache-Control: no-cache.
	rec = httptest.NewRecorder()
	logoHandler(rec, httptest.NewRequest(http.MethodGet, "/plugins/logo?name=withlogo", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET installed logo = %d: %s", rec.Code, rec.Body.String())
	}
	assertLogoHeaders(t, rec.Header(), "image/png", wantETag, "no-cache")
	if !bytes.Equal(rec.Body.Bytes(), pngBytes) {
		t.Fatal("installed logo bytes mismatch")
	}

	// Mismatched v -> Cache-Control: no-cache.
	rec = httptest.NewRecorder()
	logoHandler(rec, httptest.NewRequest(http.MethodGet, "/plugins/logo?name=withlogo&v=0000000000000000", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET mismatched v = %d", rec.Code)
	}
	assertLogoHeaders(t, rec.Header(), "image/png", wantETag, "no-cache")

	// Matching v -> immutable cache.
	rec = httptest.NewRecorder()
	logoHandler(rec, httptest.NewRequest(http.MethodGet, "/plugins/logo?name=withlogo&v="+wantHash, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET matching v = %d", rec.Code)
	}
	assertLogoHeaders(t, rec.Header(), "image/png", wantETag, "private, max-age=31536000, immutable")

	// If-None-Match -> 304 Not Modified with empty body.
	for _, inm := range []string{wantETag, "W/" + wantETag, `"other", ` + wantETag, "*"} {
		inmReq := httptest.NewRequest(http.MethodGet, "/plugins/logo?name=withlogo&v="+wantHash, nil)
		inmReq.Header.Set("If-None-Match", inm)
		inmRec := httptest.NewRecorder()
		logoHandler(inmRec, inmReq)
		if inmRec.Code != http.StatusNotModified {
			t.Fatalf("If-None-Match %q = %d, want 304", inm, inmRec.Code)
		}
		if inmRec.Body.Len() != 0 {
			t.Fatalf("304 body length = %d, want 0", inmRec.Body.Len())
		}
		if inmRec.Header().Get("ETag") != wantETag {
			t.Fatalf("304 ETag = %q, want %q", inmRec.Header().Get("ETag"), wantETag)
		}
	}

	// 3) Disable plugin -> GET /plugins/logo STILL serves 200 regardless of Enabled.
	if err := h.store.SetEnabled("withlogo", false); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	logoHandler(rec, httptest.NewRequest(http.MethodGet, "/plugins/logo?name=withlogo&v="+wantHash, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("disabled plugin logo = %d, want 200", rec.Code)
	}

	// 4) Expired preview returns 404.
	prev2, err := h.store.Preview(context.Background(), InstallOptions{Source: withLogoDir, FromPerson: true})
	if err != nil {
		t.Fatal(err)
	}
	previews.Lock()
	if staged, ok := previews.byID[prev2.ID]; ok {
		staged.preview.ExpiresAt = time.Now().Add(-time.Minute)
	}
	previews.Unlock()
	rec = httptest.NewRecorder()
	logoHandler(rec, httptest.NewRequest(http.MethodGet, "/plugins/logo?preview_id="+prev2.ID, nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expired preview logo = %d, want 404", rec.Code)
	}

	// 5) Error status codes: 405, 400, 404.
	for _, tc := range []struct {
		name   string
		method string
		target string
		want   int
	}{
		{"POST method not allowed", http.MethodPost, "/plugins/logo?name=withlogo", http.StatusMethodNotAllowed},
		{"neither name nor preview_id", http.MethodGet, "/plugins/logo", http.StatusBadRequest},
		{"both name and preview_id", http.MethodGet, "/plugins/logo?name=withlogo&preview_id=pp_1", http.StatusBadRequest},
		{"unknown plugin", http.MethodGet, "/plugins/logo?name=doesnotexist", http.StatusNotFound},
		{"unknown preview_id", http.MethodGet, "/plugins/logo?preview_id=pp_missing", http.StatusNotFound},
		{"installed without logo", http.MethodGet, "/plugins/logo?name=nologo", http.StatusNotFound},
		{"installed with degraded logo", http.MethodGet, "/plugins/logo?name=badlogo", http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			logoHandler(rec, httptest.NewRequest(tc.method, tc.target, nil))
			if rec.Code != tc.want {
				t.Fatalf("%s = %d, want %d (%s)", tc.name, rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

func assertLogoHeaders(t *testing.T, hdr http.Header, wantMIME, wantETag, wantCache string) {
	t.Helper()
	if got := hdr.Get("Content-Type"); got != wantMIME {
		t.Fatalf("Content-Type = %q, want %q", got, wantMIME)
	}
	if got := hdr.Get("Content-Disposition"); got != "inline" {
		t.Fatalf("Content-Disposition = %q, want inline", got)
	}
	if got := hdr.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := hdr.Get("Content-Security-Policy"); got != "default-src 'none'; sandbox" {
		t.Fatalf("Content-Security-Policy = %q, want default-src 'none'; sandbox", got)
	}
	if got := hdr.Get("ETag"); got != wantETag {
		t.Fatalf("ETag = %q, want %q", got, wantETag)
	}
	if got := hdr.Get("Cache-Control"); got != wantCache {
		t.Fatalf("Cache-Control = %q, want %q", got, wantCache)
	}
}

func mustJSONLogo(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
