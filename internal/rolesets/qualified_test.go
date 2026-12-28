package rolesets

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/plugins"
)

func TestResolveQualifiedRole(t *testing.T) {
	ctx := context.Background()
	stateDir := t.TempDir()

	// 1. Install an enabled plugin and a second plugin that we will disable.
	pluginA := filepath.Join(t.TempDir(), "legion")
	if err := os.MkdirAll(filepath.Join(pluginA, ".morph-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginA, ".morph-plugin", "plugin.json"), []byte(`{"name":"legion"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(pluginA, "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginA, "agents", "reviewer.md"), []byte("---\nname: Reviewer\ndescription: Audits PR diffs.\ntools: Read, Bash\nmodel_profile: coder:claude\n---\nReview carefully and report P0/P1 issues.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	pluginB := filepath.Join(t.TempDir(), "dormant")
	if err := os.MkdirAll(filepath.Join(pluginB, ".morph-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginB, ".morph-plugin", "plugin.json"), []byte(`{"name":"dormant"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(pluginB, "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginB, "agents", "helper.md"), []byte("---\nname: Helper\n---\nDormant prompt.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	pStore := plugins.NewStore(stateDir)
	if _, err := pStore.Install(ctx, plugins.InstallOptions{Source: pluginA, FromPerson: true}); err != nil {
		t.Fatalf("Install(legion): %v", err)
	}
	if _, err := pStore.Install(ctx, plugins.InstallOptions{Source: pluginB, FromPerson: true}); err != nil {
		t.Fatalf("Install(dormant): %v", err)
	}
	if err := pStore.SetEnabled("dormant", false); err != nil {
		t.Fatalf("SetEnabled(dormant, false): %v", err)
	}

	// 2. Save a custom owner role set in agent.db.
	customSet := Set{
		ID:   "guild",
		Name: "Guild",
		Roles: []Role{
			{ID: "auditor", Name: "Auditor", UseWhen: "Audits configs.", Prompt: "AUDIT-PROMPT", ModelProfile: "fast", Tools: []string{"read_file"}},
		},
	}
	if _, err := ForStateDir(stateDir).Replace(ctx, append(Templates(), customSet)); err != nil {
		t.Fatalf("Replace custom sets: %v", err)
	}

	tests := []struct {
		name           string
		pluginsEnabled string
		ref            string
		wantOK         bool
		wantErr        bool
		wantName       string
		wantProfile    string
		wantTools      []string
	}{
		{
			name:           "enabled plugin role",
			pluginsEnabled: "true",
			ref:            "plugin:legion/reviewer",
			wantOK:         true,
			wantName:       "Reviewer",
			wantProfile:    "coder:claude",
			wantTools:      []string{"read_file", "bash"},
		},
		{
			name:           "enabled plugin role with default plugins.enabled empty",
			pluginsEnabled: "",
			ref:            "plugin:legion/reviewer",
			wantOK:         true,
			wantName:       "Reviewer",
			wantProfile:    "coder:claude",
			wantTools:      []string{"read_file", "bash"},
		},
		{
			name:           "plugin role blocked when plugins.enabled is false",
			pluginsEnabled: "false",
			ref:            "plugin:legion/reviewer",
			wantOK:         false,
		},
		{
			name:           "disabled plugin role returns not found",
			pluginsEnabled: "true",
			ref:            "plugin:dormant/helper",
			wantOK:         false,
		},
		{
			name:           "uninstalled plugin role returns not found",
			pluginsEnabled: "true",
			ref:            "plugin:missing/reviewer",
			wantOK:         false,
		},
		{
			name:           "unknown role inside installed plugin",
			pluginsEnabled: "true",
			ref:            "plugin:legion/nonexistent",
			wantOK:         false,
		},
		{
			name:           "custom role set resolves even when plugins.enabled is false",
			pluginsEnabled: "false",
			ref:            "guild/auditor",
			wantOK:         true,
			wantName:       "Auditor",
			wantProfile:    "fast",
			wantTools:      []string{"read_file"},
		},
		{
			name:           "unknown custom role set",
			pluginsEnabled: "true",
			ref:            "unknown-set/auditor",
			wantOK:         false,
		},
		{
			name:           "bad ref empty",
			pluginsEnabled: "true",
			ref:            "",
			wantErr:        true,
		},
		{
			name:           "bad ref unqualified",
			pluginsEnabled: "true",
			ref:            "reviewer",
			wantErr:        true,
		},
		{
			name:           "bad ref empty plugin name",
			pluginsEnabled: "true",
			ref:            "plugin:/reviewer",
			wantErr:        true,
		},
		{
			name:           "bad ref empty role id",
			pluginsEnabled: "true",
			ref:            "plugin:legion/",
			wantErr:        true,
		},
		{
			name:           "bad ref extra slash",
			pluginsEnabled: "true",
			ref:            "plugin:legion/sub/reviewer",
			wantErr:        true,
		},
		{
			name:           "bad ref traversal plugin name",
			pluginsEnabled: "true",
			ref:            "plugin:../legion/reviewer",
			wantErr:        true,
		},
		{
			name:           "bad ref uppercase role id",
			pluginsEnabled: "true",
			ref:            "guild/Auditor",
			wantErr:        true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			role, ok, err := ResolveQualifiedRole(ctx, stateDir, tc.pluginsEnabled, tc.ref)
			if (err != nil) != tc.wantErr {
				t.Fatalf("ResolveQualifiedRole(%q) err = %v, wantErr %v", tc.ref, err, tc.wantErr)
			}
			if ok != tc.wantOK {
				t.Fatalf("ResolveQualifiedRole(%q) ok = %v, want %v (role=%+v)", tc.ref, ok, tc.wantOK, role)
			}
			if !tc.wantOK {
				if role != nil {
					t.Fatalf("expected nil role when ok=false, got %+v", role)
				}
				if _, _, reqErr := RequireQualifiedRole(ctx, stateDir, tc.pluginsEnabled, tc.ref); reqErr == nil {
					t.Fatalf("RequireQualifiedRole(%q) expected error, got nil", tc.ref)
				}
				return
			}
			if role == nil || role.Name != tc.wantName || role.ModelProfile != tc.wantProfile || !reflect.DeepEqual(role.Tools, tc.wantTools) {
				t.Fatalf("ResolveQualifiedRole(%q) = %+v, want name=%q profile=%q tools=%v", tc.ref, role, tc.wantName, tc.wantProfile, tc.wantTools)
			}
		})
	}
}
