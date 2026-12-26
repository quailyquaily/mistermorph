package consolecmd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/spf13/viper"
)

func TestHandleProxyDownloadPluginLogoForwardsCacheAndSecurityHeaders(t *testing.T) {
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, image.NewNRGBA(image.Rect(0, 0, 256, 256))); err != nil {
		t.Fatal(err)
	}
	pngBytes := pngBuf.Bytes()
	sum := sha256.Sum256(pngBytes)
	logoHash := hex.EncodeToString(sum[:8])
	wantETag := `"` + logoHash + `"`

	srcDir := filepath.Join(t.TempDir(), "logo-demo")
	if err := os.MkdirAll(filepath.Join(srcDir, ".morph-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, ".morph-plugin", "plugin.json"), []byte(`{"name":"logo-demo","logo":"logo.png"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "logo.png"), pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	stateDir := t.TempDir()
	store := plugins.NewStore(stateDir)
	if _, err := store.Install(context.Background(), plugins.InstallOptions{Source: srcDir, FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	preview, err := store.Preview(context.Background(), plugins.InstallOptions{Source: srcDir, FromPerson: true})
	if err != nil {
		t.Fatal(err)
	}

	settings := viper.New()
	configdefaults.Apply(settings)
	settings.Set("file_state_dir", stateDir)
	paths := runtimepaths.FromReader(settings)

	localRT := &consoleLocalRuntime{
		runtimePaths: paths,
		generation: &consoleLocalRuntimeGeneration{
			paths:  paths,
			reader: settings,
		},
	}
	localOpts := localRT.routesOptions("token")
	if localOpts.AgentSettingsEnabled {
		t.Fatal("consoleLocalRuntime.routesOptions().AgentSettingsEnabled = true, want false")
	}
	inProcessHandler := daemonruntime.NewHandler(localOpts)

	inProcessClient := newInProcessRuntimeEndpointClient(func() inProcessRuntimeView {
		return inProcessRuntimeView{handler: inProcessHandler, authToken: "token"}
	}, nil)

	remoteMux := http.NewServeMux()
	daemonruntime.RegisterRoutes(remoteMux, daemonruntime.RoutesOptions{
		Mode:                 "telegram",
		AuthToken:            "token",
		AgentSettingsEnabled: true,
		RuntimePaths:         paths,
		AgentSettingsReader:  settings,
	})
	remoteDaemon := httptest.NewServer(remoteMux)
	t.Cleanup(remoteDaemon.Close)
	remoteClient := newDaemonTaskClient(remoteDaemon.URL, "token")

	// Guard against flipping AgentSettingsEnabled on for the local in-process runtime:
	// Console-owned settings routes must stay absent from the local runtime handler, while
	// /plugins/logo still enforces bearer auth.
	t.Run("local runtime keeps agent settings disabled and enforces plugin auth", func(t *testing.T) {
		for _, path := range []string{"/settings/agent", "/auth/codex/status"} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Authorization", "Bearer token")
			rec := httptest.NewRecorder()
			inProcessHandler.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("local runtime GET %s status = %d, want 404 (%s)", path, rec.Code, rec.Body.String())
			}
		}
		unauthRec := httptest.NewRecorder()
		inProcessHandler.ServeHTTP(unauthRec, httptest.NewRequest(http.MethodGet, "/plugins/logo?name=logo-demo", nil))
		if unauthRec.Code != http.StatusUnauthorized {
			t.Fatalf("local runtime unauthenticated GET /plugins/logo status = %d, want 401 (%s)", unauthRec.Code, unauthRec.Body.String())
		}
	})

	for _, target := range []struct {
		name      string
		srv       *server
		uri       string
		wantCache string
	}{
		{
			name:      "in-process installed immutable",
			srv:       endpointServer(inProcessClient),
			uri:       "/plugins/logo?name=logo-demo&v=" + logoHash,
			wantCache: "private, max-age=31536000, immutable",
		},
		{
			name:      "in-process installed no-cache",
			srv:       endpointServer(inProcessClient),
			uri:       "/plugins/logo?name=logo-demo",
			wantCache: "no-cache",
		},
		{
			name:      "in-process preview immutable",
			srv:       endpointServer(inProcessClient),
			uri:       "/plugins/logo?preview_id=" + preview.ID + "&v=" + logoHash,
			wantCache: "private, max-age=31536000, immutable",
		},
		{
			name:      "remote daemon installed immutable",
			srv:       endpointServer(remoteClient),
			uri:       "/plugins/logo?name=logo-demo&v=" + logoHash,
			wantCache: "private, max-age=31536000, immutable",
		},
	} {
		t.Run(target.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/proxy/download?endpoint=ep&uri="+url.QueryEscape(target.uri), nil)
			rec := httptest.NewRecorder()
			target.srv.handleProxyDownload(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body.String())
			}
			if got := rec.Header().Get("Content-Type"); got != "image/png" {
				t.Fatalf("Content-Type = %q, want image/png", got)
			}
			if got := rec.Header().Get("Content-Disposition"); got != "inline" {
				t.Fatalf("Content-Disposition = %q, want inline", got)
			}
			if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
				t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
			}
			if got := rec.Header().Get("Content-Security-Policy"); got != "default-src 'none'; sandbox" {
				t.Fatalf("Content-Security-Policy = %q, want default-src 'none'; sandbox", got)
			}
			if got := rec.Header().Get("ETag"); got != wantETag {
				t.Fatalf("ETag = %q, want %q", got, wantETag)
			}
			if got := rec.Header().Get("Cache-Control"); got != target.wantCache {
				t.Fatalf("Cache-Control = %q, want %q", got, target.wantCache)
			}
			if !bytes.Equal(rec.Body.Bytes(), pngBytes) {
				t.Fatalf("logo body mismatch (%d vs %d bytes)", rec.Body.Len(), len(pngBytes))
			}
		})
	}

	// Missing plugin logo propagates 404.
	req := httptest.NewRequest(http.MethodGet, "/api/proxy/download?endpoint=ep&uri="+url.QueryEscape("/plugins/logo?name=missing"), nil)
	rec := httptest.NewRecorder()
	endpointServer(inProcessClient).handleProxyDownload(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing plugin logo status = %d, want 404 (%s)", rec.Code, rec.Body.String())
	}
}
