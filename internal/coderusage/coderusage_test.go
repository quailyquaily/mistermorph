package coderusage

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/llmstats"
	"github.com/quailyquaily/mistermorph/internal/shellenv"
)

// The events below are as Claude Code 2.1.323 and Codex 0.169.0 wrote them (2026-11-13).
const (
	claudeRateLimitEvent = `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","resetsAt":1794564600,"rateLimitType":"five_hour","overageStatus":"rejected","overageDisabledReason":"org_level_disabled","isUsingOverage":false,"unifiedWindows":{"five_hour":{"utilization":0.12,"resetsAt":1794564600,"status":"allowed"},"seven_day":{"utilization":0.02,"resetsAt":1795118400,"status":"allowed"}}}}`
	claudeResult         = `{"type":"result","subtype":"success","num_turns":1,"total_cost_usd":0.09425,"usage":{"input_tokens":2,"cache_creation_input_tokens":11486,"cache_read_input_tokens":11370,"output_tokens":4},"modelUsage":{"claude-opus-5-5":{"inputTokens":2,"outputTokens":4,"cacheReadInputTokens":11370,"cacheCreationInputTokens":11486,"costUSD":0.09425,"thinkingTokens":0}},"model_usage_since_last_result":{"claude-opus-5-5":{"inputTokens":2,"outputTokens":4,"cacheReadInputTokens":11370,"cacheCreationInputTokens":11486,"costUSD":0.09425,"thinkingTokens":0}}}`
	// The second task of the same process: modelUsage and total_cost_usd went on counting.
	claudeSecondResult    = `{"type":"result","subtype":"success","num_turns":2,"total_cost_usd":0.10625,"modelUsage":{"claude-opus-5-5":{"inputTokens":5,"outputTokens":10,"cacheReadInputTokens":34226,"cacheCreationInputTokens":11486,"costUSD":0.10585,"thinkingTokens":2},"claude-haiku-5-5":{"inputTokens":300,"outputTokens":20,"cacheReadInputTokens":0,"cacheCreationInputTokens":0,"costUSD":0.0004}},"model_usage_since_last_result":{"claude-opus-5-5":{"inputTokens":3,"outputTokens":6,"cacheReadInputTokens":22856,"cacheCreationInputTokens":0,"costUSD":0.0116,"thinkingTokens":2},"claude-haiku-5-5":{"inputTokens":300,"outputTokens":20,"cacheReadInputTokens":0,"cacheCreationInputTokens":0,"costUSD":0.0004}}}`
	codexTurnCompleted    = `{"type":"turn.completed","usage":{"input_tokens":17664,"cached_input_tokens":12160,"cache_write_input_tokens":0,"output_tokens":5,"reasoning_output_tokens":0}}`
	codexRateLimitsResult = `{"ordinaryUsageAllowed":true,"rateLimits":{"limitId":"codex","limitName":null,"primary":{"usedPercent":9,"windowDurationMins":10080,"resetsAt":1795099901},"secondary":null,"credits":{"hasCredits":true,"unlimited":false,"balance":"60864.73"},"planType":"pro","rateLimitReachedType":null},"rateLimitsByLimitId":{},"rateLimitResetCredits":{"availableCount":1}}`
)

