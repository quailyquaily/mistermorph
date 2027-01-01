package builtin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/proctrack"
	"github.com/quailyquaily/mistermorph/internal/shellenv"
	"github.com/quailyquaily/mistermorph/internal/toolparams"
	"github.com/quailyquaily/mistermorph/internal/userwait"
)

type shellExecutionPayload struct {
	ExitCode        int    `json:"exit_code"`
	StdoutTruncated bool   `json:"stdout_truncated"`
	StderrTruncated bool   `json:"stderr_truncated"`
	Stdout          string `json:"stdout"`
	Stderr          string `json:"stderr"`
	// LeftRunning reports a keep_running command that was still running when its timeout ended
	// the call: it was not stopped, it has no exit code (ExitCode is -1), and Stdout and Stderr
	// are what it had printed by then.
	LeftRunning bool `json:"left_running,omitempty"`
}

type shellToolCommon struct {
	ToolName        string
	DefaultTimeout  time.Duration
	MaxOutputBytes  int
	Roots           pathroots.PathRoots
	DenyPaths       []string
	DenyTokens      []string
	InjectedEnvVars []shellenv.InjectedEnvVar
}

type shellInvocation struct {
	Command string
	CWD     string
	Timeout time.Duration
	// Keep leaves what the command starts running after the run ends (keep_running); otherwise
	// the run stops it then (internal/proctrack).
	Keep bool
}

type shellRunnerSpec struct {
	Program                    string
	ArgsPrefix                 []string
	BuildEnv                   func(injected []shellenv.InjectedEnvVar) []string
	TokenBoundary              func(byte) bool
	MatchDeniedPath            func(cmd string, denyPaths []string) (string, bool)
	StreamOutput               bool
	EmitChunk                  func(ctx context.Context, stream, text string)
	TimeoutExitCode            int
	ReturnObservationOnFailure bool
	// OnStart, when set, gets the pid of the started program.
	OnStart func(pid int)
}

type shellStreamWriter struct {
	stream  string
	dst     io.Writer
	emit    func(stream, text string)
	pending [3]byte
	nPend   int
}

func (w *shellStreamWriter) Write(p []byte) (int, error) {
	n, err := w.dst.Write(p)
	if len(p) > 0 && w.emit != nil {
		var buf []byte
		if w.nPend == 0 {
			buf = p
		} else {
			buf = make([]byte, 0, w.nPend+len(p))
			buf = append(buf, w.pending[:w.nPend]...)
			buf = append(buf, p...)
		}
		ready, rem := splitUTF8StreamChunk(buf)
		w.nPend = copy(w.pending[:], rem)
		if len(ready) > 0 {
			text := string(bytes.ToValidUTF8(ready, []byte("\n[non-utf8 output]\n")))
			if strings.TrimSpace(text) != "" {
				w.emit(w.stream, text)
			}
		}
	}
	return n, err
}

// Flush drops any trailing incomplete UTF-8 rune bytes remaining at pipe EOF rather than
// emitting U+FFFD or a non-utf8 marker for a cut stream tail.
func (w *shellStreamWriter) Flush() {
	w.nPend = 0
}

// shellDetachGate stands between a kept command's output pipe and its capture. Until the call
// lets go of the command (detach) it passes writes on; after that it drops them, so the command
// can keep printing without anyone reading the capture while it is written. The lock makes detach
// wait for a write in flight.
type shellDetachGate struct {
	mu       sync.Mutex
	dst      io.Writer
	detached bool
}

func (g *shellDetachGate) Write(p []byte) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.detached {
		return len(p), nil
	}
	return g.dst.Write(p)
}

func (g *shellDetachGate) detach() {
	g.mu.Lock()
	g.detached = true
	g.mu.Unlock()
}

type shellFailureKind int

const (
	shellFailureNone shellFailureKind = iota
	shellFailureExit
	shellFailureTimeout
	shellFailureExec
)

