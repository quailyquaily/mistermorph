//go:build darwin || linux

package coderusage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestGrokDashboardCompleteUTF8(t *testing.T) {
	for _, input := range []string{"", "ascii", "│", "𐍈", "\x80", "│x"} {
		if n := grokDashboardCompleteUTF8([]byte(input)); n != len(input) {
			t.Errorf("complete %q: accepted %d of %d bytes", input, n, len(input))
		}
	}
	for _, input := range []string{"│", "𐍈"} {
		for i := 1; i < len(input); i++ {
			if n := grokDashboardCompleteUTF8([]byte("prefix" + input[:i])); n != len("prefix") {
				t.Errorf("partial %q at byte %d: accepted %d bytes", input, i, n)
			}
		}
	}
}

func TestReadGrokDashboardUsage(t *testing.T) {
	for _, key := range append(append([]string{"REQUEST_METHOD"}, grokProxyKeys...), grokNoProxyKeys...) {
		t.Setenv(key, "")
	}
	t.Setenv("HTTPS_PROXY", "http://proxy.fixture.invalid:3128")
	t.Setenv("NO_PROXY", "private.fixture.invalid")
	for _, mode := range []string{"usage", "unsafe prompt", "hung modal"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			command := filepath.Join(dir, "grok")
			ready := filepath.Join(dir, "submitted")
			// This exercises the real PTY, including cursor rewrites and a loading frame.
			const helper = `#!/bin/sh
[ "$HTTPS_PROXY" = 'http://proxy.fixture.invalid:3128' ] &&
  [ "$NO_PROXY" = 'private.fixture.invalid,localhost,127.0.0.1,::1,[::1]' ] || exit 19
if [ "$*" = 'usage --json' ]; then
  printf '%s\n' "Error: can't show your plan's usage here yet" >&2
  exit 1
fi
[ "$1" = --no-memory ] && [ "$2" = --leader-socket ] && [ "$4" = dashboard ] && [ "$#" = 4 ] || exit 20
[ "$TZ" = UTC ] && [ "$TERM" = xterm-256color ] && [ "$PWD" -ef "$HOME" ] || exit 21
stty -echo -icanon min 1 time 0 -icrnl || exit 22
printf '\033[2J\033[H+ New Agent            Resume Session'
[ "$(dd bs=1 count=6 2>/dev/null)" = /usage ] || exit 23
if [ "$MODE" = 'unsafe prompt' ]; then
  printf '\033[2J\033[HUnknown command /usage'
else
  printf '\033[3;1H/usage View usage'
fi
[ "$(dd bs=1 count=1 2>/dev/null)" = "$(printf '\r')" ] || exit 24
: > "$HOME/submitted"
printf '\033[2J\033[H│ Usage limit │\033[2;1H│ Loading usage… │'
if [ "$MODE" = 'usage' ]; then
  printf '\033[2;1H\033[2K│ Weekly limit (Fixture Plan) │\033[3;1H│ ███░░░ '
  printf '27%% │\033[4;1H│ │\033[5;1H│ Resets: %s │' "$RESET"
fi
exec sleep 60
`
			if err := os.WriteFile(command, []byte(helper), 0o700); err != nil {
				t.Fatal(err)
			}
			reset := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Minute)
			limit := 5 * time.Second
			if mode != "usage" {
				limit = time.Second
			}
			ctx, cancel := context.WithTimeout(context.Background(), limit)
			defer cancel()
			q, err := ReadGrokQuota(ctx, command, []string{"HOME=" + dir, "PATH=/usr/bin:/bin", "MODE=" + mode, "RESET=" + reset.Format("January 2, 15:04")})
			_, submitted := os.Stat(ready)
			switch mode {
			case "usage":
				if err != nil || submitted != nil || q.Plan != "Fixture Plan" || len(q.Windows) != 1 || *q.Windows[0].UsedPercent != 27 || q.Windows[0].ResetsAt != reset.Format(time.RFC3339) {
					t.Fatalf("quota = %+v, error = %v, submitted = %v", q, err, submitted)
				}
			case "unsafe prompt":
				if !errors.Is(err, ErrGrokNoUsageHere) || !errors.Is(submitted, os.ErrNotExist) {
					t.Fatalf("read should not have submitted /usage: %v, %v", err, submitted)
				}
			case "hung modal":
				if err == nil || IsQuotaNote(err) || submitted != nil || len(q.Windows) != 0 {
					t.Fatalf("expected a bounded failed read: %+v, %v, %v", q, err, submitted)
				}
			}
		})
	}
}
