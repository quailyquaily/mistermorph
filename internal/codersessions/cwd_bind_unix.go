//go:build unix

package codersessions

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"golang.org/x/sys/unix"
)

// bindProcessCWD verifies that abs still points to expected without following symlinks and, on
// Linux, returns /proc/self/fd/<fd> so cmd.Start() chdirs directly into the verified directory fd.
func bindProcessCWD(cmd *exec.Cmd, abs string, expected os.FileInfo) (string, func(), error) {
	if err := verifyBoundCWD(abs, expected); err != nil {
		return "", nil, err
	}
	fd, err := unix.Open(abs, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", nil, fmt.Errorf("open coder cwd %q: %w", abs, err)
	}
	f := os.NewFile(uintptr(fd), abs)
	finfo, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return "", nil, fmt.Errorf("stat coder cwd %q: %w", abs, err)
	}
	if !finfo.IsDir() || !os.SameFile(expected, finfo) {
		_ = f.Close()
		return "", nil, fmt.Errorf("coder cwd %q changed directory identity", abs)
	}
	cleanup := func() {
		runtime.KeepAlive(f)
		_ = f.Close()
	}
	if runtime.GOOS == "linux" && filepath.IsAbs(cmd.Path) {
		procDir := fmt.Sprintf("/proc/self/fd/%d", f.Fd())
		if pinfo, err := os.Stat(procDir); err == nil && os.SameFile(expected, pinfo) {
			return procDir, cleanup, nil
		}
	}
	return abs, cleanup, nil
}
