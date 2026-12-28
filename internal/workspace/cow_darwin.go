//go:build darwin

package workspace

import (
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

type cowProbeEntry struct {
	ok bool
	at time.Time
}

const cowProbeTTL = 5 * time.Minute

var (
	cowProbeMu    sync.Mutex
	cowProbeCache = map[uint64]cowProbeEntry{}
)

// probeCOW reports whether clonefile(2) Copy-on-Write is supported on worktreesRoot's filesystem.
func probeCOW(worktreesRoot string) bool {
	if err := os.MkdirAll(worktreesRoot, 0o700); err != nil {
		return false
	}
	var st unix.Stat_t
	if err := unix.Stat(worktreesRoot, &st); err != nil {
		return false
	}
	return probeCOWDevice(worktreesRoot, uint64(st.Dev))
}

// canTryCOW reports whether src and worktreesRoot share a filesystem that supports clonefile(2).
func canTryCOW(worktreesRoot, src string) bool {
	if err := os.MkdirAll(worktreesRoot, 0o700); err != nil {
		return false
	}
	var wSt, sSt unix.Stat_t
	if err := unix.Stat(worktreesRoot, &wSt); err != nil {
		return false
	}
	if err := unix.Lstat(src, &sSt); err != nil {
		return false
	}
	if uint64(wSt.Dev) != uint64(sSt.Dev) {
		return false
	}
	return probeCOWDevice(worktreesRoot, uint64(wSt.Dev))
}

func probeCOWDevice(worktreesRoot string, dev uint64) bool {
	cowProbeMu.Lock()
	defer cowProbeMu.Unlock()

	now := time.Now()
	if cached, found := cowProbeCache[dev]; found && now.Sub(cached.at) < cowProbeTTL {
		return cached.ok
	}

	ok := runDarwinCOWProbe(worktreesRoot)
	cowProbeCache[dev] = cowProbeEntry{ok: ok, at: now}
	return ok
}

func runDarwinCOWProbe(worktreesRoot string) bool {
	probeDir, err := os.MkdirTemp(worktreesRoot, ".cow-probe-*")
	if err != nil {
		return false
	}
	defer func() { _ = os.RemoveAll(probeDir) }()
	if err := os.Chmod(probeDir, 0o700); err != nil {
		return false
	}

	srcPath := filepath.Join(probeDir, "src")
	if err := os.WriteFile(srcPath, make([]byte, 4096), 0o600); err != nil {
		return false
	}
	dstPath := filepath.Join(probeDir, "dst")
	return unix.Clonefile(srcPath, dstPath, unix.CLONE_NOFOLLOW) == nil
}

// cloneRegularFileCOW clones a regular file src to a non-existent staging path dst using clonefile(2).
func cloneRegularFileCOW(src, dst string, mode os.FileMode) error {
	if err := unix.Clonefile(src, dst, unix.CLONE_NOFOLLOW); err != nil {
		return err
	}
	if err := os.Chmod(dst, mode.Perm()); err != nil {
		_ = os.Remove(dst)
		return err
	}
	return nil
}
