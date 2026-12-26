package promptprofile

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/personastore"
)

func TestApplyPersonaIdentityFromAgentDB(t *testing.T) {
	ctx := context.Background()
	stateDir := t.TempDir()
	personaDir := filepath.Join(stateDir, "persona")

	spec := agent.PromptSpec{}
	ApplyPersonaIdentity(&spec, nil, personaDir)
	if spec.Identity != "" {
		t.Fatalf("no identity row, but the prompt has %q", spec.Identity)
	}

	store, err := personastore.Open(ctx, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if _, err := store.SaveIdentity(ctx, personastore.Identity{Name: "Momo", Creature: "cat",
		Extra: personastore.Extra{{Key: "home", Value: "attic"}}}, personastore.ByCLI); err != nil {
		t.Fatal(err)
	}
	spec = agent.PromptSpec{}
	ApplyPersonaIdentity(&spec, nil, personaDir)
	if !strings.Contains(spec.Identity, "[identity.yaml]\nname: Momo\nname_alts: []\ncreature: cat\n") ||
		!strings.Contains(spec.Identity, "home: attic") {
		t.Fatalf("identity block = %q", spec.Identity)
	}
	if strings.Contains(spec.Identity, "[soul.md]") {
		t.Fatalf("an empty soul is in the prompt: %q", spec.Identity)
	}

	soul := "## Core Truths\n\nBe kind."
	if _, err := store.PatchIdentity(ctx, personastore.IdentityPatch{Soul: &soul}, personastore.ByCLI); err != nil {
		t.Fatal(err)
	}
	spec = agent.PromptSpec{}
	ApplyPersonaIdentity(&spec, nil, personaDir)
	if !strings.Contains(spec.Identity, "[soul.md]\n## Core Truths\n\nBe kind.") {
		t.Fatalf("soul block = %q", spec.Identity)
	}
}

func TestApplyPersonaIdentityLeavesADraftSoulOut(t *testing.T) {
	stateDir := t.TempDir()
	personaDir := filepath.Join(stateDir, "persona")
	if err := os.MkdirAll(personaDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(personaDir, "soul.md"), []byte("---\nstatus: draft\n---\nNot yet.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	spec := agent.PromptSpec{}
	ApplyPersonaIdentity(&spec, nil, personaDir)
	if strings.Contains(spec.Identity, "Not yet") || strings.Contains(spec.Identity, "[soul.md]") {
		t.Fatalf("draft soul in the prompt: %q", spec.Identity)
	}
}

func TestFormatPersonaIdentityOnly(t *testing.T) {
	ctx := context.Background()
	stateDir := t.TempDir()
	personaDir := filepath.Join(stateDir, "persona")

	if got := FormatPersonaIdentityOnly(nil, personaDir); got != "" {
		t.Fatalf("no identity row, got %q, want empty", got)
	}

	store, err := personastore.Open(ctx, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	if _, err := store.SaveIdentity(ctx, personastore.Identity{
		Name:     "Momo",
		Creature: "cat",
		Vibe:     "warm and concise",
		Emoji:    "🐱",
		Soul:     "## Core Truths\n\nUNIQUE_SOUL_MARKER",
		Extra:    personastore.Extra{{Key: "home", Value: "attic"}},
	}, personastore.ByCLI); err != nil {
		t.Fatal(err)
	}

	got := FormatPersonaIdentityOnly(nil, personaDir)
	if !strings.HasPrefix(got, "[identity.yaml]\n") {
		t.Fatalf("got = %q, want prefix [identity.yaml]\\n", got)
	}
	for _, want := range []string{"name: Momo", "creature: cat", "vibe: warm and concise", `emoji: "🐱"`, "home: attic"} {
		if !strings.Contains(got, want) {
			t.Fatalf("got = %q, missing %q", got, want)
		}
	}
	for _, forbidden := range []string{"[soul.md]", "UNIQUE_SOUL_MARKER", "You wake up from a dream"} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("got = %q, should omit %q", got, forbidden)
		}
	}
}
