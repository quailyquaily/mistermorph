package coderusage

import "regexp"

const (
	QuotaPath        = "/stats/coder/quota"
	QuotaRefreshPath = QuotaPath + "/refresh"
	GrokOnly         = "only"
	GrokSkip         = "skip"
)

// GrokQuotaShare is an operator's explicit attestation about a Grok Build subscription.
// Pool is a local, non-secret alias, not a provider account ID or proof from the CLI.
// InstanceID binds an observation to a runtime installation, not to its Grok login.
type GrokQuotaShare struct {
	Pool       string `json:"pool"`
	InstanceID string `json:"instance_id"`
	Source     bool   `json:"source,omitempty"`
}

var quotaPoolAlias = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

func (s GrokQuotaShare) Valid() bool {
	return s.InstanceID != "" && quotaPoolAlias.MatchString(s.Pool)
}

// QuotaPayload is shared by quota routes and the Console's opt-in aggregation. GrokMode
// acknowledges a filtered refresh so an older runtime cannot be treated as supporting it.
// SharedGrok is set by the forwarding Console for a verified shared reading. GrokPreview
// marks an earlier observation supplied before a fresh read completes. SplitGrokRefresh
// tells the client it can request Grok and the other coders separately.
type QuotaPayload struct {
	GeneratedAt      string            `json:"generated_at"`
	Quotas           []Quota           `json:"quotas"`
	Available        map[string]bool   `json:"available"`
	Errors           map[string]string `json:"errors,omitempty"`
	Notes            map[string]string `json:"notes,omitempty"`
	GrokShare        *GrokQuotaShare   `json:"grok_share,omitempty"`
	GrokMode         string            `json:"grok_mode,omitempty"`
	SharedGrok       bool              `json:"shared_grok,omitempty"`
	GrokPreview      bool              `json:"grok_preview,omitempty"`
	SplitGrokRefresh bool              `json:"split_grok_refresh,omitempty"`
}
