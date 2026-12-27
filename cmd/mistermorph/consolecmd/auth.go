package consolecmd

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/internal/agentdb"
	"github.com/quailyquaily/mistermorph/internal/stateimport"
	"golang.org/x/crypto/bcrypt"
)

type passwordVerifier struct {
	plain string
	hash  string
}

func newPasswordVerifier(plain, hash string) (*passwordVerifier, error) {
	plain = strings.TrimSpace(plain)
	hash = strings.TrimSpace(hash)
	if plain == "" && hash == "" {
		return nil, fmt.Errorf("missing console password (set console.password/console.password_hash or env)")
	}
	if hash != "" && !strings.HasPrefix(hash, "$2") {
		return nil, fmt.Errorf("console.password_hash currently supports bcrypt hashes only")
	}
	return &passwordVerifier{
		plain: plain,
		hash:  hash,
	}, nil
}

func consolePasswordConfigured(plain, hash string) bool {
	return strings.TrimSpace(plain) != "" || strings.TrimSpace(hash) != ""
}

func (v *passwordVerifier) Verify(candidate string) bool {
	if v == nil {
		return false
	}
	if strings.TrimSpace(v.hash) != "" {
		return bcrypt.CompareHashAndPassword([]byte(v.hash), []byte(candidate)) == nil
	}
	left := []byte(v.plain)
	right := []byte(candidate)
	if len(left) != len(right) {
		return false
	}
	return subtle.ConstantTimeCompare(left, right) == 1
}

type tokenSession struct {
	ExpiresAt time.Time
	DeviceID  string
	Paired    bool
}

const (
	defaultSessionTTL = 7 * 24 * time.Hour
	// sessionPruneInterval is how often Validate deletes expired sessions from agent.db.
	sessionPruneInterval = time.Minute
	// sessionRenewMaxStep caps the minimum extension required before Renew persists an update,
	// avoiding excessive SQLite writes during rapid interaction while keeping active sessions fresh.
	sessionRenewMaxStep = 10 * time.Minute
)

// sessionStore holds Console login sessions: in agent.db (console_sessions) when it has a state
// folder, so a restart keeps people logged in, or in memory (stream tickets). Only a token's
// SHA-256 is kept, never the token.
type sessionStore struct {
	mu        sync.Mutex
	db        *agentdb.DB
	sessions  map[string]tokenSession
	lastPrune time.Time
	now       func() time.Time
}

func init() {
	agentdb.Register(agentdb.Importer{Name: "console_sessions", Order: 70, Run: importConsoleSessions})
}

// legacySessionsFile is console/sessions.json, which held the sessions before agent.db.
var legacySessionsFile = filepath.Join("console", "sessions.json")

type persistedSessions struct {
	Version  int               `json:"version"`
	Sessions map[string]string `json:"sessions"`
}

