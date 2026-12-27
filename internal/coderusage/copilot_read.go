package coderusage

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// CopilotReadTimeout bounds `copilot --headless --stdio` `account.getQuota`.
const CopilotReadTimeout = 30 * time.Second

// States returned as grey notes (IsQuotaNote) rather than hard quota read errors.
var (
	// ErrCopilotSignIn says GitHub Copilot CLI is not authenticated.
	ErrCopilotSignIn = errors.New("copilot is not signed in: run copilot login in a terminal or set COPILOT_GITHUB_TOKEN, then try again")
	// ErrCopilotUnlimited says the subscription has unlimited premium interactions.
	ErrCopilotUnlimited = errors.New("copilot subscription has unlimited premium interactions")
	// ErrCopilotNoQuota says the CLI reported no metered premium interactions quota.
	ErrCopilotNoQuota = errors.New("copilot reports no premium interactions quota")
)

const copilotLSPMaxMessageBytes = 8 << 20

// ReadCopilotQuota asks GitHub Copilot CLI (`copilot --headless --stdio --no-auto-update --disable-builtin-mcps`)
// for subscription quota via LSP-framed JSON-RPC `account.getQuota`. It consumes no quota, reads no
// credentials, and never calls GitHub HTTP APIs directly.
func ReadCopilotQuota(ctx context.Context, command string, env []string) (Quota, error) {
	if strings.TrimSpace(command) == "" {
		return Quota{}, fmt.Errorf("copilot executable not found")
	}
	ctx, cancel := context.WithTimeout(ctx, CopilotReadTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, command, "--headless", "--stdio", "--no-auto-update", "--disable-builtin-mcps")
	if env != nil {
		cmd.Env = env
	}
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	} else {
		cmd.Dir = os.TempDir()
	}
	cmd.WaitDelay = time.Second

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return Quota{}, err
	}
	outRead, outWrite, err := os.Pipe()
	if err != nil {
		_ = stdin.Close()
		return Quota{}, err
	}
	cmd.Stdout = outWrite
	var stderr bytes.Buffer
	cmd.Stderr = &limitedWriter{buf: &stderr, limit: 4096}

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = outRead.Close()
		_ = outWrite.Close()
		return Quota{}, fmt.Errorf("start copilot headless server: %w", err)
	}
	_ = outWrite.Close()

	stopCancel := context.AfterFunc(ctx, func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = outRead.Close()
	})
	defer func() {
		stopCancel()
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = outRead.Close()
		_ = cmd.Wait()
	}()

	reqPayload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "account.getQuota",
		"params":  map[string]any{},
	})
	if err != nil {
		return Quota{}, err
	}
	frame := fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(reqPayload), reqPayload)
	if _, err := io.WriteString(stdin, frame); err != nil {
		if ctx.Err() != nil {
			return Quota{}, fmt.Errorf("copilot account.getQuota did not answer in %s", CopilotReadTimeout)
		}
		return Quota{}, fmt.Errorf("copilot account.getQuota: %w", err)
	}

	result, err := readCopilotLSPResponse(outRead, 1)
	if err != nil {
		if errors.Is(err, ErrCopilotSignIn) {
			return Quota{}, err
		}
		if ctx.Err() != nil {
			return Quota{}, fmt.Errorf("copilot account.getQuota did not answer in %s", CopilotReadTimeout)
		}
		if detail := strings.TrimSpace(stderr.String()); detail != "" {
			if isCopilotQuotaAuthError(0, detail) {
				return Quota{}, ErrCopilotSignIn
			}
			err = fmt.Errorf("%w; stderr: %s", err, detail)
		}
		return Quota{}, err
	}
	return ParseCopilotQuota(result, time.Now())
}

