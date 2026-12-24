// Package sqlitedb opens the SQLite databases mistermorph keeps under its state directory. It uses
// modernc.org/sqlite, a pure-Go build of SQLite, so release builds stay CGO_ENABLED=0.
package sqlitedb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/fsstore"

	_ "modernc.org/sqlite"
)

// BusyTimeout is how long a connection waits for another connection, in this process or another,
// to release a lock before a statement fails with SQLITE_BUSY.
const BusyTimeout = 10 * time.Second

// Migration is one step of a database's schema. Steps run in order, each once, and the database
// records how many have run in PRAGMA user_version. A released step must never change: add a new one.
type Migration struct {
	// Name says what the step does; it appears in errors.
	Name string
	// SQL runs first, when set. It may hold several statements.
	SQL string
	// Apply runs after SQL, when set, for steps that move data.
	Apply func(ctx context.Context, tx *sql.Tx) error
}

// Options change how Open configures the database.
type Options struct {
	// Durable makes every commit reach the disk before it returns (synchronous=FULL). Without it a
	// commit survives a crash of the process but may be lost on power loss (synchronous=NORMAL).
	Durable bool
}

// Open opens the database at path, creating it and its directory when missing, and applies the
// migrations it has not run yet. The file is readable only by its owner, since it can hold private
// messages. The database uses WAL, so readers do not block the writer, and every transaction
// begins IMMEDIATE, so two writers wait for each other instead of failing on a lock upgrade.
func Open(ctx context.Context, path string, migrations []Migration) (*sql.DB, error) {
	return OpenWithOptions(ctx, path, migrations, Options{})
}

// OpenWithOptions is Open with Options.
func OpenWithOptions(ctx context.Context, path string, migrations []Migration, opts Options) (*sql.DB, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, fmt.Errorf("sqlite database path is required")
	}
	path = filepath.Clean(path)
	if err := fsstore.EnsureDir(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := createPrivate(path); err != nil {
		return nil, err
	}

	db, err := sql.Open("sqlite", dsn(path, opts))
	if err != nil {
		return nil, fmt.Errorf("open sqlite database: %w", err)
	}
	if err := migrateRetryingBusy(ctx, db, migrations); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return db, nil
}

// createPrivate creates the database file when it is missing. SQLite creates the file with the
// process umask and gives the -wal and -shm files the same mode as the database, so creating it
// first with the owner-only mode is enough to keep all three private.
//
// A file that exists is left alone, and must be: on unix, closing any descriptor of a file
// releases every POSIX lock the process holds on it, whichever descriptor took them. Opening and
// closing a database this process already has open would silently drop the SHARED lock its
// connections hold, and SQLite, which tracks its locks per process, would never take it again.
// Another process could then get the file to itself while this one still writes to it. The close
// in the create case is safe: a file that did not exist a moment ago has no connection of this
// process on it, so there is no lock to drop. Two openers racing to create it both end with the
// same empty file.
func createPrivate(path string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat sqlite database: %w", err)
	}
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("create sqlite database: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("create sqlite database: %w", err)
	}
	return nil
}

// migrateRetryingBusy runs migrate, trying again while it fails with SQLITE_BUSY, for up to
// BusyTimeout. While another connection switches a new file to WAL, SQLite can report BUSY at
// once without waiting out busy_timeout. A failed attempt rolls back, and user_version says which
// steps ran, so trying again is safe.
func migrateRetryingBusy(ctx context.Context, db *sql.DB, migrations []Migration) error {
	return retryBusy(ctx, func() error {
		return migrate(ctx, db, migrations)
	})
}

func retryBusy(ctx context.Context, fn func() error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	deadline := time.Now().Add(BusyTimeout)
	wait := 5 * time.Millisecond
	for {
		err := fn()
		if err == nil || !IsBusy(err) || time.Now().After(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(wait):
		}
		wait = min(2*wait, 200*time.Millisecond)
	}
}

func dsn(path string, opts Options) string {
	synchronous := "NORMAL"
	if opts.Durable {
		synchronous = "FULL"
	}
	query := url.Values{}
	query.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", BusyTimeout.Milliseconds()))
	query.Add("_pragma", "journal_mode(WAL)")
	query.Add("_pragma", "synchronous("+synchronous+")")
	query.Add("_pragma", "foreign_keys(1)")
	query.Set("_txlock", "immediate")
	return "file:" + filepath.ToSlash(path) + "?" + query.Encode()
}

func migrate(ctx context.Context, db *sql.DB, migrations []Migration) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Read the version inside the transaction: another process may have migrated while this one
	// waited for the lock.
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	if version > len(migrations) {
		return fmt.Errorf("schema version %d is newer than this build, which knows %d", version, len(migrations))
	}
	if version == len(migrations) {
		return nil
	}
	for i := version; i < len(migrations); i++ {
		step := migrations[i]
		if strings.TrimSpace(step.SQL) != "" {
			if _, err := tx.ExecContext(ctx, step.SQL); err != nil {
				return fmt.Errorf("migration %d (%s): %w", i+1, step.Name, err)
			}
		}
		if step.Apply != nil {
			if err := step.Apply(ctx, tx); err != nil {
				return fmt.Errorf("migration %d (%s): %w", i+1, step.Name, err)
			}
		}
	}
	// PRAGMA takes no bound parameters; the value is an int this code computed.
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", len(migrations))); err != nil {
		return fmt.Errorf("write schema version: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration: %w", err)
	}
	return nil
}

// IsBusy reports whether err is SQLite's SQLITE_BUSY (or an extended code of it).
func IsBusy(err error) bool {
	var coded interface{ Code() int }
	return errors.As(err, &coded) && coded.Code()&0xff == 5
}

// IsNoRows reports whether err is sql.ErrNoRows.
func IsNoRows(err error) bool {
	return errors.Is(err, sql.ErrNoRows)
}