func importConsoleSessions(ctx context.Context, tx *sql.Tx, env agentdb.ImportEnv) (agentdb.ImportResult, error) {
	var result agentdb.ImportResult
	raw, err := os.ReadFile(filepath.Join(env.StateDir, legacySessionsFile))
	if os.IsNotExist(err) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	result.Rename = append(result.Rename, filepath.ToSlash(legacySessionsFile))
	var payload persistedSessions
	if err := json.Unmarshal(raw, &payload); err != nil {
		result.Rejects = append(result.Rejects, stateimport.Reject{Source: filepath.ToSlash(legacySessionsFile), Error: err.Error()})
		return result, nil
	}
	now := time.Now().UTC()
	for hash, expiresRaw := range payload.Sessions {
		hash = strings.TrimSpace(hash)
		expiresAt, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(expiresRaw))
		if hash == "" || err != nil {
			result.Rejects = append(result.Rejects, stateimport.Reject{Source: filepath.ToSlash(legacySessionsFile), Error: "bad session entry"})
			continue
		}
		if !expiresAt.After(now) {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO console_sessions (token_hash, created_at, expires_at) VALUES (?, ?, ?)`,
			hash, agentdb.FormatTime(now), agentdb.FormatTime(expiresAt)); err != nil {
			return result, err
		}
	}
	return result, nil
}

// newSessionStore keeps sessions in agent.db in stateDir, or in memory when stateDir is "" or the
// database cannot open.
func newSessionStore(stateDir string) *sessionStore {
	store := &sessionStore{
		sessions: map[string]tokenSession{},
		now:      func() time.Time { return time.Now().UTC() },
	}
	if strings.TrimSpace(stateDir) == "" {
		return store
	}
	db, err := agentdb.OpenStateDir(context.Background(), stateDir)
	if err != nil {
		slog.Default().Warn("console_sessions_store_unavailable", "error", err)
		return store
	}
	store.db = db
	return store
}

func (s *sessionStore) nowUTC() time.Time {
	if s != nil && s.now != nil {
		return s.now().UTC()
	}
	return time.Now().UTC()
}

func normalizeSessionTTL(ttl time.Duration) time.Duration {
	if ttl <= 0 {
		return defaultSessionTTL
	}
	return ttl
}

// sessionExpiresAt computes the persisted expiry timestamp (agent.db stores RFC 3339 seconds).
func sessionExpiresAt(now time.Time, ttl time.Duration) time.Time {
	ttl = normalizeSessionTTL(ttl)
	expiresAt := now.UTC().Add(ttl).Truncate(time.Second)
	if !expiresAt.After(now.UTC()) {
		expiresAt = now.UTC().Truncate(time.Second).Add(time.Second)
	}
	return expiresAt
}

// sessionRenewMinStep is the minimum extension before Renew persists a new expiry.
// Scaling with ttl/5 (bounded to [1s, 10m]) throttles DB writes on rapid activity while ensuring
// active users always retain at least 80% of short TTLs and >99.8% of the default 7-day window.
func sessionRenewMinStep(ttl time.Duration) time.Duration {
	ttl = normalizeSessionTTL(ttl)
	step := ttl / 5
	if step > sessionRenewMaxStep {
		step = sessionRenewMaxStep
	}
	if step < time.Second {
		step = time.Second
	}
	return step
}

// Close releases the store's database handle.
func (s *sessionStore) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// Create makes a session of a device of its own, without a name.
func (s *sessionStore) Create(ttl time.Duration) (string, time.Time, error) {
	return s.CreateFor(ttl, sessionDevice{})
}

// CreateFor makes a session of the device dev says it is.
func (s *sessionStore) CreateFor(ttl time.Duration, dev sessionDevice) (string, time.Time, error) {
	tok, _, exp, err := s.createWithOptions(ttl, dev, false)
	return tok, exp, err
}

// CreatePairedFor makes an E2EE-paired device session recorded in console_devices (paired = 1).
func (s *sessionStore) CreatePairedFor(ttl time.Duration, dev sessionDevice) (string, string, time.Time, error) {
	return s.createWithOptions(ttl, dev, true)
}

// CreateForDevice makes an in-memory ticket bound to an existing deviceID (e.g. one-time stream tickets).
func (s *sessionStore) CreateForDevice(ttl time.Duration, deviceID string) (string, time.Time, error) {
	if s == nil {
		return "", time.Time{}, fmt.Errorf("nil session store")
	}
	deviceID = strings.TrimSpace(deviceID)
	if s.db != nil || deviceID == "" {
		return s.Create(ttl)
	}
	ttl = normalizeSessionTTL(ttl)
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", time.Time{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(buf)
	hash := tokenHash(token)

	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowUTC()
	expiresAt := sessionExpiresAt(now, ttl)
	s.pruneExpiredLocked(now)
	s.sessions[hash] = tokenSession{ExpiresAt: expiresAt, DeviceID: deviceID}
	return token, expiresAt, nil
}

func (s *sessionStore) createWithOptions(ttl time.Duration, dev sessionDevice, paired bool) (string, string, time.Time, error) {
	if s == nil {
		return "", "", time.Time{}, fmt.Errorf("nil session store")
	}
	ttl = normalizeSessionTTL(ttl)

	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", "", time.Time{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(buf)
	hash := tokenHash(token)

	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowUTC()
	expiresAt := sessionExpiresAt(now, ttl)
	if s.db != nil {
		ctx := context.Background()
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return "", "", time.Time{}, err
		}
		defer func() { _ = tx.Rollback() }()
		if _, err := tx.ExecContext(ctx, `DELETE FROM console_sessions WHERE expires_at <= ?`, agentdb.FormatTime(now)); err != nil {
			return "", "", time.Time{}, err
		}
		deviceID, err := deviceForLoginWithPairedTx(ctx, tx, dev.normalized(), paired, now)
		if err != nil {
			return "", "", time.Time{}, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO console_sessions (token_hash, created_at, expires_at, device_id) VALUES (?, ?, ?, ?)`,
			hash, agentdb.FormatTime(now), agentdb.FormatTime(expiresAt), deviceID); err != nil {
			return "", "", time.Time{}, err
		}
		if err := forgetIdleDevices(ctx, tx, now); err != nil {
			return "", "", time.Time{}, err
		}
		if err := tx.Commit(); err != nil {
			return "", "", time.Time{}, err
		}
		s.lastPrune = now
		return token, deviceID, expiresAt, nil
	}
	s.pruneExpiredLocked(now)
	devID, _ := newDeviceID()
	s.sessions[hash] = tokenSession{ExpiresAt: expiresAt, DeviceID: devID, Paired: paired}
	return token, devID, expiresAt, nil
}

