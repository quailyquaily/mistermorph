package relaytunnel

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

var (
	endpointIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	routingIDPattern  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	streamIDPattern   = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// ValidEndpointID reports whether id is a valid relay tunnel endpoint identifier. The id is
// checked exactly as given: surrounding whitespace makes it invalid.
func ValidEndpointID(id string) bool {
	return endpointIDPattern.MatchString(id)
}

// ValidRoutingID reports whether rid is a valid 64-hex zero-knowledge E2EE routing ID.
func ValidRoutingID(rid string) bool {
	return routingIDPattern.MatchString(rid)
}

// ValidStreamID reports whether sid is a valid 32-hex per-client E2EE rendezvous stream ID.
func ValidStreamID(sid string) bool {
	return streamIDPattern.MatchString(sid)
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
	for _, suffix := range []string{"/v1/tunnel", "/v1/e2e/host", "/v1/e2e/client", "/v1/e2e"} {
		cleanPath = strings.TrimSuffix(cleanPath, suffix)
	}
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

// E2EHostWebSocketURL builds the WebSocket dial URL for registering or accepting an E2EE stream on baseURL.
func E2EHostWebSocketURL(baseURL, routingID, streamID string) (string, error) {
	normalized, err := NormalizeRelayURL(baseURL)
	if err != nil {
		return "", err
	}
	if normalized == "" {
		return "", fmt.Errorf("relay url is required")
	}
	if !ValidRoutingID(routingID) {
		return "", fmt.Errorf("invalid routing_id %q", routingID)
	}
	if streamID != "" && !ValidStreamID(streamID) {
		return "", fmt.Errorf("invalid stream_id %q", streamID)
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
	parsed.Path = strings.TrimRight(parsed.Path, "/") + "/v1/e2e/host"
	q := url.Values{}
	q.Set("rid", routingID)
	if streamID != "" {
		q.Set("sid", streamID)
	}
	parsed.RawQuery = q.Encode()
	return parsed.String(), nil
}

// E2EClientWebSocketURL builds the zero-knowledge E2EE client WebSocket dial URL on baseURL.
func E2EClientWebSocketURL(baseURL, routingID string) (string, error) {
	normalized, err := NormalizeRelayURL(baseURL)
	if err != nil {
		return "", err
	}
	if normalized == "" {
		return "", fmt.Errorf("relay url is required")
	}
	if !ValidRoutingID(routingID) {
		return "", fmt.Errorf("invalid routing_id %q", routingID)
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
	parsed.Path = strings.TrimRight(parsed.Path, "/") + "/v1/e2e/client"
	q := url.Values{}
	q.Set("rid", routingID)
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
