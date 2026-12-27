package credits

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/url"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/assets"
)

const DataPath = "credits/data.json"

type OpenSourceEntry struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Link    string `json:"link"`
	License string `json:"license"`
	Summary string `json:"summary"`
}

type ContributorEntry struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Link    string `json:"link"`
	Image   string `json:"image,omitempty"`
	Summary string `json:"summary"`
}

// RepositoryURL is the repository whose commits a co-contributor's requests link to.
const RepositoryURL = "https://github.com/quailyquaily/mistermorph"

// CommitURL is the page of a commit of this repository. It is "" without a SHA.
func CommitURL(sha string) string {
	sha = strings.TrimSpace(sha)
	if sha == "" {
		return ""
	}
	return RepositoryURL + "/commit/" + sha
}

const (
	// A request made in a public issue, pull request or discussion (Source is its address).
	AttributionPublic = "public"
	// A request made in private, whose origin a maintainer confirmed. Its evidence is not stored.
	AttributionMaintainerVerified = "maintainer_verified"

	// The first commit that fully built the request is known (SHA).
	ImplementationVerified = "verified"
	// The request is built and on the main branch, but its first commit is not confirmed yet.
	ImplementationPending = "pending"
)

// CoContributorEntry is a person whose requests were accepted and built. The person is not
// necessarily an author of the code. Only people who agreed to be named are listed: Consent
// must be true, and nothing about a person who has not agreed belongs in this file.
type CoContributorEntry struct {
	ID       string                 `json:"id"`
	Name     string                 `json:"name"`
	Link     string                 `json:"link,omitempty"`
	Image    string                 `json:"image,omitempty"`
	Consent  bool                   `json:"consent"`
	Requests []CoContributorRequest `json:"requests"`
}

// CoContributorRequest is one accepted request: what was asked for, where it applies, when a
// maintainer accepted it, how it is known to be this person's, and the commits that built it.
type CoContributorRequest struct {
	ID                  string             `json:"id"`
	Summary             string             `json:"summary"`
	Scope               string             `json:"scope"`
	AcceptedAt          string             `json:"accepted_at"`
	Attribution         RequestAttribution `json:"attribution"`
	FirstImplementation RequestFirstCommit `json:"first_implementation"`
	MergeSHA            string             `json:"merge_sha,omitempty"`
	FollowUps           []string           `json:"follow_ups,omitempty"`
}

type RequestAttribution struct {
	Status string `json:"status"`
	Source string `json:"source,omitempty"`
}

type RequestFirstCommit struct {
	Status string `json:"status"`
	SHA    string `json:"sha,omitempty"`
}

type Data struct {
	OpenSource     []OpenSourceEntry    `json:"open_source"`
	Contributors   []ContributorEntry   `json:"contributors"`
	CoContributors []CoContributorEntry `json:"co_contributors"`
}

func Load() (Data, error) {
	return LoadFS(assets.CreditsFS, DataPath)
}

func LoadFS(fsys fs.FS, path string) (Data, error) {
	if fsys == nil {
		return Data{}, fmt.Errorf("credits fs is nil")
	}
	dataPath := strings.TrimSpace(path)
	if dataPath == "" {
		dataPath = DataPath
	}
	raw, err := fs.ReadFile(fsys, dataPath)
	if err != nil {
		return Data{}, fmt.Errorf("read credits data: %w", err)
	}
	var out Data
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&out); err != nil {
		return Data{}, fmt.Errorf("decode credits data: %w", err)
	}
	if err := validate(out); err != nil {
		return Data{}, err
	}
	if out.OpenSource == nil {
		out.OpenSource = []OpenSourceEntry{}
	}
	if out.Contributors == nil {
		out.Contributors = []ContributorEntry{}
	}
	if out.CoContributors == nil {
		out.CoContributors = []CoContributorEntry{}
	}
	return out, nil
}

func validate(data Data) error {
	openSourceIDs := make(map[string]struct{}, len(data.OpenSource))
	for i, item := range data.OpenSource {
		if err := validateOpenSourceEntry(item, i, openSourceIDs); err != nil {
			return err
		}
	}
	contributorIDs := make(map[string]struct{}, len(data.Contributors))
	for i, item := range data.Contributors {
		if err := validateContributorEntry(item, i, contributorIDs); err != nil {
			return err
		}
	}
	coContributorIDs := make(map[string]struct{}, len(data.CoContributors))
	for i, item := range data.CoContributors {
		if err := validateCoContributorEntry(item, i, coContributorIDs); err != nil {
			return err
		}
	}
	return nil
}

func validateCoContributorEntry(item CoContributorEntry, index int, seen map[string]struct{}) error {
	if err := validateID("co_contributors", item.ID, index, seen); err != nil {
		return err
	}
	if strings.TrimSpace(item.Name) == "" {
		return fmt.Errorf("credits co_contributors[%d]: name is required", index)
	}
	if !item.Consent {
		return fmt.Errorf("credits co_contributors[%d]: consent must be true; leave out people who have not agreed to be named", index)
	}
	if link := strings.TrimSpace(item.Link); link != "" && !isHTTPSURL(link) {
		return fmt.Errorf("credits co_contributors[%d]: link must be an https URL", index)
	}
	if image := strings.TrimSpace(item.Image); image != "" && !isHTTPSURL(image) {
		return fmt.Errorf("credits co_contributors[%d]: image must be an https URL", index)
	}
	if len(item.Requests) == 0 {
		return fmt.Errorf("credits co_contributors[%d]: at least one request is required", index)
	}
	requestIDs := make(map[string]struct{}, len(item.Requests))
	for i, request := range item.Requests {
		section := fmt.Sprintf("co_contributors[%d].requests", index)
		if err := validateCoContributorRequest(request, section, i, requestIDs); err != nil {
			return err
		}
	}
	return nil
}

