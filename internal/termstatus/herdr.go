package termstatus

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const socketTimeout = 250 * time.Millisecond

type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)
type CommandFunc func(ctx context.Context, bin string, args ...string) error

func defaultRunCommand(ctx context.Context, bin string, args ...string) error {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdin = nil
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	return cmd.Run()
}

// ResolveHerdrSocketPaths returns candidate classic Herdr socket paths in priority order.
func ResolveHerdrSocketPaths(getenv func(string) string, homeDir string) []string {
	return resolveHerdrSocketPathsForOS(runtime.GOOS, getenv, homeDir)
}

func resolveHerdrSocketPathsForOS(goos string, getenv func(string) string, homeDir string) []string {
	if getenv == nil {
		return nil
	}
	if p := strings.TrimSpace(getenv("HERDR_SOCKET_PATH")); p != "" {
		return []string{p}
	}
	if p := strings.TrimSpace(getenv("HERDR_SOCKET")); p != "" {
		return []string{p}
	}
	session := strings.TrimSpace(getenv("HERDR_SESSION"))
	var candidates []string
	if goos == "windows" {
		if session != "" {
			candidates = append(candidates, `\\.\pipe\herdr-`+session)
		}
		candidates = append(candidates, `\\.\pipe\herdr`)
	}
	configDir := strings.TrimSpace(getenv("XDG_CONFIG_HOME"))
	if configDir == "" && goos == "windows" {
		configDir = strings.TrimSpace(getenv("APPDATA"))
	}
	if configDir == "" && strings.TrimSpace(homeDir) != "" {
		configDir = filepath.Join(strings.TrimSpace(homeDir), ".config")
	}
	if configDir == "" {
		return candidates
	}
	if session != "" {
		candidates = append(candidates, filepath.Join(configDir, "herdr", "sessions", session, "herdr.sock"))
	}
	candidates = append(candidates, filepath.Join(configDir, "herdr", "herdr.sock"))
	return candidates
}

func herdrCoarseState(state State) (string, bool) {
	switch state {
	case StateWorking:
		return "working", true
	case StateBlocked:
		return "blocked", true
	case StateIdle, StateDone, StateError:
		return "idle", true
	default:
		return "", false
	}
}

func hcCoarseState(state State) (string, bool) {
	switch state {
	case StateWorking:
		return "working", true
	case StateBlocked:
		return "blocked", true
	case StateError:
		return "error", true
	case StateDone:
		return "done", true
	case StateIdle:
		return "idle", true
	default:
		return "", false
	}
}

type jsonRPCEnvelope struct {
	ID      string `json:"id"`
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params"`
}

type herdrReportAgentParams struct {
	PaneID       string `json:"pane_id"`
	Source       string `json:"source"`
	Agent        string `json:"agent"`
	State        string `json:"state"`
	Seq          uint64 `json:"seq"`
	SessionKind  string `json:"session_kind,omitempty"`
	SessionValue string `json:"session_value,omitempty"`
}

type herdrReleaseAgentParams struct {
	PaneID string `json:"pane_id"`
	Source string `json:"source"`
	Agent  string `json:"agent"`
	Seq    uint64 `json:"seq"`
}

type hcTerminalLabelParams struct {
	Terminal string            `json:"terminal"`
	Labels   map[string]string `json:"labels"`
}

func writeSocketJSONLine(dial DialFunc, socketPath string, payload any) error {
	return writeSocketJSONLineWithTimeout(dial, socketPath, payload, socketTimeout)
}

