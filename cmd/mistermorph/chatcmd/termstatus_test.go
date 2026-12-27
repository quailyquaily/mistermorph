package chatcmd

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/taskruntime"
	"github.com/quailyquaily/mistermorph/internal/chatcommands"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/taskdomain"
	"github.com/quailyquaily/mistermorph/internal/termstatus"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/spf13/cobra"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *lockedBuffer) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Reset()
}

func TestBuildChatResumeArgvPreservesExplicitSessionFlags(t *testing.T) {
	root := &cobra.Command{Use: "morph"}
	root.PersistentFlags().String("config", "", "")
	root.PersistentFlags().String("state-dir", "", "")

	chat := New(Dependencies{})
	root.AddCommand(chat)

	root.SetArgs([]string{
		"chat",
		"--config", "/etc/morph/config.yaml",
		"--state-dir", "/var/lib/morph",
		"--runtime-url", "http://127.0.0.1:8787",
		"--profile", "kimi",
		"--provider", "openai",
		"--model", "gpt-5.4",
		"--workspace", "/work/repo",
		"--no-workspace",
		"--api-key", "sk-do-not-leak",
		"--max-steps", "32",
		"--topic", "old_cli_topic",
	})
	chat.RunE = func(_ *cobra.Command, _ []string) error { return nil }
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	got := buildChatResumeArgv("/usr/local/bin/morph", chat, "t_active")
	want := []string{
		"/usr/local/bin/morph", "chat",
		"--config", "/etc/morph/config.yaml",
		"--state-dir", "/var/lib/morph",
		"--runtime-url", "http://127.0.0.1:8787",
		"--profile", "kimi",
		"--provider", "openai",
		"--model", "gpt-5.4",
		"--workspace", "/work/repo",
		"--no-workspace",
		"--topic", "t_active",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("buildChatResumeArgv() = %v, want %v", got, want)
	}
	for _, arg := range got {
		if strings.Contains(arg, "sk-do-not-leak") {
			t.Fatalf("resume argv leaked --api-key: %v", got)
		}
	}

	noTopic := buildChatResumeArgv("/usr/local/bin/morph", chat, "")
	for _, arg := range noTopic {
		if arg == "--topic" || arg == "old_cli_topic" {
			t.Fatalf("expected empty activeTopicID to omit --topic, got %v", noTopic)
		}
	}
}

