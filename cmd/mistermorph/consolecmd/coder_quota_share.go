package consolecmd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/internal/coderusage"
	"golang.org/x/sync/singleflight"
)

const (
	grokShareQuery     = "share=grok"
	grokShareOnlyQuery = "share=grok&grok=only"
	// Agent switches reopen the card. Reuse a just-completed read on those switches, not
	// across a long-lived session. Every caller still rechecks both runtime attestations.
	grokShareReuse = 15 * time.Second
	// A preview is explicitly labeled with its observation time. Don't retain it
	// indefinitely, and never carry a usage percentage across a known reset.
	grokSharePreviewMaxAge = 30 * time.Minute
)

type recentGrokQuota struct {
	key        string
	reuseUntil time.Time
	until      time.Time // preview expires here; preview is never reused as a live read
	reply      quotaReply
}

// quotaReply retains the ordinary proxy response for unshared callers and upstream errors.
type quotaReply struct {
	status  int
	raw     []byte
	err     error
	payload coderusage.QuotaPayload
}

func fetchCoderQuota(ctx context.Context, ep runtimeEndpoint, method, path string) quotaReply {
	status, raw, err := ep.Client.Proxy(ctx, method, path, nil, "")
	reply := quotaReply{status: status, raw: raw, err: err}
	if err == nil && status == http.StatusOK && json.Unmarshal(raw, &reply.payload) != nil {
		reply.payload = coderusage.QuotaPayload{}
	}
	return reply
}

func (q quotaReply) member() (coderusage.GrokQuotaShare, bool) {
	if share := q.payload.GrokShare; share != nil && share.Valid() && q.payload.Available[coderusage.BackendGrok] {
		return *share, true
	}
	return coderusage.GrokQuotaShare{}, false
}

// grokQuotaSource requires matching attestations from two distinct installations, exactly one
// marked as the source. Looking them up with each endpoint's normal runtime authorization also
// ensures an inaccessible endpoint cannot become a source or member. No names, plans or limits
// are compared. Membership probes are deliberately not cached across refreshes.
func grokQuotaSource(ctx context.Context, endpoints []runtimeEndpoint, selected runtimeEndpoint, member coderusage.GrokQuotaShare) (runtimeEndpoint, coderusage.GrokQuotaShare) {
	probes := make([]coderusage.GrokQuotaShare, len(endpoints))
	var wg sync.WaitGroup
	for i, ep := range endpoints {
		if ep.Ref == selected.Ref || ep.Client == nil {
			continue
		}
		wg.Go(func() {
			other, ok := fetchCoderQuota(ctx, ep, http.MethodGet, coderusage.QuotaPath).member()
			if ok && other.Pool == member.Pool {
				probes[i] = other
			}
		})
	}
	wg.Wait()

	var source runtimeEndpoint
	var sourceMember coderusage.GrokQuotaShare
	if member.Source {
		source, sourceMember = selected, member
	}
	seen := map[string]bool{member.InstanceID: true}
	for i, other := range probes {
		if !other.Valid() {
			continue
		}
		if seen[other.InstanceID] || (other.Source && source.Ref != "") {
			return runtimeEndpoint{}, coderusage.GrokQuotaShare{}
		}
		seen[other.InstanceID] = true
		if other.Source {
			source, sourceMember = endpoints[i], other
		}
	}
	if len(seen) < 2 {
		return runtimeEndpoint{}, coderusage.GrokQuotaShare{}
	}
	return source, sourceMember
}

// savedSharedGrok augments the ordinary saved-quota response without starting a CLI.
// Nothing from the cache can cross endpoints without rechecking their live attestations.
func (s *server) savedSharedGrok(ctx context.Context, selected runtimeEndpoint) (int, []byte, error) {
	saved := fetchCoderQuota(ctx, selected, http.MethodGet, coderusage.QuotaPath)
	member, ok := saved.member()
	if !ok {
		return saved.status, saved.raw, saved.err
	}
	saved.payload.SplitGrokRefresh = true
	if s.hasGrokPreview() {
		probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		source, sourceMember, generation := s.resolveGrokQuotaSource(probeCtx, selected, member)
		if source.Ref != "" {
			s.endpointStateMu.RLock()
			var cached recentGrokQuota
			if generation == s.endpointGeneration {
				cached = s.cachedGrokReading(source, sourceMember, generation)
			}
			s.endpointStateMu.RUnlock()
			if reading, ok := cached.reply.freshGrok(); ok && reading.ObservedAt != "" {
				setGrok(&saved.payload, reading, "", "")
				saved.payload.SharedGrok = true
				saved.payload.GrokPreview = true
			}
		}
	}
	raw, err := json.Marshal(saved.payload)
	return saved.status, raw, err
}

