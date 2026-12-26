package agent

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/quailyquaily/mistermorph/llm"
)

const (
	// RunawayWindowBytes is the trailing byte window inspected for exact periodic repetition.
	RunawayWindowBytes = 16384
	// RunawayCheckIntervalBytes is how many new bytes accumulate between checks once len >= RunawayWindowBytes.
	RunawayCheckIntervalBytes = 1024
	// RunawayMaxPeriod is the maximum exact byte period checked in the trailing window.
	RunawayMaxPeriod = 256
)

// RunawayStreamError is returned when an in-flight tool-call argument stream enters an
// exact periodic repetition loop in its trailing RunawayWindowBytes window.
type RunawayStreamError struct {
	ToolIndex int
	ToolName  string
	Period    int
	Bytes     int
}

func (e *RunawayStreamError) Error() string {
	if e == nil {
		return "runaway tool-call argument stream detected"
	}
	if name := strings.TrimSpace(e.ToolName); name != "" {
		return fmt.Sprintf("runaway tool-call argument stream for %q (period=%d bytes, buffered=%d bytes)", name, e.Period, e.Bytes)
	}
	return fmt.Sprintf("runaway tool-call argument stream at index %d (period=%d bytes, buffered=%d bytes)", e.ToolIndex, e.Period, e.Bytes)
}

// RetryPrompt returns the structured recoverable parse/format retry instruction injected
// into the conversation after canceling the runaway stream attempt.
func (e *RunawayStreamError) RetryPrompt() string {
	target := "a tool call"
	if e != nil && strings.TrimSpace(e.ToolName) != "" {
		target = fmt.Sprintf("tool %q", strings.TrimSpace(e.ToolName))
	}
	period := 0
	buffered := 0
	if e != nil {
		period = e.Period
		buffered = e.Bytes
	}
	return fmt.Sprintf(
		"[[ Runtime Format Retry: Runaway Tool Arguments ]]\n"+
			"Your previous tool-call argument stream for %s entered a repetitive loop (exact %d-byte period across %d streamed bytes) and was canceled before execution. "+
			"Reissue the tool call concisely with valid, non-repetitive JSON arguments (split large writes into smaller steps if needed), or respond with a valid JSON final object.",
		target, period, buffered,
	)
}

type runawayToolCallBuffer struct {
	name      string
	buf       []byte
	nextCheck int
}

// RunawayStreamDetector tracks in-flight streaming tool-call argument deltas per tool index
// and checks the trailing 16 KiB window every 1024 new bytes once at least 16 KiB has accumulated.
type RunawayStreamDetector struct {
	calls map[int]*runawayToolCallBuffer
}

func NewRunawayStreamDetector() *RunawayStreamDetector {
	return &RunawayStreamDetector{
		calls: make(map[int]*runawayToolCallBuffer),
	}
}

func (d *RunawayStreamDetector) Reset() {
	if d == nil {
		return
	}
	clear(d.calls)
}

// Observe inspects one stream event and returns *RunawayStreamError when a tool-call argument
// buffer exhibits an exact periodic loop of period 1..256 across its trailing 16384 bytes.
func (d *RunawayStreamDetector) Observe(ev llm.StreamEvent) error {
	if d == nil {
		return nil
	}
	if ev.Done {
		d.Reset()
		return nil
	}
	delta := ev.ToolCallDelta
	if delta == nil {
		return nil
	}
	if d.calls == nil {
		d.calls = make(map[int]*runawayToolCallBuffer)
	}
	st, ok := d.calls[delta.Index]
	if !ok {
		st = &runawayToolCallBuffer{nextCheck: RunawayWindowBytes}
		d.calls[delta.Index] = st
	}
	if name := strings.TrimSpace(delta.Name); name != "" {
		st.name = name
	}
	if delta.ArgsChunk == "" {
		return nil
	}
	st.buf = append(st.buf, delta.ArgsChunk...)

	if len(st.buf) >= st.nextCheck {
		for st.nextCheck <= len(st.buf) {
			st.nextCheck += RunawayCheckIntervalBytes
		}
		if period := DetectTrailingPeriod(st.buf); period > 0 {
			return &RunawayStreamError{
				ToolIndex: delta.Index,
				ToolName:  st.name,
				Period:    period,
				Bytes:     len(st.buf),
			}
		}
	}
	return nil
}

// DetectTrailingPeriod checks the trailing 16384 bytes of buf for an exact period p in 1..256
// such that window[i] == window[i-p] for all i in [p, 16384). Returns the smallest matching
// period p, or 0 if buf is shorter than 16384 bytes or non-periodic.
func DetectTrailingPeriod(buf []byte) int {
	if len(buf) < RunawayWindowBytes {
		return 0
	}
	window := buf[len(buf)-RunawayWindowBytes:]
	for p := 1; p <= RunawayMaxPeriod; p++ {
		if bytes.Equal(window[p:], window[:RunawayWindowBytes-p]) {
			return p
		}
	}
	return 0
}