func (s *sessionStore) Validate(token string) (time.Time, bool) {
	if s == nil || strings.TrimSpace(token) == "" {
		return time.Time{}, false
	}
	hash := tokenHash(token)

	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowUTC()
	if s.db != nil {
		ctx := context.Background()
		if s.lastPrune.IsZero() || now.Sub(s.lastPrune) >= sessionPruneInterval {
			if _, err := s.db.ExecContext(ctx, `DELETE FROM console_sessions WHERE expires_at <= ?`, agentdb.FormatTime(now)); err == nil {
				s.lastPrune = now
				_ = forgetIdleDevices(ctx, s.db, now)
			}
		}
		var raw string
		if err := s.db.QueryRowContext(ctx, `SELECT expires_at FROM console_sessions WHERE token_hash = ?`, hash).Scan(&raw); err != nil {
			return time.Time{}, false
		}
		expiresAt, err := agentdb.ParseTime(raw)
		if err != nil || !expiresAt.After(now) {
			_, _ = s.db.ExecContext(ctx, `DELETE FROM console_sessions WHERE token_hash = ?`, hash)
			return time.Time{}, false
		}
		return expiresAt.UTC(), true
	}
	s.pruneExpiredLocked(now)
	session, ok := s.sessions[hash]
	if !ok || !session.ExpiresAt.After(now) {
		delete(s.sessions, hash)
		return time.Time{}, false
	}
	return session.ExpiresAt, true
}

// ValidateDeviceSession validates token and verifies that its bound device is currently active.
func (s *sessionStore) ValidateDeviceSession(token string) (time.Time, string, bool) {
	if s == nil || strings.TrimSpace(token) == "" {
		return time.Time{}, "", false
	}
	hash := tokenHash(token)

	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowUTC()
	if s.db != nil {
		ctx := context.Background()
		if s.lastPrune.IsZero() || now.Sub(s.lastPrune) >= sessionPruneInterval {
			if _, err := s.db.ExecContext(ctx, `DELETE FROM console_sessions WHERE expires_at <= ?`, agentdb.FormatTime(now)); err == nil {
				s.lastPrune = now
				_ = forgetIdleDevices(ctx, s.db, now)
			}
		}
		var raw, deviceID string
		err := s.db.QueryRowContext(ctx, `
			SELECT cs.expires_at, cs.device_id
			FROM console_sessions cs
			JOIN console_devices d ON d.id = cs.device_id
			WHERE cs.token_hash = ?`, hash).Scan(&raw, &deviceID)
		if err != nil {
			return time.Time{}, "", false
		}
		expiresAt, err := agentdb.ParseTime(raw)
		if err != nil || !expiresAt.After(now) || strings.TrimSpace(deviceID) == "" {
			_, _ = s.db.ExecContext(ctx, `DELETE FROM console_sessions WHERE token_hash = ?`, hash)
			return time.Time{}, "", false
		}
		return expiresAt.UTC(), strings.TrimSpace(deviceID), true
	}
	s.pruneExpiredLocked(now)
	session, ok := s.sessions[hash]
	if !ok || !session.ExpiresAt.After(now) || strings.TrimSpace(session.DeviceID) == "" {
		if !ok || !session.ExpiresAt.After(now) {
			delete(s.sessions, hash)
		}
		return time.Time{}, "", false
	}
	return session.ExpiresAt, strings.TrimSpace(session.DeviceID), true
}

