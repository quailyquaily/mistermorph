package consolecmd

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/internal/agentdb"
)

// A trusted device logs in again without the password. Its owner trusts it once, logged in and
// with the password: the device makes a key pair, keeps the private key where it cannot be read
// out (the Android Keystore, behind the screen lock) and gives the console the public key. To log
// in, it asks for a challenge and signs it; the console checks the signature with the key it holds.
//
// What bounds it: the trust ends after deviceTrustMaxAge, when the device is logged out from the
// list or logs out itself, and with every other session when the password changes. A challenge is
// good once, for a short while, for one device and this console only. A console that cannot read
// its password trusts nobody.

const (
	// deviceTrustMaxAge is how long a device stays trusted, however often it is used.
	deviceTrustMaxAge = 90 * 24 * time.Hour
	// trustChallengeTTL is how long a challenge may be answered.
	trustChallengeTTL = 2 * time.Minute
	// trustChallengeLimit bounds the challenges held at once: they are asked for without a login.
	trustChallengeLimit = 2048
	// trustMessagePrefix heads what a device signs, so the key signs nothing else by mistake.
	trustMessagePrefix = "mistermorph-console-device-trust-v1"
	// consoleTrustServerIDKey is the meta key of the id this console signs its challenges under.
	consoleTrustServerIDKey = "console_trust_server_id"
	authTrustRejectedCode   = "trust_rejected"
	trustPublicKeyMaxLen    = 512
)

var (
	errDeviceNotIdentified = errors.New("the device names no id of its own")
	errBadTrustKey         = errors.New("the key must be an ECDSA P-256 public key")
)

// parseTrustKey reads a device's public key: base64 of a DER SubjectPublicKeyInfo, ECDSA P-256.
func parseTrustKey(encoded string) (*ecdsa.PublicKey, error) {
	encoded = strings.TrimSpace(encoded)
	if encoded == "" || len(encoded) > trustPublicKeyMaxLen {
		return nil, errBadTrustKey
	}
	der, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, errBadTrustKey
	}
	parsed, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, errBadTrustKey
	}
	key, ok := parsed.(*ecdsa.PublicKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, errBadTrustKey
	}
	return key, nil
}

// trustMessage is what a device signs to log in: this console, this device, this challenge.
func trustMessage(serverID, clientID, challenge string) []byte {
	return []byte(strings.Join([]string{trustMessagePrefix, serverID, clientID, challenge}, "\n"))
}