func (s *server) resolveGrokQuotaSource(ctx context.Context, selected runtimeEndpoint, member coderusage.GrokQuotaShare) (runtimeEndpoint, coderusage.GrokQuotaShare, uint64) {
	s.endpointStateMu.RLock()
	endpoints := append([]runtimeEndpoint(nil), s.endpoints...)
	generation := s.endpointGeneration
	stillSelected := s.endpointByRef[selected.Ref].Client == selected.Client
	s.endpointStateMu.RUnlock()
	if !stillSelected {
		return runtimeEndpoint{}, coderusage.GrokQuotaShare{}, generation
	}
	source, sourceMember := grokQuotaSource(ctx, endpoints, selected, member)
	return source, sourceMember, generation
}

// refreshSharedGrok is reached only through the authenticated Console proxy. Other coders use
// the selected runtime as before. We don't send a credential, quota, or source failure to a
// different runtime. The serialized result goes only to the user of this Console.
func (s *server) refreshSharedGrok(ctx context.Context, selected runtimeEndpoint, only bool) (int, []byte, error) {
	local := func() quotaReply {
		path := coderusage.QuotaRefreshPath
		if only {
			path += "?grok=" + coderusage.GrokOnly
		}
		return fetchCoderQuota(ctx, selected, http.MethodPost, path)
	}
	probeCtx, cancelProbe := context.WithTimeout(ctx, 2*time.Second)
	member, ok := fetchCoderQuota(probeCtx, selected, http.MethodGet, coderusage.QuotaPath).member()
	var source runtimeEndpoint
	var sourceMember coderusage.GrokQuotaShare
	var generation uint64
	if ok {
		source, sourceMember, generation = s.resolveGrokQuotaSource(probeCtx, selected, member)
	}
	cancelProbe()
	s.endpointStateMu.RLock()
	stillSelected := s.endpointByRef[selected.Ref].Client == selected.Client
	s.endpointStateMu.RUnlock()
	if !stillSelected {
		return 0, nil, fmt.Errorf("runtime endpoint changed; try the refresh again")
	}
	if source.Ref == "" {
		reply := local()
		return reply.status, reply.raw, reply.err
	}

	result := s.sharedGrokReading(ctx, source, sourceMember, generation)
	var selectedReply quotaReply
	if only {
		// The saved response just verified selected membership and availability; no other
		// coder needs to respond before the Grok card can update.
		selectedReply = quotaReply{status: http.StatusOK, payload: coderusage.QuotaPayload{
			Available: map[string]bool{coderusage.BackendGrok: true}, GrokShare: &member,
		}}
	} else {
		selectedReply = fetchCoderQuota(ctx, selected, http.MethodPost, coderusage.QuotaRefreshPath+"?grok="+coderusage.GrokSkip)
		if selectedReply.payload.GrokMode != coderusage.GrokSkip {
			// Older runtimes ignore the filter and refresh everything; errors keep their status.
			return selectedReply.status, selectedReply.raw, selectedReply.err
		}
	}
	var shared quotaReply
	select {
	case res := <-result:
		shared = res.Val.(quotaReply)
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	}

	resultMember, memberOK := selectedReply.member()
	if only && selected.Ref != source.Ref && shared.err == nil {
		// Like the combined response, confirm the selected runtime didn't change
		// its attestation while the source was reading.
		verifyCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		verified := fetchCoderQuota(verifyCtx, selected, http.MethodGet, coderusage.QuotaPath)
		cancel()
		resultMember, memberOK = verified.member()
	}
	resultSource, sourceOK := shared.member()
	reading, hasReading := shared.freshGrok()
	s.endpointStateMu.RLock()
	sameEndpoints := generation == s.endpointGeneration
	s.endpointStateMu.RUnlock()
	if !sameEndpoints {
		return 0, nil, fmt.Errorf("runtime endpoints changed; try the refresh again")
	}

	p := &selectedReply.payload
	p.SharedGrok = memberOK && resultMember == member && sourceOK && resultSource == sourceMember && hasReading
	if p.SharedGrok {
		setGrok(p, reading, "", "")
	} else {
		fallback := shared
		if source.Ref != selected.Ref || !memberOK || resultMember != member || (sourceOK && resultSource != sourceMember) {
			// Do not pass the source's errors or notes across endpoints. Read this runtime's own
			// Grok quota instead, without refreshing its other coders a second time.
			fallback = fetchCoderQuota(ctx, selected, http.MethodPost, coderusage.QuotaRefreshPath+"?grok="+coderusage.GrokOnly)
		}
		r, _ := fallback.freshGrok()
		note, errText := fallback.payload.Notes[coderusage.BackendGrok], fallback.payload.Errors[coderusage.BackendGrok]
		if fallback.err != nil || fallback.status != http.StatusOK || fallback.payload.GrokMode != coderusage.GrokOnly {
			errText = "Grok Build quota refresh failed; try again."
		}
		setGrok(p, r, note, errText)
	}
	p.GrokMode = ""
	if only {
		p.GrokMode = coderusage.GrokOnly
		p.GeneratedAt = time.Now().UTC().Format(time.RFC3339)
		if p.Quotas == nil {
			p.Quotas = []coderusage.Quota{}
		}
	}
	raw, err := json.Marshal(p)
	return selectedReply.status, raw, err
}