// readCopilotLSPResponse reads Content-Length framed JSON-RPC messages until the response with id
// arrives, skipping notifications and unrelated messages.
func readCopilotLSPResponse(r io.Reader, id int) (json.RawMessage, error) {
	br := bufio.NewReaderSize(r, 64*1024)
	wantID := strconv.Itoa(id)
	for {
		contentLength := -1
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				if errors.Is(err, io.EOF) && line == "" {
					return nil, errors.New("copilot headless server closed without answering")
				}
				return nil, fmt.Errorf("copilot account.getQuota: %w", err)
			}
			trimmed := strings.TrimRight(line, "\r\n")
			if trimmed == "" {
				break
			}
			key, val, ok := strings.Cut(trimmed, ":")
			if ok && strings.EqualFold(strings.TrimSpace(key), "Content-Length") {
				n, parseErr := strconv.Atoi(strings.TrimSpace(val))
				if parseErr != nil || n <= 0 || n > copilotLSPMaxMessageBytes {
					return nil, fmt.Errorf("copilot account.getQuota: invalid Content-Length %q", strings.TrimSpace(val))
				}
				contentLength = n
			}
		}
		if contentLength <= 0 {
			return nil, errors.New("copilot account.getQuota: missing Content-Length header")
		}
		body := make([]byte, contentLength)
		if _, err := io.ReadFull(br, body); err != nil {
			return nil, fmt.Errorf("copilot account.getQuota: %w", err)
		}
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(body, &msg); err != nil {
			continue
		}
		if strings.TrimSpace(string(msg.ID)) != wantID {
			continue
		}
		if msg.Error != nil {
			if isCopilotQuotaAuthError(msg.Error.Code, msg.Error.Message) {
				return nil, ErrCopilotSignIn
			}
			return nil, fmt.Errorf("copilot account.getQuota: %s", strings.TrimSpace(msg.Error.Message))
		}
		trimmedRes := bytes.TrimSpace(msg.Result)
		if len(trimmedRes) == 0 || string(trimmedRes) == "null" {
			return nil, errors.New("copilot account.getQuota: empty answer")
		}
		return msg.Result, nil
	}
}

func isCopilotQuotaAuthError(code int, message string) bool {
	if code == -32000 {
		return true
	}
	lower := strings.ToLower(message)
	return strings.Contains(lower, "not authenticated") ||
		strings.Contains(lower, "authentication required") ||
		strings.Contains(lower, "not signed in") ||
		strings.Contains(lower, "not logged in")
}

type copilotQuotaSnapshot struct {
	IsUnlimitedEntitlement bool     `json:"isUnlimitedEntitlement"`
	EntitlementRequests    *float64 `json:"entitlementRequests"`
	UsedRequests           *float64 `json:"usedRequests"`
	RemainingPercentage    *float64 `json:"remainingPercentage"`
	ResetDate              string   `json:"resetDate"`
	HasQuota               *bool    `json:"hasQuota"`
}

// ParseCopilotQuota parses the `account.getQuota` result payload into a Quota.
func ParseCopilotQuota(raw json.RawMessage, now time.Time) (Quota, error) {
	var parsed struct {
		QuotaSnapshots map[string]copilotQuotaSnapshot `json:"quotaSnapshots"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return Quota{}, fmt.Errorf("copilot quota: %w", err)
	}
	snap, ok := parsed.QuotaSnapshots["premium_interactions"]
	if !ok {
		return Quota{}, ErrCopilotNoQuota
	}
	if snap.IsUnlimitedEntitlement {
		return Quota{}, ErrCopilotUnlimited
	}
	if snap.HasQuota != nil && !*snap.HasQuota {
		return Quota{}, ErrCopilotNoQuota
	}
	var used float64
	switch {
	case snap.RemainingPercentage != nil:
		used = 100 - *snap.RemainingPercentage
	case snap.EntitlementRequests != nil && *snap.EntitlementRequests > 0 && snap.UsedRequests != nil:
		used = (*snap.UsedRequests / *snap.EntitlementRequests) * 100
	default:
		return Quota{}, errors.New("copilot quota: missing remainingPercentage")
	}
	usedPct := percent(used)
	if usedPct == nil {
		return Quota{}, errors.New("copilot quota: invalid remainingPercentage")
	}
	status := StatusAllowed
	if *usedPct >= 100 {
		status = StatusRejected
	} else if *usedPct >= 90 {
		status = StatusWarning
	}
	resetsAt := ""
	if rawReset := strings.TrimSpace(snap.ResetDate); rawReset != "" {
		if parsedTime, err := time.Parse(time.RFC3339Nano, rawReset); err == nil {
			resetsAt = parsedTime.UTC().Format(time.RFC3339)
		}
	}
	window := Window{
		Kind:          "monthly",
		WindowMinutes: 0,
		UsedPercent:   usedPct,
		ResetsAt:      resetsAt,
		Status:        status,
	}
	return Quota{
		Backend:    BackendCopilot,
		Status:     window.Status,
		Windows:    []Window{window},
		ObservedAt: now.UTC().Format(time.RFC3339),
		Source:     SourceRead,
	}, nil
}
