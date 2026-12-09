package consolecmd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/coderusage"
)

type quotaTestEndpoint struct {
	pool, instance  string
	source, denied  bool
	readNote        string
	readPercent     float64
	only, skip, all atomic.Int32
	hold            <-chan struct{}
	entered         chan struct{}
}

func (f *quotaTestEndpoint) endpoint(t *testing.T, ref string) runtimeEndpoint {
	t.Helper()
	access := "test-bearer-for-" + ref
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+access {
			t.Error("request did not use this endpoint's authorization")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if f.denied {
			http.Error(w, "denied", http.StatusUnauthorized)
			return
		}
		p := coderusage.QuotaPayload{Available: map[string]bool{"grok": true, "codex": true}}
		if f.pool != "" {
			p.GrokShare = &coderusage.GrokQuotaShare{Pool: f.pool, InstanceID: f.instance, Source: f.source}
		}
		if r.Method == http.MethodPost {
			p.GrokMode = r.URL.Query().Get("grok")
			switch p.GrokMode {
			case coderusage.GrokOnly:
				if f.only.Add(1) == 1 && f.entered != nil {
					close(f.entered)
				}
				if f.hold != nil {
					select {
					case <-f.hold:
					case <-r.Context().Done():
						return
					}
				}
			case coderusage.GrokSkip:
				f.skip.Add(1)
			default:
				f.all.Add(1)
			}
		}
		if p.GrokMode != coderusage.GrokOnly {
			p.Quotas = []coderusage.Quota{{Backend: "codex", Plan: ref}}
		}
		if p.GrokMode != coderusage.GrokSkip && r.Method == http.MethodPost {
			if f.readNote != "" {
				p.Notes = map[string]string{"grok": f.readNote}
			} else {
				p.Quotas = append(p.Quotas, coderusage.Quota{Backend: "grok", Plan: "same-plan", Source: coderusage.SourceRead,
					ObservedAt: time.Now().UTC().Format(time.RFC3339), Windows: []coderusage.Window{{Kind: "weekly", UsedPercent: &f.readPercent}}})
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(p)
	}))
	t.Cleanup(srv.Close)
	return runtimeEndpoint{Ref: ref, Name: "same display name", Client: newDaemonTaskClient(srv.URL, access)}
}

func quotaTestConsole(endpoints ...runtimeEndpoint) *server {
	s := &server{endpoints: endpoints, endpointByRef: make(map[string]runtimeEndpoint)}
	for _, ep := range endpoints {
		s.endpointByRef[ep.Ref] = ep
	}
	return s
}

func quotaTestRequest(ctx context.Context, ref string) *http.Request {
	return httptest.NewRequestWithContext(ctx, http.MethodPost,
		"/api/proxy?endpoint="+url.QueryEscape(ref)+"&uri="+url.QueryEscape(coderusage.QuotaRefreshPath+"?"+grokShareQuery), nil)
}

func assertQuotaReply(t *testing.T, rec *httptest.ResponseRecorder, ref string, shared bool, percent float64) {
	t.Helper()
	var p coderusage.QuotaPayload
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &p) != nil {
		t.Fatalf("bad quota response: %d %s", rec.Code, rec.Body)
	}
	if p.SharedGrok != shared || len(p.Quotas) != 2 || p.Quotas[0].Backend != "codex" || p.Quotas[0].Plan != ref ||
		p.Quotas[1].Backend != "grok" || len(p.Quotas[1].Windows) == 0 || p.Quotas[1].Windows[0].UsedPercent == nil ||
		*p.Quotas[1].Windows[0].UsedPercent != percent || p.Notes["grok"] != "" || p.Errors["grok"] != "" {
		t.Fatalf("wrong quotas: %s", rec.Body)
	}
}

func TestGrokQuotaShareUsesOneSourceAndKeepsOtherCodersLocal(t *testing.T) {
	a := &quotaTestEndpoint{pool: "pool", instance: "installation-a", source: true, readPercent: 28}
	b := &quotaTestEndpoint{pool: "pool", instance: "installation-b", readPercent: 43}
	s := quotaTestConsole(a.endpoint(t, "a"), b.endpoint(t, "b"))
	for _, ref := range []string{"b", "a"} {
		rec := httptest.NewRecorder()
		s.handleProxy(rec, quotaTestRequest(t.Context(), ref))
		assertQuotaReply(t, rec, ref, true, a.readPercent)
	}
	if a.only.Load() != 1 || a.skip.Load() != 1 || a.all.Load() != 0 || b.only.Load() != 0 || b.skip.Load() != 1 || b.all.Load() != 0 {
		t.Fatal("switching from the member to the source should reuse the fresh read, with other coders refreshed only on the selected runtime")
	}
	// An expired reading isn't returned and doesn't prevent a new source read.
	s.grokQuotaMu.Lock()
	cached := s.recentGrokQuotas["a"]
	cached.until = time.Now().Add(-time.Second)
	s.recentGrokQuotas["a"] = cached
	s.grokQuotaMu.Unlock()
	rec := httptest.NewRecorder()
	s.handleProxy(rec, quotaTestRequest(t.Context(), "b"))
	assertQuotaReply(t, rec, "b", true, a.readPercent)
	if a.only.Load() != 2 || b.only.Load() != 0 {
		t.Fatal("an expired read should trigger exactly one new source read")
	}
}

func TestGrokQuotaSharingFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name, aPool, bPool, aInstance string
		aSource, bSource, denied      bool
		sourceNote                    string
	}{
		{name: "no attestation", aPool: "pool", aSource: true},
		{name: "different pools", aPool: "pool", bPool: "other", aSource: true},
		{name: "no designated source", aPool: "pool", bPool: "pool"},
		{name: "ambiguous sources", aPool: "pool", bPool: "pool", aSource: true, bSource: true},
		{name: "duplicate instance", aPool: "pool", bPool: "pool", aSource: true, aInstance: "installation-b"},
		{name: "unauthorized source", aPool: "pool", bPool: "pool", aSource: true, denied: true},
		{name: "source has no personal quota", aPool: "pool", bPool: "pool", aSource: true, sourceNote: "source-only team note"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := tc.aInstance
			if id == "" {
				id = "installation-a"
			}
			a := &quotaTestEndpoint{pool: tc.aPool, instance: id, source: tc.aSource, denied: tc.denied, readNote: tc.sourceNote, readPercent: 40}
			b := &quotaTestEndpoint{pool: tc.bPool, instance: "installation-b", source: tc.bSource, readPercent: 40}
			s := quotaTestConsole(a.endpoint(t, "a"), b.endpoint(t, "b"))
			rec := httptest.NewRecorder()
			s.handleProxy(rec, quotaTestRequest(t.Context(), "b"))
			assertQuotaReply(t, rec, "b", false, b.readPercent)
			if tc.sourceNote != "" {
				if a.only.Load() != 1 || b.only.Load() != 1 || b.skip.Load() != 1 || b.all.Load() != 0 || strings.Contains(rec.Body.String(), tc.sourceNote) {
					t.Fatalf("fallback must read the selected Grok once and not disclose source details: %s", rec.Body)
				}
			} else if a.only.Load() != 0 || a.skip.Load() != 0 || a.all.Load() != 0 || b.only.Load() != 0 || b.skip.Load() != 0 || b.all.Load() != 1 {
				t.Fatal("unverified refresh must only make the ordinary separate read on B")
			}
		})
	}
}

func TestGrokQuotaShareCoalescesOverlappingRefreshes(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	a := &quotaTestEndpoint{pool: "pool", instance: "installation-a", source: true, readPercent: 28, hold: release, entered: entered}
	b := &quotaTestEndpoint{pool: "pool", instance: "installation-b", readPercent: 43}
	s := quotaTestConsole(a.endpoint(t, "a"), b.endpoint(t, "b"))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result := make(chan *httptest.ResponseRecorder, 2)
	refresh := func(ref string) {
		rec := httptest.NewRecorder()
		s.handleProxy(rec, quotaTestRequest(ctx, ref))
		result <- rec
	}
	go refresh("b")
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("Grok source was not called")
	}
	go refresh("a")
	// The second caller has registered its wait on the shared read before doing its skip request.
	for a.skip.Load() == 0 && ctx.Err() == nil {
		time.Sleep(time.Millisecond)
	}
	close(release)
	for range 2 {
		select {
		case rec := <-result:
			if s := rec.Body.String(); !strings.Contains(s, `"shared_grok":true`) || !strings.Contains(s, `"used_percent":28`) {
				t.Fatalf("no shared result: %d %s", rec.Code, s)
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for shared quota")
		}
	}
	if got := a.only.Load(); got != 1 || b.only.Load() != 0 || b.skip.Load() != 1 {
		t.Fatalf("%d source reads, want 1", got)
	}
}

