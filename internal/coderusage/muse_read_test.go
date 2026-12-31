package coderusage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestMuseEnvSetsTheMandatoryVariables(t *testing.T) {
	want := []string{
		"MUSE_NO_AUTO_UPDATE=1",
		"TBH_DISABLE_FEATURE_CONFIG=1",
		"TBH_DISABLE_TELEMETRY=1",
		"MUSE_EXPERIMENTAL_REMOTE_MSP=0",
		"MUSE_EXPERIMENTAL_EXTERNAL_DOOR=0",
		"MUSE_EXPERIMENTAL_MUSE_SERVICE=0",
		"MUSE_EXPERIMENTAL_LOCAL_SESSION_MESSAGING=0",
		"MUSE_EXPERIMENTAL_CUA=0",
	}
	in := []string{"PATH=/bin", "MUSE_NO_AUTO_UPDATE=0", "MUSE_EXPERIMENTAL_CUA=1", "HOME=/h", "MUSE_NO_AUTO_UPDATE=", "MUSE_HOME=/kept"}
	got := MuseEnv(in)
	if !slices.Equal(got, append([]string{"PATH=/bin", "HOME=/h", "MUSE_HOME=/kept"}, want...)) {
		t.Fatalf("MuseEnv = %q", got)
	}
	if len(in) != 6 || in[1] != "MUSE_NO_AUTO_UPDATE=0" {
		t.Fatalf("MuseEnv changed its input: %q", in)
	}
	// nil is the process's environment, not an empty one.
	t.Setenv("MM_MUSE_ENV_PROBE", "here")
	t.Setenv("TBH_DISABLE_TELEMETRY", "0")
	got = MuseEnv(nil)
	if !slices.Contains(got, "MM_MUSE_ENV_PROBE=here") || slices.Contains(got, "TBH_DISABLE_TELEMETRY=0") {
		t.Fatalf("MuseEnv(nil) = %q", got)
	}
	for _, entry := range want {
		if !slices.Contains(got, entry) {
			t.Fatalf("MuseEnv(nil) lacks %s", entry)
		}
	}
}

func TestIsMuseSignInError(t *testing.T) {
	for text, want := range map[string]bool{
		"muse usage: not logged in: run `muse login` first": true,
		"log in to Muse before opening a session":           true,
		"Authentication required":                           true,
		"session 0000 not found":                            false,
		"Invalid params: this session offers no mode `x`":   false,
		"": false,
	} {
		if got := IsMuseSignInError(text); got != want {
			t.Errorf("IsMuseSignInError(%q) = %v, want %v", text, got, want)
		}
	}
}

// ReadMuseQuota starts no process: `muse usage` cannot carry the mandatory `-c` settings, so the
// read answers its note without running the CLI, whatever the CLI would have said.
func TestReadMuseQuotaStartsNoProcess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script stand-in")
	}
	if _, err := ReadMuseQuota(context.Background(), " ", nil); err == nil || !strings.Contains(err.Error(), "muse executable not found") {
		t.Fatalf("no command: %v", err)
	}
	dir := t.TempDir()
	seen := filepath.Join(dir, "seen")
	command := filepath.Join(dir, "muse")
	for _, tc := range []struct{ name, body string }{
		{name: "not logged in", body: "echo 'muse usage: not logged in: run `muse login` first' >&2; exit 1"},
		{name: "an answer", body: `printf '{"plan":"x","usedPercent":12}\n'`},
		{name: "a failure", body: "exit 3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + seen + "'\n" + tc.body + "\n"
			if err := os.WriteFile(command, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			for _, env := range [][]string{nil, {"PATH=/usr/bin:/bin", "HOME=" + dir}} {
				quota, err := ReadMuseQuota(context.Background(), command, env)
				if !errors.Is(err, ErrMuseNoQuota) || len(quota.Windows) != 0 || quota.Backend != "" {
					t.Fatalf("quota = %+v, err = %v: want ErrMuseNoQuota and no quota", quota, err)
				}
				if !IsQuotaNote(err) || ShouldClearSavedQuota(err) {
					t.Fatalf("IsQuotaNote(%v) = %v, ShouldClearSavedQuota = %v", err, IsQuotaNote(err), ShouldClearSavedQuota(err))
				}
			}
			if raw, err := os.ReadFile(seen); !os.IsNotExist(err) {
				t.Fatalf("muse was started with %q (%v): the quota read may start no muse process", raw, err)
			}
		})
	}
}

func TestMuseUsageHost(t *testing.T) {
	if got := Host(BackendMuse); got != "muse-code" {
		t.Fatalf("Host(muse) = %q, want muse-code", got)
	}
	hosts := map[string]string{}
	for _, backend := range Backends {
		host := Host(backend)
		if other, taken := hosts[host]; taken {
			t.Fatalf("%s and %s share the usage host %q", backend, other, host)
		}
		hosts[host] = backend
	}
}
