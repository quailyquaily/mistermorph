package credits

import (
	"strings"
	"testing"
	"testing/fstest"
)

func TestLoadFS(t *testing.T) {
	fsys := fstest.MapFS{
		DataPath: {
			Data: []byte(`{
				"open_source": [
					{
						"id": "cobra",
						"name": "Cobra",
						"link": "https://github.com/spf13/cobra",
						"license": "Apache-2.0",
						"summary": "CLI command tree."
					}
				],
				"contributors": [
					{
						"id": "quaily",
						"name": "Quaily",
						"link": "https://github.com/quailyquaily",
						"summary": "Maintains the project."
					}
				]
			}`),
		},
	}

	data, err := LoadFS(fsys, DataPath)
	if err != nil {
		t.Fatalf("LoadFS() error = %v", err)
	}
	if len(data.OpenSource) != 1 || data.OpenSource[0].ID != "cobra" {
		t.Fatalf("OpenSource = %+v", data.OpenSource)
	}
	if len(data.Contributors) != 1 || data.Contributors[0].ID != "quaily" {
		t.Fatalf("Contributors = %+v", data.Contributors)
	}
}

func TestLoadFSRejectsDuplicateIDs(t *testing.T) {
	fsys := fstest.MapFS{
		DataPath: {
			Data: []byte(`{
				"open_source": [
					{
						"id": "cobra",
						"name": "Cobra",
						"link": "https://github.com/spf13/cobra",
						"license": "Apache-2.0",
						"summary": "CLI command tree."
					},
					{
						"id": "cobra",
						"name": "Viper",
						"link": "https://github.com/spf13/viper",
						"license": "MIT",
						"summary": "Configuration loader."
					}
				],
				"contributors": []
			}`),
		},
	}

	_, err := LoadFS(fsys, DataPath)
	if err == nil {
		t.Fatalf("LoadFS() error = nil, want duplicate id error")
	}
	if !strings.Contains(err.Error(), `duplicate id "cobra"`) {
		t.Fatalf("LoadFS() error = %v, want duplicate id", err)
	}
}

func TestLoadFSRejectsMissingContributorSummary(t *testing.T) {
	fsys := fstest.MapFS{
		DataPath: {
			Data: []byte(`{
				"open_source": [],
				"contributors": [
					{
						"id": "quaily",
						"name": "Quaily",
						"link": "https://github.com/quailyquaily",
						"summary": ""
					}
				]
			}`),
		},
	}

	_, err := LoadFS(fsys, DataPath)
	if err == nil {
		t.Fatalf("LoadFS() error = nil, want validation error")
	}
	if !strings.Contains(err.Error(), "contributors[0]: summary is required") {
		t.Fatalf("LoadFS() error = %v, want summary validation error", err)
	}
}

const testSHA = "1707f05c83911431fa8b621681ca7a5485268b23"

// coContributorData is a credits file with one co-contributor whose one request is `request`.
func coContributorData(person, request string) fstest.MapFS {
	return fstest.MapFS{
		DataPath: {
			Data: []byte(`{"open_source": [], "contributors": [], "co_contributors": [{` + person + `, "requests": [{` + request + `}]}]}`),
		},
	}
}

const (
	validPerson  = `"id": "ada", "name": "Ada", "link": "https://github.com/ada", "consent": true`
	validRequest = `"id": "proxy", "summary": "Set a proxy.", "scope": "Desktop", "accepted_at": "2026-10-02",
		"attribution": {"status": "public", "source": "https://github.com/quailyquaily/mistermorph/issues/1"},
		"first_implementation": {"status": "verified", "sha": "` + testSHA + `"},
		"follow_ups": ["` + testSHA + `"]`
)

func TestLoadFSCoContributors(t *testing.T) {
	data, err := LoadFS(coContributorData(validPerson, validRequest), DataPath)
	if err != nil {
		t.Fatalf("LoadFS() error = %v", err)
	}
	if len(data.CoContributors) != 1 || len(data.CoContributors[0].Requests) != 1 {
		t.Fatalf("CoContributors = %+v", data.CoContributors)
	}
	request := data.CoContributors[0].Requests[0]
	if request.FirstImplementation.SHA != testSHA || request.AcceptedAt != "2026-10-02" {
		t.Fatalf("request = %+v", request)
	}
	if got, want := CommitURL(testSHA), RepositoryURL+"/commit/"+testSHA; got != want {
		t.Fatalf("CommitURL() = %q, want %q", got, want)
	}
	if CommitURL("") != "" {
		t.Fatalf("CommitURL(\"\") should be empty")
	}
}

func TestLoadFSWithoutCoContributors(t *testing.T) {
	fsys := fstest.MapFS{DataPath: {Data: []byte(`{"open_source": [], "contributors": []}`)}}
	data, err := LoadFS(fsys, DataPath)
	if err != nil {
		t.Fatalf("LoadFS() error = %v", err)
	}
	if data.CoContributors == nil || len(data.CoContributors) != 0 {
		t.Fatalf("CoContributors = %#v, want an empty list", data.CoContributors)
	}
}

