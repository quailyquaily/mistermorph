package relaye2e

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/internal/agentdb"
)

const (
	MaxRetiredCodes = 3
	RetiredCodeTTL  = 30 * 24 * time.Hour
)

// CodeRecord is a persisted connectCode (active or retired) in agent.db.
type CodeRecord struct {
	ID        int64
	Code      string
	RoutingID string
	Retired   bool
	CreatedAt time.Time
	RetiredAt time.Time
	ExpiresAt time.Time
}

// CodeSnapshot holds the current active pairing code and up to 3 unexpired retired codes.
type CodeSnapshot struct {
	Active  *CodeRecord
	Retired []CodeRecord
}

// Store persists active and retired pairing codes in agent.db (console_pairing_codes).
type Store struct {
	mu      sync.Mutex
	db      *agentdb.DB
	mem     *CodeSnapshot
	revoked map[string]map[string]struct{}
	now     func() time.Time
}

// OpenStore opens a pairing Store backed by stateDir/agent.db (or in-memory when stateDir is empty).
func OpenStore(ctx context.Context, stateDir string) (*Store, error) {
	s := &Store{
		now: func() time.Time { return time.Now().UTC() },
	}
	if strings.TrimSpace(stateDir) == "" {
		s.mem = &CodeSnapshot{}
		return s, nil
	}
	db, err := agentdb.OpenStateDir(ctx, stateDir)
	if err != nil {
		return nil, err
	}
	s.db = db
	return s, nil
}

// NewStoreWithDB wraps an existing *agentdb.DB without owning its Close.
func NewStoreWithDB(db *agentdb.DB) *Store {
	s := &Store{
		db:  db,
		now: func() time.Time { return time.Now().UTC() },
	}
	if db == nil {
		s.mem = &CodeSnapshot{}
	}
	return s
}

func (s *Store) SetClock(now func() time.Time) {
	s.mu.Lock()
	s.now = now
	s.mu.Unlock()
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) nowUTC() time.Time {
	if s.now != nil {
		return s.now().UTC()
	}
	return time.Now().UTC()
}

