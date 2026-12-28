//go:build linux

package workspace

import (
	"fmt"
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

// probeCOW reports whether FICLONE Copy-on-Write is supported on worktreesRoot's filesystem.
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

// canTryCOW reports whether src and worktreesRoot share a filesystem that supports FICLONE.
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

	ok := runLinuxCOWProbe(worktreesRoot)
	cowProbeCache[dev] = cowProbeEntry{ok: ok, at: now}
	return ok
}

func runLinuxCOWProbe(worktreesRoot string) bool {
	probeDir, err := os.MkdirTemp(worktreesRoot, ".cow-probe-*")
	if err != nil {
		return false
	}
	defer func() { _ = os.RemoveAll(probeDir) }()
	if err := os.Chmod(probeDir, 0o700); err != nil {
		return false
	}

	srcFile, err := os.OpenFile(filepath.Join(probeDir, "src"), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return false
	}
	defer func() { _ = srcFile.Close() }()
	buf := make([]byte, 4096)
	if n, err := srcFile.Write(buf); err != nil || n != len(buf) {
		return false
	}

	dstFile, err := os.OpenFile(filepath.Join(probeDir, "dst"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return false
	}
	defer func() { _ = dstFile.Close() }()

	return unix.IoctlFileClone(int(dstFile.Fd()), int(srcFile.Fd())) == nil
}

// cloneRegularFileCOW clones a regular file src to a non-existent staging path dst using FICLONE.
func cloneRegularFileCOW(src, dst string, mode os.FileMode) error {
	srcFD, err := unix.Open(src, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(srcFD) }()

	var st unix.Stat_t
	if err := unix.Fstat(srcFD, &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return fmt.Errorf("source is not a regular file: %s", src)
	}

	dstFile, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode.Perm())
	if err != nil {
		return err
	}
	if cloneErr := unix.IoctlFileClone(int(dstFile.Fd()), srcFD); cloneErr != nil {
		_ = dstFile.Close()
		_ = os.Remove(dst)
		return cloneErr
	}
	if chmodErr := dstFile.Chmod(mode.Perm()); chmodErr != nil {
		_ = dstFile.Close()
		_ = os.Remove(dst)
		return chmodErr
	}
	if closeErr := dstFile.Close(); closeErr != nil {
		_ = os.Remove(dst)
		return closeErr
	}
	return nil
}
