package daemonruntime

import "testing"

func TestIsUploadPathIncludesPluginPreviewArchive(t *testing.T) {
	for _, p := range []string{
		"/files/upload",
		"/voice/transcribe",
		"/settings/plugins/preview-archive",
		runtimeAPIPath + "/settings/plugins/preview-archive",
	} {
		if !isUploadPath(p) {
			t.Errorf("isUploadPath(%q) = false, want true", p)
		}
	}
	for _, p := range []string{"/tasks", "/settings/plugins", "/settings/plugins/preview"} {
		if isUploadPath(p) {
			t.Errorf("isUploadPath(%q) = true, want false", p)
		}
	}
}