func decode(t *testing.T, raw string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestClaudeRateLimitEvent(t *testing.T) {
	now := time.Unix(1794550000, 0)
	q, ok := ParseClaudeRateLimit(decode(t, claudeRateLimitEvent)["rate_limit_info"].(map[string]any), now)
	if !ok {
		t.Fatal("not parsed")
	}
	if q.Backend != BackendClaude || q.Status != StatusAllowed || q.Source != SourceRun || len(q.Windows) != 2 {
		t.Fatalf("quota = %+v", q)
	}
	five, week := q.Windows[0], q.Windows[1]
	if five.Kind != "five_hour" || five.WindowMinutes != 300 || *five.UsedPercent != 12 || five.ResetsAt != "2026-11-13T10:10:00Z" {
		t.Fatalf("five hour = %+v", five)
	}
	if week.Kind != "seven_day" || week.WindowMinutes != 10080 || *week.UsedPercent != 2 {
		t.Fatalf("seven day = %+v", week)
	}
	if got := q.Note(now); got != "claude quota: 5h 12% used (resets in 4h03m), 7d 2% used (resets in 6d 13h)" {
		t.Fatalf("note = %q", got)
	}
	// An account without a 5-hour limit in rate_limit_event (or with a placeholder null five_hour slot)
	// records only the active weekly windows without a phantom 5h tank.
	weeklyOnlyInfo := decode(t, `{"status":"allowed","rateLimitType":"seven_day","unifiedWindows":{"five_hour":{"utilization":null,"resetsAt":null,"status":"not_applicable"},"seven_day":{"utilization":0.25,"resetsAt":1795118400,"status":"allowed"},"seven_day_sonnet":{"utilization":0.40,"resetsAt":1795118400,"status":"allowed"}}}`)
	weeklyQ, ok := ParseClaudeRateLimit(weeklyOnlyInfo, now)
	if !ok || len(weeklyQ.Windows) != 2 || weeklyQ.Windows[0].Kind != "seven_day" || weeklyQ.Windows[1].Kind != "seven_day_sonnet" {
		t.Fatalf("weekly-only rate_limit_event = %+v, ok=%v", weeklyQ, ok)
	}
}

func TestClaudeRateLimitWithoutWindows(t *testing.T) {
	info := map[string]any{"status": "rejected", "rateLimitType": "seven_day_opus", "resetsAt": float64(1795118400)}
	q, ok := ParseClaudeRateLimit(info, time.Unix(1794550000, 0))
	if !ok || q.Status != StatusRejected || len(q.Windows) != 1 {
		t.Fatalf("quota = %+v, %v", q, ok)
	}
	w := q.Windows[0]
	if w.UsedPercent != nil || WindowLabel(w) != "7d opus" || w.Status != StatusRejected {
		t.Fatalf("window = %+v (%s)", w, WindowLabel(w))
	}
	if note := q.Note(time.Unix(1794550000, 0)); !strings.Contains(note, "7d opus (limit reached)") || !strings.HasSuffix(note, "the limit is reached") {
		t.Fatalf("note = %q", note)
	}
	if _, ok := ParseClaudeRateLimit(map[string]any{"status": "allowed"}, time.Now()); ok {
		t.Fatal("an event without a window parsed")
	}
}

// A result line of a stream session: the task's usage is model_usage_since_last_result; modelUsage
// and total_cost_usd are the process's running totals and are not the task's.
func TestClaudeTaskUsage(t *testing.T) {
	task, turns := ClaudeTaskUsage(decode(t, claudeResult))
	if turns != 1 || len(task) != 1 {
		t.Fatalf("task = %+v, turns %d", task, turns)
	}
	m := task[0]
	// Input counts the cache reads and writes, as llmstats does for Anthropic.
	if m.Model != "claude-opus-5-5" || m.InputTokens != 2+11370+11486 || m.CachedInputTokens != 11370 || m.CacheCreationInputTokens != 11486 || m.OutputTokens != 4 || m.CostUSD != 0.09425 {
		t.Fatalf("model usage = %+v", m)
	}

	second, turns := ClaudeTaskUsage(decode(t, claudeSecondResult))
	want := []ModelUsage{
		{Model: "claude-haiku-5-5", InputTokens: 300, OutputTokens: 20, CostUSD: 0.0004},
		{Model: "claude-opus-5-5", InputTokens: 3 + 22856, CachedInputTokens: 22856, OutputTokens: 6, ReasoningTokens: 2, CostUSD: 0.0116},
	}
	if turns != 2 || !reflect.DeepEqual(second, want) {
		t.Fatalf("second task = %+v, turns %d\nwant          %+v", second, turns, want)
	}

	// A task that called no model used nothing, whatever the running totals say.
	payload := decode(t, claudeSecondResult)
	payload["model_usage_since_last_result"] = map[string]any{}
	if none, _ := ClaudeTaskUsage(payload); len(none) != 0 {
		t.Fatalf("an empty task = %+v", none)
	}
}

// modelUsage, usage and total_cost_usd alone are not a task's usage: a result line without
// model_usage_since_last_result gives none, for the first task of a process and for the ones
// after it, whose running totals have grown.
func TestClaudeTaskUsageIsNotTheRunningTotals(t *testing.T) {
	for i, line := range []string{claudeResult, claudeSecondResult} {
		payload := decode(t, line)
		if _, ok := payload["modelUsage"]; !ok || payload["total_cost_usd"] == nil {
			t.Fatalf("task %d: the line has no running totals", i)
		}
		for name, since := range map[string]any{"absent": nil, "null": "null", "not an object": "0.5"} {
			if since == nil {
				delete(payload, "model_usage_since_last_result")
			} else {
				payload["model_usage_since_last_result"] = decode(t, `{"v":`+since.(string)+`}`)["v"]
			}
			task, turns := ClaudeTaskUsage(payload)
			if len(task) != 0 {
				t.Fatalf("task %d, %s: usage from the running totals = %+v", i, name, task)
			}
			if turns != i+1 {
				t.Fatalf("task %d, %s: turns = %d", i, name, turns)
			}
			// Nothing to record: no row, no cost.
			run := Run{Backend: BackendClaude, Models: task, Turns: turns}
			if records := run.Records(context.Background(), time.Now()); len(records) != 0 || run.Total().CostUSD != 0 {
				t.Fatalf("task %d, %s: records = %+v", i, name, records)
			}
		}
	}
	if task, turns := ClaudeTaskUsage(map[string]any{"type": "result"}); task != nil || turns != 0 {
		t.Fatalf("no usage = %+v, %d", task, turns)
	}
}

func TestCodexTurnUsageAndRun(t *testing.T) {
	m, ok := CodexTurnUsage(decode(t, codexTurnCompleted))
	if !ok || m.InputTokens != 17664 || m.CachedInputTokens != 12160 || m.OutputTokens != 5 {
		t.Fatalf("usage = %+v", m)
	}
	run := Run{Backend: BackendCodex, Models: []ModelUsage{m}, Turns: 1, DurationMs: 4200}
	if got := run.Summary(); got != "17.7k in (12.2k cached) · 5 out · 1 turn" {
		t.Fatalf("summary = %q", got)
	}
	if (Run{Backend: BackendCodex}).Summary() != "" || !(Run{}).Empty() {
		t.Fatal("an empty run says something")
	}
}

func TestCodexRateLimits(t *testing.T) {
	now := time.Unix(1794550000, 0)
	q, err := ParseCodexRateLimits(json.RawMessage(codexRateLimitsResult), now)
	if err != nil {
		t.Fatal(err)
	}
	if q.Backend != BackendCodex || q.Plan != "pro" || q.Status != StatusAllowed || q.Source != SourceRead || len(q.Windows) != 1 {
		t.Fatalf("quota = %+v", q)
	}
	w := q.Windows[0]
	if w.Kind != "primary" || WindowLabel(w) != "7d" || *w.UsedPercent != 9 || w.ResetsAt != "2026-11-19T14:51:41Z" {
		t.Fatalf("window = %+v", w)
	}
	reached := strings.Replace(codexRateLimitsResult, `"rateLimitReachedType":null`, `"rateLimitReachedType":"rate_limit_reached"`, 1)
	q, err = ParseCodexRateLimits(json.RawMessage(reached), now)
	if err != nil || q.Status != StatusRejected {
		t.Fatalf("reached = %+v, %v", q, err)
	}
	if _, err := ParseCodexRateLimits(json.RawMessage(`{"rateLimits":{}}`), now); err == nil {
		t.Fatal("no windows and no plan parsed")
	}
}

func TestRecordsAndQuotasInUsageDB(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.db")
	recorder := NewRecorder(path, nil)
	recorder.now = func() time.Time { return time.Date(2026, 11, 13, 9, 0, 0, 0, time.UTC) }
	ctx := llmstats.WithRunID(context.Background(), "run-1")
	models, turns := ClaudeTaskUsage(decode(t, claudeResult))
	recorder.RecordRun(ctx, Run{Backend: BackendClaude, Models: models, Turns: turns, DurationMs: 1200})
	quota, _ := ParseClaudeRateLimit(decode(t, claudeRateLimitEvent)["rate_limit_info"].(map[string]any), time.Unix(1794550000, 0))
	recorder.SaveQuota(ctx, quota)
	// An older report does not replace a newer one.
	older := quota
	older.ObservedAt = "2026-11-01T00:00:00Z"
	older.Status = StatusRejected
	recorder.SaveQuota(ctx, older)

	store, err := llmstats.OpenUsageStore(ctx, path, llmstats.UsageStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	records, err := store.Records(ctx, 10)
	if err != nil || len(records) != 1 {
		t.Fatalf("records = %+v, %v", records, err)
	}
	rec := records[0]
	if rec.APIHost != "claude-code" || rec.Model != "claude-opus-5-5" || rec.Operation != llmstats.OperationCoder || rec.RunID != "run-1" ||
		!rec.CostEstimated || rec.InputTokens != 22858 || rec.DurationMs != 1200 {
		t.Fatalf("record = %+v", rec)
	}
	// The catalog knows the model: its price (which says what each kind of token cost) is the
	// row's, not the $0.09425 the CLI gave.
	if rec.TotalCost <= 0 || rec.TotalCost == 0.09425 || rec.InputCost <= 0 || rec.CacheCreationInputCost <= 0 {
		t.Fatalf("cost = %+v", rec)
	}
	quotas, err := LoadQuotas(ctx, store)
	if err != nil || len(quotas) != 1 || quotas[0].Status != StatusAllowed || len(quotas[0].Windows) != 2 {
		t.Fatalf("quotas = %+v, %v", quotas, err)
	}
	// Nil recorders record nothing.
	var none *Recorder
	none.RecordRun(ctx, Run{Backend: BackendCodex})
	none.SaveQuota(ctx, quota)
	if NewRecorder("", nil) != nil {
		t.Fatal("a recorder without a path")
	}
}

// A run's rows keep what their price depends on: the cache writes by lifetime, and the model's
// requests when there are several and the CLI gave no cost.
func TestRecordsKeepRequestsAndCacheDetails(t *testing.T) {
	request := RequestUsage{InputTokens: 50_000, CachedInputTokens: 48_000, OutputTokens: 1000}
	hour := map[string]int64{"ephemeral_1h_input_tokens": 700}
	run := Run{Backend: BackendClaude, DurationMs: 900, Models: []ModelUsage{
		{Model: "claude-haiku-5-5", InputTokens: 100_000, CachedInputTokens: 96_000, OutputTokens: 2000,
			Requests: []RequestUsage{request, request}},
		{Model: "claude-sonnet-5-5", InputTokens: 710, CacheCreationInputTokens: 700, OutputTokens: 5, CacheDetails: hour,
			Requests: []RequestUsage{{InputTokens: 710, CacheCreationInputTokens: 700, OutputTokens: 5, CacheDetails: hour, Count: 1}}},
		{Model: "claude-opus-5-5", InputTokens: 10, OutputTokens: 60, Requests: []RequestUsage{
			{InputTokens: 1210, OutputTokens: 4, Count: -1}, {InputTokens: 1210, OutputTokens: 60, Count: 1}, {InputTokens: 10, Count: 1},
		}},
		// The CLI's own cost goes along with the requests: the store prices the row from the
		// catalog, and keeps the CLI's cost when the catalog has no price.
		{Model: "claude-fable-5-2", InputTokens: 100, OutputTokens: 1, CostUSD: 0.5, Requests: []RequestUsage{request, request}},
	}}
	records := run.Records(context.Background(), time.Date(2026, 11, 15, 9, 0, 0, 0, time.UTC))
	if len(records) != 4 {
		t.Fatalf("records = %+v", records)
	}
	part := llmstats.PricingPart{InputTokens: 50_000, CachedInputTokens: 48_000, OutputTokens: 1000}
	if got := records[0]; !reflect.DeepEqual(got.PricingParts, []llmstats.PricingPart{part, part}) || got.CacheDetails != nil ||
		got.InputTokens != 100_000 || got.TotalTokens != 102_000 || got.DurationMs != 900 {
		t.Fatalf("two requests = %+v", got)
	}
	// One request that is the whole usage: the row's own numbers say it.
	if got := records[1]; got.PricingParts != nil || !reflect.DeepEqual(got.CacheDetails, hour) || got.CacheCreationInputTokens != 700 {
		t.Fatalf("one request = %+v", got)
	}
	if got := records[2]; len(got.PricingParts) != 3 || got.PricingParts[0].Count != -1 || got.PricingParts[1].Count != 1 {
		t.Fatalf("corrected request = %+v", got)
	}
	if got := records[3]; len(got.PricingParts) != 2 || got.TotalCost != 0.5 || !got.CostEstimated {
		t.Fatalf("the CLI's cost = %+v", got)
	}
	// The row's details are its own copy.
	records[1].CacheDetails["ephemeral_1h_input_tokens"] = 1
	if hour["ephemeral_1h_input_tokens"] != 700 {
		t.Fatal("the run's cache details changed with the record's")
	}
}

func TestReadCodexQuotaFromAppServer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "codex")
	// A stand-in app server: it checks the subcommand, answers initialize, sends a notification,
	// then answers the rate limits read.
	body := "#!/bin/sh\n[ \"$1\" = app-server ] && [ \"$2\" = -c ] && [ \"$3\" = analytics.enabled=false ] && [ $# = 3 ] || exit 2\nread -r a\nprintf '%s\\n' '{\"id\":1,\"result\":{}}'\nread -r b\nread -r c\n" +
		"printf '%s\\n' '{\"method\":\"account/rateLimits/updated\",\"params\":{}}'\n" +
		"printf '%s\\n' '{\"id\":2,\"result\":" + codexRateLimitsResult + "}'\nsleep 5\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	q, err := ReadCodexQuota(context.Background(), script, nil)
	if err != nil {
		t.Fatal(err)
	}
	if q.Plan != "pro" || len(q.Windows) != 1 {
		t.Fatalf("quota = %+v", q)
	}
	// The server is stopped once it answered, not waited for.
	if time.Since(started) > 4*time.Second {
		t.Fatalf("read took %s", time.Since(started))
	}

	errorScript := filepath.Join(dir, "codex-error")
	body = "#!/bin/sh\nread -r a\nread -r b\nread -r c\nprintf '%s\\n' '{\"id\":2,\"error\":{\"message\":\"not logged in\"}}'\n"
	if err := os.WriteFile(errorScript, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadCodexQuota(context.Background(), errorScript, nil); err == nil || !strings.Contains(err.Error(), "not logged in") {
		t.Fatalf("error = %v", err)
	}
}

// Claude Code's /usage text: the session is the 5-hour window, the weeks are 7-day ones (a
// model's own named by it), resets read in their time zone; the rest of the text is left.
func TestParseClaudeUsage(t *testing.T) {
	now := time.Date(2026, 11, 13, 14, 0, 0, 0, time.UTC) // 23:00 in Tokyo
	text := "You are currently using your subscription to power your Claude Code usage\n\n" +
		"Current session: 70% used · resets Nov 14, 12:10am (Asia/Tokyo)\n" +
		"Current week (all models): 12% used · resets Nov 20, 5am (Asia/Tokyo)\n" +
		"Current week (Fable): 100% used · resets Nov 20, 5am (Asia/Tokyo)\n\n" +
		"What's contributing to your usage?\nLast 24h · 1156 requests · 13 sessions\n  77%  Start fresh when you switch tasks · run /clear\n"
	q, err := ParseClaudeUsage(text, now)
	if err != nil {
		t.Fatal(err)
	}
	if q.Backend != BackendClaude || q.Source != SourceRead || q.Status != StatusRejected || len(q.Windows) != 3 {
		t.Fatalf("quota = %+v", q)
	}
	want := []struct {
		kind, label, resets string
		used                float64
	}{
		{"five_hour", "5h", "2026-11-13T15:10:00Z", 70},
		{"seven_day", "7d", "2026-11-19T20:00:00Z", 12},
		{"seven_day_fable", "7d fable", "2026-11-19T20:00:00Z", 100},
	}
	for i, w := range q.Windows {
		if w.Kind != want[i].kind || WindowLabel(w) != want[i].label || w.ResetsAt != want[i].resets || *w.UsedPercent != want[i].used {
			t.Fatalf("window %d = %+v (%s), want %+v", i, w, WindowLabel(w), want[i])
		}
	}
	if q.Windows[2].Status != StatusRejected || q.Windows[0].Status != StatusAllowed {
		t.Fatalf("statuses = %+v", q.Windows)
	}

	// A reset with no date is today's, or tomorrow's once passed; one in early January seen in
	// late December is next year's.
	if at, ok := parseClaudeReset("5pm (Asia/Tokyo)", now); !ok || at.UTC().Format(time.RFC3339) != "2026-11-14T08:00:00Z" {
		t.Fatalf("time alone = %v %v", at, ok)
	}
	december := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	if at, ok := parseClaudeReset("Jan 2, 9:30am (UTC)", december); !ok || at.Format(time.RFC3339) != "2027-01-02T09:30:00Z" {
		t.Fatalf("next year = %v %v", at, ok)
	}
	if at, ok := parseClaudeReset("Jan 1, 2027, 5am (Asia/Tokyo)", december); !ok || at.UTC().Format(time.RFC3339) != "2026-12-31T20:00:00Z" {
		t.Fatalf("explicit year = %v %v", at, ok)
	}
	for _, bad := range []string{"soon", "Nov 14, 25pm (Asia/Tokyo)", "Nov 14, 5pm (Nowhere/City)"} {
		if _, ok := parseClaudeReset(bad, now); ok {
			t.Fatalf("%q read as a time", bad)
		}
	}
	// No limits: an API key, or another text.
	if _, err := ParseClaudeUsage("You are using an API key\n\nNo subscription limits apply.", now); err == nil || !strings.Contains(err.Error(), "You are using an API key") {
		t.Fatalf("api key err = %v", err)
	}
	// Subscription banner without fetched limit lines gives a clear fetch message instead of
	// "reported no subscription limits: You are currently using your subscription...".
	if _, err := ParseClaudeUsage("You are currently using your subscription to power your Claude Code usage\n\nWhat's contributing to your usage?\n", now); err == nil || strings.Contains(err.Error(), "reported no subscription limits") {
		t.Fatalf("subscription banner err = %v", err)
	}
}

func TestParseClaudeAccountsWithoutFiveHourLimit(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)

	t.Run("plain text weekly-only without 5h session or parentheses", func(t *testing.T) {
		text := "You are currently using your subscription to power your Claude Code usage\n\n" +
			"Current week: 18% used · day 3 of 7 · resets Jan 1, 2027, 5am (Asia/Tokyo)\n\n" +
			"What's contributing to your usage?\n  78%  Start fresh when you switch tasks\n"
		q, err := ParseClaudeUsage(text, now)
		if err != nil {
			t.Fatalf("ParseClaudeUsage(weekly-only) error = %v", err)
		}
		if len(q.Windows) != 1 || q.Windows[0].Kind != "seven_day" || *q.Windows[0].UsedPercent != 18 || q.Windows[0].ResetsAt != "2026-12-31T20:00:00Z" {
			t.Fatalf("windows = %+v", q.Windows)
		}
	})

	t.Run("plain text team daily, team weekly, and model-scoped week without 5h session", func(t *testing.T) {
		text := "You are currently using your subscription to power your Claude Code usage\n\n" +
			"Team day: 15% used · resets Dec 28, 9am (UTC)\n" +
			"Team week: 34% used · resets Jan 2, 2027, 9am (UTC)\n" +
			"Current week (Sonnet only): 22% used · resets Jan 2, 2027, 9am (UTC)\n"
		q, err := ParseClaudeUsage(text, now)
		if err != nil {
			t.Fatalf("ParseClaudeUsage(team) error = %v", err)
		}
		if len(q.Windows) != 3 {
			t.Fatalf("windows = %+v, want 3", q.Windows)
		}
		if q.Windows[0].Kind != "team_daily" || WindowLabel(q.Windows[0]) != "1d team" {
			t.Fatalf("window[0] = %+v (%s)", q.Windows[0], WindowLabel(q.Windows[0]))
		}
		if q.Windows[1].Kind != "seven_day_sonnet" || WindowLabel(q.Windows[1]) != "7d sonnet" {
			t.Fatalf("window[1] = %+v (%s)", q.Windows[1], WindowLabel(q.Windows[1]))
		}
		if q.Windows[2].Kind != "team_weekly" || WindowLabel(q.Windows[2]) != "7d team" {
			t.Fatalf("window[2] = %+v (%s)", q.Windows[2], WindowLabel(q.Windows[2]))
		}
	})

	t.Run("stream-json usage_report without 5h session limit", func(t *testing.T) {
		stream := strings.Join([]string{
			`{"type":"system","subtype":"init","session_id":"s1"}`,
			`{"type":"assistant","usage_report":{"rate_limits":{"limits":[{"kind":"weekly_all","group":"weekly","percent":19.5,"resets_at":"2026-12-31T20:00:00+00:00","scope":null,"severity":"normal","is_active":true},{"kind":"weekly_scoped","group":"weekly","percent":82,"resets_at":"2026-12-31T20:00:00+00:00","scope":"Sonnet only","severity":"warning","is_active":false}],"extra_usage":{"is_enabled":false}}}}`,
			`{"type":"result","is_error":false,"result":"You are currently using your subscription to power your Claude Code usage"}`,
		}, "\n")
		q, err := ParseClaudeCommandOutput(stream, now)
		if err != nil {
			t.Fatalf("ParseClaudeCommandOutput error = %v", err)
		}
		if len(q.Windows) != 2 || q.Status != StatusWarning {
			t.Fatalf("quota = %+v", q)
		}
		if q.Windows[0].Kind != "seven_day" || *q.Windows[0].UsedPercent != 19.5 || q.Windows[0].ResetsAt != "2026-12-31T20:00:00Z" {
			t.Fatalf("window[0] = %+v", q.Windows[0])
		}
		if q.Windows[1].Kind != "seven_day_sonnet" || *q.Windows[1].UsedPercent != 82 || q.Windows[1].Status != StatusWarning {
			t.Fatalf("window[1] = %+v", q.Windows[1])
		}
	})

	t.Run("stream-json usage_report confirming unmetered subscription returns IsQuotaNote", func(t *testing.T) {
		stream := strings.Join([]string{
			`{"type":"assistant","usage_report":{"rate_limits":{"limits":[],"extra_usage":{"is_enabled":false}}}}`,
			`{"type":"result","is_error":false,"result":"You are currently using your subscription to power your Claude Code usage"}`,
		}, "\n")
		_, err := ParseClaudeCommandOutput(stream, now)
		if err == nil || !IsQuotaNote(err) || !ShouldClearSavedQuota(err) {
			t.Fatalf("err = %v, want ErrClaudeNoSubscriptionLimits (IsQuotaNote & ShouldClearSavedQuota)", err)
		}
	})

	t.Run("stream-json usage_report with nested model/surface scope objects (Claude Code 2.1.358)", func(t *testing.T) {
		stream := strings.Join([]string{
			`{"type":"system","subtype":"init","session_id":"s1"}`,
			`{"type":"assistant","usage_report":{"session":{"total_cost_usd":0},"rate_limits":{"limits":[{"kind":"session","group":"session","percent":0,"resets_at":null,"scope":null,"severity":"normal","is_active":true},{"kind":"weekly_all","group":"weekly","percent":14,"resets_at":"2027-01-06T06:00:00+00:00","scope":null,"severity":"normal","is_active":false},{"kind":"weekly_scoped","group":"weekly","percent":35,"resets_at":"2027-01-06T06:00:00+00:00","scope":{"model":{"id":null,"display_name":"Fable"},"surface":null},"severity":"normal","is_active":false}],"extra_usage":{"is_enabled":false,"monthly_limit":4000,"used_credits":0,"utilization":0,"currency":"USD"}}}}`,
			`{"type":"result","is_error":false,"result":"You are currently using your subscription to power your Claude Code usage\n\nCurrent session: 0% used\nCurrent week (all models): 14% used · resets Jan 6, 2027, 3pm (Asia/Tokyo)\nCurrent week (Fable): 35% used · resets Jan 6, 2027, 3pm (Asia/Tokyo)"}`,
		}, "\n")
		q, err := ParseClaudeCommandOutput(stream, now)
		if err != nil {
			t.Fatalf("ParseClaudeCommandOutput error = %v", err)
		}
		if len(q.Windows) != 3 {
			t.Fatalf("windows = %+v, want 3", q.Windows)
		}
		if q.Windows[0].Kind != "five_hour" || *q.Windows[0].UsedPercent != 0 || q.Windows[0].ResetsAt != "" {
			t.Fatalf("window[0] = %+v", q.Windows[0])
		}
		if q.Windows[1].Kind != "seven_day" || WindowLabel(q.Windows[1]) != "7d" || *q.Windows[1].UsedPercent != 14 || q.Windows[1].ResetsAt != "2027-01-06T06:00:00Z" {
			t.Fatalf("window[1] = %+v (%s)", q.Windows[1], WindowLabel(q.Windows[1]))
		}
		if q.Windows[2].Kind != "seven_day_fable" || WindowLabel(q.Windows[2]) != "7d fable" || *q.Windows[2].UsedPercent != 35 || q.Windows[2].ResetsAt != "2027-01-06T06:00:00Z" {
			t.Fatalf("window[2] = %+v (%s)", q.Windows[2], WindowLabel(q.Windows[2]))
		}

		// Surface-scoped, combined model+surface, and scope_key fallback shapes.
		surfaceStream := strings.Join([]string{
			`{"type":"assistant","usage_report":{"rate_limits":{"limits":[` +
				`{"kind":"weekly_scoped","group":"weekly","percent":10,"resets_at":"2027-01-06T06:00:00+00:00","scope":{"model":null,"surface":{"display_name":"Cowork"}},"severity":"normal"},` +
				`{"kind":"weekly_scoped","group":"weekly","percent":20,"resets_at":"2027-01-06T06:00:00+00:00","scope":{"model":{"display_name":"Opus"},"surface":{"display_name":"Web"}},"severity":"normal"},` +
				`{"kind":"weekly_scoped","group":"weekly","percent":30,"resets_at":"2027-01-06T06:00:00+00:00","scope":null,"scope_key":"mythos","severity":"normal"}` +
				`]}}}`,
			`{"type":"result","is_error":false,"result":"You are currently using your subscription to power your Claude Code usage"}`,
		}, "\n")
		sq, err := ParseClaudeCommandOutput(surfaceStream, now)
		if err != nil || len(sq.Windows) != 3 {
			t.Fatalf("ParseClaudeCommandOutput(surface/scope_key) = %+v, %v", sq, err)
		}
		wantKinds := []string{"seven_day_cowork", "seven_day_mythos", "seven_day_opus_web"}
		for i, wk := range wantKinds {
			if sq.Windows[i].Kind != wk {
				t.Fatalf("sq.Windows[%d].Kind = %q, want %q", i, sq.Windows[i].Kind, wk)
			}
		}
	})

	t.Run("stream-json usage_report with null rate_limits reports transient fetch failure", func(t *testing.T) {
		stream := strings.Join([]string{
			`{"type":"assistant","usage_report":{"rate_limits":null}}`,
			`{"type":"result","is_error":false,"result":"You are currently using your subscription to power your Claude Code usage"}`,
		}, "\n")
		_, err := ParseClaudeCommandOutput(stream, now)
		if err == nil || IsQuotaNote(err) || ShouldClearSavedQuota(err) || strings.Contains(err.Error(), "reported no subscription limits") {
			t.Fatalf("err = %v, want non-note transient fetch error", err)
		}
	})

	t.Run("stream-json usage_report with null rate_limits.limits does not report unmetered subscription", func(t *testing.T) {
		// Regression: when rate_limits is populated with extra_usage metadata while limits is null
		// (unfetched), it must never emit ErrClaudeNoSubscriptionLimits or clear saved quota.
		noTextStream := strings.Join([]string{
			`{"type":"assistant","usage_report":{"rate_limits":{"limits":null,"extra_usage":{"is_enabled":false,"monthly_limit":4000,"used_credits":0,"utilization":0,"currency":"USD"}}}}`,
			`{"type":"result","is_error":false,"result":"You are currently using your subscription to power your Claude Code usage"}`,
		}, "\n")
		_, err := ParseClaudeCommandOutput(noTextStream, now)
		if err == nil || IsQuotaNote(err) || ShouldClearSavedQuota(err) || strings.Contains(err.Error(), "reported no subscription limits") {
			t.Fatalf("err = %v, want non-note transient fetch error", err)
		}

		// When limits is null (e.g. skipped bootstrap) but result text rendered from snapshot,
		// text meters are used.
		withTextStream := strings.Join([]string{
			`{"type":"assistant","usage_report":{"rate_limits":{"limits":null,"extra_usage":{"is_enabled":false,"monthly_limit":4000,"used_credits":0,"utilization":0,"currency":"USD"}}}}`,
			`{"type":"result","is_error":false,"result":"You are currently using your subscription to power your Claude Code usage\n\nCurrent session: 0% used\nCurrent week (all models): 0% used · resets Jan 6, 2027, 3pm (Asia/Tokyo)\nCurrent week (Fable): 0% used · resets Jan 6, 2027, 3pm (Asia/Tokyo)"}`,
		}, "\n")
		q, err := ParseClaudeCommandOutput(withTextStream, now)
		if err != nil || len(q.Windows) != 3 || q.Windows[2].Kind != "seven_day_fable" {
			t.Fatalf("ParseClaudeCommandOutput(limits:null with text) = %+v, %v", q, err)
		}
	})
}

