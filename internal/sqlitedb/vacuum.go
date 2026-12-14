package sqlitedb

import (
	"context"
	"database/sql"
	"fmt"
)

const (
	// DefaultVacuumMinFreeRatio is the default free-page fraction (20%) above which VACUUM runs.
	DefaultVacuumMinFreeRatio = 0.20
	// DefaultVacuumMinFreeBytes is the default free-page byte count (4 MiB) above which VACUUM runs.
	DefaultVacuumMinFreeBytes int64 = 4 << 20
)

// VacuumOptions controls when VacuumIfNeeded runs SQLite VACUUM.
type VacuumOptions struct {
	// MinFreeRatio triggers VACUUM when freelist_count / page_count >= MinFreeRatio.
	// When both MinFreeRatio and MinFreeBytes are zero, DefaultVacuumMinFreeRatio and
	// DefaultVacuumMinFreeBytes are used. Negative disables the ratio trigger.
	MinFreeRatio float64
	// MinFreeBytes triggers VACUUM when freelist_count * page_size >= MinFreeBytes.
	// When both MinFreeRatio and MinFreeBytes are zero, DefaultVacuumMinFreeRatio and
	// DefaultVacuumMinFreeBytes are used. Negative disables the byte trigger.
	MinFreeBytes int64
	// Force runs VACUUM unconditionally, even when free pages are below the threshold.
	Force bool
}

// VacuumResult reports the database page statistics observed before VACUUM and whether VACUUM ran.
type VacuumResult struct {
	PageCount     int64
	FreelistCount int64
	PageSize      int64
	FreeRatio     float64
	FreeBytes     int64
	Vacuumed      bool
}

func (o VacuumOptions) shouldVacuum(pageCount, freelistCount, pageSize int64) bool {
	if o.Force {
		return true
	}
	if pageCount <= 0 || freelistCount <= 0 {
		return false
	}
	minRatio := o.MinFreeRatio
	minBytes := o.MinFreeBytes
	if minRatio == 0 && minBytes == 0 {
		minRatio = DefaultVacuumMinFreeRatio
		minBytes = DefaultVacuumMinFreeBytes
	}
	if minRatio > 0 && float64(freelistCount)/float64(pageCount) >= minRatio {
		return true
	}
	if minBytes > 0 && freelistCount*pageSize >= minBytes {
		return true
	}
	return false
}

// VacuumIfNeeded inspects SQLite's page_count, freelist_count, and page_size PRAGMAs and runs
// VACUUM (outside a transaction, retrying SQLITE_BUSY up to BusyTimeout) when free pages meet
// opts' threshold. After VACUUM succeeds, a best-effort TRUNCATE WAL checkpoint shrinks the WAL.
func VacuumIfNeeded(ctx context.Context, db *sql.DB, opts VacuumOptions) (VacuumResult, error) {
	if db == nil {
		return VacuumResult{}, fmt.Errorf("sqlite database is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var res VacuumResult
	if err := db.QueryRowContext(ctx, "PRAGMA page_count").Scan(&res.PageCount); err != nil {
		return res, fmt.Errorf("read sqlite page_count: %w", err)
	}
	if err := db.QueryRowContext(ctx, "PRAGMA freelist_count").Scan(&res.FreelistCount); err != nil {
		return res, fmt.Errorf("read sqlite freelist_count: %w", err)
	}
	if err := db.QueryRowContext(ctx, "PRAGMA page_size").Scan(&res.PageSize); err != nil {
		return res, fmt.Errorf("read sqlite page_size: %w", err)
	}
	if res.PageCount > 0 {
		res.FreeRatio = float64(res.FreelistCount) / float64(res.PageCount)
	}
	res.FreeBytes = res.FreelistCount * res.PageSize
	if !opts.shouldVacuum(res.PageCount, res.FreelistCount, res.PageSize) {
		return res, nil
	}
	if err := retryBusy(ctx, func() error {
		_, err := db.ExecContext(ctx, "VACUUM")
		return err
	}); err != nil {
		return res, fmt.Errorf("vacuum sqlite database: %w", err)
	}
	res.Vacuumed = true
	// Best-effort WAL truncate so freed pages actually shrink the WAL file on disk.
	_, _ = db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
	return res, nil
}
