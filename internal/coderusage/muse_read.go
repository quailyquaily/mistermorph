package coderusage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// MuseReadTimeout bounds `muse usage --json`.
const MuseReadTimeout = 30 * time.Second

// What a Muse Code quota read says in place of a quota. Each is a state of the CLI, not a failed
// read: the quota routes give them as notes (IsQuotaNote), not as errors.
var (
	// ErrMuseSignIn says Muse Code has no sign-in: `muse usage --json` prints
	// "muse usage: not logged in: run `muse login` first" on stderr and exits 1 with nothing on
	// stdout (Muse Code 1.5.5, 2026-12-31).
	ErrMuseSignIn = errors.New("muse is not signed in: run `muse login` in a terminal, then try again")
	// ErrMuseNoQuota says the CLI answered, and that the answer is not read here. See ReadMuseQuota.
	ErrMuseNoQuota = errors.New("muse reports its subscription allowance only in a form this version does not read: run `muse usage` in a terminal")
)

// museMandatoryEnv is set for every Muse Code process the runtime starts, over whatever the
// environment held: no self-update (the launcher's hourly check starts curl children, which
// would also keep an idle session from being put to sleep), no remotely fetched feature
// configuration, no telemetry, and none of the experimental remote, cross-device, cross-session
// or computer-use surfaces.
var museMandatoryEnv = []string{
	"MUSE_NO_AUTO_UPDATE=1",
	"TBH_DISABLE_FEATURE_CONFIG=1",
	"TBH_DISABLE_TELEMETRY=1",
	"MUSE_EXPERIMENTAL_REMOTE_MSP=0",
	"MUSE_EXPERIMENTAL_EXTERNAL_DOOR=0",
	"MUSE_EXPERIMENTAL_MUSE_SERVICE=0",
	"MUSE_EXPERIMENTAL_LOCAL_SESSION_MESSAGING=0",
	"MUSE_EXPERIMENTAL_CUA=0",
}

// MuseEnv returns env (the process's own when nil) with Muse Code's mandatory variables set,
// replacing any value env had for them.
func MuseEnv(env []string) []string {
	if env == nil {
		env = os.Environ()
	}
	fixed := make(map[string]bool, len(museMandatoryEnv))
	for _, entry := range museMandatoryEnv {
		name, _, _ := strings.Cut(entry, "=")
		fixed[name] = true
	}
	out := make([]string, 0, len(env)+len(museMandatoryEnv))
	for _, entry := range env {
		if name, _, _ := strings.Cut(entry, "="); fixed[name] {
			continue
		}
		out = append(out, entry)
	}
	return append(out, museMandatoryEnv...)
}

// IsMuseSignInError reports Muse Code saying it has no sign-in: `muse usage` ("not logged in:
// run `muse login` first") and `muse acp` ("log in to Muse before opening a session", JSON-RPC
// error -32000), both as Muse Code 1.5.5 words them.
func IsMuseSignInError(message string) bool {
	message = strings.ToLower(message)
	return strings.Contains(message, "not logged in") ||
		strings.Contains(message, "log in to muse") ||
		strings.Contains(message, "muse login") ||
		strings.Contains(message, "authentication required") ||
		strings.Contains(message, "not authenticated")
}

// ReadMuseQuota asks Muse Code for its subscription allowance: `muse usage --json` ("Show your
// subscription allowance (no model turn)"), started with the mandatory Muse environment. It
// never returns a quota yet:
//
// Blocker (2026-12-31, Muse Code 1.5.5): the JSON object the command prints for a signed-in
// account could not be seen. The machine this was built on has no Muse sign-in (no
// ~/.config/muse/auth.json), where the command prints only "muse usage: not logged in: run `muse
// login` first" on stderr and exits 1; neither `muse usage --help` nor the CLI's shipped texts
// describe the object's fields. Reading it would mean guessing names, units (percent or count)
// and reset times, so a signed-in answer is reported as ErrMuseNoQuota and no window is stored.
// A missing sign-in is ErrMuseSignIn. Both are quota notes. A run's tokens are recorded apart
// from this, from the ACP turn, when the CLI reports them (codersessions).
//
// To wire it: capture `muse usage --json` of a signed-in account, write its parser beside
// ParseGrokUsage, and return the Quota here.
func ReadMuseQuota(ctx context.Context, command string, env []string) (Quota, error) {
	if strings.TrimSpace(command) == "" {
		return Quota{}, fmt.Errorf("muse executable not found")
	}
	ctx, cancel := context.WithTimeout(ctx, MuseReadTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, command, "usage", "--json")
	cmd.Env = MuseEnv(env)
	// The read is about the account, not a folder.
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	} else {
		cmd.Dir = os.TempDir()
	}
	cmd.WaitDelay = time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &limitedWriter{buf: &stdout, limit: 1 << 20}
	cmd.Stderr = &limitedWriter{buf: &stderr, limit: 4096}
	err := cmd.Run()
	if err == nil {
		return Quota{}, ErrMuseNoQuota
	}
	if ctx.Err() == context.DeadlineExceeded {
		return Quota{}, fmt.Errorf("muse usage did not answer in %s", MuseReadTimeout)
	}
	detail := strings.TrimSpace(stderr.String())
	if detail == "" {
		detail = strings.TrimSpace(stdout.String())
	}
	if IsMuseSignInError(detail) {
		return Quota{}, ErrMuseSignIn
	}
	if detail == "" {
		return Quota{}, fmt.Errorf("muse usage: %w", err)
	}
	if len(detail) > 300 {
		detail = detail[:300]
	}
	return Quota{}, fmt.Errorf("muse usage: %s", detail)
}