func TestParseClaudeUsageSegments(t *testing.T) {
	now := time.Date(2026, 11, 13, 14, 0, 0, 0, time.UTC)
	type wantWindow struct {
		kind   string
		used   float64
		resets string
	}
	for _, tc := range []struct {
		name string
		text string
		want []wantWindow
	}{
		{
			name: "progress segments",
			text: "Current session: 57% used · 1h 8m of 5h · resets Dec 12, 11:40am (Asia/Tokyo)\n" +
				"Current week (all models): 48% used · day 3 of 7 · resets Dec 16, 3pm (Asia/Tokyo)\n" +
				"Current week (Fable): 86% used · resets Dec 16, 3pm (Asia/Tokyo)",
			want: []wantWindow{
				{"five_hour", 57, "2026-12-12T02:40:00Z"},
				{"seven_day", 48, "2026-12-16T06:00:00Z"},
				{"seven_day_fable", 86, "2026-12-16T06:00:00Z"},
			},
		},
		{
			name: "old format with and without a reset",
			text: "Current session: 70% used · resets Nov 14, 12:10am (Asia/Tokyo)\n" +
				"Current week (all models): 12% used",
			want: []wantWindow{{"five_hour", 70, "2026-11-13T15:10:00Z"}, {"seven_day", 12, ""}},
		},
		{
			name: "rightmost reset",
			text: "Current session: 57% used · resets in an hour · 1h 8m of 5h · resets Dec 12, 11:40am (Asia/Tokyo)",
			want: []wantWindow{{"five_hour", 57, "2026-12-12T02:40:00Z"}},
		},
		{
			name: "missing or malformed reset",
			text: "Current session: 57% used · 1h 8m of 5h\n" +
				"Current week (all models): 48% used · day 3 of 7 · resets unknown",
			want: []wantWindow{{"five_hour", 57, ""}, {"seven_day", 48, ""}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q, err := ParseClaudeUsage(tc.text, now)
			if err != nil {
				t.Fatal(err)
			}
			if len(q.Windows) != len(tc.want) {
				t.Fatalf("got %d windows, want %d: %+v", len(q.Windows), len(tc.want), q.Windows)
			}
			for i, want := range tc.want {
				w := q.Windows[i]
				if w.Kind != want.kind || w.UsedPercent == nil || *w.UsedPercent != want.used || w.ResetsAt != want.resets {
					t.Errorf("window %d = %+v, want %+v", i, w, want)
				}
			}
		})
	}
}