func prepareShellInvocation(ctx context.Context, params map[string]any, common shellToolCommon, spec shellRunnerSpec) (shellInvocation, error) {

	params, paramErr := toolparams.Normalize(common.ToolName, params, nil)
	if paramErr != nil {
		return shellInvocation{}, paramErr
	}
	cmdStr, _ := params["command"].(string)
	cmdStr = strings.TrimSpace(cmdStr)
	if cmdStr == "" {
		return shellInvocation{}, fmt.Errorf("missing required param: command")
	}

	var err error
	cmdStr, err = expandShellPathAliases(pathroots.Resolve(ctx, common.Roots), cmdStr, spec.TokenBoundary)
	if err != nil {
		return shellInvocation{}, err
	}

	if err := validateShellCommandAllowed(cmdStr, common, spec); err != nil {
		return shellInvocation{}, err
	}

	cwd, _ := params["cwd"].(string)
	cwd, err = resolveShellCWD(ctx, common.Roots, strings.TrimSpace(cwd))
	if err != nil {
		return shellInvocation{}, err
	}

	timeout := common.DefaultTimeout
	if v, ok := params["timeout_seconds"]; ok {
		if secs, ok := asFloat64(v); ok && secs > 0 {
			timeout = time.Duration(secs * float64(time.Second))
		}
	}

	keep, _ := asBool(params["keep_running"])
	return shellInvocation{
		Command: cmdStr,
		CWD:     cwd,
		Timeout: timeout,
		Keep:    keep,
	}, nil
}

func validateShellCommandAllowed(cmdStr string, common shellToolCommon, spec shellRunnerSpec) error {
	if spec.MatchDeniedPath != nil {
		if offending, ok := spec.MatchDeniedPath(cmdStr, EffectiveDenyPaths(common.DenyPaths)); ok {
			return fmt.Errorf("%s command references denied path %q (configure via tools.%s.deny_paths)", common.ToolName, offending, common.ToolName)
		}
	}
	if offending, ok := bashCommandDeniedTokens(cmdStr, common.DenyTokens); ok {
		return fmt.Errorf("%s command references denied token %q", common.ToolName, offending)
	}
	return nil
}

func executeShellCommand(ctx context.Context, params map[string]any, common shellToolCommon, spec shellRunnerSpec) (string, error) {
	inv, err := prepareShellInvocation(ctx, params, common, spec)
	if err != nil {
		return "", err
	}
	payload, failureKind, err := runShellCommand(ctx, common, spec, inv)
	if err != nil {
		observation := formatShellObservation(payload)
		if failureKind == shellFailureExit || spec.ReturnObservationOnFailure {
			return observation, err
		}
		return "", err
	}
	return formatShellObservation(payload), nil
}

