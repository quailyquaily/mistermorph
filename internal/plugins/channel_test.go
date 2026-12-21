package plugins

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChannelIconValidationAndHTTPView(t *testing.T) {
	t.Run("valid SVG icon produces data URL and appears in HTTP view", func(t *testing.T) {
		pluginDir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(pluginDir, ".morph-plugin"), 0o755); err != nil {
			t.Fatal(err)
		}
		manifest := `{
  "name": "chan-icon-ok",
  "description": "Channel with SVG icon",
  "channel": {
    "id": "icon_ok_js",
    "title": "Icon OK",
    "entry": "channel.js",
    "icon": "icon.svg",
    "contact_prefixes": ["icon_ok_js:"],
    "capabilities": ["dm"]
  }
}`
		if err := os.WriteFile(filepath.Join(pluginDir, ".morph-plugin", "plugin.json"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pluginDir, "channel.js"), []byte(`export default { async run(h) {}, async sendText(h, r) { return {}; } };`), 0o644); err != nil {
			t.Fatal(err)
		}
		svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><circle cx="16" cy="16" r="14" fill="#4466ee"/></svg>`
		if err := os.WriteFile(filepath.Join(pluginDir, "icon.svg"), []byte(svg), 0o644); err != nil {
			t.Fatal(err)
		}

		rep := Validate(pluginDir)
		if !rep.OK() {
			t.Fatalf("Validate() problems = %v", rep.Problems)
		}
		if rep.Plugin == nil || rep.Plugin.Channel == nil || !strings.HasPrefix(rep.Plugin.Channel.IconDataURL, "data:image/svg+xml;base64,") {
			t.Fatalf("expected SVG data URL on preview, got %+v", rep.Plugin)
		}

		stateDir := t.TempDir()
		onChangeCalls := 0
		h := NewHTTPHandler(HTTPHandlerOptions{
			StateDir: stateDir,
			OnChange: func() { onChangeCalls++ },
		})

		// Preview and install via HTTP handler, then inspect GET /settings/plugins.
		prevBody, _ := json.Marshal(map[string]any{"source": pluginDir})
		prevRec := httptest.NewRecorder()
		h.Preview(prevRec, httptest.NewRequest(http.MethodPost, "/settings/plugins/preview", bytes.NewReader(prevBody)))
		if prevRec.Code != http.StatusOK {
			t.Fatalf("Preview status = %d: %s", prevRec.Code, prevRec.Body.String())
		}
		var prevResp struct {
			Preview Preview `json:"preview"`
		}
		_ = json.Unmarshal(prevRec.Body.Bytes(), &prevResp)

		instBody, _ := json.Marshal(map[string]any{
			"preview_id": prevResp.Preview.ID,
			"name":       prevResp.Preview.Name,
			"source":     prevResp.Preview.Source.URL,
			"commit":     prevResp.Preview.Source.Commit,
		})
		instRec := httptest.NewRecorder()
		h.Install(instRec, httptest.NewRequest(http.MethodPost, "/settings/plugins/install", bytes.NewReader(instBody)))
		if instRec.Code != http.StatusOK {
			t.Fatalf("Install status = %d: %s", instRec.Code, instRec.Body.String())
		}
		if onChangeCalls != 1 {
			t.Fatalf("onChangeCalls = %d, want 1", onChangeCalls)
		}

		listRec := httptest.NewRecorder()
		h.List(listRec, httptest.NewRequest(http.MethodGet, "/settings/plugins", nil))
		var listResp struct {
			Items []View `json:"items"`
		}
		if err := json.Unmarshal(listRec.Body.Bytes(), &listResp); err != nil {
			t.Fatal(err)
		}
		var found *View
		for i := range listResp.Items {
			if listResp.Items[i].Name == "chan-icon-ok" {
				found = &listResp.Items[i]
				break
			}
		}
		if found == nil || found.Channel == nil || found.Channel.ID != "icon_ok_js" || !strings.HasPrefix(found.Channel.IconDataURL, "data:image/svg+xml;base64,") {
			t.Fatalf("expected channel + icon_data_url in View, got %+v", found)
		}
	})

	t.Run("SVG with script or event handler is rejected", func(t *testing.T) {
		for _, badSVG := range []string{
			`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`,
			`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"></svg>`,
		} {
			pluginDir := t.TempDir()
			_ = os.MkdirAll(filepath.Join(pluginDir, ".morph-plugin"), 0o755)
			_ = os.WriteFile(filepath.Join(pluginDir, ".morph-plugin", "plugin.json"), []byte(`{
  "name": "bad-svg",
  "channel": { "id": "bad_svg_js", "entry": "channel.js", "icon": "icon.svg" }
}`), 0o644)
			_ = os.WriteFile(filepath.Join(pluginDir, "channel.js"), []byte(`export default { async run() {} };`), 0o644)
			_ = os.WriteFile(filepath.Join(pluginDir, "icon.svg"), []byte(badSVG), 0o644)

			rep := Validate(pluginDir)
			if rep.OK() {
				t.Fatalf("expected bad SVG %q to fail validation", badSVG)
			}
		}
	})
}