// Opt in to read the installed Claude Code's subscription usage (/usage: no model call).
func TestInstalledClaudeUsage(t *testing.T) {
	if os.Getenv("MISTERMORPH_TEST_CLAUDE") != "1" {
		t.Skip("set MISTERMORPH_TEST_CLAUDE=1 to read the installed CLI's usage")
	}
	command, env, err := shellenv.CoderEnv{}.Command(BackendClaude)
	if err != nil {
		t.Fatal(err)
	}
	q, err := ReadClaudeQuota(context.Background(), command, env)
	if err != nil && !IsQuotaNote(err) {
		t.Fatal(err)
	}
	if err == nil && len(q.Windows) == 0 {
		t.Fatalf("quota = %+v", q)
	}
	t.Log(q.Note(time.Now()))
}

func TestReadCodexModelsFromAppServer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "codex")
	// Two pages: the second is asked for with the first's cursor. `model` is the name a request takes.
	body := "#!/bin/sh\n[ \"$1\" = app-server ] && [ \"$2\" = -c ] && [ \"$3\" = analytics.enabled=false ] && [ $# = 3 ] || exit 2\nread -r a\nprintf '%s\\n' '{\"id\":1,\"result\":{}}'\nread -r b\nread -r c\n" +
		"case \"$c\" in *model/list*) ;; *) exit 3 ;; esac\n" +
		"case \"$c\" in *page-2*) printf '%s\\n' '{\"id\":2,\"result\":{\"data\":[{\"id\":\"c\",\"model\":\"gpt-c\"},{\"id\":\"a\",\"model\":\"gpt-a\"}],\"nextCursor\":null}}' ;; " +
		"*) printf '%s\\n' '{\"method\":\"note\"}' '{\"id\":2,\"result\":{\"data\":[{\"id\":\"a\",\"model\":\"gpt-a\",\"isDefault\":true},{\"id\":\"gpt-b\"}],\"nextCursor\":\"page-2\"}}' ;; esac\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := ReadCodexModels(context.Background(), script, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "gpt-a,gpt-b,gpt-c" {
		t.Fatalf("models = %v", got)
	}
	if _, err := ReadCodexModels(context.Background(), "", nil); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("no executable: err = %v", err)
	}
	empty := filepath.Join(dir, "codex-empty")
	if err := os.WriteFile(empty, []byte("#!/bin/sh\nread -r a\nprintf '%s\\n' '{\"id\":1,\"result\":{}}'\nread -r b\nread -r c\nprintf '%s\\n' '{\"id\":2,\"result\":{\"data\":[]}}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadCodexModels(context.Background(), empty, nil); err == nil || !strings.Contains(err.Error(), "no models") {
		t.Fatalf("empty list: err = %v", err)
	}
}