// runShellCommand runs the command and waits for it to end or for inv.Timeout of active time.
//
// A command that is still running at the timeout is killed with its process group, unless the call
// asked to keep it running (inv.Keep): then the timeout only ends the call. The command and its
// group are left alone, the payload holds what it had printed and LeftRunning, and there is no
// error. Cancelling ctx while the call waits kills the command either way.
func runShellCommand(ctx context.Context, common shellToolCommon, spec shellRunnerSpec, inv shellInvocation) (shellExecutionPayload, shellFailureKind, error) {
	runCtx, cancel := userwait.WithActiveTimeout(ctx, inv.Timeout)
	defer cancel()

	// A kept command is not tied to the timeout, nor to ctx once the call has let go of it: only
	// kept.kill stops it, and the call uses that for a ctx cancelled while it still waits.
	// (The cancel function sits in a struct because the goroutine that waits for the command
	// releases it, which may be after this function returns.)
	cmdCtx := runCtx
	var kept struct{ kill context.CancelFunc }
	if inv.Keep {
		cmdCtx, kept.kill = context.WithCancel(context.WithoutCancel(ctx))
	}

	args := append(append([]string(nil), spec.ArgsPrefix...), inv.Command)
	cmd := exec.CommandContext(cmdCtx, spec.Program, args...)
	configureShellProcess(cmd)
	if inv.CWD != "" {
		cmd.Dir = inv.CWD
	}
	if spec.BuildEnv != nil {
		cmd.Env = spec.BuildEnv(common.InjectedEnvVars)
	}
	if extra := shellenv.ExtraEnv(ctx); len(extra) > 0 {
		if cmd.Env == nil {
			cmd.Env = os.Environ()
		}
		cmd.Env = shellenv.AppendExtraEnv(ctx, cmd.Env)
	}
	// The run's tags let it find what the command leaves running (internal/proctrack).
	if proctrack.RunID(ctx) != "" {
		if cmd.Env == nil {
			cmd.Env = os.Environ()
		}
		cmd.Env = proctrack.ShellEnv(ctx, cmd.Env, agent.ToolActivityID(ctx))
	}

	resolvedRoots := pathroots.Resolve(ctx, common.Roots)
	stdout := newShellStreamCapture(shellCaptureConfig{
		ToolName:     common.ToolName,
		StreamName:   "stdout",
		Budget:       common.MaxOutputBytes,
		FileCacheDir: resolvedRoots.FileCacheDir,
	})
	defer stdout.Close()
	stderr := newShellStreamCapture(shellCaptureConfig{
		ToolName:     common.ToolName,
		StreamName:   "stderr",
		Budget:       common.MaxOutputBytes,
		FileCacheDir: resolvedRoots.FileCacheDir,
	})
	defer stderr.Close()

	emit := streamEmitter(spec, ctx)
	stdoutWriter := &shellStreamWriter{stream: "stdout", dst: stdout, emit: emit}
	stderrWriter := &shellStreamWriter{stream: "stderr", dst: stderr, emit: emit}
	cmd.Stdout = stdoutWriter
	cmd.Stderr = stderrWriter
	var gates []*shellDetachGate
	if inv.Keep {
		stdoutGate := &shellDetachGate{dst: stdoutWriter}
		stderrGate := &shellDetachGate{dst: stderrWriter}
		cmd.Stdout, cmd.Stderr = stdoutGate, stderrGate
		gates = []*shellDetachGate{stdoutGate, stderrGate}
	}
	cmd.WaitDelay = 100 * time.Millisecond
	leftRunning := false
	// stopped: the timeout or a cancelled ctx killed the command. A kept command only ever is
	// stopped by a cancelled ctx; one that ends by itself as its timeout fires reports its exit.
	stopped := func() bool { return runCtx.Err() != nil }
	err := cmd.Start()
	if err != nil {
		if kept.kill != nil {
			kept.kill()
		}
	} else {
		agent.RecordWorkerProcess(ctx, spec.Program, cmd.Process.Pid)
		proctrack.AddRoot(ctx, proctrack.Root{PID: cmd.Process.Pid, Kind: proctrack.KindShell, Program: common.ToolName, ActivityID: agent.ToolActivityID(ctx), Keep: inv.Keep})
		if spec.OnStart != nil {
			spec.OnStart(cmd.Process.Pid)
		}
		if !inv.Keep {
			err = cmd.Wait()
		} else {
			// This goroutine lives as long as the command: after a detach it keeps reading the
			// command's output (into the gates, which drop it), so the command never blocks on a
			// full pipe, and it reaps the command when it exits.
			waited := make(chan error, 1)
			cancelled := false
			stopped = func() bool { return cancelled }
			go func() {
				waitErr := cmd.Wait()
				kept.kill() // releases the context; the command is gone
				waited <- waitErr
			}()
			select {
			case err = <-waited:
			case <-runCtx.Done():
				if ctx.Err() != nil {
					// The run was cancelled, not timed out: stop the command as for any other.
					cancelled = true
					kept.kill()
					err = <-waited
				} else {
					for _, gate := range gates {
						gate.detach()
					}
					// The command may have ended just as the timeout fired; its output is
					// complete then, and it is reported as ended.
					select {
					case err = <-waited:
					default:
						leftRunning = true
					}
				}
			}
		}
	}
	stdoutWriter.Flush()
	stderrWriter.Flush()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	if leftRunning {
		stdoutText, stdoutTruncated := stdout.Finalize()
		stderrText, stderrTruncated := stderr.Finalize()
		return shellExecutionPayload{
			ExitCode:        -1,
			StdoutTruncated: stdoutTruncated,
			StderrTruncated: stderrTruncated,
			Stdout:          stdoutText,
			Stderr:          stderrText,
			LeftRunning:     true,
		}, shellFailureNone, nil
	}

	exitCode := 0
	failureKind := shellFailureNone
	if err != nil {
		switch {
		case stopped():
			exitCode = spec.TimeoutExitCode
			failureKind = shellFailureTimeout
			err = fmt.Errorf("%s timed out after %s", common.ToolName, inv.Timeout)
		case isExitError(err):
			exitCode = exitCodeFromError(err)
			failureKind = shellFailureExit
		default:
			exitCode = -1
			failureKind = shellFailureExec
		}
	}

	stdoutText, stdoutTruncated := stdout.Finalize()
	stderrText, stderrTruncated := stderr.Finalize()
	payload := shellExecutionPayload{
		ExitCode:        exitCode,
		StdoutTruncated: stdoutTruncated,
		StderrTruncated: stderrTruncated,
		Stdout:          stdoutText,
		Stderr:          stderrText,
	}
	if err == nil {
		return payload, shellFailureNone, nil
	}
	if failureKind == shellFailureExit {
		err = fmt.Errorf("%s exited with code %d", common.ToolName, exitCode)
	}
	return payload, failureKind, err
}

