package consolecmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/configstore"
)

func TestRuntimeConfigPollerWaitsForActiveReloadAfterCancel(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	reloadStarted := make(chan struct{})
	releaseReload := make(chan struct{})
	srv := &server{
		cfg: serveConfig{configPath: configPath},
		reloadRuntimeConfigFunc: func() error {
			close(reloadStarted)
			<-releaseReload
			return nil
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	srv.startRuntimeConfigPoller(ctx)
	if err := os.WriteFile(configPath, []byte("llm:\n  model: changed\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(config) error = %v", err)
	}

	select {
	case <-reloadStarted:
	case <-time.After(2 * consoleConfigPollInterval):
		t.Fatal("runtime config reload did not start")
	}
	cancel()
	pollerDone := make(chan struct{})
	go func() {
		srv.runtimeConfigPollerWG.Wait()
		close(pollerDone)
	}()
	select {
	case <-pollerDone:
		t.Fatal("config poller exited before the active reload returned")
	case <-time.After(20 * time.Millisecond):
	}

	close(releaseReload)
	select {
	case <-pollerDone:
	case <-time.After(time.Second):
		t.Fatal("config poller did not exit after the active reload returned")
	}
}

// Since the config moved into agent.db its path names no file, so a poller that looked at the
// file's time never saw a save and the Console kept the models it started with.
func TestRuntimeConfigPollerReloadsAfterAnAgentDBSave(t *testing.T) {
	configPath := configstore.DBConfigPath(t.TempDir())
	if err := configstore.WriteFileBy(configPath, []byte("llm:\n  model: before\n"), configstore.ByConsole); err != nil {
		t.Fatalf("WriteFileBy(before) error = %v", err)
	}
	reloaded := make(chan struct{}, 4)
	srv := &server{
		cfg: serveConfig{configPath: configPath},
		reloadRuntimeConfigFunc: func() error {
			reloaded <- struct{}{}
			return nil
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		srv.runtimeConfigPollerWG.Wait()
	}()
	srv.startRuntimeConfigPoller(ctx)

	select {
	case <-reloaded:
		t.Fatal("reloaded with no save")
	case <-time.After(consoleConfigPollInterval + 200*time.Millisecond):
	}
	if err := configstore.WriteFileBy(configPath, []byte("llm:\n  model: after\n"), configstore.ByConsole); err != nil {
		t.Fatalf("WriteFileBy(after) error = %v", err)
	}
	select {
	case <-reloaded:
	case <-time.After(3 * consoleConfigPollInterval):
		t.Fatal("runtime config did not reload after an agent.db save")
	}
}

func TestConfigReloadRetryBacksOffAndKeepsTheUnappliedConfigPending(t *testing.T) {
	start := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	retry := newConfigReloadRetry("v1", time.Second, 8*time.Second)

	if retry.due("v1", start, false) {
		t.Fatal("due with the applied config")
	}
	if !retry.due("v2", start, false) {
		t.Fatal("not due with a new config")
	}
	// Each failure of the same config doubles the wait, up to the cap.
	now := start
	for i, want := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 8 * time.Second} {
		if got := retry.failed("v2", now); got != want {
			t.Fatalf("wait after failure %d = %s, want %s", i+1, got, want)
		}
		if retry.applied != "v1" {
			t.Fatalf("applied fingerprint after failure %d = %q, want v1", i+1, retry.applied)
		}
		if retry.due("v2", now.Add(want-time.Millisecond), false) {
			t.Fatalf("due before the wait after failure %d passed", i+1)
		}
		now = now.Add(want)
		if !retry.due("v2", now, false) {
			t.Fatalf("not due once the wait after failure %d passed", i+1)
		}
	}

	// A reported save is tried at once, inside the wait.
	retry.failed("v2", now)
	if !retry.due("v2", now, true) {
		t.Fatal("a reported save waited for the backoff")
	}
	// So is a config that changed again, and its backoff starts over.
	retry.failed("v2", now)
	if !retry.due("v3", now, false) {
		t.Fatal("a config that changed again waited for the backoff of the one before")
	}
	if got := retry.failed("v3", now); got != time.Second {
		t.Fatalf("wait after the first failure of a new config = %s, want 1s", got)
	}
	if got := retry.succeeded("v3"); got != 1 {
		t.Fatalf("failed attempts reported on success = %d, want 1", got)
	}
	if retry.due("v3", now.Add(time.Hour), true) {
		t.Fatal("due again after the config was applied")
	}
	// Back at the applied config while a newer one is failing: nothing to apply, and the count
	// starts over.
	retry.due("v4", now, false)
	retry.failed("v4", now)
	if retry.due("v3", now.Add(time.Hour), false) {
		t.Fatal("due with the applied config after another one failed")
	}
	if !retry.due("v4", now.Add(time.Hour), false) || retry.failures != 0 {
		t.Fatalf("failures after returning to the applied config = %d, want 0", retry.failures)
	}
}

// A reload that failed used to be given up: the poller had already taken the new fingerprint as
// seen, so the runtime kept the old config until the file changed once more.
func TestRuntimeConfigPollerRetriesAFailedReloadWithoutAnotherChange(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(configPath, []byte("llm:\n  model: before\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(before) error = %v", err)
	}
	attempts := make(chan int, 8)
	calls := 0
	srv := &server{
		cfg:                       serveConfig{configPath: configPath},
		runtimeConfigPollInterval: 20 * time.Millisecond,
		reloadRuntimeConfigFunc: func() error {
			calls++
			attempts <- calls
			if calls == 1 {
				return errors.New("provider not ready")
			}
			return nil
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		srv.runtimeConfigPollerWG.Wait()
	}()
	srv.startRuntimeConfigPoller(ctx)
	if err := os.WriteFile(configPath, []byte("llm:\n  model: after, and longer\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(after) error = %v", err)
	}

	for want := 1; want <= 2; want++ {
		select {
		case got := <-attempts:
			if got != want {
				t.Fatalf("reload attempt = %d, want %d", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("reload attempt %d did not happen; the config did not change again", want)
		}
	}
	// Applied: the poller is done with this config.
	select {
	case got := <-attempts:
		t.Fatalf("reload attempt %d after the config was applied", got)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestRuntimeConfigPollerBacksOffAReloadThatKeepsFailing(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(configPath, []byte("llm:\n  model: before\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(before) error = %v", err)
	}
	const (
		interval   = 20 * time.Millisecond
		maxBackoff = 160 * time.Millisecond
	)
	var mu sync.Mutex
	var times []time.Time
	srv := &server{
		cfg:                          serveConfig{configPath: configPath},
		runtimeConfigPollInterval:    interval,
		runtimeConfigRetryMaxBackoff: maxBackoff,
		reloadRuntimeConfigFunc: func() error {
			mu.Lock()
			times = append(times, time.Now())
			mu.Unlock()
			return errors.New("config cannot be applied")
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	srv.startRuntimeConfigPoller(ctx)
	if err := os.WriteFile(configPath, []byte("llm:\n  model: after, and longer\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(after) error = %v", err)
	}
	const window = 1200 * time.Millisecond
	time.Sleep(window)
	cancel()
	srv.runtimeConfigPollerWG.Wait()

	mu.Lock()
	defer mu.Unlock()
	// Without backoff the window holds about 60 polls. With it the waits are 20, 40, 80, 160,
	// 160… ms: at most 4 attempts in the first 140ms and then one per 160ms, so no more than 11,
	// and it never stops trying, so there are several.
	if len(times) < 4 || len(times) > 11 {
		t.Fatalf("reload attempts in %s = %d, want 4 to 11", window, len(times))
	}
	// No retry comes sooner than its backoff (the wait is counted from the end of the failed
	// attempt, the times here are starts, and the attempt takes no time).
	wait := interval
	for i := 1; i < len(times); i++ {
		if gap := times[i].Sub(times[i-1]); gap < wait-2*time.Millisecond {
			t.Fatalf("attempt %d came %s after attempt %d, sooner than its %s backoff", i+1, gap, i, wait)
		}
		if wait *= 2; wait > maxBackoff {
			wait = maxBackoff
		}
	}
}
