package daemonruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/spf13/viper"
)

func TestRuntimePluginRoutesDecoupledFromAgentSettingsEnabled(t *testing.T) {
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, image.NewNRGBA(image.Rect(0, 0, 256, 256))); err != nil {
		t.Fatal(err)
	}
	srcDir := filepath.Join(t.TempDir(), "logo-demo")
	if err := os.MkdirAll(filepath.Join(srcDir, ".morph-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, ".morph-plugin", "plugin.json"), []byte(`{"name":"logo-demo","logo":"logo.png"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "logo.png"), pngBuf.Bytes(), 0o644); err != nil {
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

	t.Run("state dir configured without AgentSettingsEnabled", func(t *testing.T) {
		handler := NewHandler(RoutesOptions{
			Mode:      "console",
			AuthToken: "token",
			RuntimePaths: runtimepaths.Paths{
				StateDir:   stateDir,
				PluginsDir: filepath.Join(stateDir, plugins.DirName),
			},
		})

		// Auth is enforced on plugin routes.
		unauthRec := httptest.NewRecorder()
		handler.ServeHTTP(unauthRec, httptest.NewRequest(http.MethodGet, "/plugins/logo?name=logo-demo", nil))
		if unauthRec.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated /plugins/logo = %d, want 401", unauthRec.Code)
		}

		// Plugin logo (installed and preview) and plugin list work with active=true.
		for _, path := range []string{"/plugins/logo?name=logo-demo", "/plugins/logo?preview_id=" + preview.ID} {
			logoReq := httptest.NewRequest(http.MethodGet, path, nil)
			logoReq.Header.Set("Authorization", "Bearer token")
			logoRec := httptest.NewRecorder()
			handler.ServeHTTP(logoRec, logoReq)
			if logoRec.Code != http.StatusOK || logoRec.Header().Get("Content-Type") != "image/png" {
				t.Fatalf("GET %s = %d %q (%s), want 200 image/png", path, logoRec.Code, logoRec.Header().Get("Content-Type"), logoRec.Body.String())
			}
		}

		listReq := httptest.NewRequest(http.MethodGet, "/settings/plugins", nil)
		listReq.Header.Set("Authorization", "Bearer token")
		listRec := httptest.NewRecorder()
		handler.ServeHTTP(listRec, listReq)
		if listRec.Code != http.StatusOK {
			t.Fatalf("GET /settings/plugins = %d (%s), want 200", listRec.Code, listRec.Body.String())
		}
		var listPayload struct {
			Active bool `json:"active"`
		}
		if err := json.Unmarshal(listRec.Body.Bytes(), &listPayload); err != nil {
			t.Fatalf("decode /settings/plugins: %v", err)
		}
		if !listPayload.Active {
			t.Fatal("GET /settings/plugins active = false, want true")
		}

		// Agent settings and codex auth stay disabled.
		for _, path := range []string{"/settings/agent", "/auth/codex/status"} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Authorization", "Bearer token")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("GET %s = %d, want 404 (%s)", path, rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("plugins disabled (empty PluginsDir, non-empty StateDir) still serves inactive plugin routes", func(t *testing.T) {
		handler := NewHandler(RoutesOptions{
			Mode:      "console",
			AuthToken: "token",
			RuntimePaths: runtimepaths.Paths{
				StateDir: stateDir,
			},
		})

		listReq := httptest.NewRequest(http.MethodGet, "/settings/plugins", nil)
		listReq.Header.Set("Authorization", "Bearer token")
		listRec := httptest.NewRecorder()
		handler.ServeHTTP(listRec, listReq)
		if listRec.Code != http.StatusOK {
			t.Fatalf("GET /settings/plugins = %d (%s), want 200", listRec.Code, listRec.Body.String())
		}
		var listPayload struct {
			Active bool `json:"active"`
		}
		if err := json.Unmarshal(listRec.Body.Bytes(), &listPayload); err != nil {
			t.Fatalf("decode /settings/plugins: %v", err)
		}
		if listPayload.Active {
			t.Fatal("GET /settings/plugins active = true, want false when PluginsDir is empty")
		}

		logoReq := httptest.NewRequest(http.MethodGet, "/plugins/logo?name=logo-demo", nil)
		logoReq.Header.Set("Authorization", "Bearer token")
		logoRec := httptest.NewRecorder()
		handler.ServeHTTP(logoRec, logoReq)
		if logoRec.Code != http.StatusOK {
			t.Fatalf("GET /plugins/logo = %d (%s), want 200", logoRec.Code, logoRec.Body.String())
		}
	})

	t.Run("partial RuntimePaths with empty StateDir does not register plugin routes", func(t *testing.T) {
		handler := NewHandler(RoutesOptions{
			Mode:      "console",
			AuthToken: "token",
			RuntimePaths: runtimepaths.Paths{
				CronPath: filepath.Join(t.TempDir(), "cron.json"),
			},
		})
		for _, path := range []string{"/plugins/logo?name=logo-demo", "/settings/plugins"} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Authorization", "Bearer token")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("GET %s with empty StateDir = %d, want 404 (%s)", path, rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("AgentSettingsEnabled with reader and zero RuntimePaths still serves both settings and plugin routes", func(t *testing.T) {
		reader := viper.New()
		reader.Set("file_state_dir", stateDir)
		handler := NewHandler(RoutesOptions{
			Mode:                 "telegram",
			AuthToken:            "token",
			AgentSettingsEnabled: true,
			AgentSettingsReader:  reader,
		})
		for _, path := range []string{"/settings/agent", "/plugins/logo?name=logo-demo", "/settings/plugins"} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Authorization", "Bearer token")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s = %d, want 200 (%s)", path, rec.Code, rec.Body.String())
			}
		}
	})
}