func writeSocketJSONLineWithTimeout(dial DialFunc, socketPath string, payload any, timeout time.Duration) error {
	if dial == nil || strings.TrimSpace(socketPath) == "" {
		return fmt.Errorf("socket unavailable")
	}
	if timeout <= 0 {
		timeout = socketTimeout
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		conn, dialErr := dial(ctx, "unix", socketPath)
		if dialErr != nil {
			errCh <- dialErr
			return
		}
		defer func() { _ = conn.Close() }()

		if ctx.Err() != nil {
			errCh <- ctx.Err()
			return
		}
		_ = conn.SetWriteDeadline(time.Now().Add(timeout))
		_, writeErr := conn.Write(raw)
		errCh <- writeErr
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func sendHerdrReport(
	dial DialFunc,
	runCmd CommandFunc,
	sockets []string,
	binPath string,
	pid int,
	seq uint64,
	paneID string,
	state string,
	topicID string,
) {
	params := herdrReportAgentParams{
		PaneID: paneID,
		Source: AppName,
		Agent:  AppName,
		State:  state,
		Seq:    seq,
	}
	if topicID != "" {
		params.SessionKind = "morph-topic"
		params.SessionValue = topicID
	}
	req := jsonRPCEnvelope{
		ID:      fmt.Sprintf("morph:%d:%d", pid, seq),
		JSONRPC: "2.0",
		Method:  "pane.report_agent",
		Params:  params,
	}
	for _, sock := range sockets {
		if writeSocketJSONLine(dial, sock, req) == nil {
			return
		}
	}
	if binPath == "" || runCmd == nil {
		return
	}
	args := []string{
		"pane", "report-agent", paneID,
		"--source", AppName,
		"--agent", AppName,
		"--state", state,
	}
	if topicID != "" {
		args = append(args, "--session-kind", "morph-topic", "--session-value", topicID)
	}
	ctx, cancel := context.WithTimeout(context.Background(), socketTimeout)
	defer cancel()
	_ = runCmd(ctx, binPath, args...)
}

func sendHerdrRelease(
	dial DialFunc,
	runCmd CommandFunc,
	sockets []string,
	binPath string,
	pid int,
	seq uint64,
	paneID string,
) {
	sendHerdrReleaseWithTimeout(dial, runCmd, sockets, binPath, pid, seq, paneID, socketTimeout)
}

func sendHerdrReleaseWithTimeout(
	dial DialFunc,
	runCmd CommandFunc,
	sockets []string,
	binPath string,
	pid int,
	seq uint64,
	paneID string,
	timeout time.Duration,
) {
	if timeout <= 0 {
		timeout = socketTimeout
	}
	req := jsonRPCEnvelope{
		ID:      fmt.Sprintf("morph:%d:%d", pid, seq),
		JSONRPC: "2.0",
		Method:  "pane.release_agent",
		Params: herdrReleaseAgentParams{
			PaneID: paneID,
			Source: AppName,
			Agent:  AppName,
			Seq:    seq,
		},
	}
	for _, sock := range sockets {
		if writeSocketJSONLineWithTimeout(dial, sock, req, timeout) == nil {
			return
		}
	}
	if binPath == "" || runCmd == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	_ = runCmd(ctx, binPath, "pane", "release-agent", paneID, "--source", AppName, "--agent", AppName)
}

func sendHerdrCoreLabel(
	dial DialFunc,
	socketPath string,
	pid int,
	seq uint64,
	terminalID string,
	topicID string,
	state string,
) {
	sendHerdrCoreLabelWithTimeout(dial, socketPath, pid, seq, terminalID, topicID, state, socketTimeout)
}

func sendHerdrCoreLabelWithTimeout(
	dial DialFunc,
	socketPath string,
	pid int,
	seq uint64,
	terminalID string,
	topicID string,
	state string,
	timeout time.Duration,
) {
	req := jsonRPCEnvelope{
		ID:      fmt.Sprintf("morph:%d:%d", pid, seq),
		JSONRPC: "2.0",
		Method:  "terminal.label",
		Params: hcTerminalLabelParams{
			Terminal: terminalID,
			Labels: map[string]string{
				"morph.topic":  topicID,
				"morph.status": state,
			},
		},
	}
	_ = writeSocketJSONLineWithTimeout(dial, socketPath, req, timeout)
}