func TestCodexAppServerArgs(t *testing.T) {
	want := []string{"app-server", "-c", "analytics.enabled=false"}
	got := CodexAppServerArgs()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("CodexAppServerArgs() = %v, want %v", got, want)
	}
	got[0] = "mutated"
	if !reflect.DeepEqual(CodexAppServerArgs(), want) {
		t.Fatal("CodexAppServerArgs() returned a shared backing slice")
	}
}

func TestClaudeEnvAndReadClaudeQuotaTelemetryOptOut(t *testing.T) {
	input := []string{"PATH=/usr/bin", "DISABLE_TELEMETRY=0", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=0", "KEEP_ME=yes"}
	origInput := append([]string(nil), input...)
	got := ClaudeEnv(input)
	if !reflect.DeepEqual(input, origInput) {
		t.Fatalf("ClaudeEnv mutated caller slice: %v", input)
	}
	want := []string{
		"PATH=/usr/bin",
		"KEEP_ME=yes",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"DISABLE_TELEMETRY=1",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ClaudeEnv() = %v, want %v", got, want)
	}

	usageInput := []string{"PATH=/usr/bin", "DISABLE_TELEMETRY=0", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "KEEP_ME=yes"}
	origUsageInput := append([]string(nil), usageInput...)
	gotUsage := ClaudeUsageEnv(usageInput)
	if !reflect.DeepEqual(usageInput, origUsageInput) {
		t.Fatalf("ClaudeUsageEnv mutated caller slice: %v", usageInput)
	}
	wantUsage := []string{
		"PATH=/usr/bin",
		"KEEP_ME=yes",
		"DISABLE_TELEMETRY=1",
	}
	if !reflect.DeepEqual(gotUsage, wantUsage) {
		t.Fatalf("ClaudeUsageEnv() = %v, want %v", gotUsage, wantUsage)
	}

	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in")
	}
	t.Setenv("DISABLE_TELEMETRY", "0")
	t.Setenv("CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "1")
	t.Setenv("HOST_SECRET_NOT_IN_CODER_ENV", "secret")

	dir := t.TempDir()
	envLog := filepath.Join(dir, "claude.env")
	script := filepath.Join(dir, "claude")
	usageText := `Current session: 42% used · resets Nov 14, 12:10am (UTC)`
	payload, _ := json.Marshal(map[string]any{"result": usageText, "is_error": false})
	// Stand-in rejects nonessential-traffic=1 (mirroring Claude Code skipping /api/oauth/usage)
	// and requires DISABLE_TELEMETRY=1.
	body := "#!/bin/sh\n" +
		"[ \"$1\" = -p ] && [ \"$2\" = /usage ] && [ \"$3\" = --output-format ] && [ \"$4\" = json ] && [ \"$5\" = --no-session-persistence ] && [ $# = 5 ] || exit 2\n" +
		"[ -z \"$CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC\" ] || exit 3\n" +
		"[ \"$DISABLE_TELEMETRY\" = 1 ] || exit 4\n" +
		"env > '" + envLog + "'\n" +
		"printf '%s\\n' '" + string(payload) + "'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	// Case 1: whitelisted CoderEnv (production path) receives DISABLE_TELEMETRY=1 without
	// CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC or host secrets.
	whitelisted := (shellenv.CoderEnv{DefaultDirs: func() []string { return nil }}).Env()
	q, err := ReadClaudeQuota(context.Background(), script, whitelisted)
	if err != nil || len(q.Windows) != 1 || *q.Windows[0].UsedPercent != 42 {
		t.Fatalf("ReadClaudeQuota(whitelisted) = %+v, %v", q, err)
	}
	envBytes, err := os.ReadFile(envLog)
	if err != nil {
		t.Fatal(err)
	}
	envText := "\n" + string(envBytes)
	if strings.Contains(envText, "HOST_SECRET_NOT_IN_CODER_ENV") {
		t.Fatalf("host secret leaked into ReadClaudeQuota: %s", envText)
	}
	if strings.Count(envText, "\nDISABLE_TELEMETRY=") != 1 || !strings.Contains(envText, "\nDISABLE_TELEMETRY=1\n") {
		t.Fatalf("unexpected DISABLE_TELEMETRY entries:\n%s", envText)
	}
	if strings.Contains(envText, "\nCLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=") {
		t.Fatalf("unexpected CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC in /usage env:\n%s", envText)
	}

	// Case 2: nil env strips host CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 and forces DISABLE_TELEMETRY=1.
	q, err = ReadClaudeQuota(context.Background(), script, nil)
	if err != nil || len(q.Windows) != 1 || *q.Windows[0].UsedPercent != 42 {
		t.Fatalf("ReadClaudeQuota(nil) = %+v, %v", q, err)
	}
}

func pctPtr(v float64) *float64 { return &v }

func TestMergeQuota(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

	fullRead := Quota{
		Backend:    BackendClaude,
		Plan:       "max",
		Status:     StatusWarning,
		ObservedAt: "2026-12-30T10:00:00Z",
		Source:     SourceRead,
		Groups: []Group{
			{Name: "Claude Models", Models: []string{"claude-opus-4-6", "claude-sonnet-4-6"}},
		},
		Windows: []Window{
			{Kind: "five_hour", WindowMinutes: 300, UsedPercent: pctPtr(15), ResetsAt: "2026-12-30T15:00:00Z", Status: StatusAllowed},
			{Kind: "seven_day", WindowMinutes: 10080, UsedPercent: pctPtr(20), ResetsAt: "2027-01-05T00:00:00Z", Status: StatusAllowed},
			{Kind: "seven_day_opus", WindowMinutes: 10080, UsedPercent: pctPtr(85), ResetsAt: "2027-01-05T00:00:00Z", Status: StatusWarning},
			{Kind: "seven_day_sonnet", WindowMinutes: 10080, UsedPercent: pctPtr(30), ResetsAt: "2027-01-05T00:00:00Z", Status: StatusAllowed},
			{Kind: "extra_usage", WindowMinutes: 43200, UsedPercent: pctPtr(10), Status: StatusAllowed},
		},
	}

	tests := []struct {
		name     string
		existing Quota
		incoming Quota
		now      time.Time
		want     Quota
	}{
		{
			name:     "SourceRead then multi-window SourceRun preserves Plan Groups model windows and extra_usage",
			existing: fullRead,
			incoming: Quota{
				Backend:    BackendClaude,
				Status:     StatusAllowed,
				ObservedAt: "2026-12-30T10:30:00Z",
				Source:     SourceRun,
				Windows: []Window{
					{Kind: "seven_day", WindowMinutes: 10080, UsedPercent: pctPtr(24), ResetsAt: "2027-01-05T00:00:00Z", Status: StatusAllowed},
					{Kind: "five_hour", WindowMinutes: 300, UsedPercent: pctPtr(32), ResetsAt: "2026-12-30T15:00:00Z", Status: StatusAllowed},
				},
			},
			now: now,
			want: Quota{
				Backend:    BackendClaude,
				Plan:       "max",
				Status:     StatusWarning, // retained seven_day_opus is still StatusWarning
				ObservedAt: "2026-12-30T10:30:00Z",
				Source:     SourceRun,
				Groups: []Group{
					{Name: "Claude Models", Models: []string{"claude-opus-4-6", "claude-sonnet-4-6"}},
				},
				Windows: []Window{
					{Kind: "five_hour", WindowMinutes: 300, UsedPercent: pctPtr(32), ResetsAt: "2026-12-30T15:00:00Z", Status: StatusAllowed},
					{Kind: "seven_day", WindowMinutes: 10080, UsedPercent: pctPtr(24), ResetsAt: "2027-01-05T00:00:00Z", Status: StatusAllowed},
					{Kind: "seven_day_opus", WindowMinutes: 10080, UsedPercent: pctPtr(85), ResetsAt: "2027-01-05T00:00:00Z", Status: StatusWarning},
					{Kind: "seven_day_sonnet", WindowMinutes: 10080, UsedPercent: pctPtr(30), ResetsAt: "2027-01-05T00:00:00Z", Status: StatusAllowed},
					{Kind: "extra_usage", WindowMinutes: 43200, UsedPercent: pctPtr(10), Status: StatusAllowed},
				},
			},
		},
		{
			name:     "single-window five_hour SourceRun preserves seven_day and model windows",
			existing: fullRead,
			incoming: Quota{
				Backend:    BackendClaude,
				Status:     StatusRejected,
				ObservedAt: "2026-12-30T11:00:00Z",
				Source:     SourceRun,
				Windows: []Window{
					{Kind: "five_hour", WindowMinutes: 300, UsedPercent: pctPtr(100), ResetsAt: "2026-12-30T15:00:00Z", Status: StatusRejected},
				},
			},
			now: now,
			want: Quota{
				Backend:    BackendClaude,
				Plan:       "max",
				Status:     StatusRejected,
				ObservedAt: "2026-12-30T11:00:00Z",
				Source:     SourceRun,
				Groups: []Group{
					{Name: "Claude Models", Models: []string{"claude-opus-4-6", "claude-sonnet-4-6"}},
				},
				Windows: []Window{
					{Kind: "five_hour", WindowMinutes: 300, UsedPercent: pctPtr(100), ResetsAt: "2026-12-30T15:00:00Z", Status: StatusRejected},
					{Kind: "seven_day", WindowMinutes: 10080, UsedPercent: pctPtr(20), ResetsAt: "2027-01-05T00:00:00Z", Status: StatusAllowed},
					{Kind: "seven_day_opus", WindowMinutes: 10080, UsedPercent: pctPtr(85), ResetsAt: "2027-01-05T00:00:00Z", Status: StatusWarning},
					{Kind: "seven_day_sonnet", WindowMinutes: 10080, UsedPercent: pctPtr(30), ResetsAt: "2027-01-05T00:00:00Z", Status: StatusAllowed},
					{Kind: "extra_usage", WindowMinutes: 43200, UsedPercent: pctPtr(10), Status: StatusAllowed},
				},
			},
		},
		{
			name: "expired retained windows at or before incoming Observed are pruned while extra_usage without ResetsAt stays",
			existing: Quota{
				Backend:    BackendClaude,
				Plan:       "max",
				Status:     StatusRejected,
				ObservedAt: "2026-12-30T10:00:00Z",
				Source:     SourceRead,
				Windows: []Window{
					{Kind: "five_hour", WindowMinutes: 300, UsedPercent: pctPtr(100), ResetsAt: "2026-12-30T15:00:00Z", Status: StatusRejected},
					{Kind: "seven_day_opus", WindowMinutes: 10080, UsedPercent: pctPtr(100), ResetsAt: "2027-01-05T00:00:00Z", Status: StatusRejected},
					{Kind: "seven_day_sonnet", WindowMinutes: 10080, UsedPercent: pctPtr(40), ResetsAt: "2027-01-04T23:59:59Z", Status: StatusAllowed},
					{Kind: "team_weekly", WindowMinutes: 10080, UsedPercent: pctPtr(50), ResetsAt: "2027-01-06T00:00:00Z", Status: StatusAllowed},
					{Kind: "extra_usage", WindowMinutes: 43200, UsedPercent: pctPtr(10), Status: StatusAllowed},
				},
			},
			incoming: Quota{
				Backend:    BackendClaude,
				Status:     StatusAllowed,
				ObservedAt: "2027-01-05T00:00:00Z", // exact ResetsAt boundary of seven_day_opus and after five_hour + seven_day_sonnet
				Source:     SourceRun,
				Windows: []Window{
					{Kind: "seven_day", WindowMinutes: 10080, UsedPercent: pctPtr(3), ResetsAt: "2027-01-12T00:00:00Z", Status: StatusAllowed},
				},
			},
			now: now,
			want: Quota{
				Backend:    BackendClaude,
				Plan:       "max",
				Status:     StatusAllowed, // expired rejected windows pruned, status recovers to allowed
				ObservedAt: "2027-01-05T00:00:00Z",
				Source:     SourceRun,
				Windows: []Window{
					{Kind: "seven_day", WindowMinutes: 10080, UsedPercent: pctPtr(3), ResetsAt: "2027-01-12T00:00:00Z", Status: StatusAllowed},
					{Kind: "team_weekly", WindowMinutes: 10080, UsedPercent: pctPtr(50), ResetsAt: "2027-01-06T00:00:00Z", Status: StatusAllowed},
					{Kind: "extra_usage", WindowMinutes: 43200, UsedPercent: pctPtr(10), Status: StatusAllowed},
				},
			},
		},
		{
			name: "zero incoming Observed falls back to now for expiry pruning",
			existing: Quota{
				Backend:    BackendClaude,
				ObservedAt: "2026-12-30T10:00:00Z",
				Source:     SourceRead,
				Windows: []Window{
					{Kind: "five_hour", WindowMinutes: 300, UsedPercent: pctPtr(80), ResetsAt: "2026-12-30T12:00:00Z", Status: StatusWarning},
					{Kind: "seven_day", WindowMinutes: 10080, UsedPercent: pctPtr(20), ResetsAt: "2027-01-05T00:00:00Z", Status: StatusAllowed},
				},
			},
			incoming: Quota{
				Backend: BackendClaude,
				Status:  StatusAllowed,
				Source:  SourceRun,
				Windows: []Window{
					{Kind: "seven_day", WindowMinutes: 10080, UsedPercent: pctPtr(22), ResetsAt: "2027-01-05T00:00:00Z", Status: StatusAllowed},
				},
			},
			now: now, // 2026-12-30T12:00:00Z == five_hour.ResetsAt -> pruned
			want: Quota{
				Backend: BackendClaude,
				Status:  StatusAllowed,
				Source:  SourceRun,
				Windows: []Window{
					{Kind: "seven_day", WindowMinutes: 10080, UsedPercent: pctPtr(22), ResetsAt: "2027-01-05T00:00:00Z", Status: StatusAllowed},
				},
			},
		},
		{
			name:     "subsequent SourceRead authoritatively replaces full snapshot",
			existing: fullRead,
			incoming: Quota{
				Backend:    BackendClaude,
				Plan:       "pro",
				Status:     StatusAllowed,
				ObservedAt: "2026-12-30T12:00:00Z",
				Source:     SourceRead,
				Windows: []Window{
					{Kind: "seven_day", WindowMinutes: 10080, UsedPercent: pctPtr(5), ResetsAt: "2027-01-06T00:00:00Z", Status: StatusAllowed},
					{Kind: "five_hour", WindowMinutes: 300, UsedPercent: pctPtr(8), ResetsAt: "2026-12-30T17:00:00Z", Status: StatusAllowed},
				},
			},
			now: now,
			want: Quota{
				Backend:    BackendClaude,
				Plan:       "pro",
				Status:     StatusAllowed,
				ObservedAt: "2026-12-30T12:00:00Z",
				Source:     SourceRead,
				Windows: []Window{
					{Kind: "five_hour", WindowMinutes: 300, UsedPercent: pctPtr(8), ResetsAt: "2026-12-30T17:00:00Z", Status: StatusAllowed},
					{Kind: "seven_day", WindowMinutes: 10080, UsedPercent: pctPtr(5), ResetsAt: "2027-01-06T00:00:00Z", Status: StatusAllowed},
				},
			},
		},
		{
			name:     "out-of-order older SourceRun does not overwrite newer saved quota",
			existing: fullRead,
			incoming: Quota{
				Backend:    BackendClaude,
				Status:     StatusRejected,
				ObservedAt: "2026-12-30T09:59:59Z",
				Source:     SourceRun,
				Windows: []Window{
					{Kind: "five_hour", WindowMinutes: 300, UsedPercent: pctPtr(100), ResetsAt: "2026-12-30T15:00:00Z", Status: StatusRejected},
				},
			},
			now:  now,
			want: fullRead,
		},
		{
			name:     "out-of-order older SourceRead does not overwrite newer saved quota",
			existing: fullRead,
			incoming: Quota{
				Backend:    BackendClaude,
				Plan:       "pro",
				Status:     StatusAllowed,
				ObservedAt: "2026-12-30T09:00:00Z",
				Source:     SourceRead,
				Windows: []Window{
					{Kind: "five_hour", WindowMinutes: 300, UsedPercent: pctPtr(1), ResetsAt: "2026-12-30T14:00:00Z", Status: StatusAllowed},
				},
			},
			now:  now,
			want: fullRead,
		},
		{
			name: "windows merge by (Group, Kind) preserving group order",
			existing: Quota{
				Backend:    BackendAgy,
				Status:     StatusAllowed,
				ObservedAt: "2026-12-30T10:00:00Z",
				Source:     SourceRead,
				Groups: []Group{
					{Name: "Gemini Models", Models: []string{"Gemini 3.8 Pro"}},
					{Name: "Claude and GPT models", Models: []string{"Claude Opus 4.6"}},
				},
				Windows: []Window{
					{Group: "Gemini Models", Kind: "weekly", WindowMinutes: 10080, UsedPercent: pctPtr(10), ResetsAt: "2027-01-06T00:00:00Z", Status: StatusAllowed},
					{Group: "Claude and GPT models", Kind: "weekly", WindowMinutes: 10080, UsedPercent: pctPtr(40), ResetsAt: "2027-01-06T00:00:00Z", Status: StatusAllowed},
				},
			},
			incoming: Quota{
				Backend:    BackendAgy,
				Status:     StatusWarning,
				ObservedAt: "2026-12-30T11:00:00Z",
				Source:     SourceRun,
				Windows: []Window{
					{Group: "Claude and GPT models", Kind: "weekly", WindowMinutes: 10080, UsedPercent: pctPtr(92), ResetsAt: "2027-01-06T00:00:00Z", Status: StatusWarning},
				},
			},
			now: now,
			want: Quota{
				Backend:    BackendAgy,
				Status:     StatusWarning,
				ObservedAt: "2026-12-30T11:00:00Z",
				Source:     SourceRun,
				Groups: []Group{
					{Name: "Gemini Models", Models: []string{"Gemini 3.8 Pro"}},
					{Name: "Claude and GPT models", Models: []string{"Claude Opus 4.6"}},
				},
				Windows: []Window{
					{Group: "Gemini Models", Kind: "weekly", WindowMinutes: 10080, UsedPercent: pctPtr(10), ResetsAt: "2027-01-06T00:00:00Z", Status: StatusAllowed},
					{Group: "Claude and GPT models", Kind: "weekly", WindowMinutes: 10080, UsedPercent: pctPtr(92), ResetsAt: "2027-01-06T00:00:00Z", Status: StatusWarning},
				},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := MergeQuota(tc.existing, tc.incoming, tc.now)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("MergeQuota() =\n%+v\nwant\n%+v", got, tc.want)
			}
		})
	}
}

