package coderusage

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestHelperCopilotQuotaServer acts as a hermetic fake `copilot --headless --stdio` process
// speaking LSP Content-Length JSON-RPC 2.0 when MM_COPILOT_QUOTA_HELPER=1.
func TestHelperCopilotQuotaServer(t *testing.T) {
	if os.Getenv("MM_COPILOT_QUOTA_HELPER") != "1" {
		return
	}
	idx := slices.Index(os.Args, "--")
	if idx < 0 {
		os.Exit(2)
	}
	cliArgs := os.Args[idx+1:]
	for _, want := range []string{"--headless", "--stdio", "--no-auto-update", "--disable-builtin-mcps"} {
		if !slices.Contains(cliArgs, want) {
			fmt.Fprintf(os.Stderr, "missing required arg %s in %v\n", want, cliArgs)
			os.Exit(3)
		}
	}

	mode := os.Getenv("MM_COPILOT_QUOTA_MODE")
	if mode == "hang" {
		time.Sleep(10 * time.Second)
		os.Exit(0)
	}

	br := bufio.NewReader(os.Stdin)
	contentLength := -1
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			os.Exit(4)
		}
		trimmed := strings.TrimRight(line, "\r\n")
		if trimmed == "" {
			break
		}
		if k, v, ok := strings.Cut(trimmed, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "Content-Length") {
			contentLength, _ = strconv.Atoi(strings.TrimSpace(v))
		}
	}
	if contentLength <= 0 {
		os.Exit(5)
	}
	body := make([]byte, contentLength)
	if _, err := io.ReadFull(br, body); err != nil {
		os.Exit(6)
	}
	var req struct {
		ID     int    `json:"id"`
		Method string `json:"method"`
	}
	if err := json.Unmarshal(body, &req); err != nil || req.Method != "account.getQuota" {
		fmt.Fprintf(os.Stderr, "unexpected request: %s\n", string(body))
		os.Exit(7)
	}

	sendLSP := func(v any) {
		b, _ := json.Marshal(v)
		fmt.Printf("Content-Length: %d\r\n\r\n%s", len(b), b)
	}

	// Send an unrelated notification first to prove the reader skips it.
	sendLSP(map[string]any{"jsonrpc": "2.0", "method": "telemetry/log", "params": map[string]any{"ok": true}})

	switch mode {
	case "unauth":
		sendLSP(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"error":   map[string]any{"code": -32603, "message": "Not authenticated. Please authenticate first."},
		})
	case "unlimited":
		sendLSP(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result": map[string]any{
				"quotaSnapshots": map[string]any{
					"premium_interactions": map[string]any{
						"isUnlimitedEntitlement": true,
						"hasQuota":               true,
					},
				},
			},
		})
	case "no-quota":
		sendLSP(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result": map[string]any{
				"quotaSnapshots": map[string]any{
					"chat": map[string]any{"isUnlimitedEntitlement": true},
				},
			},
		})
	default:
		sendLSP(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result": map[string]any{
				"quotaSnapshots": map[string]any{
					"chat":        map[string]any{"isUnlimitedEntitlement": true},
					"completions": map[string]any{"isUnlimitedEntitlement": true},
					"premium_interactions": map[string]any{
						"isUnlimitedEntitlement": false,
						"entitlementRequests":    1500,
						"usedRequests":           375,
						"remainingPercentage":    75,
						"resetDate":              "2027-01-01T00:00:00.000Z",
						"hasQuota":               true,
						"tokenBasedBilling":      true,
					},
				},
			},
		})
	}
	os.Exit(0)
}

func makeFakeCopilotQuotaScript(t *testing.T) (string, []string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	script := filepath.Join(t.TempDir(), "copilot")
	content := fmt.Sprintf("#!/bin/sh\nexport MM_COPILOT_QUOTA_HELPER=1\nexec %q -test.run=^TestHelperCopilotQuotaServer$ -- \"$@\"\n", exe)
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	env := append([]string{}, os.Environ()...)
	env = append(env,
		"HOME="+home,
		"XDG_CONFIG_HOME="+filepath.Join(home, ".config"),
		"XDG_DATA_HOME="+filepath.Join(home, ".local", "share"),
		"XDG_STATE_HOME="+filepath.Join(home, ".local", "state"),
		"XDG_CACHE_HOME="+filepath.Join(home, ".cache"),
	)
	return script, env
}