func grokReadingKey(source runtimeEndpoint, member coderusage.GrokQuotaShare, generation uint64) string {
	return fmt.Sprintf("%d/%s/%s/%s", generation, source.Ref, member.InstanceID, member.Pool)
}

// Called under grokQuotaMu.
func (s *server) pruneGrokPreviews(now time.Time) {
	for ref, cached := range s.recentGrokQuotas {
		if !now.Before(cached.until) {
			delete(s.recentGrokQuotas, ref)
		}
	}
}

func (s *server) hasGrokPreview() bool {
	s.grokQuotaMu.Lock()
	defer s.grokQuotaMu.Unlock()
	s.pruneGrokPreviews(time.Now())
	return len(s.recentGrokQuotas) > 0
}

func (s *server) cachedGrokReading(source runtimeEndpoint, member coderusage.GrokQuotaShare, generation uint64) recentGrokQuota {
	s.grokQuotaMu.Lock()
	defer s.grokQuotaMu.Unlock()
	s.pruneGrokPreviews(time.Now())
	cached := s.recentGrokQuotas[source.Ref]
	if cached.key != grokReadingKey(source, member, generation) {
		return recentGrokQuota{}
	}
	return cached
}

// Only successful, authenticated readings for this exact source can be briefly reused. A
// waiter closing its page does not cancel the bounded read another waiter may be using.
func (s *server) sharedGrokReading(ctx context.Context, source runtimeEndpoint, member coderusage.GrokQuotaShare, generation uint64) <-chan singleflight.Result {
	key := grokReadingKey(source, member, generation)
	return s.grokQuotaFlights.DoChan(key, func() (any, error) {
		cached := s.cachedGrokReading(source, member, generation)
		if time.Now().Before(cached.reuseUntil) {
			return cached.reply, nil
		}
		readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), coderusage.GrokReadTimeout+time.Second)
		defer cancel()
		reply := fetchCoderQuota(readCtx, source, http.MethodPost, coderusage.QuotaRefreshPath+"?grok="+coderusage.GrokOnly)
		// Don't let a read that started before endpoint reconfiguration replace a current cache.
		s.endpointStateMu.RLock()
		defer s.endpointStateMu.RUnlock()
		if generation != s.endpointGeneration {
			return reply, nil
		}
		s.grokQuotaMu.Lock()
		defer s.grokQuotaMu.Unlock()
		if s.recentGrokQuotas[source.Ref].key == key {
			// If a fresh read failed (e.g. the CLI signed out), stop previewing the old number.
			delete(s.recentGrokQuotas, source.Ref)
		}
		reading, fresh := reply.freshGrok()
		if attested, ok := reply.member(); ok && attested == member && fresh {
			now := time.Now()
			until := now.Add(grokSharePreviewMaxAge)
			for _, window := range reading.Windows {
				if reset, err := time.Parse(time.RFC3339, window.ResetsAt); err == nil && reset.Before(until) {
					until = reset
				}
			}
			if now.Before(until) {
				if s.recentGrokQuotas == nil {
					s.recentGrokQuotas = make(map[string]recentGrokQuota)
				}
				reuseUntil := now.Add(grokShareReuse)
				if until.Before(reuseUntil) {
					reuseUntil = until
				}
				s.recentGrokQuotas[source.Ref] = recentGrokQuota{
					key: key, reuseUntil: reuseUntil, until: until, reply: reply,
				}
			}
		}
		return reply, nil
	})
}

func (q quotaReply) freshGrok() (*coderusage.Quota, bool) {
	if q.payload.GrokMode != coderusage.GrokOnly || !q.payload.Available[coderusage.BackendGrok] ||
		q.payload.Errors[coderusage.BackendGrok] != "" || q.payload.Notes[coderusage.BackendGrok] != "" {
		return nil, false
	}
	for _, reading := range q.payload.Quotas {
		if reading.Backend == coderusage.BackendGrok && reading.Source == coderusage.SourceRead && len(reading.Windows) > 0 {
			return &reading, true
		}
	}
	return nil, false
}

func setGrok(p *coderusage.QuotaPayload, reading *coderusage.Quota, note, errText string) {
	// A filtered reply must not carry a local or stale Grok row alongside this result.
	p.Quotas = slices.DeleteFunc(p.Quotas, func(q coderusage.Quota) bool { return q.Backend == coderusage.BackendGrok })
	delete(p.Notes, coderusage.BackendGrok)
	delete(p.Errors, coderusage.BackendGrok)
	if reading != nil {
		p.Quotas = append(p.Quotas, *reading)
	}
	if note != "" {
		if p.Notes == nil {
			p.Notes = make(map[string]string)
		}
		p.Notes[coderusage.BackendGrok] = note
	}
	if errText != "" {
		if p.Errors == nil {
			p.Errors = make(map[string]string)
		}
		p.Errors[coderusage.BackendGrok] = errText
	}
}
