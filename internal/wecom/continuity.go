package wecom

import (
	"context"
	"crypto/hmac"
	"os"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/fsstore"
)

// The old client reads the pairing with DisallowUnknownFields. Keep consent
// outside it. Seal it to the *committed* revision and exact owner under the
// same store lock. A crash, rollback to an older binary, or a stale/corrupt
// sidecar loses memory access rather than losing the pairing or reviving a grant.
type memorySeal struct {
	Token, MAC string
	Direct     *consoleConsent `json:",omitempty"`
}

// Signing the two decisions together keeps a memory-only seal from granting
// execution. A stripped, altered or pre-revocation seal never authorizes a task.
func (m memorySeal) signature(state *installationState) string {
	if m.Direct == nil {
		return state.consentMAC(m.Token) // unmodified legacy memory-only choice
	}
	return state.consentMAC(strings.Join([]string{"wecom:persistent-owner:v1", m.Token, m.Direct.Topic, m.Direct.Since.UTC().Format(time.RFC3339Nano)}, "\x00"))
}

func (s *installationState) consentMAC(token string) string {
	b := s.Binding
	return fingerprint(s.Key, strings.Join([]string{"wecom:consent:v1", s.Installation, s.Credential, s.Epoch, b.Handle, b.Bot, b.Organization, b.User, s.Revision, token}, "\x00"))
}
func (s *store) readMemoryConsent(state *installationState) {
	if !state.Enabled || state.Binding == nil || state.Revision == "" {
		return
	}
	var seal memorySeal
	found, err := fsstore.ReadJSONStrict(s.revisionPath+".memory", &seal)
	if err == nil && found && len(seal.Token) == 22 && hmac.Equal([]byte(seal.MAC), []byte(seal.signature(state))) {
		if d := seal.Direct; d != nil && (len(d.Topic) != 22 || !identifier(d.Topic) || d.Since.IsZero() || d.Since.Before(state.Binding.Activated)) {
			return
		}
		state.Binding.direct = seal.Direct
		state.Binding.memoryConsent = seal.Token
	}
}

// Remove before advancing the fence, under the same store lock. Even a
// failed state write or restoring both old pairing files cannot revive a
// revoked grant. Never remove a directory in place of the sidecar.
func (s *store) removeMemoryConsent() error {
	path := s.revisionPath + ".memory"
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil || info.IsDir() {
		return errState
	}
	return os.Remove(path)
}

func (s *store) writeMemoryConsent(state *installationState) error {
	token := state.Binding.memoryConsent
	seal := memorySeal{Token: token, Direct: state.Binding.direct}
	seal.MAC = seal.signature(state)
	return fsstore.WriteJSONAtomic(s.revisionPath+".memory", seal, fsstore.FileOptions{})
}

// A memory decision is separate from the pairing and from web consent. Only
// the authenticated Console sees the identity and the opaque comparison key.
type MemoryAccess struct {
	Bot          string `json:"bot"`
	Organization string `json:"organization"`
	User         string `json:"user"`
	Revision     string `json:"revision"`
	Enabled      bool   `json:"enabled"`
}

func (s *installationState) memoryAccess() *MemoryAccess {
	b := s.Binding
	if b == nil || !s.Enabled {
		return nil
	}
	rev := b.memoryConsent
	if rev == "" {
		rev = s.Revision
	}
	key := fingerprint(s.Key, strings.Join([]string{"wecom:memory:v1", s.Installation, s.Credential, s.Epoch, b.Handle, b.Bot, b.Organization, b.User, rev}, "\x00"))
	return &MemoryAccess{Bot: b.Bot, Organization: b.Organization, User: b.User, Revision: key, Enabled: b.memoryConsent != ""}
}

