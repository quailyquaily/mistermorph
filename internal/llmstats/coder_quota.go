package llmstats

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/sqlitedb"
)

// coderQuotaSchemaSQL keeps the last subscription quota each local coding CLI reported (Codex,
// Claude Code): one row per coder, replaced or merged by newer reports. The quota itself is the
// coder's own JSON (internal/coderusage), stored as given.
//
// It is not a migration step: a step raises the schema version, and a build that knows fewer steps
// refuses the file, so going back to an older build would lose the usage page over a table that
// build never reads. The table is created when missing each time usage.db opens instead.
const coderQuotaSchemaSQL = `
CREATE TABLE IF NOT EXISTS coder_quota (
	backend     TEXT PRIMARY KEY,
	observed_at INTEGER NOT NULL,
	data        TEXT NOT NULL
);
`

// CoderQuotaRow is one coder's last reported quota.
type CoderQuotaRow struct {
	Backend    string
	ObservedAt time.Time
	Data       []byte
}

// CoderQuotaTransform computes the next saved quota row for a backend inside a single SQLite
// transaction. existing is nil when no row is saved yet. Returning write=false leaves any
// existing row unchanged.
type CoderQuotaTransform func(existing *CoderQuotaRow) (data []byte, observedAt time.Time, write bool, err error)

// PutCoderQuota saves backend's quota observed at observedAt, unless the saved one is newer.
func (s *UsageStore) PutCoderQuota(ctx context.Context, backend string, observedAt time.Time, data []byte) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("usage store is not open")
	}
	backend = strings.TrimSpace(backend)
	if backend == "" {
		return fmt.Errorf("coder quota: backend is required")
	}
	if len(data) == 0 {
		return fmt.Errorf("coder quota: data is required")
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO coder_quota (backend, observed_at, data) VALUES (?, ?, ?)
		ON CONFLICT (backend) DO UPDATE SET observed_at = excluded.observed_at, data = excluded.data
		WHERE excluded.observed_at >= coder_quota.observed_at`,
		backend, observedAt.UTC().UnixMilli(), string(data))
	return err
}

// UpdateCoderQuota atomically reads backend's saved quota row (if any), runs fn inside one
// SQLite transaction, and writes the resulting row when write is true.
func (s *UsageStore) UpdateCoderQuota(ctx context.Context, backend string, fn CoderQuotaTransform) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("usage store is not open")
	}
	backend = strings.TrimSpace(backend)
	if backend == "" {
		return fmt.Errorf("coder quota: backend is required")
	}
	if fn == nil {
		return fmt.Errorf("coder quota: transform is required")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var existing *CoderQuotaRow
	var observedMs int64
	var rawData string
	err = tx.QueryRowContext(ctx, `SELECT observed_at, data FROM coder_quota WHERE backend = ?`, backend).Scan(&observedMs, &rawData)
	switch {
	case err == nil:
		existing = &CoderQuotaRow{
			Backend:    backend,
			ObservedAt: time.UnixMilli(observedMs).UTC(),
			Data:       []byte(rawData),
		}
	case sqlitedb.IsNoRows(err):
	default:
		return err
	}

	nextData, nextObserved, write, err := fn(existing)
	if err != nil {
		return err
	}
	if !write {
		return tx.Commit()
	}
	if len(nextData) == 0 {
		return fmt.Errorf("coder quota: data is required")
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO coder_quota (backend, observed_at, data) VALUES (?, ?, ?)
		ON CONFLICT (backend) DO UPDATE SET observed_at = excluded.observed_at, data = excluded.data`,
		backend, nextObserved.UTC().UnixMilli(), string(nextData)); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteCoderQuota removes any saved quota row for backend (for example when a refresh confirms
// the signed-in subscription tier no longer has metered rate-limit windows).
func (s *UsageStore) DeleteCoderQuota(ctx context.Context, backend string) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("usage store is not open")
	}
	backend = strings.TrimSpace(backend)
	if backend == "" {
		return fmt.Errorf("coder quota: backend is required")
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM coder_quota WHERE backend = ?`, backend)
	return err
}

// CoderQuotas returns every coder's last quota, by backend.
func (s *UsageStore) CoderQuotas(ctx context.Context) ([]CoderQuotaRow, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("usage store is not open")
	}
	rows, err := s.db.QueryContext(ctx, `SELECT backend, observed_at, data FROM coder_quota ORDER BY backend`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CoderQuotaRow
	for rows.Next() {
		var row CoderQuotaRow
		var observed int64
		var data string
		if err := rows.Scan(&row.Backend, &observed, &data); err != nil {
			return nil, err
		}
		row.ObservedAt = time.UnixMilli(observed).UTC()
		row.Data = []byte(data)
		out = append(out, row)
	}
	return out, rows.Err()
}

// PutCoderQuota saves a coder's quota through the sink, logging rather than returning a failure.
func (s *UsageSink) PutCoderQuota(ctx context.Context, backend string, observedAt time.Time, data []byte) {
	if s == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx = context.WithoutCancel(ctx)
	store, err := s.open(ctx)
	if err == nil {
		err = store.PutCoderQuota(ctx, backend, observedAt, data)
	}
	if err != nil && s.logger != nil {
		s.logger.Warn("coder_quota_record_error", "error", err.Error(), "backend", backend)
	}
}

// UpdateCoderQuota atomically reads, transforms, and writes a coder's quota through the sink,
// logging rather than returning a failure.
func (s *UsageSink) UpdateCoderQuota(ctx context.Context, backend string, fn CoderQuotaTransform) {
	if s == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx = context.WithoutCancel(ctx)
	store, err := s.open(ctx)
	if err == nil {
		err = store.UpdateCoderQuota(ctx, backend, fn)
	}
	if err != nil && s.logger != nil {
		s.logger.Warn("coder_quota_record_error", "error", err.Error(), "backend", backend)
	}
}