func TestChatModelTermStatusLifecycleAndBubbleTeaIsolation(t *testing.T) {
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	var tty lockedBuffer
	r := termstatus.New(termstatus.Options{
		Getenv: func(k string) string {
			if k == "TERM" {
				return "xterm-256color"
			}
			return ""
		},
		TTY: &tty,
	})

	m := newChatModel(nil)
	m.width, m.height = 40, 20
	m.termStatus = r

	// Startup -> idle.
	_ = m.Init()
	if got := tty.String(); got != "\x1b]7501;state=idle:app=morph\x1b\\" {
		t.Fatalf("after Init() = %q, want idle", got)
	}

	// Turn start -> working ("Thinking...").
	tty.Reset()
	_, _ = m.Update(thinkingMsg{on: true, message: "waiting for model"})
	if got := tty.String(); got != "\x1b]7501;state=working:app=morph:msg="+b64("Thinking...")+"\x1b\\" {
		t.Fatalf("after thinking start = %q", got)
	}

	// Active tool with plan progress -> working + progress + tool summary.
	tty.Reset()
	_, _ = m.Update(thinkingMsg{on: true, message: "bash · go test ./...", tool: true, progress: termstatus.Progress(50)})
	if got := tty.String(); got != "\x1b]7501;state=working:app=morph:progress=50:msg="+b64("bash · go test ./...")+"\x1b\\" {
		t.Fatalf("after tool progress = %q", got)
	}

	// Guard approval -> blocked:kind=permission.
	tty.Reset()
	_, _ = m.Update(approvalMsg{record: guard.ApprovalRecord{ID: "ap1", ToolName: "bash", ActionSummaryRedacted: "$ rm -rf build"}})
	if !strings.HasPrefix(tty.String(), "\x1b]7501;state=blocked:kind=permission:app=morph:msg=") {
		t.Fatalf("after approvalMsg = %q, want blocked:kind=permission", tty.String())
	}
	_, _ = m.Update(approvalClearedMsg{})

	// ask_user / coder question -> blocked:kind=question.
	tty.Reset()
	qPrompt := newQuestionPrompt("local:1", taskruntime.UserQuestion{Text: "Which branch?"}, time.Time{})
	_, _ = m.Update(promptOpenMsg{prompt: qPrompt})
	if got := tty.String(); got != "\x1b]7501;state=blocked:kind=question:app=morph:msg="+b64("Which branch?")+"\x1b\\" {
		t.Fatalf("after question prompt = %q", got)
	}
	_, _ = m.Update(promptExpiredMsg{key: "local:1"})

	// Elevated command password -> blocked:kind=auth.
	tty.Reset()
	ePrompt := newElevationPrompt("local:2", "apt-get update", "/work", "", time.Now().Add(time.Minute), 1)
	_, _ = m.Update(promptOpenMsg{prompt: ePrompt})
	if got := tty.String(); got != "\x1b]7501;state=blocked:kind=auth:app=morph:msg="+b64("$ apt-get update")+"\x1b\\" {
		t.Fatalf("after elevation prompt = %q", got)
	}
	_, _ = m.Update(promptExpiredMsg{key: "local:2"})

	// Turn completes -> done, then next keystroke -> idle.
	_, _ = m.Update(thinkingMsg{on: true, message: "Thinking..."})
	tty.Reset()
	_, _ = m.Update(agentResultMsg{output: "Completed!", turnDone: true})
	if got := tty.String(); got != "\x1b]7501;state=done:app=morph\x1b\\" {
		t.Fatalf("after successful turn = %q, want done", got)
	}
	tty.Reset()
	_, _ = m.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
	if got := tty.String(); got != "\x1b]7501;state=idle:app=morph\x1b\\" {
		t.Fatalf("after next keystroke from done = %q, want idle", got)
	}

	// User stop (context.Canceled) -> idle (must NOT emit error).
	_, _ = m.Update(thinkingMsg{on: true, message: "Thinking..."})
	tty.Reset()
	_, _ = m.Update(agentResultMsg{err: context.Canceled})
	if strings.Contains(tty.String(), "state=error") {
		t.Fatalf("context.Canceled emitted state=error: %q", tty.String())
	}
	if got := tty.String(); got != "\x1b]7501;state=idle:app=morph\x1b\\" {
		t.Fatalf("after context.Canceled = %q, want idle", got)
	}

	// Unrecovered error -> error, then next keystroke -> idle.
	_, _ = m.Update(thinkingMsg{on: true, message: "Thinking..."})
	tty.Reset()
	_, _ = m.Update(agentResultMsg{err: errors.New("upstream 502\nbad gateway")})
	if got := tty.String(); got != "\x1b]7501;state=error:app=morph:msg="+b64("upstream 502 bad gateway")+"\x1b\\" {
		t.Fatalf("after unrecovered error = %q", got)
	}
	tty.Reset()
	_, _ = m.Update(tea.KeyPressMsg{Code: 'b', Text: "b"})
	if got := tty.String(); got != "\x1b]7501;state=idle:app=morph\x1b\\" {
		t.Fatalf("after next keystroke from error = %q, want idle", got)
	}

	// Verify Bubble Tea View() and transcript queue never contain OSC 7501/7577 sequences.
	view := m.View().Content
	if strings.Contains(view, "\x1b]7501;") || strings.Contains(view, "\x1b]7577;") {
		t.Fatalf("Bubble Tea View leaked OSC status sequences: %q", view)
	}
	for _, block := range m.transcriptQueue {
		if strings.Contains(block, "\x1b]7501;") || strings.Contains(block, "\x1b]7577;") {
			t.Fatalf("Bubble Tea transcript leaked OSC status sequences: %q", block)
		}
	}

	tty.Reset()
	if err := r.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := tty.String(); got != "\x1b]7501;state=clear\x1b\\" {
		t.Fatalf("after Close() = %q, want clear", got)
	}
}