// EnsureActive loads the active connectCode (creating one if none exists) and up to 3 unexpired retired codes.
func (s *Store) EnsureActive(ctx context.Context) (CodeSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowUTC()

	if s.db == nil {
		s.pruneMemLocked(now)
		if s.mem.Active == nil {
			rec, err := generateRecord(now)
			if err != nil {
				return CodeSnapshot{}, err
			}
			s.mem.Active = &rec
		}
		return cloneSnapshot(*s.mem), nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return CodeSnapshot{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if err := pruneRetiredTx(ctx, tx, now); err != nil {
		return CodeSnapshot{}, err
	}
	snap, err := loadSnapshotTx(ctx, tx)
	if err != nil {
		return CodeSnapshot{}, err
	}
	if snap.Active == nil {
		rec, err := insertNewActiveTx(ctx, tx, now)
		if err != nil {
			return CodeSnapshot{}, err
		}
		snap.Active = &rec
	}
	if err := tx.Commit(); err != nil {
		return CodeSnapshot{}, err
	}
	return snap, nil
}

// Snapshot reads the current active and unexpired retired codes without generating a new active code.
func (s *Store) Snapshot(ctx context.Context) (CodeSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowUTC()

	if s.db == nil {
		s.pruneMemLocked(now)
		return cloneSnapshot(*s.mem), nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return CodeSnapshot{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if err := pruneRetiredTx(ctx, tx, now); err != nil {
		return CodeSnapshot{}, err
	}
	snap, err := loadSnapshotTx(ctx, tx)
	if err != nil {
		return CodeSnapshot{}, err
	}
	if err := tx.Commit(); err != nil {
		return CodeSnapshot{}, err
	}
	return snap, nil
}

// Rotate retires the active connectCode (retaining up to 3 retired codes for 30 days) and generates a new active code.
func (s *Store) Rotate(ctx context.Context) (CodeSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowUTC()

	if s.db == nil {
		s.pruneMemLocked(now)
		if s.mem.Active != nil {
			old := *s.mem.Active
			old.Retired = true
			old.RetiredAt = now
			old.ExpiresAt = now.Add(RetiredCodeTTL)
			s.mem.Retired = append([]CodeRecord{old}, s.mem.Retired...)
			if len(s.mem.Retired) > MaxRetiredCodes {
				s.mem.Retired = s.mem.Retired[:MaxRetiredCodes]
			}
		}
		s.revoked = nil
		rec, err := generateRecord(now)
		if err != nil {
			return CodeSnapshot{}, err
		}
		s.mem.Active = &rec
		return cloneSnapshot(*s.mem), nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return CodeSnapshot{}, err
	}
	defer func() { _ = tx.Rollback() }()

	stamp := agentdb.FormatTime(now)
	expStamp := agentdb.FormatTime(now.Add(RetiredCodeTTL))
	if _, err := tx.ExecContext(ctx,
		`UPDATE console_pairing_codes SET status = 'retired', retired_at = ?, expires_at = ? WHERE status = 'active'`,
		stamp, expStamp,
	); err != nil {
		return CodeSnapshot{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM console_pairing_revoked_clients`); err != nil {
		return CodeSnapshot{}, err
	}
	if err := pruneRetiredTx(ctx, tx, now); err != nil {
		return CodeSnapshot{}, err
	}
	if _, err := insertNewActiveTx(ctx, tx, now); err != nil {
		return CodeSnapshot{}, err
	}
	snap, err := loadSnapshotTx(ctx, tx)
	if err != nil {
		return CodeSnapshot{}, err
	}
	if err := tx.Commit(); err != nil {
		return CodeSnapshot{}, err
	}
	return snap, nil
}

// Matcher returns a CodeLookup function for ServerHandshake against snap:
// - If hintRID matches a retired code, returns that retired code (triggering pairing-replaced HMAC proof).
// - Otherwise returns the active code (preventing unauthenticated enumeration of active routingIDs on LAN).
func (snap CodeSnapshot) Matcher() CodeLookup {
	return func(hintRID string) LookupResult {
		if hintRID != "" {
			for _, ret := range snap.Retired {
				if ret.RoutingID == hintRID {
					return LookupResult{
						ConnectCode: ret.Code,
						RoutingID:   ret.RoutingID,
						Retired:     true,
						Found:       true,
					}
				}
			}
		}
		if snap.Active != nil {
			return LookupResult{
				ConnectCode: snap.Active.Code,
				RoutingID:   snap.Active.RoutingID,
				Retired:     false,
				Found:       true,
			}
		}
		return LookupResult{}
	}
}

func (s *Store) pruneMemLocked(now time.Time) {
	kept := s.mem.Retired[:0]
	for _, r := range s.mem.Retired {
		if r.ExpiresAt.After(now) {
			kept = append(kept, r)
		}
	}
	if len(kept) > MaxRetiredCodes {
		kept = kept[:MaxRetiredCodes]
	}
	s.mem.Retired = kept
}

func cloneSnapshot(in CodeSnapshot) CodeSnapshot {
	var out CodeSnapshot
	if in.Active != nil {
		cp := *in.Active
		out.Active = &cp
	}
	if len(in.Retired) > 0 {
		out.Retired = append([]CodeRecord(nil), in.Retired...)
	}
	return out
}

func generateRecord(now time.Time) (CodeRecord, error) {
	for i := 0; i < 4; i++ {
		code, err := GenerateConnectCode()
		if err != nil {
			return CodeRecord{}, err
		}
		rid, err := DeriveRoutingID(code)
		if err != nil {
			return CodeRecord{}, err
		}
		return CodeRecord{
			Code:      code,
			RoutingID: rid,
			CreatedAt: now,
		}, nil
	}
	return CodeRecord{}, errors.New("relaye2e: failed to generate connect code")
}

func pruneRetiredTx(ctx context.Context, tx *sql.Tx, now time.Time) error {
	nowStamp := agentdb.FormatTime(now)
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM console_pairing_codes WHERE status = 'retired' AND expires_at <> '' AND expires_at <= ?`,
		nowStamp,
	); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `
		DELETE FROM console_pairing_codes
		WHERE status = 'retired'
		  AND id NOT IN (
		      SELECT id FROM console_pairing_codes
		      WHERE status = 'retired'
		      ORDER BY retired_at DESC, id DESC
		      LIMIT ?
		  )`, MaxRetiredCodes)
	return err
}

func insertNewActiveTx(ctx context.Context, tx *sql.Tx, now time.Time) (CodeRecord, error) {
	rec, err := generateRecord(now)
	if err != nil {
		return CodeRecord{}, err
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO console_pairing_codes (status, code, routing_id, created_at, retired_at, expires_at) VALUES ('active', ?, ?, ?, '', '')`,
		rec.Code, rec.RoutingID, agentdb.FormatTime(now),
	)
	if err != nil {
		return CodeRecord{}, fmt.Errorf("insert active pairing code: %w", err)
	}
	rec.ID, _ = res.LastInsertId()
	return rec, nil
}

func loadSnapshotTx(ctx context.Context, tx *sql.Tx) (CodeSnapshot, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT id, status, code, routing_id, created_at, retired_at, expires_at
		FROM console_pairing_codes
		ORDER BY CASE WHEN status = 'active' THEN 0 ELSE 1 END, retired_at DESC, id DESC`)
	if err != nil {
		return CodeSnapshot{}, err
	}
	defer rows.Close()

	var snap CodeSnapshot
	for rows.Next() {
		var rec CodeRecord
		var status, createdRaw, retiredRaw, expiresRaw string
		if err := rows.Scan(&rec.ID, &status, &rec.Code, &rec.RoutingID, &createdRaw, &retiredRaw, &expiresRaw); err != nil {
			return CodeSnapshot{}, err
		}
		rec.CreatedAt, _ = agentdb.ParseTime(createdRaw)
		if retiredRaw != "" {
			rec.RetiredAt, _ = agentdb.ParseTime(retiredRaw)
		}
		if expiresRaw != "" {
			rec.ExpiresAt, _ = agentdb.ParseTime(expiresRaw)
		}
		if status == "active" && snap.Active == nil {
			cp := rec
			snap.Active = &cp
		} else {
			rec.Retired = true
			if len(snap.Retired) < MaxRetiredCodes {
				snap.Retired = append(snap.Retired, rec)
			}
		}
	}
	return snap, rows.Err()
}

// RevokeClients records clientKeys as revoked under routingID until the pairing code is rotated.
func (s *Store) RevokeClients(ctx context.Context, routingID string, clientKeys ...string) error {
	if s == nil {
		return nil
	}
	routingID = strings.TrimSpace(routingID)
	if routingID == "" {
		return nil
	}
	var cleaned []string
	for _, k := range clientKeys {
		if k = strings.TrimSpace(k); k != "" {
			cleaned = append(cleaned, k)
		}
	}
	if len(cleaned) == 0 {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		if s.revoked == nil {
			s.revoked = make(map[string]map[string]struct{})
		}
		if s.revoked[routingID] == nil {
			s.revoked[routingID] = make(map[string]struct{})
		}
		for _, k := range cleaned {
			s.revoked[routingID][k] = struct{}{}
		}
		return nil
	}
	stamp := agentdb.FormatTime(s.nowUTC())
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, k := range cleaned {
		if _, err := tx.ExecContext(ctx,
			`INSERT OR REPLACE INTO console_pairing_revoked_clients (routing_id, client_key, revoked_at) VALUES (?, ?, ?)`,
			routingID, k, stamp,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// IsClientRevoked reports whether clientKey was revoked under routingID.
func (s *Store) IsClientRevoked(ctx context.Context, routingID, clientKey string) bool {
	if s == nil {
		return false
	}
	routingID = strings.TrimSpace(routingID)
	clientKey = strings.TrimSpace(clientKey)
	if routingID == "" || clientKey == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		if s.revoked == nil || s.revoked[routingID] == nil {
			return false
		}
		_, exists := s.revoked[routingID][clientKey]
		return exists
	}
	var one int
	err := s.db.QueryRowContext(ctx,
		`SELECT 1 FROM console_pairing_revoked_clients WHERE routing_id = ? AND client_key = ? LIMIT 1`,
		routingID, clientKey,
	).Scan(&one)
	return err == nil
}