func streamEmitter(spec shellRunnerSpec, ctx context.Context) func(stream, text string) {
	if !spec.StreamOutput || spec.EmitChunk == nil {
		return nil
	}
	return func(stream, text string) {
		spec.EmitChunk(ctx, stream, text)
	}
}

func resolveShellCWD(ctx context.Context, roots pathroots.PathRoots, raw string) (string, error) {
	roots = pathroots.Resolve(ctx, roots)
	raw = strings.TrimSpace(raw)
	if raw == "" {
		if workspaceDir := strings.TrimSpace(roots.WorkspaceDir); workspaceDir != "" {
			return workspaceDir, nil
		}
		return "", nil
	}
	raw = pathutil.ExpandHomePath(raw)
	alias, rest := detectPathAlias(raw)
	if alias != "" {
		return resolveAliasedPath(roots, alias, rest, false)
	}
	if filepath.IsAbs(raw) {
		return filepath.Abs(filepath.Clean(raw))
	}
	if workspaceDir := strings.TrimSpace(roots.WorkspaceDir); workspaceDir != "" {
		return filepath.Abs(filepath.Join(workspaceDir, raw))
	}
	return pathutil.ExpandHomePath(raw), nil
}

func expandShellPathAliases(roots pathroots.PathRoots, cmd string, isBoundary func(byte) bool) (string, error) {
	var err error
	cmd, err = replaceAliasTokenInCommand(cmd, "workspace_dir", strings.TrimSpace(roots.WorkspaceDir), isBoundary)
	if err != nil {
		return "", err
	}
	cmd, err = replaceAliasTokenInCommand(cmd, "file_cache_dir", strings.TrimSpace(roots.FileCacheDir), isBoundary)
	if err != nil {
		return "", err
	}
	cmd, err = replaceAliasTokenInCommand(cmd, "file_state_dir", strings.TrimSpace(roots.FileStateDir), isBoundary)
	if err != nil {
		return "", err
	}
	return cmd, nil
}

func formatShellObservation(payload shellExecutionPayload) string {
	var out strings.Builder
	fmt.Fprintf(&out, "exit_code: %d\n", payload.ExitCode)
	fmt.Fprintf(&out, "stdout_truncated: %t\n", payload.StdoutTruncated)
	fmt.Fprintf(&out, "stderr_truncated: %t\n", payload.StderrTruncated)
	if payload.LeftRunning {
		out.WriteString(shellLeftRunningLine + "\n")
	}
	out.WriteString("stdout:\n")
	out.WriteString(payload.Stdout)
	out.WriteString("\n\nstderr:\n")
	out.WriteString(payload.Stderr)
	return out.String()
}

// shellLeftRunningLine is the observation line of a keep_running command its timeout did not stop
// (shellExecutionPayload.LeftRunning). It is written only for such a call.
const shellLeftRunningLine = "left_running: true (the timeout ended this call; the command was not stopped and is still running, so there is no exit code, and the output below is what it had printed by then)"