func TestReadCopilotQuota(t *testing.T) {
	script, baseEnv := makeFakeCopilotQuotaScript(t)

	t.Run("metered premium_interactions", func(t *testing.T) {
		q, err := ReadCopilotQuota(context.Background(), script, baseEnv)
		if err != nil {
			t.Fatalf("ReadCopilotQuota() error = %v", err)
		}
		if q.Backend != BackendCopilot || q.Source != SourceRead || q.Status != StatusAllowed || len(q.Windows) != 1 {
			t.Fatalf("quota = %+v", q)
		}
		w := q.Windows[0]
		if w.Kind != "monthly" || w.WindowMinutes != 0 || w.UsedPercent == nil || *w.UsedPercent != 25 || w.ResetsAt != "2027-01-01T00:00:00Z" || w.Status != StatusAllowed {
			t.Fatalf("window = %+v", w)
		}
	})

	t.Run("unauthenticated is quota note", func(t *testing.T) {
		_, err := ReadCopilotQuota(context.Background(), script, append(slices.Clone(baseEnv), "MM_COPILOT_QUOTA_MODE=unauth"))
		if !errors.Is(err, ErrCopilotSignIn) || !IsQuotaNote(err) {
			t.Fatalf("err = %v, want ErrCopilotSignIn (IsQuotaNote=true)", err)
		}
	})

	t.Run("unlimited entitlement is quota note", func(t *testing.T) {
		_, err := ReadCopilotQuota(context.Background(), script, append(slices.Clone(baseEnv), "MM_COPILOT_QUOTA_MODE=unlimited"))
		if !errors.Is(err, ErrCopilotUnlimited) || !IsQuotaNote(err) {
			t.Fatalf("err = %v, want ErrCopilotUnlimited (IsQuotaNote=true)", err)
		}
	})

	t.Run("missing premium_interactions is quota note", func(t *testing.T) {
		_, err := ReadCopilotQuota(context.Background(), script, append(slices.Clone(baseEnv), "MM_COPILOT_QUOTA_MODE=no-quota"))
		if !errors.Is(err, ErrCopilotNoQuota) || !IsQuotaNote(err) {
			t.Fatalf("err = %v, want ErrCopilotNoQuota (IsQuotaNote=true)", err)
		}
	})

	t.Run("enforces context timeout cleanly", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		started := time.Now()
		_, err := ReadCopilotQuota(ctx, script, append(slices.Clone(baseEnv), "MM_COPILOT_QUOTA_MODE=hang"))
		if err == nil || !strings.Contains(err.Error(), "did not answer") {
			t.Fatalf("err = %v, want timeout error", err)
		}
		if elapsed := time.Since(started); elapsed > 3*time.Second {
			t.Fatalf("ReadCopilotQuota hung for %s", elapsed)
		}
	})

	t.Run("empty command fails", func(t *testing.T) {
		if _, err := ReadCopilotQuota(context.Background(), "", nil); err == nil {
			t.Fatal("expected error for empty command")
		}
	})
}

func TestParseCopilotQuotaStatuses(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name       string
		raw        string
		wantUsed   float64
		wantStatus string
		wantNote   error
	}{
		{
			name:       "normal",
			raw:        `{"quotaSnapshots":{"premium_interactions":{"isUnlimitedEntitlement":false,"remainingPercentage":62.5,"resetDate":"2027-01-01T00:00:00.000Z","hasQuota":true}}}`,
			wantUsed:   37.5,
			wantStatus: StatusAllowed,
		},
		{
			name:       "warning at 90 percent",
			raw:        `{"quotaSnapshots":{"premium_interactions":{"isUnlimitedEntitlement":false,"remainingPercentage":10,"resetDate":"2027-01-01T00:00:00.000Z","hasQuota":true}}}`,
			wantUsed:   90,
			wantStatus: StatusWarning,
		},
		{
			name:       "rejected at 100 percent and clamped",
			raw:        `{"quotaSnapshots":{"premium_interactions":{"isUnlimitedEntitlement":false,"remainingPercentage":-5,"resetDate":"2027-01-01T00:00:00.000Z","hasQuota":true}}}`,
			wantUsed:   100,
			wantStatus: StatusRejected,
		},
		{
			name:     "hasQuota false is note",
			raw:      `{"quotaSnapshots":{"premium_interactions":{"isUnlimitedEntitlement":false,"hasQuota":false}}}`,
			wantNote: ErrCopilotNoQuota,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q, err := ParseCopilotQuota(json.RawMessage(tc.raw), now)
			if tc.wantNote != nil {
				if !errors.Is(err, tc.wantNote) || !IsQuotaNote(err) {
					t.Fatalf("err = %v, want %v", err, tc.wantNote)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseCopilotQuota() error = %v", err)
			}
			if q.Status != tc.wantStatus || len(q.Windows) != 1 || *q.Windows[0].UsedPercent != tc.wantUsed || q.Windows[0].Status != tc.wantStatus {
				t.Fatalf("quota = %+v, want used=%v status=%s", q, tc.wantUsed, tc.wantStatus)
			}
		})
	}
}

func TestCopilotHostAndRecords(t *testing.T) {
	if got := Host(BackendCopilot); got != "github-copilot-cli" {
		t.Fatalf("Host(BackendCopilot) = %q, want github-copilot-cli", got)
	}
	if !slices.Contains(Backends, BackendCopilot) {
		t.Fatalf("Backends = %v, missing %q", Backends, BackendCopilot)
	}
	run := Run{
		Backend:    BackendCopilot,
		Turns:      2,
		DurationMs: 1500,
		Models: []ModelUsage{{
			Model:             "gpt-5.2",
			InputTokens:       1000,
			CachedInputTokens: 400,
			OutputTokens:      200,
			Requests: []RequestUsage{
				{InputTokens: 400, CachedInputTokens: 100, OutputTokens: 80, Count: 1},
				{InputTokens: 600, CachedInputTokens: 300, OutputTokens: 120, Count: 1},
			},
		}},
	}
	records := run.Records(context.Background(), time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC))
	if len(records) != 1 {
		t.Fatalf("records = %+v", records)
	}
	rec := records[0]
	if rec.Provider != "github-copilot-cli" || rec.APIHost != "github-copilot-cli" || rec.Model != "gpt-5.2" || len(rec.PricingParts) != 2 {
		t.Fatalf("record = %+v", rec)
	}
}
