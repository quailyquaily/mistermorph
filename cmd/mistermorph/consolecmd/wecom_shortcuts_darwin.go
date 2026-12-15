package consolecmd

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"golang.org/x/sys/unix"
)

const weComMacSupported = true

// Only called at StartChrome, with its fixed URL. No scripts, tab reads,
// debugging port, executable from PATH, shell, or Chrome command-line flags.
func startWeComChrome(ctx context.Context, target string) (func() error, error) {
	cmd := exec.CommandContext(ctx, "/usr/bin/open", "-a", "/Applications/Google Chrome.app", target)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	if err := cmd.Start(); err != nil {
		return nil, errShortcut
	}
	return cmd.Wait, nil
}

// No shell, arbitrary app names, launch arguments, URL schemes or redirects
// supplied by the user. Rebuild the only permitted URL from digits alone.
func shortcutLaunch(a weComShortcut) ([]string, error) {
	switch a.name {
	case "calculator":
		return []string{"/System/Applications/Calculator.app"}, nil
	case "calendar":
		return []string{"/System/Applications/Calendar.app"}, nil
	case "taobao":
		if m := taobaoItem.FindStringSubmatch(a.arg); m != nil && m[1] == a.arg {
			return []string{"-a", "/Applications/Google Chrome.app", "https://item.taobao.com/item.htm?id=" + m[1]}, nil
		}
	}
	return nil, errShortcut
}

// Called at the one-use grant boundary. Wait for Launch Services only once
// the grant lock is released. Neither a successful start nor a successful
// open request proves that the GUI was visible to the user.
func startMacShortcut(ctx context.Context, paths runtimepaths.Paths, a weComShortcut, shares weComShares) (string, func() error, error) {
	if a.file() {
		home, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(home) || filepath.Clean(home) == "/" {
			return "", nil, errShortcut
		}
		result, err := weComPreview(ctx, home, paths, a, shares)
		return result, nil, err
	}
	switch a.name {
	case "space":
		var stats unix.Statfs_t
		if err := unix.Statfs("/", &stats); err != nil {
			return "", nil, errShortcut
		}
		return fmt.Sprintf("Free disk space: %.1f GiB", float64(stats.Bavail)*float64(stats.Bsize)/(1<<30)), nil, nil
	case "uptime":
		boot, err := unix.SysctlTimeval("kern.boottime")
		if err != nil {
			return "", nil, errShortcut
		}
		return "Uptime: " + time.Since(time.Unix(boot.Sec, 0)).Round(time.Second).String(), nil, nil
	}
	args, err := shortcutLaunch(a)
	if err != nil {
		return "", nil, err
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/open", args...)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	if err := cmd.Start(); err != nil {
		return "", nil, errShortcut
	}
	return "Requested opening " + a.name + " on the Mac.", cmd.Wait, nil
}