// ActiveDeviceSession checks whether deviceID still exists in console_devices with at least one unexpired session.
func (s *sessionStore) ActiveDeviceSession(deviceID string) (time.Time, bool) {
	deviceID = strings.TrimSpace(deviceID)
	if s == nil || deviceID == "" {
		return time.Time{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowUTC()
	if s.db != nil {
		ctx := context.Background()
		var raw string
		err := s.db.QueryRowContext(ctx, `
			SELECT COALESCE(MAX(cs.expires_at), '')
			FROM console_devices d
			JOIN console_sessions cs ON cs.device_id = d.id
			WHERE d.id = ? AND cs.expires_at > ?`,
			deviceID, agentdb.FormatTime(now)).Scan(&raw)
		if err != nil || strings.TrimSpace(raw) == "" {
			return time.Time{}, false
		}
		expiresAt, err := agentdb.ParseTime(raw)
		if err != nil || !expiresAt.After(now) {
			return time.Time{}, false
		}
		return expiresAt.UTC(), true
	}
	s.pruneExpiredLocked(now)
	var latest time.Time
	for _, sess := range s.sessions {
		if sess.DeviceID == deviceID && sess.ExpiresAt.After(now) && sess.ExpiresAt.After(latest) {
			latest = sess.ExpiresAt
		}
	}
	if latest.IsZero() {
		return time.Time{}, false
	}
	return latest, true
}

// Renew validates a live session and, when the candidate expiry advances it by at least
// sessionRenewMinStep(ttl), monotonically persists the extended expiry for the same token.
// Expired, unknown, or revoked sessions are never revived.
func (s *sessionStore) Renew(token string, ttl time.Duration) (time.Time, bool, bool) {
	if s == nil || strings.TrimSpace(token) == "" {
		return time.Time{}, false, false
	}
	ttl = normalizeSessionTTL(ttl)
	hash := tokenHash(token)

	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowUTC()
	candidate := sessionExpiresAt(now, ttl)
	minStep := sessionRenewMinStep(ttl)

	if s.db != nil {
		ctx := context.Background()
		var raw string
		if err := s.db.QueryRowContext(ctx, `SELECT expires_at FROM console_sessions WHERE token_hash = ?`, hash).Scan(&raw); err != nil {
			return time.Time{}, false, false
		}
		currentExpiresAt, err := agentdb.ParseTime(raw)
		if err != nil || !currentExpiresAt.After(now) {
			_, _ = s.db.ExecContext(ctx, `DELETE FROM console_sessions WHERE token_hash = ?`, hash)
			return time.Time{}, false, false
		}
		currentExpiresAt = currentExpiresAt.UTC()
		if !candidate.After(currentExpiresAt) || candidate.Sub(currentExpiresAt) < minStep {
			return currentExpiresAt, false, true
		}
		res, err := s.db.ExecContext(
			ctx,
			`UPDATE console_sessions SET expires_at = ? WHERE token_hash = ? AND expires_at > ? AND expires_at < ?`,
			agentdb.FormatTime(candidate),
			hash,
			agentdb.FormatTime(now),
			agentdb.FormatTime(candidate),
		)
		if err != nil {
			slog.Default().Warn("console_session_renew_failed", "error", err)
			return currentExpiresAt, false, true
		}
		if rows, rowsErr := res.RowsAffected(); rowsErr == nil && rows > 0 {
			// The device was in use just now. Stamped with the expiry, so as rarely as it is written.
			_, _ = s.db.ExecContext(ctx, `UPDATE console_devices SET last_seen_at = ? WHERE id = (SELECT device_id FROM console_sessions WHERE token_hash = ?)`,
				agentdb.FormatTime(now), hash)
			return candidate, true, true
		}
		// Another writer deleted or extended the row; return the true persisted state.
		var latestRaw string
		if err := s.db.QueryRowContext(ctx, `SELECT expires_at FROM console_sessions WHERE token_hash = ?`, hash).Scan(&latestRaw); err != nil {
			return time.Time{}, false, false
		}
		latestExpiresAt, err := agentdb.ParseTime(latestRaw)
		if err != nil || !latestExpiresAt.After(now) {
			_, _ = s.db.ExecContext(ctx, `DELETE FROM console_sessions WHERE token_hash = ?`, hash)
			return time.Time{}, false, false
		}
		return latestExpiresAt.UTC(), false, true
	}

	s.pruneExpiredLocked(now)
	session, ok := s.sessions[hash]
	if !ok || !session.ExpiresAt.After(now) {
		delete(s.sessions, hash)
		return time.Time{}, false, false
	}
	if !candidate.After(session.ExpiresAt) || candidate.Sub(session.ExpiresAt) < minStep {
		return session.ExpiresAt, false, true
	}
	s.sessions[hash] = tokenSession{
		ExpiresAt: candidate,
		DeviceID:  session.DeviceID,
		Paired:    session.Paired,
	}
	return candidate, true, true
}

func (s *sessionStore) Delete(token string) {
	if s == nil || strings.TrimSpace(token) == "" {
		return
	}
	hash := tokenHash(token)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db != nil {
		ctx := context.Background()
		_, _ = s.db.ExecContext(ctx, `DELETE FROM console_sessions WHERE token_hash = ?`, hash)
		_ = forgetIdleDevices(ctx, s.db, s.nowUTC())
		return
	}
	delete(s.sessions, hash)
}

func (s *sessionStore) pruneExpiredLocked(now time.Time) {
	for k, v := range s.sessions {
		if !v.ExpiresAt.After(now) {
			delete(s.sessions, k)
		}
	}
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

type loginLimiter struct {
	mu                sync.Mutex
	window            time.Duration
	maxFailuresPerIP  int
	maxFailuresPerKey int
	lockDuration      time.Duration
	delayMin          time.Duration
	delayMax          time.Duration
	ipFailures        map[string][]time.Time
	keyFailures       map[string][]time.Time
	locks             map[string]time.Time
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{
		window:            10 * time.Minute,
		maxFailuresPerIP:  20,
		maxFailuresPerKey: 5,
		lockDuration:      15 * time.Minute,
		delayMin:          200 * time.Millisecond,
		delayMax:          1200 * time.Millisecond,
		ipFailures:        map[string][]time.Time{},
		keyFailures:       map[string][]time.Time{},
		locks:             map[string]time.Time{},
	}
}

func (l *loginLimiter) CheckLocked(key string, now time.Time) (time.Duration, bool) {
	if l == nil {
		return 0, false
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return 0, false
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	l.pruneLocked(now)
	until, ok := l.locks[key]
	if !ok || !until.After(now) {
		return 0, false
	}
	return until.Sub(now), true
}

func (l *loginLimiter) RecordFailure(ip, key string, now time.Time) time.Time {
	if l == nil {
		return time.Time{}
	}
	ip = strings.TrimSpace(ip)
	key = strings.TrimSpace(key)

	l.mu.Lock()
	defer l.mu.Unlock()

	l.pruneFailuresLocked(now)
	l.pruneLocked(now)

	if ip != "" {
		l.ipFailures[ip] = append(l.ipFailures[ip], now)
	}
	if key != "" {
		l.keyFailures[key] = append(l.keyFailures[key], now)
	}

	reachedIP := ip != "" && len(l.ipFailures[ip]) >= l.maxFailuresPerIP
	reachedKey := key != "" && len(l.keyFailures[key]) >= l.maxFailuresPerKey
	if reachedIP || reachedKey {
		lockUntil := now.Add(l.lockDuration)
		if key != "" {
			l.locks[key] = lockUntil
		}
		return lockUntil
	}
	return time.Time{}
}

func (l *loginLimiter) RecordSuccess(ip, key string, now time.Time) {
	if l == nil {
		return
	}
	ip = strings.TrimSpace(ip)
	key = strings.TrimSpace(key)

	l.mu.Lock()
	defer l.mu.Unlock()

	l.pruneFailuresLocked(now)
	l.pruneLocked(now)
	if ip != "" {
		delete(l.ipFailures, ip)
	}
	if key != "" {
		delete(l.keyFailures, key)
		delete(l.locks, key)
	}
}

func (l *loginLimiter) FailureDelay() time.Duration {
	if l == nil {
		return 0
	}
	if l.delayMax <= l.delayMin {
		return l.delayMin
	}
	span := l.delayMax - l.delayMin
	// 8 random bytes -> uint64.
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return l.delayMin
	}
	var n uint64
	for _, b := range buf {
		n = (n << 8) | uint64(b)
	}
	return l.delayMin + time.Duration(n%uint64(span))
}

func (l *loginLimiter) pruneFailuresLocked(now time.Time) {
	cutoff := now.Add(-l.window)
	for ip, items := range l.ipFailures {
		next := filterRecent(items, cutoff)
		if len(next) == 0 {
			delete(l.ipFailures, ip)
			continue
		}
		l.ipFailures[ip] = next
	}
	for key, items := range l.keyFailures {
		next := filterRecent(items, cutoff)
		if len(next) == 0 {
			delete(l.keyFailures, key)
			continue
		}
		l.keyFailures[key] = next
	}
}

func (l *loginLimiter) pruneLocked(now time.Time) {
	for key, until := range l.locks {
		if !until.After(now) {
			delete(l.locks, key)
		}
	}
}

func filterRecent(items []time.Time, cutoff time.Time) []time.Time {
	if len(items) == 0 {
		return nil
	}
	out := make([]time.Time, 0, len(items))
	for _, ts := range items {
		if ts.After(cutoff) {
			out = append(out, ts)
		}
	}
	return out
}
