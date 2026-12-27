package consolecmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sharedcredits "github.com/quailyquaily/mistermorph/internal/credits"
)

func TestHandleCreditsGet(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/settings/credits", nil)
	rec := httptest.NewRecorder()

	(&server{}).handleCredits(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (%s)", rec.Code, http.StatusOK, rec.Body.String())
	}

	var body creditsPayload
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	if len(body.OpenSource) == 0 {
		t.Fatalf("OpenSource = empty")
	}
	if len(body.Contributors) == 0 {
		t.Fatalf("Contributors = empty")
	}
	if body.OpenSource[0].ID == "" || body.OpenSource[0].Name == "" {
		t.Fatalf("OpenSource[0] = %+v", body.OpenSource[0])
	}
}

func TestHandleCreditsMethodNotAllowed(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/settings/credits", nil)
	rec := httptest.NewRecorder()

	(&server{}).handleCredits(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
}

func TestBuildCreditsPayloadCoContributors(t *testing.T) {
	const first = "1707f05c83911431fa8b621681ca7a5485268b23"
	const then = "799dfcd62a4aa748489f2b84da7444ae71bba409"
	payload := buildCreditsPayload(sharedcredits.Data{
		CoContributors: []sharedcredits.CoContributorEntry{{
			ID:      "ada",
			Name:    "Ada",
			Link:    "https://github.com/ada",
			Image:   "https://example.org/ada.png",
			Consent: true,
			Requests: []sharedcredits.CoContributorRequest{
				{
					ID:                  "paste",
					Summary:             "Paste an image.",
					Scope:               "Web",
					AcceptedAt:          "2026-10-02",
					Attribution:         sharedcredits.RequestAttribution{Status: sharedcredits.AttributionMaintainerVerified},
					FirstImplementation: sharedcredits.RequestFirstCommit{Status: sharedcredits.ImplementationVerified, SHA: first},
					FollowUps:           []string{then},
				},
				{
					ID:                  "drop",
					Summary:             "Drop files.",
					Scope:               "Desktop",
					AcceptedAt:          "2026-11-01",
					Attribution:         sharedcredits.RequestAttribution{Status: sharedcredits.AttributionMaintainerVerified},
					FirstImplementation: sharedcredits.RequestFirstCommit{Status: sharedcredits.ImplementationPending},
				},
			},
		}},
	})
	if len(payload.CoContributors) != 1 || len(payload.CoContributors[0].Requests) != 2 {
		t.Fatalf("CoContributors = %+v", payload.CoContributors)
	}
	if got := payload.CoContributors[0].Image; got != "https://example.org/ada.png" {
		t.Fatalf("Image = %q, want https://example.org/ada.png", got)
	}
	paste, drop := payload.CoContributors[0].Requests[0], payload.CoContributors[0].Requests[1]
	if paste.FirstImplementation == nil || paste.FirstImplementation.URL != sharedcredits.RepositoryURL+"/commit/"+first {
		t.Fatalf("first implementation = %+v", paste.FirstImplementation)
	}
	if len(paste.FollowUps) != 1 || paste.FollowUps[0].SHA != then {
		t.Fatalf("follow-ups = %+v", paste.FollowUps)
	}
	if drop.FirstImplementation != nil {
		t.Fatalf("a pending first implementation must be null, got %+v", drop.FirstImplementation)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	// Consent is a gate on the data file, not something the page shows.
	if strings.Contains(string(raw), "consent") {
		t.Fatalf("payload carries consent: %s", raw)
	}
	if !strings.Contains(string(raw), `"follow_ups":[]`) {
		t.Fatalf("a request without follow-ups should carry an empty list: %s", raw)
	}
}

func TestBuildCreditsPayloadWithoutCoContributors(t *testing.T) {
	raw, err := json.Marshal(buildCreditsPayload(sharedcredits.Data{}))
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	if !strings.Contains(string(raw), `"co_contributors":[]`) {
		t.Fatalf("payload = %s", raw)
	}
}