func validateCoContributorRequest(item CoContributorRequest, section string, index int, seen map[string]struct{}) error {
	if err := validateID(section, item.ID, index, seen); err != nil {
		return err
	}
	if strings.TrimSpace(item.Summary) == "" {
		return fmt.Errorf("credits %s[%d]: summary is required", section, index)
	}
	if strings.TrimSpace(item.Scope) == "" {
		return fmt.Errorf("credits %s[%d]: scope is required", section, index)
	}
	if _, err := time.Parse("2006-01-02", item.AcceptedAt); err != nil {
		return fmt.Errorf("credits %s[%d]: accepted_at must be a date as YYYY-MM-DD", section, index)
	}
	switch item.Attribution.Status {
	case AttributionPublic:
		if !isHTTPSURL(item.Attribution.Source) {
			return fmt.Errorf("credits %s[%d]: a public attribution needs its https source", section, index)
		}
	case AttributionMaintainerVerified:
		if strings.TrimSpace(item.Attribution.Source) != "" {
			return fmt.Errorf("credits %s[%d]: a maintainer-verified attribution has no source here (private evidence is not stored)", section, index)
		}
	default:
		return fmt.Errorf("credits %s[%d]: attribution.status must be %q or %q", section, index, AttributionPublic, AttributionMaintainerVerified)
	}
	switch item.FirstImplementation.Status {
	case ImplementationVerified:
		if !isFullSHA(item.FirstImplementation.SHA) {
			return fmt.Errorf("credits %s[%d]: a verified first implementation needs its full commit SHA", section, index)
		}
	case ImplementationPending:
		if item.FirstImplementation.SHA != "" {
			return fmt.Errorf("credits %s[%d]: a pending first implementation has no SHA", section, index)
		}
	default:
		return fmt.Errorf("credits %s[%d]: first_implementation.status must be %q or %q", section, index, ImplementationVerified, ImplementationPending)
	}
	if item.MergeSHA != "" && !isFullSHA(item.MergeSHA) {
		return fmt.Errorf("credits %s[%d]: merge_sha must be a full commit SHA", section, index)
	}
	for i, sha := range item.FollowUps {
		if !isFullSHA(sha) {
			return fmt.Errorf("credits %s[%d]: follow_ups[%d] must be a full commit SHA", section, index, i)
		}
	}
	return nil
}

// isFullSHA reports whether s is a full Git commit SHA: 40 lower-case hex digits.
func isFullSHA(s string) bool {
	if len(s) != 40 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func isHTTPSURL(s string) bool {
	parsed, err := url.Parse(strings.TrimSpace(s))
	return err == nil && parsed.Scheme == "https" && parsed.Host != ""
}

func validateOpenSourceEntry(item OpenSourceEntry, index int, seen map[string]struct{}) error {
	if err := validateID("open_source", item.ID, index, seen); err != nil {
		return err
	}
	if strings.TrimSpace(item.Name) == "" {
		return fmt.Errorf("credits open_source[%d]: name is required", index)
	}
	if strings.TrimSpace(item.Link) == "" {
		return fmt.Errorf("credits open_source[%d]: link is required", index)
	}
	if strings.TrimSpace(item.License) == "" {
		return fmt.Errorf("credits open_source[%d]: license is required", index)
	}
	if strings.TrimSpace(item.Summary) == "" {
		return fmt.Errorf("credits open_source[%d]: summary is required", index)
	}
	return nil
}

func validateContributorEntry(item ContributorEntry, index int, seen map[string]struct{}) error {
	if err := validateID("contributors", item.ID, index, seen); err != nil {
		return err
	}
	if strings.TrimSpace(item.Name) == "" {
		return fmt.Errorf("credits contributors[%d]: name is required", index)
	}
	if strings.TrimSpace(item.Link) == "" {
		return fmt.Errorf("credits contributors[%d]: link is required", index)
	}
	if image := strings.TrimSpace(item.Image); image != "" && !isHTTPSURL(image) {
		return fmt.Errorf("credits contributors[%d]: image must be an https URL", index)
	}
	if strings.TrimSpace(item.Summary) == "" {
		return fmt.Errorf("credits contributors[%d]: summary is required", index)
	}
	return nil
}

func validateID(section, id string, index int, seen map[string]struct{}) error {
	key := strings.TrimSpace(id)
	if key == "" {
		return fmt.Errorf("credits %s[%d]: id is required", section, index)
	}
	if _, exists := seen[key]; exists {
		return fmt.Errorf("credits %s[%d]: duplicate id %q", section, index, key)
	}
	seen[key] = struct{}{}
	return nil
}