func TestLoadFSRejectsInvalidCoContributors(t *testing.T) {
	pending := `"id": "drop", "summary": "Drop files.", "scope": "Desktop", "accepted_at": "2026-10-02",
		"attribution": {"status": "maintainer_verified"}, "first_implementation": {"status": "pending"}`
	cases := []struct {
		name    string
		person  string
		request string
		want    string
	}{
		{"no consent", `"id": "ada", "name": "Ada", "consent": false`, validRequest, "consent must be true"},
		{"consent left out", `"id": "ada", "name": "Ada"`, validRequest, "consent must be true"},
		{"no name", `"id": "ada", "name": " ", "consent": true`, validRequest, "name is required"},
		{"link not https", `"id": "ada", "name": "Ada", "link": "http://example.org", "consent": true`, validRequest, "link must be an https URL"},
		{"image not https", `"id": "ada", "name": "Ada", "image": "http://example.org/logo.png", "consent": true`, validRequest, "image must be an https URL"},
		{"private evidence field", validPerson + `, "email": "ada@example.org"`, validRequest, "unknown field"},
		{"no summary", validPerson, strings.Replace(validRequest, "Set a proxy.", "", 1), "summary is required"},
		{"no scope", validPerson, strings.Replace(validRequest, `"Desktop"`, `""`, 1), "scope is required"},
		{"bad date", validPerson, strings.Replace(validRequest, "2026-10-02", "October", 1), "accepted_at must be a date"},
		{"public without a source", validPerson, strings.Replace(validRequest, `, "source": "https://github.com/quailyquaily/mistermorph/issues/1"`, "", 1), "needs its https source"},
		{"private evidence as a source", validPerson, strings.Replace(pending, `{"status": "maintainer_verified"}`, `{"status": "maintainer_verified", "source": "a chat"}`, 1), "has no source here"},
		{"unknown attribution", validPerson, strings.Replace(validRequest, `"public"`, `"guess"`, 1), "attribution.status must be"},
		{"verified without a SHA", validPerson, strings.Replace(validRequest, `"status": "verified", "sha": "`+testSHA+`"`, `"status": "verified"`, 1), "needs its full commit SHA"},
		{"short SHA", validPerson, strings.Replace(validRequest, `"sha": "`+testSHA+`"`, `"sha": "1707f05"`, 1), "needs its full commit SHA"},
		{"pending with a SHA", validPerson, strings.Replace(pending, `{"status": "pending"}`, `{"status": "pending", "sha": "`+testSHA+`"}`, 1), "has no SHA"},
		{"unknown implementation status", validPerson, strings.Replace(pending, `"pending"`, `"soon"`, 1), "first_implementation.status must be"},
		{"bad merge SHA", validPerson, pending + `, "merge_sha": "HEAD"`, "merge_sha must be a full commit SHA"},
		{"bad follow-up", validPerson, pending + `, "follow_ups": ["abc"]`, "follow_ups[0] must be a full commit SHA"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadFS(coContributorData(tc.person, tc.request), DataPath)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("LoadFS() error = %v, want %q", err, tc.want)
			}
		})
	}

	t.Run("pending is valid", func(t *testing.T) {
		if _, err := LoadFS(coContributorData(validPerson, pending), DataPath); err != nil {
			t.Fatalf("LoadFS() error = %v", err)
		}
	})
	t.Run("explicit https image is valid", func(t *testing.T) {
		data, err := LoadFS(coContributorData(validPerson+`, "image": "https://example.org/logo.png"`, pending), DataPath)
		if err != nil {
			t.Fatalf("LoadFS() error = %v", err)
		}
		if got := data.CoContributors[0].Image; got != "https://example.org/logo.png" {
			t.Fatalf("Image = %q, want https://example.org/logo.png", got)
		}
	})
	t.Run("no requests", func(t *testing.T) {
		fsys := fstest.MapFS{DataPath: {Data: []byte(`{"co_contributors": [{` + validPerson + `, "requests": []}]}`)}}
		if _, err := LoadFS(fsys, DataPath); err == nil || !strings.Contains(err.Error(), "at least one request") {
			t.Fatalf("LoadFS() error = %v", err)
		}
	})
	t.Run("duplicate request ids", func(t *testing.T) {
		fsys := fstest.MapFS{DataPath: {Data: []byte(`{"co_contributors": [{` + validPerson + `, "requests": [{` + pending + `}, {` + pending + `}]}]}`)}}
		if _, err := LoadFS(fsys, DataPath); err == nil || !strings.Contains(err.Error(), `duplicate id "drop"`) {
			t.Fatalf("LoadFS() error = %v", err)
		}
	})
}

func TestEmbeddedDataLoads(t *testing.T) {
	if _, err := Load(); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
}
