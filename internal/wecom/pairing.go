package wecom

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"time"
)

var errPairing = errors.New("WeCom pairing is unavailable")

type candidate struct {
	ID           string
	Bot          string
	User         string
	Organization string
	Generation   string
}

type challenge struct {
	id          string
	key         string
	verifier    string
	expires     time.Time
	lastAttempt time.Time
	seen        map[string]bool
	candidate   *candidate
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

// Pairing state belongs to the serialized installation owner. It is intentionally
// ephemeral so a restart cannot resume an unfinished confirmation.
func newChallenge(now time.Time) (*challenge, string) {
	code := randomToken()
	key := randomToken()
	return &challenge{
		id: randomToken(), key: key, verifier: fingerprint(key, code),
		expires: now.Add(5 * time.Minute), seen: make(map[string]bool),
	}, code
}

func (p *challenge) observe(now time.Time, generation string, c callback) {
	if p.candidate != nil || !now.Before(p.expires) || len(p.seen) >= 5 ||
		generation == "" || c.Type != "text" || c.Text == nil || len(c.Quote) != 0 {
		return
	}
	code, ok := strings.CutPrefix(c.Text.Content, "/pair ")
	if !ok || !identifier(code) {
		return
	}
	id := fingerprint(p.key, c.Bot+"\x00"+c.MessageID)
	if p.seen[id] || now.Sub(p.lastAttempt) < time.Second {
		return
	}
	p.lastAttempt = now
	p.seen[id] = true
	if hmac.Equal([]byte(p.verifier), []byte(fingerprint(p.key, code))) {
		organization := ""
		if c.From.Organization != nil {
			organization = *c.From.Organization
		}
		p.candidate = &candidate{Organization: organization, ID: p.id, Bot: c.Bot, User: c.From.User, Generation: generation}
		p.verifier = ""
	}
}

func (p *challenge) confirm(now time.Time, expected candidate, generation string, pairingAllowed bool) (candidate, error) {
	if !pairingAllowed || p.candidate == nil || !now.Before(p.expires) ||
		generation == "" || generation != expected.Generation || *p.candidate != expected {
		return candidate{}, errPairing
	}
	confirmed := *p.candidate
	p.candidate = nil
	p.expires = time.Time{}
	return confirmed, nil
}
