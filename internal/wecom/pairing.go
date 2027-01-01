package wecom

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"time"
)

const (
	pairCommand  = "/pair"
	pairWindow   = 5 * time.Minute
	pairAttempts = 5
	// 32 symbols without 0/O and 1/I: a code is read off a phone and may be
	// typed by hand. Eight of them are 40 bits, guessed only through the
	// authenticated Console and only pairAttempts times per challenge.
	pairAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	pairCodeSize = 8
)

var errPairing = errors.New("WeCom pairing is unavailable")

type candidate struct {
	ID           string
	Bot          string
	User         string
	Organization string
	Generation   string
}

// A challenge is the whole of an unfinished pairing: the sender who asked for
// it, the connection it was asked on and the keyed digest of the code that was
// sent back to that sender. It lives only in Runtime (under Runtime.mu), so a
// restart, a disconnect or a revocation cannot resume it, and neither the code
// nor the candidate ever enters the state file, a log, history or the outbox.
type challenge struct {
	candidate candidate
	key       string
	verifier  string // Empty once the code has been used.
	request   string // The callback the passive reply answers.
	issued    time.Time
	expires   time.Time
	attempts  int
	validated bool
	notice    *outbound // The passive reply, until its single write attempt.
}

func randomToken() string {
	var token [16]byte
	rand.Read(token[:])
	return base64.RawURLEncoding.EncodeToString(token[:])
}

func fingerprint(key, value string) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(value))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func pairingCode() string {
	var raw [pairCodeSize]byte
	rand.Read(raw[:])
	code := make([]byte, pairCodeSize)
	for i, b := range raw {
		code[i] = pairAlphabet[int(b)%len(pairAlphabet)] // 256 is a multiple of 32: unbiased.
	}
	return string(code)
}

// The code as it is shown in the chat: two groups of four.
func displayCode(code string) string { return code[:pairCodeSize/2] + "-" + code[pairCodeSize/2:] }

// Accept the code however it was copied: spaces, a hyphen, lower case.
func normalizeCode(input string) string {
	var code strings.Builder
	for _, r := range strings.ToUpper(input) {
		if r == '-' || r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			continue
		}
		if r > 127 || code.Len() >= 64 {
			return ""
		}
		code.WriteRune(r)
	}
	return code.String()
}

// Only a standalone /pair in private text, with no quote, asks for a code.
// privateCallback has already refused group chats and malformed senders.
func pairRequest(c callback) bool {
	return c.Type == "text" && c.Text != nil && len(c.Quote) == 0 && strings.TrimSpace(c.Text.Content) == pairCommand
}

func pairingNotice(code string) string {
	return "Pairing code: " + displayCode(code) + "\n" +
		"Enter it within 5 minutes in the Mister Morph Console you are signed in to (Settings > Channels > WeCom). " +
		"It makes this WeCom account the owner of that assistant. Never share this code.\n" +
		"配对码见上。请在 5 分钟内，在你已登录的 Mister Morph 控制台（设置 > 频道 > 企业微信）中输入。" +
		"这会让此企业微信账号成为该助手的所有者。请勿将配对码告诉任何人。"
}

func newChallenge(now time.Time, generation string, c callback) (*challenge, string, error) {
	code, key := pairingCode(), randomToken()
	notice, err := passiveReply(c.RequestID, randomToken(), pairingNotice(code))
	if err != nil || generation == "" {
		return nil, "", errPairing
	}
	organization := ""
	if c.From.Organization != nil {
		organization = *c.From.Organization
	}
	return &challenge{
		candidate: candidate{ID: randomToken(), Bot: c.Bot, User: c.From.User, Organization: organization, Generation: generation},
		key:       key, verifier: fingerprint(key, code), request: c.RequestID,
		issued: now, expires: now.Add(pairWindow), notice: &notice,
	}, code, nil
}

// live reports whether the challenge still belongs to this connection.
func (p *challenge) live(now time.Time, generation string) bool {
	return p != nil && generation != "" && p.candidate.Generation == generation &&
		!now.Before(p.issued) && now.Before(p.expires)
}

// validate checks a code typed into the Console. It reports whether the
// challenge survives: a wrong code costs one of a bounded number of attempts,
// and a code is accepted once.
func (p *challenge) validate(now time.Time, generation, input string) (accepted, keep bool) {
	if !p.live(now, generation) {
		return false, false
	}
	// A code that was never written to the chat is known to nobody.
	if p.notice != nil {
		return false, true
	}
	code := normalizeCode(input)
	if code == "" {
		return false, true
	}
	p.attempts++
	if p.verifier != "" && !p.validated && hmac.Equal([]byte(p.verifier), []byte(fingerprint(p.key, code))) {
		p.validated, p.verifier = true, ""
		return true, true
	}
	return false, p.attempts < pairAttempts
}