func TestStoreQuotaAndSaveQuotaTransactionalMerge(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "usage.db")
	store, err := llmstats.OpenUsageStore(ctx, path, llmstats.UsageStoreOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	baseTime := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	seedRead := Quota{
		Backend:    BackendClaude,
		Plan:       "max",
		Status:     StatusAllowed,
		ObservedAt: baseTime.Format(time.RFC3339),
		Source:     SourceRead,
		Groups: []Group{
			{Name: "All Claude Models", Models: []string{"claude-opus-4-6", "claude-sonnet-4-6"}},
		},
		Windows: []Window{
			{Kind: "five_hour", WindowMinutes: 300, UsedPercent: pctPtr(10), ResetsAt: "2026-12-30T15:00:00Z", Status: StatusAllowed},
			{Kind: "seven_day", WindowMinutes: 10080, UsedPercent: pctPtr(15), ResetsAt: "2027-01-06T00:00:00Z", Status: StatusAllowed},
			{Kind: "seven_day_opus", WindowMinutes: 10080, UsedPercent: pctPtr(45), ResetsAt: "2027-01-06T00:00:00Z", Status: StatusAllowed},
			{Kind: "seven_day_sonnet", WindowMinutes: 10080, UsedPercent: pctPtr(25), ResetsAt: "2027-01-06T00:00:00Z", Status: StatusAllowed},
			{Kind: "extra_usage", WindowMinutes: 43200, UsedPercent: pctPtr(5), Status: StatusAllowed},
		},
	}

	// Race StoreQuota(SourceRead at baseTime) concurrently with SaveQuota(SourceRun at baseTime+1s..+20s)
	// across multiple recorders so whether SourceRead lands before or between SourceRun updates,
	// once SourceRead is present at t0 and SourceRun updates at t1..t20 merge onto it, no metadata is wiped.
	if err := StoreQuota(ctx, store, seedRead); err != nil {
		t.Fatalf("seed StoreQuota: %v", err)
	}

	const updates = 20
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	// Re-apply StoreQuota(seedRead at t0) concurrently with 20 SourceRun stream updates at t1..t20:
	// out-of-order t0 SourceRead must NOT clobber newer t_k merged updates, and concurrent SourceRun
	// updates must NOT wipe Plan, Groups, seven_day_opus, seven_day_sonnet, or extra_usage.
	for r := range 2 {
		wg.Add(1)
		go func(offset int) {
			defer wg.Done()
			if err := StoreQuota(ctx, store, seedRead); err != nil {
				errs <- err
			}
		}(r)
	}
	for i := 1; i <= updates; i++ {
		wg.Add(1)
		go func(step int) {
			defer wg.Done()
			rec := NewRecorder(path, nil)
			defer func() { _ = rec.Close() }()
			obs := baseTime.Add(time.Duration(step) * time.Second).Format(time.RFC3339)
			var win Window
			if step%2 == 0 {
				win = Window{Kind: "five_hour", WindowMinutes: 300, UsedPercent: pctPtr(float64(10 + step)), ResetsAt: "2026-12-30T15:00:00Z", Status: StatusAllowed}
			} else {
				win = Window{Kind: "seven_day", WindowMinutes: 10080, UsedPercent: pctPtr(float64(15 + step)), ResetsAt: "2027-01-06T00:00:00Z", Status: StatusAllowed}
			}
			rec.SaveQuota(ctx, Quota{
				Backend:    BackendClaude,
				Status:     StatusAllowed,
				ObservedAt: obs,
				Source:     SourceRun,
				Windows:    []Window{win},
			})
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent StoreQuota error: %v", err)
	}

	quotas, err := LoadQuotas(ctx, store)
	if err != nil || len(quotas) != 1 {
		t.Fatalf("LoadQuotas = %+v, %v", quotas, err)
	}
	got := quotas[0]
	if got.Plan != "max" || len(got.Groups) != 1 || got.Groups[0].Name != "All Claude Models" {
		t.Fatalf("lost Plan/Groups after concurrent SourceRun merges: %+v", got)
	}
	byKind := map[string]Window{}
	for _, w := range got.Windows {
		byKind[w.Kind] = w
	}
	for _, kind := range []string{"five_hour", "seven_day", "seven_day_opus", "seven_day_sonnet", "extra_usage"} {
		if _, ok := byKind[kind]; !ok {
			t.Fatalf("missing window %q in merged quota: %+v", kind, got.Windows)
		}
	}
	if *byKind["seven_day_opus"].UsedPercent != 45 || *byKind["seven_day_sonnet"].UsedPercent != 25 || *byKind["extra_usage"].UsedPercent != 5 {
		t.Fatalf("retained model/extra windows altered: %+v", got.Windows)
	}
	// Step 20 (newest timestamp) updated five_hour to 30%.
	if *byKind["five_hour"].UsedPercent != 30 || got.ObservedAt != baseTime.Add(updates*time.Second).Format(time.RFC3339) {
		t.Fatalf("latest five_hour update missing: %+v", got)
	}
}