func decodeOSC7577Argvs(t *testing.T, raw string) [][]string {
	t.Helper()
	var out [][]string
	rem := raw
	for {
		idx := strings.Index(rem, "\x1b]7577;")
		if idx < 0 {
			break
		}
		rem = rem[idx+len("\x1b]7577;"):]
		end := strings.Index(rem, "\x1b\\")
		if end < 0 {
			t.Fatalf("unterminated OSC 7577 in %q", raw)
		}
		payload := rem[:end]
		rem = rem[end+2:]

		var argv []string
		isClear := false
		for _, field := range strings.Split(payload, ":") {
			k, v, ok := strings.Cut(field, "=")
			if !ok {
				continue
			}
			if k == "clear" && v == "1" {
				isClear = true
			}
			if k == "argv" {
				for _, enc := range strings.Split(v, ",") {
					dec, err := base64.StdEncoding.DecodeString(enc)
					if err != nil {
						t.Fatalf("decode argv %q: %v", enc, err)
					}
					argv = append(argv, string(dec))
				}
			}
		}
		if isClear {
			out = append(out, []string{"<CLEAR>"})
		} else {
			out = append(out, argv)
		}
	}
	return out
}

func TestChatTopicTransitionsUpdateOSC7577AndExitSemantics(t *testing.T) {
	var tty lockedBuffer
	now := time.Unix(1700000500, 0)
	chatCmd := New(Dependencies{})
	r := termstatus.New(termstatus.Options{
		Getenv: func(k string) string {
			switch k {
			case "TERM":
				return "xterm-256color"
			case "OSC7577_TOKEN":
				return "tok-chat-123"
			default:
				return ""
			}
		},
		Now: func() time.Time { return now },
		PID: 3210,
		TTY: &tty,
	})
	r.ConfigureResume("/work/project", func(topicID string) []string {
		return buildChatResumeArgv("/bin/morph", chatCmd, topicID)
	})

	sess := &chatSession{
		fileStateDir: t.TempDir(),
		workspaceDir: t.TempDir(),
		rootContext:  context.Background(),
	}
	if err := sess.openLocalTopics(""); err != nil {
		t.Fatal(err)
	}
	defer sess.closeLocalTopics()

	// 1. Startup without --topic -> bare `/bin/morph chat`.
	sess.setTermStatus(r)

	// 2. First user message creates topic -> re-emits with `--topic <id>`.
	firstTask, err := sess.startLocalTask("run_1", "hello morph")
	if err != nil {
		t.Fatal(err)
	}

	reg := chatcommands.NewRegistry()
	var history []llm.Message
	var boundaries []string
	registerChatCommands(reg, sess, &history, &boundaries)

	// 3. `/solo` -> re-emits `--topic _solo`.
	if _, _, err := reg.Dispatch(context.Background(), "/solo"); err != nil {
		t.Fatalf("/solo: %v", err)
	}

	// 4. `/topic switch <id>` -> re-emits `--topic <firstTask.TopicID>`.
	if _, _, err := reg.Dispatch(context.Background(), "/topic switch "+firstTask.TopicID); err != nil {
		t.Fatalf("/topic switch: %v", err)
	}

	// 5. `/topic new` -> omits `--topic`.
	if _, _, err := reg.Dispatch(context.Background(), "/topic new"); err != nil {
		t.Fatalf("/topic new: %v", err)
	}

	// 6. Deliberate interactive exit (`quitMsg`) -> emits `clear=1`, followed by Close().
	m := newChatModel(sess)
	_, _ = m.Update(quitMsg{})
	if err := r.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	events := decodeOSC7577Argvs(t, tty.String())
	wantEvents := []string{
		"/bin/morph chat",
		"/bin/morph chat --topic " + firstTask.TopicID,
		"/bin/morph chat --topic " + daemonruntime.ConsoleSoloTopicID,
		"/bin/morph chat --topic " + firstTask.TopicID,
		"/bin/morph chat",
		"<CLEAR>",
	}
	if len(events) != len(wantEvents) {
		t.Fatalf("OSC 7577 events (%d) = %v, want (%d) %v", len(events), events, len(wantEvents), wantEvents)
	}
	for i, want := range wantEvents {
		if got := strings.Join(events[i], " "); got != want {
			t.Fatalf("OSC 7577 event[%d] = %q, want %q", i, got, want)
		}
	}

	// Verify remote chat model topic tracking and non-deliberate Close() preserving resume command.
	var remoteTTY lockedBuffer
	rRemote := termstatus.New(termstatus.Options{
		Getenv: func(k string) string {
			switch k {
			case "TERM":
				return "xterm-256color"
			case "OSC7577_TOKEN":
				return "tok-remote-456"
			default:
				return ""
			}
		},
		Now: func() time.Time { return now },
		PID: 3211,
		TTY: &remoteTTY,
	})
	rRemote.ConfigureResume("/work/remote", func(topicID string) []string {
		return buildChatResumeArgv("/bin/morph", chatCmd, topicID)
	})
	rm := newChatModel(nil)
	rm.sharedChat = &sharedChat{
		ctx:               context.Background(),
		drafts:            map[string]*remoteDraft{"": {}},
		operations:        map[uint64]bool{1: true},
		streams:           map[string]*remoteStreamSub{},
		resolvedApprovals: map[string]bool{},
	}
	rm.termStatus = rRemote
	rRemote.SetTopic(rm.activeRemoteTopicID())

	// Remote first submit binds topic `rt_1`, followed by its remoteLoaded completion.
	_, _ = rm.Update(remoteWrite{
		op:   1,
		kind: "submit",
		id:   "",
		task: daemonruntime.SubmitTaskResponse{ID: "task_1", TopicID: "rt_1"},
	})
	rm.applyLoaded(remoteLoaded{id: "rt_1", topic: taskdomain.TopicInfo{ID: "rt_1"}})
	// Switch to Solo via remoteLoaded.
	rm.applyLoaded(remoteLoaded{id: daemonruntime.ConsoleSoloTopicID, topic: taskdomain.TopicInfo{ID: daemonruntime.ConsoleSoloTopicID}})
	// Reset via /topic new (`newDraft`).
	_ = rm.newDraft()
	// Re-bind to `rt_2` then simulate SIGHUP/SIGTERM teardown (Close without markDeliberateExit).
	rm.applyLoaded(remoteLoaded{id: "rt_2", topic: taskdomain.TopicInfo{ID: "rt_2"}})
	_ = rRemote.Close()

	remoteEvents := decodeOSC7577Argvs(t, remoteTTY.String())
	wantRemote := []string{
		"/bin/morph chat",
		"/bin/morph chat --topic rt_1",
		"/bin/morph chat --topic " + daemonruntime.ConsoleSoloTopicID,
		"/bin/morph chat",
		"/bin/morph chat --topic rt_2",
	}
	if len(remoteEvents) != len(wantRemote) {
		t.Fatalf("remote OSC 7577 events (%d) = %v, want (%d) %v", len(remoteEvents), remoteEvents, len(wantRemote), wantRemote)
	}
	for i, want := range wantRemote {
		if got := strings.Join(remoteEvents[i], " "); got != want {
			t.Fatalf("remote OSC 7577 event[%d] = %q, want %q", i, got, want)
		}
	}
}