// SetMemory is not reachable through Control, chat text or agent tools. A
// revocation also retires an in-flight answer, including a pending wire write.
func (r *Runtime) SetMemory(ctx context.Context, revision string, enabled bool) error {
	if !r.HandsFree() || revision == "" || (enabled && (r.ownerAccess() == nil || !r.config.MemoryAvailable)) {
		return errScope
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.blocked || (enabled && (r.status != connected || len(r.active) != 0 || r.quickReply != nil || r.chat.current(r.generation, time.Now()))) {
		return errScope
	}
	err := r.store.update(ctx, func(s *installationState) error {
		a := s.memoryAccess()
		if a == nil || s.Binding.direct != nil || a.Enabled == enabled || !hmac.Equal([]byte(a.Revision), []byte(revision)) {
			return errScope
		}
		if enabled {
			s.Binding.memoryConsent = randomToken()
		} else {
			s.Binding.memoryConsent = ""
			if g := r.owner; g != nil && g.memory != "" {
				t := s.Tasks[g.id]
				if t.State == "running" || t.State == "reply_pending" {
					t.State = "stopped"
					s.Tasks[g.id] = t
				}
			}
		}
		return nil
	}, nil)
	if err != nil {
		return err
	}
	r.dialog = dialog{}
	if r.console != nil {
		r.chat = nil
	}
	r.console, r.consoleNonce = nil, ""
	if !enabled && r.owner != nil && r.owner.memory != "" {
		if stop := r.active[r.owner.id]; stop != nil {
			stop()
		}
		r.quickReply = nil
		r.interruptOwner()
	}
	return nil
}

// No durable transcript. Only complete, successfully written text exchanges
// live here. Each release excerpt belongs to the exact answer it accompanied.
type Exchange struct {
	Question, Answer, Changelog string
	FactsRevision               string `json:"-"`
	at                          time.Time
}
type Conversation struct {
	Enabled bool
	Recent  []Exchange
}
type dialog struct {
	scope               authorization
	generation, consent string
	pairs               []Exchange
}

func (d *dialog) recent(g *ownerGrant, now time.Time) []Exchange {
	if g.memory == "" || d.scope != g.scope || d.generation != g.generation || d.consent != g.memory {
		return nil
	}
	remaining := 24 << 10
	i := len(d.pairs)
	for i > 0 && len(d.pairs)-i < 8 {
		p := d.pairs[i-1]
		remaining -= len(p.Question) + len(p.Answer) + len(p.Changelog)
		age := now.UTC().Sub(p.at.UTC())
		if remaining < 0 || age < 0 || age >= 24*time.Hour {
			break
		}
		i--
	}
	return append([]Exchange(nil), d.pairs[i:]...)
}

// StartConversation consumes the same one-shot passive grant as ordinary
// chat. No prior turn is ever part of Request or forwarded to action routing.
func (r *Runtime) StartConversation(ctx context.Context, req Request) (Conversation, error) {
	var c Conversation
	if err := r.StartPrivateReply(ctx, req); err != nil {
		return c, err
	}
	err := r.checkOwnerRun(ctx, req, func() error {
		g := r.owner
		if g.memory != "" && g.privateReplyClaimed && g.chromeIssued.IsZero() {
			c.Enabled = true
			c.Recent = r.dialog.recent(g, time.Now())
			g.conversational = true
		}
		return nil
	})
	if err != nil {
		return Conversation{}, err
	}
	return c, nil
}

// Stage only the already guarded answer. A failed write never commits it.
func (r *Runtime) StageExchange(ctx context.Context, req Request, answer, notes, revision string) error {
	if !r.HandsFree() {
		return errScope
	}
	return r.checkOwnerRun(ctx, req, func() error {
		g := r.owner
		if !g.conversational || g.memory == "" || g.exchange != nil || answer == "" || len(notes) > 8192 || (notes != "" && (!g.releaseStarted || !r.WebShortcuts())) {
			return errScope
		}
		g.exchange = &Exchange{Question: req.Text, Answer: answer, Changelog: notes, FactsRevision: revision}
		return nil
	})
}

func (r *Runtime) commitExchange(p *privateReply) {
	g := r.owner
	if p.exchange == nil || g == nil || g.id != p.id || g.memory == "" {
		return
	}
	now := time.Now()
	p.exchange.at = now
	d := dialog{scope: g.scope, generation: g.generation, consent: g.memory, pairs: append(r.dialog.recent(g, now), *p.exchange)}
	d.pairs = d.recent(g, now)
	r.dialog = d
}

// CheckConversation rechecks consent after a local DB read or classification.
func (r *Runtime) CheckConversation(ctx context.Context, req Request) error {
	if !r.HandsFree() {
		return errScope
	}
	return r.checkOwnerRun(ctx, req, func() error {
		if !r.owner.conversational || r.owner.memory == "" {
			return errScope
		}
		return nil
	})
}