// TrustDevice records key as the key of the device the session token belongs to, and returns the
// device and when the trust ends. The device must have named an id at its login.
func (s *sessionStore) TrustDevice(token, key string, maxAge time.Duration) (string, time.Time, error) {
	if s == nil || s.db == nil {
		return "", time.Time{}, errDevicesUnavailable
	}
	if _, err := parseTrustKey(key); err != nil {
		return "", time.Time{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := context.Background()
	now := s.nowUTC()
	var id, clientKey string
	err := s.db.QueryRowContext(ctx, `SELECT d.id, d.client_key FROM console_devices d JOIN console_sessions s ON s.device_id = d.id WHERE s.token_hash = ? AND s.expires_at > ?`,
		tokenHash(token), agentdb.FormatTime(now)).Scan(&id, &clientKey)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && clientKey == "") {
		return "", time.Time{}, errDeviceNotIdentified
	}
	if err != nil {
		return "", time.Time{}, err
	}
	expiresAt := now.Add(maxAge).Truncate(time.Second)
	_, err = s.db.ExecContext(ctx, `UPDATE console_devices SET trust_key = ?, trusted_at = ?, trust_expires_at = ? WHERE id = ?`,
		strings.TrimSpace(key), agentdb.FormatTime(now), agentdb.FormatTime(expiresAt), id)
	return id, expiresAt, err
}

// UntrustDevice ends a device's trust and leaves its sessions. It reports whether it was trusted.
func (s *sessionStore) UntrustDevice(id string) (bool, error) {
	if s == nil || s.db == nil {
		return false, errDevicesUnavailable
	}
	if id = strings.TrimSpace(id); id == "" {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := context.Background()
	res, err := s.db.ExecContext(ctx, `UPDATE console_devices SET trust_key = '', trusted_at = '', trust_expires_at = '' WHERE id = ? AND trust_key <> ''`, id)
	if err != nil {
		return false, err
	}
	changed, _ := res.RowsAffected()
	_ = forgetIdleDevices(ctx, s.db, s.nowUTC())
	return changed > 0, nil
}

// trustedKey returns the key of the trusted device that names itself clientID, if its trust holds.
func (s *sessionStore) trustedKey(clientID string) (*ecdsa.PublicKey, bool) {
	dev := sessionDevice{ClientID: clientID}.normalized()
	if s == nil || s.db == nil || dev.ClientID == "" {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var encoded string
	if err := s.db.QueryRowContext(context.Background(), `SELECT trust_key FROM console_devices WHERE client_key = ? AND trust_key <> '' AND trust_expires_at > ?`,
		dev.clientKey(), agentdb.FormatTime(s.nowUTC())).Scan(&encoded); err != nil {
		return nil, false
	}
	key, err := parseTrustKey(encoded)
	return key, err == nil
}

// TrustServerID returns the id this console's challenges are signed under: made once, kept.
func (s *sessionStore) TrustServerID() (string, error) {
	if s == nil || s.db == nil {
		return "", errDevicesUnavailable
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx := context.Background()
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, consoleTrustServerIDKey).Scan(&id)
	if err == nil && id != "" {
		return id, nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	id = hex.EncodeToString(buf)
	_, err = s.db.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, consoleTrustServerIDKey, id)
	return id, err
}

// trustChallenges holds the challenges that wait for an answer.
type trustChallenges struct {
	mu      sync.Mutex
	pending map[string]trustChallenge
	now     func() time.Time
}

type trustChallenge struct {
	clientID  string
	expiresAt time.Time
}

func newTrustChallenges() *trustChallenges {
	return &trustChallenges{pending: map[string]trustChallenge{}, now: func() time.Time { return time.Now().UTC() }}
}

// Issue makes a challenge for the device that names itself clientID.
func (c *trustChallenges) Issue(clientID string) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	challenge := base64.RawURLEncoding.EncodeToString(buf)
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	for key, pending := range c.pending {
		if !pending.expiresAt.After(now) {
			delete(c.pending, key)
		}
	}
	// Full of challenges nobody answered: the oldest go, so asking for them cannot fill memory.
	for len(c.pending) >= trustChallengeLimit {
		oldest, at := "", time.Time{}
		for key, pending := range c.pending {
			if oldest == "" || pending.expiresAt.Before(at) {
				oldest, at = key, pending.expiresAt
			}
		}
		delete(c.pending, oldest)
	}
	c.pending[challenge] = trustChallenge{clientID: clientID, expiresAt: now.Add(trustChallengeTTL)}
	return challenge, nil
}

// Take uses a challenge up, whoever answers it and however: it reports whether it was a live one
// made for clientID.
func (c *trustChallenges) Take(challenge, clientID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	pending, ok := c.pending[challenge]
	delete(c.pending, challenge)
	return ok && pending.clientID == clientID && pending.expiresAt.After(c.now())
}

// trustUnavailable answers the requests a console cannot take: one without a password trusts no
// device (anyone is in), and one that cannot read its password trusts nobody.
func (s *server) trustUnavailable(w http.ResponseWriter) bool {
	switch {
	case s.authState().locked():
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error": "the saved console password cannot be read; repair the config and restart the console",
			"code":  authConfigUnavailableCode,
		})
	case s.authState().disabled():
		writeError(w, http.StatusConflict, "a console without a password trusts no device")
	case s.sessions == nil || s.sessions.db == nil:
		writeError(w, http.StatusConflict, errDevicesUnavailable.Error())
	default:
		return false
	}
	return true
}