func TestRemoteChatFirstTurnFailureReportsErrorStatus(t *testing.T) {
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	var remoteTTY lockedBuffer
	rRemote := termstatus.New(termstatus.Options{
		Getenv: func(k string) string {
			if k == "TERM" {
				return "xterm-256color"
			}
			return ""
		},
		TTY: &remoteTTY,
	})
	defer func() { _ = rRemote.Close() }()

	rm := newChatModel(nil)
	rm.sharedChat = &sharedChat{
		ctx:               context.Background(),
		drafts:            map[string]*remoteDraft{"": {}},
		operations:        map[uint64]bool{1: true},
		streams:           map[string]*remoteStreamSub{},
		resolvedApprovals: map[string]bool{},
	}
	rm.termStatus = rRemote

	// User submits the first turn of a brand-new remote topic (`id == ""`).
	_, _ = rm.Update(remoteWrite{
		op:   1,
		kind: "submit",
		id:   "",
		task: daemonruntime.SubmitTaskResponse{ID: "task_fail_1", TopicID: "rt_new_fail"},
	})

	// Before the initial `load(rt_new_fail, refresh=false)` completes, the task has already failed!
	remoteTTY.Reset()
	_, _ = rm.Update(remoteLoaded{
		gen:     rm.gen,
		id:      "rt_new_fail",
		topic:   taskdomain.TopicInfo{ID: "rt_new_fail", Title: "Failed topic"},
		refresh: false,
		tasks: []taskdomain.TaskInfo{{
			ID:        "task_fail_1",
			TopicID:   "rt_new_fail",
			Task:      "hello",
			Status:    taskdomain.TaskFailed,
			Error:     "provider auth failed",
			CreatedAt: time.Unix(1700000600, 0),
		}},
	})

	wantErrSeq := "\x1b]7501;state=error:app=morph:msg=" + b64("provider auth failed") + "\x1b\\"
	if !strings.Contains(remoteTTY.String(), wantErrSeq) {
		t.Fatalf("expected state=error on first remote turn failure before first load, got %q", remoteTTY.String())
	}

	// Subsequent periodic refresh with unchanged failed task stays in error until user types.
	remoteTTY.Reset()
	_, _ = rm.Update(remoteLoaded{
		gen:     rm.gen,
		id:      "rt_new_fail",
		topic:   taskdomain.TopicInfo{ID: "rt_new_fail", Title: "Failed topic"},
		refresh: true,
		tasks: []taskdomain.TaskInfo{{
			ID:        "task_fail_1",
			TopicID:   "rt_new_fail",
			Task:      "hello",
			Status:    taskdomain.TaskFailed,
			Error:     "provider auth failed",
			CreatedAt: time.Unix(1700000600, 0),
		}},
	})
	st, ok := rm.currentTermStatus()
	if !ok || st.State != termstatus.StateError || st.Msg != "provider auth failed" {
		t.Fatalf("currentTermStatus after refresh = %+v (ok=%v), want error", st, ok)
	}

	// Explicitly opening an existing historical topic with an old failed task must still start idle.
	rm2 := newChatModel(nil)
	rm2.sharedChat = &sharedChat{
		ctx:               context.Background(),
		drafts:            map[string]*remoteDraft{"": {}},
		operations:        map[uint64]bool{},
		streams:           map[string]*remoteStreamSub{},
		resolvedApprovals: map[string]bool{},
	}
	rm2.applyLoaded(remoteLoaded{
		id:      "rt_old_hist",
		topic:   taskdomain.TopicInfo{ID: "rt_old_hist"},
		refresh: false,
		tasks: []taskdomain.TaskInfo{{
			ID:        "task_old_fail",
			TopicID:   "rt_old_hist",
			Task:      "old prompt",
			Status:    taskdomain.TaskFailed,
			Error:     "old failure",
			CreatedAt: time.Unix(1700000100, 0),
		}},
	})
	if st2, ok2 := rm2.currentTermStatus(); !ok2 || st2.State != termstatus.StateIdle {
		t.Fatalf("explicit historical topic load status = %+v, want idle", st2)
	}
}
