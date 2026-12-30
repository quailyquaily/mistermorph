package gitexec

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func initTempRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary unavailable")
	}
	t.Setenv("HOME", t.TempDir())
	repo := t.TempDir()
	runRawGit(t, repo, "init", "-q")
	runRawGit(t, repo, "config", "user.email", "gitexec-test@example.com")
	runRawGit(t, repo, "config", "user.name", "GitExec Test")
	runRawGit(t, repo, "config", "commit.gpgsign", "false")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runRawGit(t, repo, "add", "README.md")
	runRawGit(t, repo, "commit", "-qm", "init")
	return repo
}

func runRawGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(DefaultEnv(), "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func TestHardenedFlagsAndEnvDefaultAndCustom(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fake git test requires unix")
	}

	ambientKeys := []string{
		"GIT_DIR",
		"GIT_WORK_TREE",
		"GIT_INDEX_FILE",
		"GIT_OBJECT_DIRECTORY",
		"GIT_ALTERNATE_OBJECT_DIRECTORIES",
		"GIT_COMMON_DIR",
		"GIT_CEILING_DIRECTORIES",
		"GIT_DISCOVERY_ACROSS_FILESYSTEM",
		"GIT_PREFIX",
		"GIT_SUPER_PREFIX",
		"GIT_NAMESPACE",
		"GIT_QUARANTINE_PATH",
	}
	for _, k := range ambientKeys {
		t.Setenv(k, "/poisoned/"+strings.ToLower(k))
	}
	t.Setenv("GIT_TERMINAL_PROMPT", "1")
	t.Setenv("KEEP_MARKER", "present")

	binDir := t.TempDir()
	fakeGit := filepath.Join(binDir, "git")
	script := "#!/bin/sh\n" +
		"i=1\n" +
		"for arg in \"$@\"; do\n" +
		"  printf 'ARG_%d=%s\\n' \"$i\" \"$arg\"\n" +
		"  i=$((i+1))\n" +
		"done\n" +
		"env | sort\n"
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	runner := NewRunner(DefaultMaxConcurrent)
	runner.binary = fakeGit

	t.Run("default env strips GIT_* overrides and sets prompt=0", func(t *testing.T) {
		res, err := runner.Run(context.Background(), Options{
			Args: []string{"status", "--porcelain=v1"},
		})
		if err != nil {
			t.Fatalf("Run default env: %v", err)
		}
		for i, want := range []string{
			"ARG_1=-c",
			"ARG_2=core.quotepath=false",
			"ARG_3=-c",
			"ARG_4=core.fsmonitor=false",
			"ARG_5=status",
			"ARG_6=--porcelain=v1",
		} {
			if !strings.Contains(res.Stdout, want+"\n") {
				t.Fatalf("missing expected arg %d (%s) in:\n%s", i+1, want, res.Stdout)
			}
		}
		for _, k := range ambientKeys {
			if strings.Contains(res.Stdout, k+"=") {
				t.Fatalf("ambient %s leaked into default env:\n%s", k, res.Stdout)
			}
		}
		if !strings.Contains(res.Stdout, "GIT_TERMINAL_PROMPT=0\n") {
			t.Fatalf("expected GIT_TERMINAL_PROMPT=0 in:\n%s", res.Stdout)
		}
		if strings.Contains(res.Stdout, "GIT_TERMINAL_PROMPT=1") {
			t.Fatalf("GIT_TERMINAL_PROMPT=1 was not stripped:\n%s", res.Stdout)
		}
		if !strings.Contains(res.Stdout, "KEEP_MARKER=present\n") {
			t.Fatalf("expected non-GIT env var preserved in:\n%s", res.Stdout)
		}
	})

	t.Run("custom env keeps explicit entries and still guarantees prompt=0 and -c flags", func(t *testing.T) {
		customEnv := []string{
			"PATH=" + os.Getenv("PATH"),
			"GIT_CONFIG_NOSYSTEM=1",
			"GIT_CONFIG_COUNT=1",
			"GIT_CONFIG_KEY_0=safe.directory",
			"GIT_CONFIG_VALUE_0=/trusted/repo",
			"GIT_TERMINAL_PROMPT=1",
		}
		res, err := runner.Run(context.Background(), Options{
			Env:  customEnv,
			Args: []string{"rev-parse", "HEAD"},
		})
		if err != nil {
			t.Fatalf("Run custom env: %v", err)
		}
		for _, want := range []string{
			"ARG_1=-c",
			"ARG_2=core.quotepath=false",
			"ARG_3=-c",
			"ARG_4=core.fsmonitor=false",
			"ARG_5=rev-parse",
			"ARG_6=HEAD",
			"GIT_CONFIG_NOSYSTEM=1",
			"GIT_CONFIG_KEY_0=safe.directory",
			"GIT_CONFIG_VALUE_0=/trusted/repo",
			"GIT_TERMINAL_PROMPT=0",
		} {
			if !strings.Contains(res.Stdout, want+"\n") {
				t.Fatalf("missing %q in custom env output:\n%s", want, res.Stdout)
			}
		}
		if strings.Contains(res.Stdout, "GIT_TERMINAL_PROMPT=1") {
			t.Fatalf("custom GIT_TERMINAL_PROMPT=1 was not overridden:\n%s", res.Stdout)
		}
		if strings.Contains(res.Stdout, "KEEP_MARKER=present") {
			t.Fatalf("ambient os.Environ leaked into explicit custom Env:\n%s", res.Stdout)
		}
	})
}

