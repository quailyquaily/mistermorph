//go:build unix

package sqlitedb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// The helper modes of TestLockProbeHelper, which the tests below run in a child process. A lock
// this process holds never conflicts with its own requests, so only another process can tell
// whether the lock is still there.
const (
	lockProbeEnv = "MISTERMORPH_SQLITEDB_LOCK_PROBE"
	lockProbeDB  = "MISTERMORPH_SQLITEDB_LOCK_PROBE_DB"

	// probeExclusive asks for the lock SQLite takes to have the database file to itself.
	probeExclusive = "exclusive"
	// probeOpenClose opens the database with SQLite and closes it, as a stray external tool would.
	probeOpenClose = "open-close"
)

// SQLite's unix locking: every connection holds a read lock on these bytes of the database file
// (the SHARED range) and takes a write lock on them for EXCLUSIVE. A WAL connection keeps its
// SHARED lock for as long as it is open, and that lock is what stops another process, when it
// closes its own connection, from concluding it was the last one, checkpointing and deleting the
// -wal file.
const (
	sqliteSharedFirst = 0x40000000 + 2
	sqliteSharedSize  = 510
)

func TestLockProbeHelper(t *testing.T) {
	mode := os.Getenv(lockProbeEnv)
	if mode == "" {
		t.Skip("helper for the lock tests; runs only in their child process")
	}
	path := os.Getenv(lockProbeDB)
	switch mode {
	case probeExclusive:
		file, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		defer func() { _ = file.Close() }()
		lock := syscall.Flock_t{Type: syscall.F_WRLCK, Start: sqliteSharedFirst, Len: sqliteSharedSize}
		err = syscall.FcntlFlock(file.Fd(), syscall.F_SETLK, &lock)
		switch {
		case err == nil:
			fmt.Println("probe: locked")
		case errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EACCES):
			fmt.Println("probe: busy")
		default:
			t.Fatalf("fcntl: %v", err)
		}
	case probeOpenClose:
		db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?_pragma=busy_timeout(0)")
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		var n int
		if err := db.QueryRow("SELECT count(*) FROM items").Scan(&n); err != nil {
			t.Fatalf("read: %v", err)
		}
		if err := db.Close(); err != nil {
			t.Fatalf("close: %v", err)
		}
		fmt.Println("probe: closed")
	default:
		t.Fatalf("unknown probe mode %q", mode)
	}
}

// runLockProbe runs TestLockProbeHelper in a child process and returns what it printed.
func runLockProbe(t *testing.T, mode, path string) string {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestLockProbeHelper$", "-test.v")
	cmd.Env = append(os.Environ(), lockProbeEnv+"="+mode, lockProbeDB+"="+path)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("lock probe %s: %v\n%s", mode, err, out)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "probe: "); ok {
			return rest
		}
	}
	t.Fatalf("lock probe %s printed no result:\n%s", mode, out)
	return ""
}

// Opening a database this process already has open must not release the locks the open
// connections hold. On unix, closing any descriptor of a file releases every lock the process has
// on it, so Open may not open and close a file that exists.
func TestOpenExistingKeepsProcessLocks(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.db")
	first, err := OpenWithOptions(ctx, path, testMigrations, Options{Durable: true})
	if err != nil {
		t.Fatalf("OpenWithOptions() error = %v", err)
	}
	t.Cleanup(func() { _ = first.Close() })
	// A connection that has read the database holds its SHARED lock until it closes; keep one out
	// of the pool so the pool cannot retire it.
	conn, err := first.Conn(ctx)
	if err != nil {
		t.Fatalf("Conn() error = %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if _, err := conn.ExecContext(ctx, `INSERT INTO items (text) VALUES ('held')`); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if got := runLockProbe(t, probeExclusive, path); got != "busy" {
		t.Fatalf("exclusive lock from another process = %q before the second open, want busy", got)
	}

	second, err := OpenWithOptions(ctx, path, testMigrations, Options{Durable: true})
	if err != nil {
		t.Fatalf("second OpenWithOptions() error = %v", err)
	}
	t.Cleanup(func() { _ = second.Close() })

	if got := runLockProbe(t, probeExclusive, path); got != "busy" {
		t.Fatalf("exclusive lock from another process = %q after the second open, want busy: the open dropped this process's locks", got)
	}
	if err := second.Close(); err != nil {
		t.Fatalf("close second: %v", err)
	}
	if got := runLockProbe(t, probeExclusive, path); got != "busy" {
		t.Fatalf("exclusive lock from another process = %q after the second pool closed, want busy", got)
	}
}

// What the daemon relies on when something else opens its database: a process that opens and
// closes the database while this one has it open, and has opened it a second time, leaves the
// -wal file and the events in it alone. (TestOpenExistingKeepsProcessLocks is the test that
// fails when Open drops the locks; this one states the outcome that must hold.)
func TestOpenExistingKeepsWALFromExternalClose(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.db")
	first, err := OpenWithOptions(ctx, path, testMigrations, Options{Durable: true})
	if err != nil {
		t.Fatalf("OpenWithOptions() error = %v", err)
	}
	t.Cleanup(func() { _ = first.Close() })
	conn, err := first.Conn(ctx)
	if err != nil {
		t.Fatalf("Conn() error = %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if _, err := conn.ExecContext(ctx, `INSERT INTO items (text) VALUES ('held')`); err != nil {
		t.Fatalf("insert: %v", err)
	}
	wal := path + "-wal"
	before, err := os.Stat(wal)
	if err != nil || before.Size() == 0 {
		t.Fatalf("stat %s = %v, %v; want a WAL with frames", wal, before, err)
	}

	second, err := OpenWithOptions(ctx, path, testMigrations, Options{Durable: true})
	if err != nil {
		t.Fatalf("second OpenWithOptions() error = %v", err)
	}
	t.Cleanup(func() { _ = second.Close() })

	if got := runLockProbe(t, probeOpenClose, path); got != "closed" {
		t.Fatalf("external open and close = %q, want closed", got)
	}
	after, err := os.Stat(wal)
	if err != nil {
		t.Fatalf("the WAL is gone after another process opened and closed the database: %v", err)
	}
	if !os.SameFile(before, after) || after.Size() == 0 {
		t.Fatalf("the WAL was replaced or emptied by another process (size %d)", after.Size())
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO items (text) VALUES ('after')`); err != nil {
		t.Fatalf("insert after the external close: %v", err)
	}
	if got := countItems(t, second); got != 3 {
		t.Fatalf("items = %d, want 3", got)
	}
}
