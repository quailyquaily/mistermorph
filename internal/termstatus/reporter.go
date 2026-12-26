package termstatus

import (
	"context"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

type Options struct {
	// Getenv reads environment variables (defaults to os.Getenv).
	Getenv func(string) string
	// UserHomeDir returns the user's home directory (defaults to os.UserHomeDir).
	UserHomeDir func() (string, error)
	// Now returns current wall-clock time (defaults to time.Now).
	Now func() time.Time
	// PID overrides process ID (defaults to os.Getpid()).
	PID int
	// TTY overrides the controlling TTY writer for tests. When non-nil, it is
	// treated as an attached TTY unless NoTTY is true.
	TTY io.Writer
	// NoTTY forces raw OSC suppression as if no controlling TTY is attached.
	NoTTY bool
	// OpenTTY overrides default controlling-TTY discovery (/dev/tty -> stderr if TTY).
	OpenTTY func() (writer io.Writer, closeFn func() error, ok bool)
	// Dial overrides Unix socket / named pipe dialing (defaults to net.Dialer).
	Dial DialFunc
	// RunCommand overrides $HERDR_BIN_PATH CLI fallback execution.
	RunCommand CommandFunc
}

type Reporter struct {
	mu sync.Mutex

	getenv     func(string) string
	now        func() time.Time
	pid        int
	tty        io.Writer
	closeTTY   func() error
	oscEnabled bool

	osc7577Token string
	resumeCwd    string
	buildArgv    func(topicID string) []string

	herdrPaneID  string
	herdrSockets []string
	herdrBinPath string

	hcSocket     string
	hcTerminalID string

	dial   DialFunc
	runCmd CommandFunc

	seq            uint64
	topicID        string
	currentState   State
	hasState       bool
	lastOSC7501    string
	lastOSC7577Key string

	hasHerdrReport bool
	lastHerdrState string
	lastHerdrTopic string

	hasHCLabel  bool
	lastHCState string
	lastHCTopic string

	closed bool

	workerOnce sync.Once
	queueMu    sync.Mutex
	queueCond  *sync.Cond
	queue      []func()
	queueStop  bool
	workerDone chan struct{}
}

func New(opts Options) *Reporter {
	getenv := opts.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	homeFn := opts.UserHomeDir
	if homeFn == nil {
		homeFn = os.UserHomeDir
	}
	homeDir, err := homeFn()
	if err != nil || strings.TrimSpace(homeDir) == "" {
		homeDir = strings.TrimSpace(getenv("HOME"))
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	pid := opts.PID
	if pid <= 0 {
		pid = os.Getpid()
	}
	dial := opts.Dial
	if dial == nil {
		dial = defaultDialSocket
	}
	runCmd := opts.RunCommand
	if runCmd == nil {
		runCmd = defaultRunCommand
	}

	dumbTerm := isDumbTerm(getenv("TERM"))
	var (
		tty      io.Writer
		closeTTY func() error
		hasTTY   bool
	)
	switch {
	case opts.NoTTY || dumbTerm:
		hasTTY = false
	case opts.TTY != nil:
		tty = opts.TTY
		hasTTY = true
	case opts.OpenTTY != nil:
		tty, closeTTY, hasTTY = opts.OpenTTY()
	default:
		tty, closeTTY, hasTTY = defaultOpenTTY()
	}

	oscEnabled := hasTTY && tty != nil && !dumbTerm

	herdrPaneID := strings.TrimSpace(getenv("HERDR_PANE_ID"))
	var herdrSockets []string
	if herdrPaneID != "" {
		herdrSockets = ResolveHerdrSocketPaths(getenv, homeDir)
	}

	r := &Reporter{
		getenv:       getenv,
		now:          nowFn,
		pid:          pid,
		tty:          tty,
		closeTTY:     closeTTY,
		oscEnabled:   oscEnabled,
		osc7577Token: getenv("OSC7577_TOKEN"),
		herdrPaneID:  herdrPaneID,
		herdrSockets: herdrSockets,
		herdrBinPath: strings.TrimSpace(getenv("HERDR_BIN_PATH")),
		hcSocket:     strings.TrimSpace(getenv("HC_TERMINAL_SOCKET")),
		hcTerminalID: strings.TrimSpace(getenv("HC_TERMINAL_ID")),
		dial:         dial,
		runCmd:       runCmd,
	}
	return r
}

func (r *Reporter) ensureWorker() {
	r.workerOnce.Do(func() {
		r.queueCond = sync.NewCond(&r.queueMu)
		r.workerDone = make(chan struct{})
		go r.runWorker()
	})
}

func (r *Reporter) enqueueAsync(fn func()) {
	if fn == nil {
		return
	}
	r.ensureWorker()
	r.queueMu.Lock()
	if !r.queueStop {
		r.queue = append(r.queue, fn)
		r.queueCond.Signal()
	}
	r.queueMu.Unlock()
}

func (r *Reporter) runWorker() {
	defer close(r.workerDone)
	for {
		r.queueMu.Lock()
		for len(r.queue) == 0 && !r.queueStop {
			r.queueCond.Wait()
		}
		if len(r.queue) == 0 && r.queueStop {
			r.queueMu.Unlock()
			return
		}
		batch := r.queue
		r.queue = nil
		r.queueMu.Unlock()

		for _, job := range batch {
			job()
		}
	}
}

// Flush waits until all currently queued socket/CLI notifications finish or ctx expires.
func (r *Reporter) Flush(ctx context.Context) error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	hasRemote := r.herdrPaneID != "" || (r.hcSocket != "" && r.hcTerminalID != "")
	closed := r.closed
	r.mu.Unlock()
	if !hasRemote {
		return nil
	}
	if closed {
		if r.workerDone == nil {
			return nil
		}
		select {
		case <-r.workerDone:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	done := make(chan struct{})
	r.enqueueAsync(func() { close(done) })
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Reporter) nextSeqLocked() uint64 {
	r.seq++
	return r.seq
}

func (r *Reporter) writeOSCLocked(seq string) {
	if !r.oscEnabled || r.tty == nil || seq == "" {
		return
	}
	_, _ = io.WriteString(r.tty, seq)
}

// ConfigureResume sets the working directory and argv builder for OSC 7577 resume
// tracking (used exclusively by morph chat, never morph run).
func (r *Reporter) ConfigureResume(cwd string, buildArgv func(topicID string) []string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.resumeCwd = cwd
	r.buildArgv = buildArgv
}

// SetTopic updates the active topic ID, emitting an updated OSC 7577 resume
// command (when configured and $OSC7577_TOKEN is set) and updating Herdr /
// Herdr Core topic bindings when changed.
func (r *Reporter) SetTopic(topicID string) {
	if r == nil {
		return
	}
	topicID = strings.TrimSpace(topicID)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.topicID = topicID
	r.emitResumeLocked()
	if r.hasState {
		r.emitHerdrLocked(r.currentState)
	}
}

// SetResume emits an explicit OSC 7577 registration for argv and cwd (deduplicated).
func (r *Reporter) SetResume(argv []string, cwd string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || len(argv) == 0 {
		return
	}
	r.emitResumeArgvLocked(argv, cwd)
}

func (r *Reporter) emitResumeLocked() {
	if r.buildArgv == nil {
		return
	}
	argv := r.buildArgv(r.topicID)
	if len(argv) == 0 {
		return
	}
	r.emitResumeArgvLocked(argv, r.resumeCwd)
}

func (r *Reporter) emitResumeArgvLocked(argv []string, cwd string) {
	if r.osc7577Token == "" || !r.oscEnabled {
		return
	}
	key := osc7577ResumeKey(argv, cwd)
	if key == r.lastOSC7577Key {
		return
	}
	seq := FormatOSC7577Register(r.pid, r.now(), argv, cwd, r.osc7577Token)
	if seq == "" {
		return
	}
	r.writeOSCLocked(seq)
	r.lastOSC7577Key = key
}

// ClearResume emits OSC 7577 clear=1 on deliberate interactive user exit.
// It is intentionally NOT called by Close() so SIGTERM/SIGHUP/crashes leave the
// terminal's resume command intact.
func (r *Reporter) ClearResume() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.osc7577Token == "" || !r.oscEnabled {
		return
	}
	if r.lastOSC7577Key == "clear" {
		return
	}
	seq := FormatOSC7577Clear(r.pid, r.now(), r.osc7577Token)
	if seq == "" {
		return
	}
	r.writeOSCLocked(seq)
	r.lastOSC7577Key = "clear"
}

// Report emits an OSC 7501 status update (deduplicated) and updates Classic Herdr
// and Herdr Core when coarse status or topic changes.
func (r *Reporter) Report(st Status) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || st.State == "" {
		return
	}

	seq := FormatOSC7501(st)
	if seq != "" && seq != r.lastOSC7501 {
		r.writeOSCLocked(seq)
		r.lastOSC7501 = seq
	}

	if st.State == StateClear {
		return
	}
	r.currentState = st.State
	r.hasState = true
	r.emitHerdrLocked(st.State)
}

func (r *Reporter) emitHerdrLocked(state State) {
	topicID := r.topicID

	if r.herdrPaneID != "" {
		if coarse, ok := herdrCoarseState(state); ok {
			if !r.hasHerdrReport || r.lastHerdrState != coarse || r.lastHerdrTopic != topicID {
				r.hasHerdrReport = true
				r.lastHerdrState = coarse
				r.lastHerdrTopic = topicID
				seq := r.nextSeqLocked()
				pid := r.pid
				paneID := r.herdrPaneID
				sockets := append([]string(nil), r.herdrSockets...)
				binPath := r.herdrBinPath
				dial := r.dial
				runCmd := r.runCmd
				r.enqueueAsync(func() {
					sendHerdrReport(dial, runCmd, sockets, binPath, pid, seq, paneID, coarse, topicID)
				})
			}
		}
	}

	if r.hcSocket != "" && r.hcTerminalID != "" {
		if coarse, ok := hcCoarseState(state); ok {
			if !r.hasHCLabel || r.lastHCState != coarse || r.lastHCTopic != topicID {
				r.hasHCLabel = true
				r.lastHCState = coarse
				r.lastHCTopic = topicID
				seq := r.nextSeqLocked()
				pid := r.pid
				sock := r.hcSocket
				termID := r.hcTerminalID
				dial := r.dial
				r.enqueueAsync(func() {
					sendHerdrCoreLabel(dial, sock, pid, seq, termID, topicID, coarse)
				})
			}
		}
	}
}

// Close emits OSC 7501 state=clear, releases Classic Herdr pane agent ownership,
// clears/marks idle Herdr Core terminal labels, and closes the TTY handle.
func (r *Reporter) Close() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true

	clearSeq := FormatOSC7501(Status{State: StateClear})
	if clearSeq != "" && clearSeq != r.lastOSC7501 {
		r.writeOSCLocked(clearSeq)
		r.lastOSC7501 = clearSeq
	}

	if r.herdrPaneID != "" {
		seq := r.nextSeqLocked()
		pid := r.pid
		paneID := r.herdrPaneID
		sockets := append([]string(nil), r.herdrSockets...)
		binPath := r.herdrBinPath
		dial := r.dial
		runCmd := r.runCmd
		r.enqueueAsync(func() {
			sendHerdrRelease(dial, runCmd, sockets, binPath, pid, seq, paneID)
		})
	}

	if r.hcSocket != "" && r.hcTerminalID != "" {
		seq := r.nextSeqLocked()
		pid := r.pid
		sock := r.hcSocket
		termID := r.hcTerminalID
		dial := r.dial
		r.enqueueAsync(func() {
			sendHerdrCoreLabel(dial, sock, pid, seq, termID, "", "idle")
		})
	}

	closeTTY := r.closeTTY
	r.closeTTY = nil
	r.mu.Unlock()

	if r.workerDone != nil {
		r.queueMu.Lock()
		r.queueStop = true
		r.queueCond.Broadcast()
		r.queueMu.Unlock()

		select {
		case <-r.workerDone:
		case <-time.After(2 * socketTimeout):
		}
	}

	if closeTTY != nil {
		_ = closeTTY()
	}
	return nil
}