func TestGrokQuotaShareRequiresConsoleAuthAndKnownEndpoint(t *testing.T) {
	a := &quotaTestEndpoint{pool: "pool", instance: "installation-a", source: true}
	b := &quotaTestEndpoint{pool: "pool", instance: "installation-b"}
	s := quotaTestConsole(a.endpoint(t, "a"), b.endpoint(t, "b"))
	s.cfg.password = "test-console-password"
	s.sessions = newSessionStore("")
	access, _, err := s.sessions.Create(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		ref, bearer string
		status      int
	}{{"a", "", 401}, {"not-configured", access, 400}} {
		rec := httptest.NewRecorder()
		req := quotaTestRequest(t.Context(), tc.ref)
		req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", tc.bearer))
		s.withAuth(s.handleProxy)(rec, req)
		if rec.Code != tc.status {
			t.Fatalf("got %d, want %d", rec.Code, tc.status)
		}
	}
	if a.only.Load()+a.all.Load()+a.skip.Load()+b.only.Load()+b.all.Load()+b.skip.Load() != 0 {
		t.Fatal("a denied client should not trigger backend refresh")
	}
}

func TestGrokQuotaPreviewDoesNotWaitForFreshRead(t *testing.T) {
	a := &quotaTestEndpoint{pool: "pool", instance: "instance-a", source: true, readPercent: 28}
	b := &quotaTestEndpoint{pool: "pool", instance: "instance-b", readPercent: 43}
	s := quotaTestConsole(a.endpoint(t, "a"), b.endpoint(t, "b"))
	preview := func(ref string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.handleProxy(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet,
			"/api/proxy?endpoint="+url.QueryEscape(ref)+"&uri="+url.QueryEscape(coderusage.QuotaPath), nil))
		return rec
	}
	assertEmpty := func(rec *httptest.ResponseRecorder) {
		t.Helper()
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"backend":"grok"`) || strings.Contains(rec.Body.String(), `"grok_preview"`) {
			t.Fatalf("unexpected preview: %d %s", rec.Code, rec.Body)
		}
	}
	assertEmpty(preview("b"))
	if a.only.Load() != 0 {
		t.Fatal("a cold preview must not trigger a CLI read")
	}
	s.handleProxy(httptest.NewRecorder(), quotaTestRequest(t.Context(), "a"))

	// Beyond the live reuse period but within the preview TTL, GET still displays the last
	// reading, and a POST really does obtain a new one rather than reuse the preview.
	s.grokQuotaMu.Lock()
	cached := s.recentGrokQuotas["a"]
	cached.reuseUntil = time.Now().Add(-time.Second)
	s.recentGrokQuotas["a"] = cached
	s.grokQuotaMu.Unlock()
	for _, ref := range []string{"a", "b"} {
		rec := preview(ref)
		assertQuotaReply(t, rec, ref, true, a.readPercent)
		if !strings.Contains(rec.Body.String(), `"grok_preview":true`) || !strings.Contains(rec.Body.String(), `"observed_at":`) {
			t.Fatalf("preview must be labeled and dated: %s", rec.Body)
		}
	}
	if a.only.Load() != 1 || b.only.Load() != 0 {
		t.Fatal("preview must not start a CLI read")
	}
	rec := httptest.NewRecorder()
	s.handleProxy(rec, quotaTestRequest(t.Context(), "b"))
	assertQuotaReply(t, rec, "b", true, a.readPercent)
	if a.only.Load() != 2 || strings.Contains(rec.Body.String(), `"grok_preview"`) {
		t.Fatalf("refresh should return a new reading, not a preview: %s", rec.Body)
	}
	// The previous key is unusable after a change to the Console endpoints.
	s.endpointStateMu.Lock()
	s.endpointGeneration++
	s.endpointStateMu.Unlock()
	assertEmpty(preview("b"))
}

func TestGrokQuotaOnlyRefreshDoesNotRunOtherCoders(t *testing.T) {
	a := &quotaTestEndpoint{pool: "pool", instance: "instance-a", source: true, readPercent: 28}
	b := &quotaTestEndpoint{pool: "pool", instance: "instance-b", readPercent: 43}
	s := quotaTestConsole(a.endpoint(t, "a"), b.endpoint(t, "b"))
	for _, ref := range []string{"a", "b"} {
		uri := "/api/proxy?endpoint=" + url.QueryEscape(ref) + "&uri=" + url.QueryEscape(coderusage.QuotaRefreshPath+"?"+grokShareOnlyQuery)
		rec := httptest.NewRecorder()
		s.handleProxy(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, uri, nil))
		var p coderusage.QuotaPayload
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &p) != nil || p.GrokMode != coderusage.GrokOnly || !p.SharedGrok || p.GrokPreview || len(p.Quotas) != 1 || p.Quotas[0].Backend != coderusage.BackendGrok {
			t.Fatalf("wrong Grok-only reply: %d %s", rec.Code, rec.Body)
		}
	}
	if a.only.Load() != 1 || a.skip.Load() != 0 || a.all.Load() != 0 || b.only.Load() != 0 || b.skip.Load() != 0 || b.all.Load() != 0 {
		t.Fatal("a split Grok refresh must read only the shared source, once")
	}
}
