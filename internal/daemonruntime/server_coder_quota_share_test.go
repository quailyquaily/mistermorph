package daemonruntime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/coderusage"
	"github.com/quailyquaily/mistermorph/internal/shellenv"
	"github.com/spf13/viper"
)

func TestGrokQuotaShareRuntimeFiltersAndOptIn(t *testing.T) {
	paths := testRuntimePaths(t.TempDir())
	store := openTestUsageStore(t, paths.UsageDBPath)
	makeGrok := func(percent float64) coderusage.Quota {
		return coderusage.Quota{Backend: "grok", Source: coderusage.SourceRead, Windows: []coderusage.Window{{Kind: "weekly", UsedPercent: &percent}}}
	}
	if err := coderusage.StoreQuota(t.Context(), store, makeGrok(90)); err != nil {
		t.Fatal(err)
	}
	origFind, origRead := findCoderCommand, readCoderQuota
	t.Cleanup(func() { findCoderCommand, readCoderQuota = origFind, origRead })
	findCoderCommand = func(backend string, _ shellenv.CoderEnv) (string, []string, error) {
		if backend == "codex" || backend == "grok" {
			return backend, nil, nil
		}
		return "", nil, errors.New("not installed")
	}
	var grokReads, codexReads int
	readCoderQuota = func(_ context.Context, backend string, _ shellenv.CoderEnv) (coderusage.Quota, error) {
		if backend == "codex" {
			codexReads++
			return coderusage.Quota{Backend: backend}, nil
		}
		grokReads++
		if grokReads > 1 {
			return coderusage.Quota{}, coderusage.ErrGrokTeamManaged
		}
		return makeGrok(21), nil
	}
	call := func(mux http.Handler, method, path, auth string) (int, coderusage.QuotaPayload) {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", auth)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		var p coderusage.QuotaPayload
		if rec.Code == http.StatusOK && json.Unmarshal(rec.Body.Bytes(), &p) != nil {
			t.Fatalf("invalid quota payload: %s", rec.Body)
		}
		return rec.Code, p
	}
	makeMux := func(pool string) *http.ServeMux {
		mux := http.NewServeMux()
		settings := viper.New()
		settings.Set("tools.coder.grok_quota_share.pool", pool)
		settings.Set("tools.coder.grok_quota_share.source", true)
		RegisterRoutes(mux, RoutesOptions{Mode: "serve", AuthToken: "test-token", RuntimePaths: paths, AgentSettingsReader: settings})
		return mux
	}
	for _, pool := range []string{"", "no spaces"} {
		if _, p := call(makeMux(pool), http.MethodGet, coderusage.QuotaPath, "Bearer test-token"); p.GrokShare != nil {
			t.Fatalf("invalid opt-in accepted: %q", pool)
		}
	}
	mux := makeMux("verified-pool")
	if code, _ := call(mux, http.MethodGet, coderusage.QuotaPath, ""); code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET got %d", code)
	}
	if code, p := call(mux, http.MethodGet, coderusage.QuotaPath, "Bearer test-token"); code != http.StatusOK ||
		p.GrokShare == nil || p.GrokShare.Pool != "verified-pool" || p.GrokShare.InstanceID == "" || !p.GrokShare.Source ||
		len(p.Quotas) != 0 || grokReads != 0 || codexReads != 0 {
		t.Fatalf("GET must provide metadata but not a saved Grok reading: %d %+v", code, p)
	}
	if code, _ := call(mux, http.MethodPost, coderusage.QuotaRefreshPath+"?grok=invalid", "Bearer test-token"); code != http.StatusBadRequest {
		t.Fatalf("invalid filter got %d", code)
	}
	if code, p := call(mux, http.MethodPost, coderusage.QuotaRefreshPath+"?grok=skip", "Bearer test-token"); code != http.StatusOK ||
		p.GrokMode != "skip" || len(p.Quotas) != 1 || p.Quotas[0].Backend != "codex" || grokReads != 0 || codexReads != 1 {
		t.Fatalf("skip Grok: %d %+v", code, p)
	}
	if code, p := call(mux, http.MethodPost, coderusage.QuotaRefreshPath+"?grok=only", "Bearer test-token"); code != http.StatusOK ||
		p.GrokMode != "only" || len(p.Quotas) != 1 || p.Quotas[0].Backend != "grok" || *p.Quotas[0].Windows[0].UsedPercent != 21 || grokReads != 1 || codexReads != 1 {
		t.Fatalf("only Grok: %d %+v", code, p)
	}
	if code, p := call(mux, http.MethodPost, coderusage.QuotaRefreshPath+"?grok=only", "Bearer test-token"); code != http.StatusOK ||
		len(p.Quotas) != 0 || p.Notes["grok"] == "" || grokReads != 2 || codexReads != 1 {
		t.Fatalf("failed fresh read leaked database quota: %d %+v", code, p)
	}
	quotas, err := coderusage.LoadQuotas(t.Context(), store)
	if err != nil || len(quotas) != 2 || quotas[1].Backend != "grok" || *quotas[1].Windows[0].UsedPercent != 90 {
		t.Fatalf("Grok sharing routes changed the saved quota: %v %+v", err, quotas)
	}
}
