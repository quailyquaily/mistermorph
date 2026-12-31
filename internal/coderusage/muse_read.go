package coderusage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
)

// ErrMuseNoQuota is what a Muse Code quota read says in place of a quota: the allowance is not
// read (ReadMuseQuota says why). It is not a failed read: the quota routes give it as a note
// (IsQuotaNote), not as an error.
var ErrMuseNoQuota = errors.New("muse reports its subscription allowance only in a form this version does not read: run `muse usage` in a terminal")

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

// IsMuseSignInError reports Muse Code saying it has no sign-in: `muse acp` ("log in to Muse
// before opening a session", JSON-RPC error -32000) and the CLI's other commands ("not logged
// in: run `muse login` first"), both as Muse Code 1.5.5 words them.
func IsMuseSignInError(message string) bool {
	message = strings.ToLower(message)
	return strings.Contains(message, "not logged in") ||
		strings.Contains(message, "log in to muse") ||
		strings.Contains(message, "muse login") ||
		strings.Contains(message, "authentication required") ||
		strings.Contains(message, "not authenticated")
}

// ReadMuseQuota is Muse Code's quota read, and it starts no process: it answers ErrMuseNoQuota, a
// quota note, for any installed `muse`. command and env are taken as the other coders' reads take
// them and are not used.
//
// Blocker (2026-12-31, Muse Code 1.5.5): the CLI's own allowance command, `muse usage --json`
// ("Show your subscription allowance (no model turn)"), cannot be started under the lock-down
// every Muse Code process the runtime starts must have: the mandatory environment (MuseEnv) and
// the mandatory `-c` settings (`muse acp -c feature_config.enabled=false ...`, codersessions).
// The settings cannot be given to it: the CLI refuses `-c` around `usage` (before or after the
// subcommand) and exits 2. A process with only half of the lock-down is not started, so the
// command is not run at all, and with it goes the only way to tell a missing sign-in here: a
// session that is not signed in says so when a run opens it (codersessions). The JSON object the
// command prints for a signed-in account was also never seen (no sign-in on the machine this was
// built on), so there is no parser for it either.
//
// A run's tokens are recorded apart from this, from the ACP turn, when the CLI reports them
// (codersessions).
//
// To wire it: a `muse usage` that takes the `-c` settings (or an ACP method for the allowance),
// a captured answer of a signed-in account, and its parser beside ParseGrokUsage.
func ReadMuseQuota(_ context.Context, command string, _ []string) (Quota, error) {
	if strings.TrimSpace(command) == "" {
		return Quota{}, fmt.Errorf("muse executable not found")
	}
	return Quota{}, ErrMuseNoQuota
}
