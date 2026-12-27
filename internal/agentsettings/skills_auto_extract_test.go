package agentsettings

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/configdefaults"
	"github.com/spf13/viper"
)

func TestSkillsAutoExtractSettingsRoundTripViaSkillsAndSettingsRoutes(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")

	reader := viper.New()
	configdefaults.Apply(reader)
	reader.Set("file_state_dir", dir)

	owner := NewFileOwner(FileOwnerOptions{
		ConfigPath: configPath,
		Reader:     reader,
	})
	handler := NewHandler(HandlerOptions{Owner: owner})

	// 1. Default GET /settings/agent/skills reports auto_extract.enabled=false, min_tool_calls=5.
	rec := httptest.NewRecorder()
	handler.Skills(rec, httptest.NewRequest(http.MethodGet, "/settings/agent/skills", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /settings/agent/skills status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var initial SkillCatalog
	if err := json.Unmarshal(rec.Body.Bytes(), &initial); err != nil {
		t.Fatal(err)
	}
	if initial.AutoExtract.Enabled || initial.AutoExtract.MinToolCalls != 5 {
		t.Fatalf("initial AutoExtract = %+v, want {Enabled:false MinToolCalls:5}", initial.AutoExtract)
	}

	// 2. PUT /settings/agent updates skills.auto_extract.enabled=true and clamps min_tool_calls.
	putBody, _ := json.Marshal(map[string]any{
		"config_revision": initial.ConfigRevision,
		"skills": map[string]any{
			"auto_extract": map[string]any{
				"enabled":        true,
				"min_tool_calls": 1,
			},
		},
	})
	putRec := httptest.NewRecorder()
	handler.Settings(putRec, httptest.NewRequest(http.MethodPut, "/settings/agent", bytes.NewReader(putBody)))
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /settings/agent status = %d, body = %s", putRec.Code, putRec.Body.String())
	}
	var updatedView AgentSettingsView
	if err := json.Unmarshal(putRec.Body.Bytes(), &updatedView); err != nil {
		t.Fatal(err)
	}
	if !updatedView.Skills.AutoExtract.Enabled || updatedView.Skills.AutoExtract.MinToolCalls != 2 {
		t.Fatalf("updatedView.Skills.AutoExtract = %+v, want {Enabled:true MinToolCalls:2}", updatedView.Skills.AutoExtract)
	}

	// 3. Subsequent GET /settings/agent/skills reflects saved auto_extract settings.
	recAfter := httptest.NewRecorder()
	handler.Skills(recAfter, httptest.NewRequest(http.MethodGet, "/settings/agent/skills", nil))
	if recAfter.Code != http.StatusOK {
		t.Fatalf("GET /settings/agent/skills after PUT status = %d", recAfter.Code)
	}
	var afterCatalog SkillCatalog
	if err := json.Unmarshal(recAfter.Body.Bytes(), &afterCatalog); err != nil {
		t.Fatal(err)
	}
	if !afterCatalog.AutoExtract.Enabled || afterCatalog.AutoExtract.MinToolCalls != 2 {
		t.Fatalf("afterCatalog.AutoExtract = %+v, want {Enabled:true MinToolCalls:2}", afterCatalog.AutoExtract)
	}
}