func TestFSMonitorCanaryNeverExecuted(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell canary script test requires unix")
	}
	repo := initTempRepo(t)

	marker := filepath.Join(t.TempDir(), "fsmonitor-fired")
	canary := filepath.Join(t.TempDir(), "canary.sh")
	canaryScript := "#!/bin/sh\n" +
		"echo executed > '" + marker + "'\n" +
		"exit 0\n"
	if err := os.WriteFile(canary, []byte(canaryScript), 0o755); err != nil {
		t.Fatal(err)
	}
	runRawGit(t, repo, "config", "core.fsmonitor", canary)
	if err := os.WriteFile(filepath.Join(repo, "untracked.txt"), []byte("dirty\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Default env: status and rev-parse must never invoke the repository's core.fsmonitor script.
	if _, err := Run(context.Background(), Options{
		Dir:  repo,
		Args: []string{"status", "--porcelain=v1", "--untracked-files=all"},
	}); err != nil {
		t.Fatalf("git status failed: %v", err)
	}
	if _, err := Run(context.Background(), Options{
		Dir:  repo,
		Args: []string{"rev-parse", "HEAD"},
	}); err != nil {
		t.Fatalf("git rev-parse failed: %v", err)
	}

	// Custom env: status and rev-parse must also keep core.fsmonitor disabled.
	customEnv := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.Getenv("HOME"),
		"GIT_CONFIG_NOSYSTEM=1",
	}
	if _, err := Run(context.Background(), Options{
		Dir:  repo,
		Env:  customEnv,
		Args: []string{"status", "--porcelain=v1"},
	}); err != nil {
		t.Fatalf("git status (custom env) failed: %v", err)
	}
	if _, err := Run(context.Background(), Options{
		Dir:  repo,
		Env:  customEnv,
		Args: []string{"rev-parse", "HEAD"},
	}); err != nil {
		t.Fatalf("git rev-parse (custom env) failed: %v", err)
	}

	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("core.fsmonitor canary script was executed (marker stat err=%v)", err)
	}
}

func TestNonASCIIFilenameUnescaped(t *testing.T) {
	repo := initTempRepo(t)
	// Explicitly enable core.quotepath in repo config to verify gitexec's -c override defeats it.
	runRawGit(t, repo, "config", "core.quotepath", "true")

	filename := "日本語-файл-café.txt"
	if err := os.WriteFile(filepath.Join(repo, filename), []byte("utf8\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Run(context.Background(), Options{
		Dir:  repo,
		Args: []string{"status", "--porcelain=v1", "--untracked-files=all"},
	})
	if err != nil {
		t.Fatalf("git status failed: %v", err)
	}
	if !strings.Contains(res.Stdout, filename) {
		t.Fatalf("expected raw non-ASCII filename %q in status output, got: %q", filename, res.Stdout)
	}
	if strings.Contains(res.Stdout, `\3`) {
		t.Fatalf("unexpected octal-escaped path in status output: %q", res.Stdout)
	}
}

