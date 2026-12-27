package consolecmd

import (
	"net/http"

	sharedcredits "github.com/quailyquaily/mistermorph/internal/credits"
)

type creditsOpenSourcePayload struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Link    string `json:"link"`
	License string `json:"license"`
	Summary string `json:"summary"`
}

type creditsContributorPayload struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Link    string `json:"link"`
	Image   string `json:"image,omitempty"`
	Summary string `json:"summary"`
}

type creditsCommitPayload struct {
	SHA string `json:"sha"`
	URL string `json:"url"`
}

type creditsRequestPayload struct {
	ID         string `json:"id"`
	Summary    string `json:"summary"`
	Scope      string `json:"scope"`
	AcceptedAt string `json:"accepted_at"`
	// How the request is known to be this person's, and its public source when it has one.
	Attribution       string `json:"attribution"`
	AttributionSource string `json:"attribution_source,omitempty"`
	// Nil while the first commit that built the request is not verified.
	FirstImplementation *creditsCommitPayload  `json:"first_implementation"`
	Merge               *creditsCommitPayload  `json:"merge,omitempty"`
	FollowUps           []creditsCommitPayload `json:"follow_ups"`
}

type creditsCoContributorPayload struct {
	ID       string                  `json:"id"`
	Name     string                  `json:"name"`
	Link     string                  `json:"link,omitempty"`
	Image    string                  `json:"image,omitempty"`
	Requests []creditsRequestPayload `json:"requests"`
}

type creditsPayload struct {
	OpenSource     []creditsOpenSourcePayload    `json:"open_source"`
	Contributors   []creditsContributorPayload   `json:"contributors"`
	CoContributors []creditsCoContributorPayload `json:"co_contributors"`
}

func (s *server) handleCredits(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	data, err := sharedcredits.Load()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, buildCreditsPayload(data))
}

func buildCreditsPayload(data sharedcredits.Data) creditsPayload {
	out := creditsPayload{
		OpenSource:     make([]creditsOpenSourcePayload, 0, len(data.OpenSource)),
		Contributors:   make([]creditsContributorPayload, 0, len(data.Contributors)),
		CoContributors: make([]creditsCoContributorPayload, 0, len(data.CoContributors)),
	}
	for _, item := range data.OpenSource {
		out.OpenSource = append(out.OpenSource, creditsOpenSourcePayload{
			ID:      item.ID,
			Name:    item.Name,
			Link:    item.Link,
			License: item.License,
			Summary: item.Summary,
		})
	}
	for _, item := range data.Contributors {
		out.Contributors = append(out.Contributors, creditsContributorPayload{
			ID:      item.ID,
			Name:    item.Name,
			Link:    item.Link,
			Image:   item.Image,
			Summary: item.Summary,
		})
	}
	for _, item := range data.CoContributors {
		person := creditsCoContributorPayload{
			ID:       item.ID,
			Name:     item.Name,
			Link:     item.Link,
			Image:    item.Image,
			Requests: make([]creditsRequestPayload, 0, len(item.Requests)),
		}
		for _, request := range item.Requests {
			entry := creditsRequestPayload{
				ID:                request.ID,
				Summary:           request.Summary,
				Scope:             request.Scope,
				AcceptedAt:        request.AcceptedAt,
				Attribution:       request.Attribution.Status,
				AttributionSource: request.Attribution.Source,
				FollowUps:         make([]creditsCommitPayload, 0, len(request.FollowUps)),
			}
			if request.FirstImplementation.Status == sharedcredits.ImplementationVerified {
				entry.FirstImplementation = creditsCommit(request.FirstImplementation.SHA)
			}
			if request.MergeSHA != "" {
				entry.Merge = creditsCommit(request.MergeSHA)
			}
			for _, sha := range request.FollowUps {
				entry.FollowUps = append(entry.FollowUps, *creditsCommit(sha))
			}
			person.Requests = append(person.Requests, entry)
		}
		out.CoContributors = append(out.CoContributors, person)
	}
	return out
}

func creditsCommit(sha string) *creditsCommitPayload {
	return &creditsCommitPayload{SHA: sha, URL: sharedcredits.CommitURL(sha)}
}