// confirm binds consent to the exact candidate the Console showed.
func (p *challenge) confirm(now time.Time, expected candidate, generation string, pairingAllowed bool) (candidate, error) {
	if !pairingAllowed || !p.live(now, generation) || !p.validated || p.candidate != expected {
		return candidate{}, errPairing
	}
	return p.candidate, nil
}

// receivePair consumes a pairing request before the store, the model, history,
// jobs and delivery see it. It reports whether the message was consumed, which
// is always the case unless an owner is already bound. Called with r.mu held.
func (r *Runtime) receivePair(ctx context.Context, generation string, c callback, now time.Time) bool {
	bound, enabled := false, false
	err := r.store.view(ctx, func(state *installationState) error {
		bound, enabled = state.Binding != nil, state.Enabled
		return nil
	})
	if err == nil && bound {
		return false // The owner's own /pair is an ordinary unknown command.
	}
	if r.pairing != nil && !r.pairing.live(now, generation) {
		r.pairing = nil
	}
	// Whoever asked first keeps the pending code: neither another sender nor a
	// repeat can replace it or its candidate.
	if err != nil || !enabled || r.pairing != nil {
		return true
	}
	if c.Created != 0 {
		// A dated request must be fresh. Undated robots are still bound to
		// the live connection the callback arrived on.
		sent := time.Unix(c.Created, 0)
		if sent.After(now) || now.Sub(sent) > pairWindow {
			return true
		}
	}
	if p, _, err := newChallenge(now, generation, c); err == nil {
		r.pairing = p
	}
	return true
}

// writePairing sends the one fixed reply of a pending challenge: a passive
// stream frame correlated to the /pair callback. It needs no proactive send
// and is attempted once. Called with r.mu held.
func (r *Runtime) writePairing(ctx context.Context, generation string, write func(outbound) error) {
	p := r.pairing
	if !p.live(time.Now(), generation) || r.status != connected || r.blocked || !r.canPair() {
		r.pairing = nil
		return
	}
	if p.notice == nil {
		return
	}
	// Fence a binding or a disable that landed in another process at the wire write.
	err := r.store.access(ctx, func(state *installationState) error {
		if !state.Enabled || state.Binding != nil || time.Since(p.issued) >= ackBudget {
			return errScope
		}
		return nil
	}, func() error { return write(*p.notice) }, false)
	if err != nil {
		r.pairing = nil
		return
	}
	p.notice = nil
}

// rejectPairing drops a challenge whose reply WeCom refused: the sender never
// saw the code.
func (r *Runtime) rejectPairing(generation string, ack frame) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p := r.pairing; p != nil && p.candidate.Generation == generation && p.request == ack.Headers.RequestID &&
		ack.Code != nil && *ack.Code != 0 && !p.validated {
		r.pairing = nil
	}
}

// ValidatePairing checks the code the signed-in Console user copied from their
// own WeCom chat and returns who would become the owner. It grants nothing.
func (r *Runtime) ValidatePairing(ctx context.Context, code string) (Candidate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pairing == nil || r.blocked || r.status != connected || !r.canPair() || ctx.Err() != nil {
		return Candidate{}, errPairing
	}
	accepted, keep := r.pairing.validate(time.Now(), r.generation, code)
	if !keep {
		r.pairing = nil
	}
	if !accepted {
		return Candidate{}, errPairing
	}
	c := r.pairing.candidate
	return Candidate{ID: c.ID, Bot: c.Bot, User: c.User, Organization: c.Organization}, nil
}

// CancelPairing discards the pending challenge, for a Console user who does
// not recognize the candidate.
func (r *Runtime) CancelPairing() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pairing = nil
}

// Confirm binds consent to this exact candidate. It is the only path to an
// owner binding, and needs a challenge whose code the Console has validated.
func (r *Runtime) Confirm(ctx context.Context, expected Candidate) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pairing == nil || r.blocked || r.status != connected {
		return errPairing
	}
	now := time.Now()
	owner, err := r.pairing.confirm(now, candidate{
		ID: expected.ID, Bot: expected.Bot, User: expected.User,
		Organization: expected.Organization, Generation: r.generation,
	}, r.generation, r.canPair())
	if err != nil {
		return err
	}
	// Single use, even when the commit below fails.
	r.pairing = nil
	return r.store.bind(ctx, owner, now)
}