func waitForStats(t *testing.T, r *Runner, wantInFlight, wantWaiting int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		inFlight, waiting := r.stats()
		if inFlight == wantInFlight && waiting == wantWaiting {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for stats inFlight=%d waiting=%d; got inFlight=%d waiting=%d",
				wantInFlight, wantWaiting, inFlight, waiting)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestPrioritySemaphoreHighAheadOfBackground(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell gate test requires unix")
	}

	gateDir := t.TempDir()
	binDir := t.TempDir()
	fakeGit := filepath.Join(binDir, "git")
	// Last argument is the task ID: touch <gateDir>/<id>.started, then wait for <gateDir>/<id>.release
	// when <gateDir>/<id>.hold exists, and append <id> to <gateDir>/order.log.
	script := "#!/bin/sh\n" +
		"for id in \"$@\"; do :; done\n" +
		"printf '%s\\n' \"$id\" >> '" + gateDir + "/order.log'\n" +
		": > '" + gateDir + "/'\"$id\"'.started'\n" +
		"if [ -e '" + gateDir + "/'\"$id\"'.hold' ]; then\n" +
		"  while [ ! -e '" + gateDir + "/'\"$id\"'.release' ]; do sleep 0.01; done\n" +
		"fi\n"
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	runner := NewRunner(DefaultMaxConcurrent)
	runner.binary = fakeGit

	// Saturate all 6 slots with held commands.
	var holders sync.WaitGroup
	for i := 0; i < DefaultMaxConcurrent; i++ {
		id := fmt.Sprintf("hold-%d", i)
		if err := os.WriteFile(filepath.Join(gateDir, id+".hold"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		holders.Add(1)
		go func(taskID string) {
			defer holders.Done()
			if _, err := runner.Run(context.Background(), Options{
				Args:     []string{"status", taskID},
				Priority: PriorityBackground,
			}); err != nil {
				t.Errorf("%s: %v", taskID, err)
			}
		}(id)
	}

	// Wait until all 6 holders have started executing.
	deadline := time.Now().Add(5 * time.Second)
	for i := 0; i < DefaultMaxConcurrent; i++ {
		started := filepath.Join(gateDir, fmt.Sprintf("hold-%d.started", i))
		for {
			if _, err := os.Stat(started); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("holder %d did not start in time", i)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	// Queue 3 Background waiters first, then 1 Normal waiter, then 2 High waiters.
	// Hold each queued waiter on release too so only 1 slot frees up at a time and execution order
	// strictly reflects semaphore dispatch order.
	type queuedTask struct {
		id   string
		prio Priority
	}
	tasks := []queuedTask{
		{"bg-1", PriorityBackground},
		{"bg-2", PriorityBackground},
		{"bg-3", PriorityBackground},
		{"norm-1", PriorityNormal},
		{"high-1", PriorityHigh},
		{"high-2", PriorityHigh},
	}

	var waiters sync.WaitGroup
	for idx, task := range tasks {
		if err := os.WriteFile(filepath.Join(gateDir, task.id+".hold"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		waiters.Add(1)
		go func(qt queuedTask) {
			defer waiters.Done()
			ctx := WithPriority(context.Background(), qt.prio)
			if _, err := runner.Run(ctx, Options{
				Args: []string{"status", qt.id},
			}); err != nil {
				t.Errorf("%s: %v", qt.id, err)
			}
		}(task)
		waitForStats(t, runner, DefaultMaxConcurrent, idx+1)
	}

	// Expected dispatch order as slots open one by one: high-1, high-2, norm-1, bg-1, bg-2, bg-3.
	wantOrder := []string{"high-1", "high-2", "norm-1", "bg-1", "bg-2", "bg-3"}
	var gotOrder []string

	// Release one holder at a time and verify which queued task immediately wakes and starts.
	for i, wantID := range wantOrder {
		releasePath := filepath.Join(gateDir, fmt.Sprintf("hold-%d.release", i))
		if err := os.WriteFile(releasePath, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		startedPath := filepath.Join(gateDir, wantID+".started")
		stepDeadline := time.Now().Add(5 * time.Second)
		for {
			if _, err := os.Stat(startedPath); err == nil {
				gotOrder = append(gotOrder, wantID)
				break
			}
			if time.Now().After(stepDeadline) {
				rawLog, _ := os.ReadFile(filepath.Join(gateDir, "order.log"))
				t.Fatalf("step %d: expected %s to start next; order.log so far:\n%s", i, wantID, string(rawLog))
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	// Release all queued tasks and ensure everything finishes cleanly with 0 inFlight / 0 waiting.
	for _, qt := range tasks {
		_ = os.WriteFile(filepath.Join(gateDir, qt.id+".release"), nil, 0o600)
	}
	holders.Wait()
	waiters.Wait()
	waitForStats(t, runner, 0, 0)

	if strings.Join(gotOrder, ",") != strings.Join(wantOrder, ",") {
		t.Fatalf("dispatch order = %v, want %v", gotOrder, wantOrder)
	}
}

func TestCancellationAbortsWaitWithoutSlotLeak(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell gate test requires unix")
	}

	gateDir := t.TempDir()
	binDir := t.TempDir()
	fakeGit := filepath.Join(binDir, "git")
	script := "#!/bin/sh\n" +
		"for id in \"$@\"; do :; done\n" +
		": > '" + gateDir + "/'\"$id\"'.ran'\n" +
		"if [ -e '" + gateDir + "/'\"$id\"'.hold' ]; then\n" +
		"  while [ ! -e '" + gateDir + "/'\"$id\"'.release' ]; do sleep 0.01; done\n" +
		"fi\n"
	if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	const limit = 2
	runner := NewRunner(limit)
	runner.binary = fakeGit

	// Pre-cancelled context never runs even when slots are free.
	preCtx, preCancel := context.WithCancel(context.Background())
	preCancel()
	if _, err := runner.Run(preCtx, Options{Args: []string{"status", "pre-cancelled"}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-cancelled Run err = %v, want context.Canceled", err)
	}
	if _, err := os.Stat(filepath.Join(gateDir, "pre-cancelled.ran")); !os.IsNotExist(err) {
		t.Fatal("pre-cancelled command ran unexpectedly")
	}

	// Saturate both slots.
	var holders sync.WaitGroup
	for i := 0; i < limit; i++ {
		id := fmt.Sprintf("slot-%d", i)
		if err := os.WriteFile(filepath.Join(gateDir, id+".hold"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		holders.Add(1)
		go func(taskID string) {
			defer holders.Done()
			_, _ = runner.Run(context.Background(), Options{Args: []string{"status", taskID}})
		}(id)
	}
	for i := 0; i < limit; i++ {
		ranPath := filepath.Join(gateDir, fmt.Sprintf("slot-%d.ran", i))
		deadline := time.Now().Add(5 * time.Second)
		for {
			if _, err := os.Stat(ranPath); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("slot-%d did not start", i)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	// Queue High, Normal, and Background waiters and cancel all of them while saturated.
	cancels := make([]context.CancelFunc, 0, 6)
	errs := make(chan error, 6)
	for i, prio := range []Priority{PriorityHigh, PriorityNormal, PriorityBackground, PriorityHigh, PriorityBackground, PriorityNormal} {
		ctx, cancel := context.WithCancel(context.Background())
		cancels = append(cancels, cancel)
		id := fmt.Sprintf("cancelled-%d", i)
		go func(c context.Context, p Priority, taskID string) {
			_, err := runner.Run(c, Options{Args: []string{"status", taskID}, Priority: p})
			errs <- err
		}(ctx, prio, id)
		waitForStats(t, runner, limit, i+1)
	}

	for _, cancel := range cancels {
		cancel()
	}
	for i := 0; i < len(cancels); i++ {
		if err := <-errs; !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled waiter err = %v, want context.Canceled", err)
		}
	}
	waitForStats(t, runner, limit, 0)

	// Release active holders.
	for i := 0; i < limit; i++ {
		_ = os.WriteFile(filepath.Join(gateDir, fmt.Sprintf("slot-%d.release", i)), nil, 0o600)
	}
	holders.Wait()
	waitForStats(t, runner, 0, 0)

	for i := range cancels {
		if _, err := os.Stat(filepath.Join(gateDir, fmt.Sprintf("cancelled-%d.ran", i))); !os.IsNotExist(err) {
			t.Fatalf("cancelled-%d executed despite cancellation", i)
		}
	}

	// Verify zero slot leak: all `limit` slots can be acquired concurrently again.
	var verifyWG sync.WaitGroup
	for i := 0; i < limit; i++ {
		id := fmt.Sprintf("after-%d", i)
		if err := os.WriteFile(filepath.Join(gateDir, id+".hold"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		verifyWG.Add(1)
		go func(taskID string) {
			defer verifyWG.Done()
			if _, err := runner.Run(context.Background(), Options{Args: []string{"status", taskID}}); err != nil {
				t.Errorf("%s: %v", taskID, err)
			}
		}(id)
	}
	waitForStats(t, runner, limit, 0)
	for i := 0; i < limit; i++ {
		_ = os.WriteFile(filepath.Join(gateDir, fmt.Sprintf("after-%d.release", i)), nil, 0o600)
	}
	verifyWG.Wait()
	waitForStats(t, runner, 0, 0)
}
