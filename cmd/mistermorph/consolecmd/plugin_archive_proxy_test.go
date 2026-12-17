package consolecmd

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/spf13/viper"
)

func buildPluginTestZip(t *testing.T, extraBytes int) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	writeEntry := func(name string, method uint16, content []byte) {
		t.Helper()
		hdr := &zip.FileHeader{Name: name, Method: method}
		hdr.SetMode(0o644)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	writeEntry("demo-main/.morph-plugin/plugin.json", zip.Deflate, []byte(`{"name":"proxy-zip","version":"1.0.0","description":"Uploaded via proxy."}`))
	writeEntry("demo-main/skills/hi/SKILL.md", zip.Deflate, []byte("---\nname: hi\ndescription: Hi\n---\nHi\n"))
	if extraBytes > 0 {
		// Store incompressible random data so the ZIP itself exceeds the default 4 MiB proxy cap.
		blob := make([]byte, extraBytes)
		if _, err := rand.Read(blob); err != nil {
			t.Fatal(err)
		}
		writeEntry("demo-main/assets/data.bin", zip.Store, blob)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestPluginPreviewArchiveDirectAndThroughProxy(t *testing.T) {
	stateDir := t.TempDir()
	settings := viper.New()
	configdefaults.Apply(settings)
	mux := http.NewServeMux()
	daemonruntime.RegisterRoutes(mux, daemonruntime.RoutesOptions{
		Mode:                 "console",
		AuthToken:            "token",
		AgentSettingsEnabled: true,
		RuntimePaths: runtimepaths.Paths{
			StateDir:   stateDir,
			PluginsDir: filepath.Join(stateDir, plugins.DirName),
		},
		AgentSettingsReader: settings,
	})

	client := newInProcessRuntimeEndpointClient(func() inProcessRuntimeView {
		return inProcessRuntimeView{handler: mux, authToken: "token"}
	}, nil)
	srv := endpointServer(client)

	// Build a ~5 MiB ZIP so we also verify handleProxy allows >4 MiB for /settings/plugins/preview-archive.
	zipData := buildPluginTestZip(t, 5<<20)
	if len(zipData) <= 4<<20 {
		t.Fatalf("expected test zip > 4 MiB, got %d", len(zipData))
	}

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", "proxy-plugin.zip")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(zipData); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/proxy?endpoint=ep&uri=/settings/plugins/preview-archive", bytes.NewReader(body.Bytes()))
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	srv.handleProxy(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("proxied preview-archive = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK      bool            `json:"ok"`
		Preview plugins.Preview `json:"preview"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v: %s", err, rec.Body.String())
	}
	if !resp.OK || resp.Preview.Name != "proxy-zip" || resp.Preview.Source.URL != "proxy-plugin.zip" || !strings.HasPrefix(resp.Preview.Source.Commit, "sha256:") {
		t.Fatalf("preview = %+v", resp.Preview)
	}

	// Install the proxied preview via /api/proxy?endpoint=ep&uri=/settings/plugins/install.
	installBody, _ := json.Marshal(map[string]any{
		"preview_id": resp.Preview.ID,
		"name":       resp.Preview.Name,
		"source":     resp.Preview.Source.URL,
		"commit":     resp.Preview.Source.Commit,
	})
	instReq := httptest.NewRequest(http.MethodPost, "/api/proxy?endpoint=ep&uri=/settings/plugins/install", bytes.NewReader(installBody))
	instReq.Header.Set("Content-Type", "application/json")
	instRec := httptest.NewRecorder()
	srv.handleProxy(instRec, instReq)
	if instRec.Code != http.StatusOK {
		t.Fatalf("proxied install = %d: %s", instRec.Code, instRec.Body.String())
	}
	var listResp struct {
		OK    bool           `json:"ok"`
		Items []plugins.View `json:"items"`
	}
	if err := json.Unmarshal(instRec.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Items) != 1 || listResp.Items[0].Name != "proxy-zip" || listResp.Items[0].Kind != plugins.KindArchive {
		t.Fatalf("items = %+v", listResp.Items)
	}

	// Also verify direct Console API registration and auth middleware for /api/settings/plugins/preview-archive.
	localState := t.TempDir()
	sessions := newSessionStore(localState)
	t.Cleanup(func() { _ = sessions.Close() })
	sessionToken, _, err := sessions.Create(time.Hour)
	if err != nil {
		t.Fatalf("create console session: %v", err)
	}
	directSrv := &server{
		cfg: serveConfig{
			basePath: "/",
			stateDir: localState,
			password: "configured",
		},
		sessions: sessions,
	}
	directHandler := directSrv.handler()
	smallZip := buildPluginTestZip(t, 0)

	unauthReq := httptest.NewRequest(http.MethodPost, "/api/settings/plugins/preview-archive", bytes.NewReader(smallZip))
	unauthReq.Header.Set("Content-Type", "application/zip")
	unauthRec := httptest.NewRecorder()
	directHandler.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated direct preview-archive = %d, want 401 (%s)", unauthRec.Code, unauthRec.Body.String())
	}

	directReq := httptest.NewRequest(http.MethodPost, "/api/settings/plugins/preview-archive", bytes.NewReader(smallZip))
	directReq.Header.Set("Content-Type", "application/zip")
	directReq.Header.Set("Authorization", "Bearer "+sessionToken)
	directRec := httptest.NewRecorder()
	directHandler.ServeHTTP(directRec, directReq)
	if directRec.Code != http.StatusOK {
		t.Fatalf("direct preview-archive = %d: %s", directRec.Code, directRec.Body.String())
	}
	var directResp struct {
		OK      bool            `json:"ok"`
		Preview plugins.Preview `json:"preview"`
	}
	if err := json.Unmarshal(directRec.Body.Bytes(), &directResp); err != nil {
		t.Fatalf("decode direct response: %v: %s", err, directRec.Body.String())
	}
	if !directResp.OK || directResp.Preview.Name != "proxy-zip" || !strings.HasPrefix(directResp.Preview.Source.Commit, "sha256:") {
		t.Fatalf("direct preview = %+v", directResp.Preview)
	}

	// Raw application/zip uploads through /api/proxy must preserve the uploaded filename
	// (from Content-Disposition or X-Filename) across both in-process and remote daemon clients.
	remoteDaemon := httptest.NewServer(mux)
	t.Cleanup(remoteDaemon.Close)
	remoteSrv := endpointServer(newDaemonTaskClient(remoteDaemon.URL, "token"))

	rawCases := []struct {
		name       string
		srv        *server
		headers    map[string]string
		wantSource string
	}{
		{
			name:       "in-process proxy Content-Disposition filename",
			srv:        srv,
			headers:    map[string]string{"Content-Disposition": `attachment; filename="raw-dispo.zip"`},
			wantSource: "raw-dispo.zip",
		},
		{
			name:       "in-process proxy X-Filename",
			srv:        srv,
			headers:    map[string]string{"X-Filename": "raw-xfile.zip"},
			wantSource: "raw-xfile.zip",
		},
		{
			name:       "in-process proxy fallback without filename",
			srv:        srv,
			headers:    nil,
			wantSource: "uploaded.zip",
		},
		{
			name:       "remote daemon proxy Content-Disposition filename",
			srv:        remoteSrv,
			headers:    map[string]string{"Content-Disposition": `attachment; filename="remote-dispo.zip"`},
			wantSource: "remote-dispo.zip",
		},
		{
			name:       "remote daemon proxy X-Filename",
			srv:        remoteSrv,
			headers:    map[string]string{"X-Filename": "remote-xfile.zip"},
			wantSource: "remote-xfile.zip",
		},
	}
	for _, tc := range rawCases {
		t.Run(tc.name, func(t *testing.T) {
			rawReq := httptest.NewRequest(http.MethodPost, "/api/proxy?endpoint=ep&uri=/settings/plugins/preview-archive", bytes.NewReader(smallZip))
			rawReq.Header.Set("Content-Type", "application/zip")
			for k, v := range tc.headers {
				rawReq.Header.Set(k, v)
			}
			rawRec := httptest.NewRecorder()
			tc.srv.handleProxy(rawRec, rawReq)
			if rawRec.Code != http.StatusOK {
				t.Fatalf("proxied raw preview-archive = %d: %s", rawRec.Code, rawRec.Body.String())
			}
			var rawResp struct {
				OK      bool            `json:"ok"`
				Preview plugins.Preview `json:"preview"`
			}
			if err := json.Unmarshal(rawRec.Body.Bytes(), &rawResp); err != nil {
				t.Fatalf("decode raw proxy response: %v: %s", err, rawRec.Body.String())
			}
			if !rawResp.OK || rawResp.Preview.Source.URL != tc.wantSource {
				t.Fatalf("raw proxy preview source = %q, want %q (preview=%+v)", rawResp.Preview.Source.URL, tc.wantSource, rawResp.Preview)
			}
		})
	}
}