// ShellResult is how a bash or powershell call ended and what it printed, read back from its
// observation (ParseShellObservation). Stdout and Stderr are as captured: StdoutTruncated and
// StderrTruncated report that the tool's output limit (max_output_bytes) cut the stream there.
type ShellResult struct {
	ExitCode        int
	Stdout          string
	Stderr          string
	StdoutTruncated bool
	StderrTruncated bool
	// LeftRunning reports a keep_running command its timeout did not stop: the call ended without
	// an error, the command is still running, and ExitCode (-1) is not an exit code.
	LeftRunning bool
}

// IsShellTool reports whether a tool is one whose observation ParseShellObservation reads.
func IsShellTool(name string) bool {
	switch strings.TrimSpace(name) {
	case "bash", "powershell":
		return true
	}
	return false
}

// ParseShellObservation reads a bash or powershell call's observation: the text
// formatShellObservation writes (and the elevation hint bash may add after it), or the result
// envelope of a command bash ran as a subtask. It reports false for anything else, such as a call
// refused before it ran or output a guard blocked.
//
// toolError is the error the call failed with ("" for none). The engine ends a failed call's
// observation with "error: <that error>" for the model; that framing is not something the command
// printed, so it is left out of the result. Only that ending is removed: the same words printed by
// the command stay.
func ParseShellObservation(observation, toolError string) (ShellResult, bool) {
	if payload, ok := parseShellSubtaskObservation(observation); ok {
		return shellResultFromPayload(payload), true
	}
	text := trimEngineToolError(observation, toolError)
	text = strings.TrimSuffix(text, "\n\n"+sudoElevationHint)
	var payload shellExecutionPayload
	rest, ok := cutShellObservationLine(text, "exit_code: ", func(v string) (err error) {
		_, err = fmt.Sscanf(v, "%d", &payload.ExitCode)
		return err
	})
	if ok {
		rest, ok = cutShellObservationLine(rest, "stdout_truncated: ", func(v string) error {
			payload.StdoutTruncated = v == "true"
			return nil
		})
	}
	if ok {
		rest, ok = cutShellObservationLine(rest, "stderr_truncated: ", func(v string) error {
			payload.StderrTruncated = v == "true"
			return nil
		})
	}
	if !ok {
		return ShellResult{}, false
	}
	if after, found := strings.CutPrefix(rest, shellLeftRunningLine+"\n"); found {
		payload.LeftRunning = true
		rest = after
	}
	rest, ok = strings.CutPrefix(rest, "stdout:\n")
	if !ok {
		return ShellResult{}, false
	}
	// The stderr heading is the last one: what the command printed to stdout may hold the same
	// text, and stderr is the part people read for the cause.
	cut := strings.LastIndex(rest, "\n\nstderr:\n")
	if cut < 0 {
		return ShellResult{}, false
	}
	payload.Stdout = rest[:cut]
	payload.Stderr = rest[cut+len("\n\nstderr:\n"):]
	return shellResultFromPayload(payload), true
}

// engineToolErrorHeading starts what the engine adds to a failed call's observation
// (agent.Engine.executeFoundTool).
const engineToolErrorHeading = "\n\nerror: "

// redactionMarker matches what Guard writes in place of a secret ("[redacted]", "[redacted_jwt]").
var redactionMarker = regexp.MustCompile(`\[redacted[a-z_]*\]`)

// trimEngineToolError removes the engine's "error: <toolError>" ending from a failed call's
// observation. Guard may have redacted the observation after the engine wrote it, so an ending
// that is toolError with secrets replaced by redaction markers counts too. Any other text, and an
// observation with no such ending, is returned whole.
func trimEngineToolError(observation, toolError string) string {
	whole := observation
	// Events carry the error trimmed; the engine wrote it as it was.
	toolError = strings.TrimSpace(toolError)
	if toolError == "" {
		return observation
	}
	observation = strings.TrimRight(observation, " \t\r\n")
	if text, ok := strings.CutSuffix(observation, engineToolErrorHeading+toolError); ok {
		return text
	}
	if !redactionMarker.MatchString(observation) {
		return whole
	}
	// The ending starts at one of the headings; the command's own output may hold the heading too,
	// so take the first (longest) ending that reads as the error.
	for from := 0; ; {
		at := strings.Index(observation[from:], engineToolErrorHeading)
		if at < 0 {
			return whole
		}
		at += from
		if isRedactionOf(observation[at+len(engineToolErrorHeading):], toolError) {
			return observation[:at]
		}
		from = at + 1
	}
}

