package relaytunnel

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

var endpointIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// ValidEndpointID reports whether id is a valid relay tunnel endpoint identifier. The id is
// checked exactly as given: surrounding whitespace makes it invalid.
func ValidEndpointID(id string) bool {
	return endpointIDPattern.MatchString(id)
}

// NormalizeEndpointID validates an optional configured endpoint ID. An empty value means the
// runtime uses its default instance ID.
func NormalizeEndpointID(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if !ValidEndpointID(trimmed) {
		return "", fmt.Errorf("endpoint_id must be 1-64 characters of letters, digits, '-' or '_'")
	}
	return trimmed, nil
}

// NormalizeRelayURL validates and canonicalizes a relay base URL. An empty value returns "".
// Both http(s):// and ws(s):// schemes are accepted and stored in canonical http(s):// form
// without a trailing slash.
func NormalizeRelayURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid relay url: %w", err)
	}
	var scheme string
	switch strings.ToLower(parsed.Scheme) {
	case "http", "ws":
		scheme = "http"
	case "https", "wss":
		scheme = "https"
	default:
		return "", fmt.Errorf("relay url must start with https:// or http://")
	}
	if strings.TrimSpace(parsed.Host) == "" {
		return "", fmt.Errorf("relay url host is required")
	}
	if parsed.User != nil {
		return "", fmt.Errorf("relay url must not embed credentials")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("relay url must not include query parameters or fragments")
	}
	cleanPath := strings.TrimRight(parsed.Path, "/")
	// Strip accidental "/v1/tunnel" suffix if a user pasted the tunnel route directly.
	cleanPath = strings.TrimSuffix(cleanPath, "/v1/tunnel")
	out := url.URL{
		Scheme: scheme,
		Host:   parsed.Host,
		Path:   cleanPath,
	}
	return out.String(), nil
}

// TunnelWebSocketURL builds the WebSocket dial URL for registering endpointID on baseURL.
func TunnelWebSocketURL(baseURL, endpointID string) (string, error) {
	normalized, err := NormalizeRelayURL(baseURL)
	if err != nil {
		return "", err
	}
	if normalized == "" {
		return "", fmt.Errorf("relay url is required")
	}
	if !ValidEndpointID(endpointID) {
		return "", fmt.Errorf("invalid endpoint_id %q", endpointID)
	}
	parsed, err := url.Parse(normalized)
	if err != nil {
		return "", err
	}
	if parsed.Scheme == "https" {
		parsed.Scheme = "wss"
	} else {
		parsed.Scheme = "ws"
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + "/v1/tunnel"
	q := url.Values{}
	q.Set("endpoint_id", endpointID)
	parsed.RawQuery = q.Encode()
	return parsed.String(), nil
}

// ExternalRuntimeURL returns the URL another Morph Console uses in console.endpoints.
func ExternalRuntimeURL(baseURL, endpointID string) (string, error) {
	normalized, err := NormalizeRelayURL(baseURL)
	if err != nil {
		return "", err
	}
	if normalized == "" {
		return "", fmt.Errorf("relay url is required")
	}
	if !ValidEndpointID(endpointID) {
		return "", fmt.Errorf("invalid endpoint_id %q", endpointID)
	}
	parsed, err := url.Parse(normalized)
	if err != nil {
		return "", err
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/") + "/e/" + endpointID + "/runtime"
	return parsed.String(), nil
}
