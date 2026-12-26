package relaye2e

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
)

// PairingTarget holds the parsed fields of a morph://connect?... E2EE pairing URI.
type PairingTarget struct {
	RelayURL    string
	LANTargets  []string // Normalized ws:// or wss:// host:port base URLs (without trailing slash or /__morph_e2e__)
	ConnectCode string
}

// BuildPairingURI constructs a canonical morph://connect?... pairing URI:
// - Relay + optional LAN fallback: morph://connect?r=<relay>&k=<code>&e2e=1[&l=ws://ip:port...]
// - LAN/Tailnet only: morph://connect?l=ws://ip:port[&l=...]&k=<code>&e2e=1
func BuildPairingURI(t PairingTarget) (string, error) {
	if !ValidConnectCode(t.ConnectCode) {
		return "", ErrInvalidConnectCode
	}
	relayURL := ""
	if strings.TrimSpace(t.RelayURL) != "" {
		norm, err := normalizeRelayBase(t.RelayURL)
		if err != nil {
			return "", err
		}
		relayURL = norm
	}
	lans := make([]string, 0, len(t.LANTargets))
	seen := make(map[string]struct{}, len(t.LANTargets))
	for _, raw := range t.LANTargets {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		norm, err := normalizeLANTarget(raw)
		if err != nil {
			continue
		}
		if _, exists := seen[norm]; exists {
			continue
		}
		seen[norm] = struct{}{}
		lans = append(lans, norm)
	}
	if relayURL == "" && len(lans) == 0 {
		return "", errors.New("relaye2e: pairing URI requires relay URL or at least one LAN target")
	}

	var parts []string
	if relayURL != "" {
		parts = append(parts, "r="+url.QueryEscape(relayURL))
		parts = append(parts, "k="+url.QueryEscape(t.ConnectCode))
		parts = append(parts, "e2e=1")
		for _, l := range lans {
			parts = append(parts, "l="+url.QueryEscape(l))
		}
	} else {
		for _, l := range lans {
			parts = append(parts, "l="+url.QueryEscape(l))
		}
		parts = append(parts, "k="+url.QueryEscape(t.ConnectCode))
		parts = append(parts, "e2e=1")
	}
	return "morph://connect?" + strings.Join(parts, "&"), nil
}

// ParsePairingURI validates and normalizes a morph://connect?... URI.
func ParsePairingURI(raw string) (PairingTarget, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return PairingTarget{}, errors.New("relaye2e: empty pairing URI")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return PairingTarget{}, fmt.Errorf("relaye2e: invalid pairing URI: %w", err)
	}
	if !strings.EqualFold(parsed.Scheme, "morph") || !strings.EqualFold(parsed.Host, "connect") {
		return PairingTarget{}, errors.New("relaye2e: pairing URI must start with morph://connect")
	}
	if parsed.User != nil || (parsed.Path != "" && parsed.Path != "/") || parsed.Fragment != "" {
		return PairingTarget{}, errors.New("relaye2e: unexpected user, path, or fragment in pairing URI")
	}
	q, err := url.ParseQuery(parsed.RawQuery)
	if err != nil {
		return PairingTarget{}, fmt.Errorf("relaye2e: invalid pairing query: %w", err)
	}
	if q.Get("e2e") != "1" {
		return PairingTarget{}, errors.New("relaye2e: pairing URI requires e2e=1")
	}
	code := q.Get("k")
	if !ValidConnectCode(code) {
		return PairingTarget{}, ErrInvalidConnectCode
	}

	var out PairingTarget
	out.ConnectCode = code

	if rRaw := strings.TrimSpace(q.Get("r")); rRaw != "" {
		rNorm, rErr := normalizeRelayBase(rRaw)
		if rErr != nil {
			return PairingTarget{}, rErr
		}
		out.RelayURL = rNorm
	}

	seen := make(map[string]struct{})
	for _, lRaw := range q["l"] {
		lRaw = strings.TrimSpace(lRaw)
		if lRaw == "" {
			continue
		}
		lNorm, lErr := normalizeLANTarget(lRaw)
		if lErr != nil {
			return PairingTarget{}, lErr
		}
		if _, exists := seen[lNorm]; !exists {
			seen[lNorm] = struct{}{}
			out.LANTargets = append(out.LANTargets, lNorm)
		}
	}

	if out.RelayURL == "" && len(out.LANTargets) == 0 {
		return PairingTarget{}, errors.New("relaye2e: pairing URI requires r or l parameter")
	}
	return out, nil
}

func normalizeRelayBase(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("relaye2e: invalid relay URL")
	}
	var scheme string
	switch strings.ToLower(u.Scheme) {
	case "http", "ws":
		scheme = "http"
	case "https", "wss":
		scheme = "https"
	default:
		return "", errors.New("relaye2e: relay URL must use http(s) or ws(s)")
	}
	cleanPath := strings.TrimRight(u.Path, "/")
	out := url.URL{Scheme: scheme, Host: strings.ToLower(u.Host), Path: cleanPath}
	return out.String(), nil
}

func normalizeLANTarget(raw string) (string, error) {
	text := strings.TrimSpace(raw)
	if !strings.Contains(text, "://") {
		text = "ws://" + text
	}
	u, err := url.Parse(text)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("relaye2e: invalid LAN target")
	}
	var scheme string
	switch strings.ToLower(u.Scheme) {
	case "ws", "http":
		scheme = "ws"
	case "wss", "https":
		scheme = "wss"
	default:
		return "", errors.New("relaye2e: LAN target must use ws(s)")
	}
	host, port, err := net.SplitHostPort(u.Host)
	if err != nil || host == "" || port == "" {
		return "", errors.New("relaye2e: LAN target requires host:port")
	}
	cleanPath := strings.TrimRight(u.Path, "/")
	cleanPath = strings.TrimSuffix(cleanPath, LANEndpointPath)
	if cleanPath != "" {
		return "", errors.New("relaye2e: LAN target must not contain custom path")
	}
	hostPort := net.JoinHostPort(strings.ToLower(host), port)
	return scheme + "://" + hostPort, nil
}

// LANWebSocketURL returns the full WebSocket dial URL for a normalized LAN target (e.g. ws://192.168.1.5:23019/__morph_e2e__?rid=...).
func LANWebSocketURL(lanTarget, routingID string) (string, error) {
	norm, err := normalizeLANTarget(lanTarget)
	if err != nil {
		return "", err
	}
	if routingID != "" && ValidRoutingID(routingID) {
		return norm + LANEndpointPath + "?rid=" + routingID, nil
	}
	return norm + LANEndpointPath, nil
}
