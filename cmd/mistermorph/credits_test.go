package main

import (
	"bytes"
	"strings"
	"testing"

	sharedcredits "github.com/quailyquaily/mistermorph/internal/credits"
)

func TestCreditsCommand(t *testing.T) {
	cmd := newCreditsCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)

	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	got := out.String()
	for _, want := range []string{
		"Open Source",
		"Cobra",
		"Contributors",
		"Lyric Wai",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("output missing %q:\n%s", want, got)
		}
	}
}

func TestPrintCoContributorCredits(t *testing.T) {
	const sha = "1707f05c83911431fa8b621681ca7a5485268b23"
	var out bytes.Buffer
	printCredits(&out, sharedcredits.Data{
		CoContributors: []sharedcredits.CoContributorEntry{{
			ID:      "ada",
			Name:    "Ada",
			Consent: true,
			Requests: []sharedcredits.CoContributorRequest{
				{Summary: "Set a proxy.", Scope: "Desktop", FirstImplementation: sharedcredits.RequestFirstCommit{Status: sharedcredits.ImplementationVerified, SHA: sha}},
				{Summary: "Drop files.", Scope: "Desktop", FirstImplementation: sharedcredits.RequestFirstCommit{Status: sharedcredits.ImplementationPending}},
			},
		}},
	})
	got := out.String()
	for _, want := range []string{
		"Co-contributors (1)",
		"The code is by its commit authors.",
		"Ada",
		"- Set a proxy. [Desktop]",
		"First built in: https://github.com/quailyquaily/mistermorph/commit/" + sha,
		"First build not verified yet",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("output missing %q:\n%s", want, got)
		}
	}
}