// isRedactionOf reports whether redacted is original with some parts replaced by redaction
// markers: at least one marker, and the text around the markers is original's, in order, from its
// first character to its last.
func isRedactionOf(redacted, original string) bool {
	parts := redactionMarker.Split(redacted, -1)
	if len(parts) < 2 {
		return false
	}
	last := len(parts) - 1
	rest, ok := strings.CutPrefix(original, parts[0])
	if !ok {
		return false
	}
	for _, part := range parts[1:last] {
		at := strings.Index(rest, part)
		if at < 0 {
			return false
		}
		rest = rest[at+len(part):]
	}
	return strings.HasSuffix(rest, parts[last])
}

func cutShellObservationLine(text, prefix string, read func(string) error) (string, bool) {
	rest, ok := strings.CutPrefix(text, prefix)
	if !ok {
		return "", false
	}
	line, rest, ok := strings.Cut(rest, "\n")
	if !ok || read(strings.TrimSpace(line)) != nil {
		return "", false
	}
	return rest, true
}

func parseShellSubtaskObservation(observation string) (shellExecutionPayload, bool) {
	text := strings.TrimSpace(observation)
	if !strings.HasPrefix(text, "{") {
		return shellExecutionPayload{}, false
	}
	var envelope struct {
		OutputSchema string          `json:"output_schema"`
		Output       json.RawMessage `json:"output"`
	}
	if json.Unmarshal([]byte(text), &envelope) != nil || envelope.OutputSchema != "subtask.bash.result.v1" {
		return shellExecutionPayload{}, false
	}
	var payload struct {
		shellExecutionPayload
		ExitCode *int `json:"exit_code"`
	}
	if json.Unmarshal(envelope.Output, &payload) != nil || payload.ExitCode == nil {
		return shellExecutionPayload{}, false
	}
	payload.shellExecutionPayload.ExitCode = *payload.ExitCode
	return payload.shellExecutionPayload, true
}

func shellResultFromPayload(payload shellExecutionPayload) ShellResult {
	return ShellResult{
		ExitCode:        payload.ExitCode,
		Stdout:          payload.Stdout,
		Stderr:          payload.Stderr,
		StdoutTruncated: payload.StdoutTruncated,
		StderrTruncated: payload.StderrTruncated,
		LeftRunning:     payload.LeftRunning,
	}
}

// shellTimeoutParamDescription is the shell tools' timeout_seconds parameter. It states the
// timeout a call gets when it leaves the parameter out: the tool's configured default.
func shellTimeoutParamDescription(defaultTimeout time.Duration) string {
	const base = "Optional timeout in seconds."
	if defaultTimeout <= 0 {
		return base
	}
	seconds := strconv.FormatFloat(defaultTimeout.Seconds(), 'f', -1, 64)
	return base + " Defaults to " + seconds + "s when omitted."
}

// keepRunningParamDescription is the shell tools' keep_running parameter.
const keepRunningParamDescription = "Optional. Set true when what this command starts must keep running after your reply: a dev server, a tunnel or a watcher the user asked for, or an app or browser window it opens (xdg-open, open). Start a server in the background with its output redirected (e.g. `npm run dev > /tmp/dev.log 2>&1 &`). Without it, processes the command leaves running are stopped when the task ends. With it, a command still running when timeout_seconds is reached is not stopped either: the call returns the output so far and says the command was left running."

// addKeepRunningParam offers keep_running where leftover processes are stopped.
func addKeepRunningParam(schema map[string]any) {
	if !proctrack.Supported {
		return
	}
	schema["properties"].(map[string]any)["keep_running"] = map[string]any{
		"type":        "boolean",
		"description": keepRunningParamDescription,
	}
}
