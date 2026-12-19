package plugins

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"
)

// JobOffer is a scheduled job a native manifest offers (`jobs`). Installing the plugin creates
// none: the owner adds the ones they want (`mistermorph plugins jobs add`), and a job once added
// is theirs to change, like any other.
type JobOffer struct {
	// Name tells the plugin's offers apart; the job it becomes has the ID JobID gives.
	Name  string `json:"name"`
	Title string `json:"title"`
	// Description says what the job does, for the person deciding whether to add it.
	Description string `json:"description,omitempty"`
	// Cron is the five-field schedule, and TZ its time zone ("" for the machine's).
	Cron string `json:"cron"`
	TZ   string `json:"tz,omitempty"`
	// Content is the job's prompt: what the agent is asked at each run.
	Content string `json:"content"`
	// Disabled offers are added switched off: for a prompt the owner has to fill in first.
	Disabled bool `json:"disabled,omitempty"`
}

const (
	maxJobOffers        = 20
	maxJobContentBytes  = 32 * 1024
	maxJobTitleRunes    = 120
	maxJobDescribeRunes = 300
)

var jobOfferNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)

// JobID is the ID of the job the plugin's offer becomes.
func JobID(plugin, offer string) string {
	return "plugin-" + strings.ToLower(plugin) + "-" + offer
}

// parseManifestJobs reads a native manifest's `jobs`: a list of
// {name, title, description, cron, tz, content | file, enabled}.
func parseManifestJobs(root, manifestFile string, raw json.RawMessage) ([]JobOffer, []string, error) {
	var entries []struct {
		Name        string `json:"name"`
		Title       string `json:"title"`
		Description string `json:"description"`
		Cron        string `json:"cron"`
		TZ          string `json:"tz"`
		Content     string `json:"content"`
		File        string `json:"file"`
		Enabled     *bool  `json:"enabled"`
	}
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, nil, fmt.Errorf("%s: jobs must be a list of jobs: %w", manifestFile, err)
	}
	if len(entries) > maxJobOffers {
		return nil, nil, fmt.Errorf("%s: jobs: at most %d jobs", manifestFile, maxJobOffers)
	}
	var out []JobOffer
	var sources []string
	seen := map[string]bool{}
	for i, entry := range entries {
		name := strings.TrimSpace(entry.Name)
		where := fmt.Sprintf("%s: jobs[%d]", manifestFile, i)
		if !jobOfferNameRE.MatchString(name) {
			return nil, nil, fmt.Errorf("%s: name %q must be lower-case letters, digits, - or _", where, name)
		}
		where = fmt.Sprintf("%s: job %q", manifestFile, name)
		if seen[name] {
			return nil, nil, fmt.Errorf("%s is listed twice", where)
		}
		seen[name] = true
		cron := strings.Join(strings.Fields(entry.Cron), " ")
		if n := len(strings.Fields(cron)); n != 5 {
			return nil, nil, fmt.Errorf("%s: cron %q must have five fields (minute hour day month weekday)", where, entry.Cron)
		}
		content := entry.Content
		if file := strings.TrimSpace(entry.File); file != "" {
			if strings.TrimSpace(content) != "" {
				return nil, nil, fmt.Errorf("%s: give content or file, not both", where)
			}
			path, ok := insideRoot(root, file)
			if !ok {
				return nil, nil, fmt.Errorf("%s: file %q is not inside the plugin", where, file)
			}
			sources = append(sources, path)
			info, err := os.Stat(path)
			if err != nil || info.IsDir() {
				return nil, nil, fmt.Errorf("%s: file %q does not exist", where, file)
			}
			if info.Size() > maxJobContentBytes {
				return nil, nil, fmt.Errorf("%s: file %q is larger than %d KB", where, file, maxJobContentBytes/1024)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: %w", where, err)
			}
			content = string(data)
		}
		content = strings.TrimSpace(content)
		switch {
		case content == "":
			return nil, nil, fmt.Errorf("%s needs content, or a file that has it", where)
		case len(content) > maxJobContentBytes:
			return nil, nil, fmt.Errorf("%s: content is larger than %d KB", where, maxJobContentBytes/1024)
		case !utf8.ValidString(content):
			return nil, nil, fmt.Errorf("%s: content is not UTF-8 text", where)
		}
		title := strings.Join(strings.Fields(entry.Title), " ")
		if title == "" {
			title = name
		}
		out = append(out, JobOffer{
			Name:        name,
			Title:       clipRunes(title, maxJobTitleRunes),
			Description: clipRunes(strings.Join(strings.Fields(entry.Description), " "), maxJobDescribeRunes),
			Cron:        cron,
			TZ:          strings.TrimSpace(entry.TZ),
			Content:     content,
			Disabled:    entry.Enabled != nil && !*entry.Enabled,
		})
	}
	return out, sources, nil
}