// handleAuthDevicesTrust makes the caller's own device a trusted one ({"password", "public_key"}),
// or ends a device's trust ({"trusted": false, "id"}; the caller's own without an id). Trusting
// asks for the password again: a session alone must not be enough to make a way in that outlives it.
func (s *server) handleAuthDevicesTrust(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.trustUnavailable(w) {
		return
	}
	var req struct {
		Trusted   *bool  `json:"trusted"`
		ID        string `json:"id"`
		Password  string `json:"password"`
		PublicKey string `json:"public_key"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	token, _ := bearerToken(r)
	if req.Trusted != nil && !*req.Trusted {
		id := strings.TrimSpace(req.ID)
		if id == "" {
			id = s.sessions.DeviceOf(token)
		}
		ended, err := s.sessions.UntrustDevice(id)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to end the device's trust")
			return
		}
		if ended {
			s.logger().Info("console_device_untrusted", "device", id)
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "trusted": false})
		return
	}

	now := time.Now().UTC()
	ip := clientIP(r.RemoteAddr)
	key := "console@" + ip
	if remaining, locked := s.limiter.CheckLocked(key, now); locked {
		w.Header().Set("Retry-After", strconv.Itoa(int(remaining.Seconds())+1))
		writeError(w, http.StatusTooManyRequests, "too many failed attempts")
		return
	}
	if !s.authState().verifier.Verify(req.Password) {
		s.limiter.RecordFailure(ip, key, now)
		time.Sleep(s.limiter.FailureDelay())
		// Not 401: the session is good, the password given with it is not.
		writeError(w, http.StatusForbidden, "invalid credentials")
		return
	}
	id, expiresAt, err := s.sessions.TrustDevice(token, req.PublicKey, deviceTrustMaxAge)
	switch {
	case errors.Is(err, errBadTrustKey), errors.Is(err, errDeviceNotIdentified):
		writeError(w, http.StatusBadRequest, err.Error())
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "failed to trust the device")
		return
	}
	serverID, err := s.sessions.TrustServerID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to trust the device")
		return
	}
	s.logger().Info("console_device_trusted", "device", id, "until", expiresAt.Format(time.RFC3339))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"trusted":          true,
		"device_id":        id,
		"server_id":        serverID,
		"trust_expires_at": expiresAt.Format(time.RFC3339),
	})
}

// handleAuthTrustChallenge gives a device a challenge to sign. Every device gets one, trusted or
// not, so asking tells nobody which devices are.
func (s *server) handleAuthTrustChallenge(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.trustUnavailable(w) {
		return
	}
	var req struct {
		DeviceID string `json:"device_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	dev := sessionDevice{ClientID: req.DeviceID}.normalized()
	if dev.ClientID == "" {
		writeError(w, http.StatusBadRequest, "device_id is required")
		return
	}
	serverID, err := s.sessions.TrustServerID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to make a challenge")
		return
	}
	challenge, err := s.trustChallenges.Issue(dev.ClientID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to make a challenge")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"challenge":  challenge,
		"server_id":  serverID,
		"expires_in": int(trustChallengeTTL.Seconds()),
	})
}

// handleAuthTrustLogin logs a trusted device in on its signature of a challenge. Every refusal is
// the same answer, and counts as a failed login of its address.
func (s *server) handleAuthTrustLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.trustUnavailable(w) {
		return
	}
	now := time.Now().UTC()
	ip := clientIP(r.RemoteAddr)
	limiterKey := "console@" + ip
	if remaining, locked := s.limiter.CheckLocked(limiterKey, now); locked {
		w.Header().Set("Retry-After", strconv.Itoa(int(remaining.Seconds())+1))
		writeError(w, http.StatusTooManyRequests, "too many failed attempts")
		return
	}
	var req struct {
		Device    loginDeviceSaid `json:"device"`
		Challenge string          `json:"challenge"`
		Signature string          `json:"signature"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	dev := loginDevice(r, req.Device)
	refuse := func() {
		s.limiter.RecordFailure(ip, limiterKey, now)
		time.Sleep(s.limiter.FailureDelay())
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "the device is not trusted", "code": authTrustRejectedCode})
	}
	// The challenge is used up before anything is checked: a wrong answer cannot be tried again.
	if dev.ClientID == "" || !s.trustChallenges.Take(strings.TrimSpace(req.Challenge), dev.ClientID) {
		refuse()
		return
	}
	key, trusted := s.sessions.trustedKey(dev.ClientID)
	signature, sigErr := base64.StdEncoding.DecodeString(strings.TrimSpace(req.Signature))
	serverID, idErr := s.sessions.TrustServerID()
	if !trusted || sigErr != nil || idErr != nil {
		refuse()
		return
	}
	digest := sha256.Sum256(trustMessage(serverID, dev.ClientID, strings.TrimSpace(req.Challenge)))
	if !ecdsa.VerifyASN1(key, digest[:], signature) {
		refuse()
		return
	}
	s.limiter.RecordSuccess(ip, limiterKey, now)
	token, expiresAt, err := s.sessions.CreateFor(s.cfg.sessionTTL, dev)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create session")
		return
	}
	s.logger().Info("console_trusted_device_login", "device", s.sessions.DeviceOf(token))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"access_token": token,
		"token_type":   "Bearer",
		"expires_at":   expiresAt.Format(time.RFC3339),
	})
}
