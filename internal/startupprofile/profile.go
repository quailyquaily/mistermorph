package startupprofile

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"runtime"
	"runtime/metrics"
	"strings"
	"sync"
	"time"
)

var (
	processStartMu sync.Mutex
	processStart   = time.Now()
)

// MarkProcessStart records the earliest timestamp observed in main().
func MarkProcessStart() {
	now := time.Now()
	processStartMu.Lock()
	if now.Before(processStart) {
		processStart = now
	}
	processStartMu.Unlock()
}

// ProcessStart returns the process start timestamp.
func ProcessStart() time.Time {
	processStartMu.Lock()
	defer processStartMu.Unlock()
	return processStart
}

type contextKey struct{}

// WithContext attaches p to ctx.
func WithContext(ctx context.Context, p *Profiler) context.Context {
	if p == nil {
		return ctx
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, contextKey{}, p)
}

// FromContext returns the Profiler attached to ctx, or nil when startup profiling is disabled.
func FromContext(ctx context.Context) *Profiler {
	if ctx == nil {
		return nil
	}
	p, _ := ctx.Value(contextKey{}).(*Profiler)
	return p
}

// Attr is a key-value annotation attached to a startup phase or milestone.
type Attr struct {
	Key   string
	Value any
}

// KV constructs an Attr.
func KV(key string, value any) Attr {
	return Attr{Key: key, Value: value}
}

type memSample struct {
	allocBytes   uint64
	allocObjects uint64
	liveBytes    uint64
	gcCycles     uint64
}

func readMemSample() memSample {
	samples := [4]metrics.Sample{
		{Name: "/gc/heap/allocs:bytes"},
		{Name: "/gc/heap/allocs:objects"},
		{Name: "/memory/classes/heap/objects:bytes"},
		{Name: "/gc/cycles/total:gc-cycles"},
	}
	metrics.Read(samples[:])
	out := memSample{}
	if samples[0].Value.Kind() == metrics.KindUint64 {
		out.allocBytes = samples[0].Value.Uint64()
	}
	if samples[1].Value.Kind() == metrics.KindUint64 {
		out.allocObjects = samples[1].Value.Uint64()
	}
	if samples[2].Value.Kind() == metrics.KindUint64 {
		out.liveBytes = samples[2].Value.Uint64()
	}
	if samples[3].Value.Kind() == metrics.KindUint64 {
		out.gcCycles = samples[3].Value.Uint64()
	}
	return out
}

// Event records a completed startup phase.
type Event struct {
	Phase        string
	StartOffset  time.Duration
	Duration     time.Duration
	EndOffset    time.Duration
	AllocBytes   uint64
	AllocObjects uint64
	Attrs        []Attr
}

// Milestone records a point-in-time readiness marker relative to process start.
type Milestone struct {
	Name   string
	Offset time.Duration
	Attrs  []Attr
}

// Profiler collects startup phase timings and Go runtime allocation metrics.
type Profiler struct {
	start      time.Time
	out        io.Writer
	mu         sync.Mutex
	events     []Event
	milestones []Milestone
	milestoneM map[string]bool
	emitted    bool
}

// New creates a Profiler anchored at start, writing its report to out (defaults to os.Stderr).
func New(start time.Time, out io.Writer) *Profiler {
	if start.IsZero() {
		start = ProcessStart()
	}
	if out == nil {
		out = os.Stderr
	}
	return &Profiler{
		start:      start,
		out:        out,
		milestoneM: make(map[string]bool),
	}
}

// Elapsed returns the time elapsed since the profiler's start timestamp.
func (p *Profiler) Elapsed() time.Duration {
	if p == nil {
		return 0
	}
	return time.Since(p.start)
}

// RecordBootSpan records the initial span from process start up to now.
func (p *Profiler) RecordBootSpan(phase string, attrs ...Attr) {
	if p == nil {
		return
	}
	now := time.Now()
	mem := readMemSample()
	dur := now.Sub(p.start)
	if dur < 0 {
		dur = 0
	}
	p.mu.Lock()
	p.events = append(p.events, Event{
		Phase:        phase,
		StartOffset:  0,
		Duration:     dur,
		EndOffset:    dur,
		AllocBytes:   mem.allocBytes,
		AllocObjects: mem.allocObjects,
		Attrs:        append([]Attr(nil), attrs...),
	})
	p.mu.Unlock()
}

// Span tracks an in-flight startup phase.
type Span struct {
	profiler  *Profiler
	phase     string
	startedAt time.Time
	startMem  memSample
	attrs     []Attr
	once      sync.Once
}

// Start begins timing a startup phase. Calling Start on a nil Profiler is safe.
func (p *Profiler) Start(phase string, attrs ...Attr) *Span {
	if p == nil {
		return nil
	}
	return &Span{
		profiler:  p,
		phase:     phase,
		startedAt: time.Now(),
		startMem:  readMemSample(),
		attrs:     append([]Attr(nil), attrs...),
	}
}

// StartContext begins timing a startup phase if ctx carries a Profiler.
func StartContext(ctx context.Context, phase string, attrs ...Attr) *Span {
	return FromContext(ctx).Start(phase, attrs...)
}

// End finishes the span and records its duration and allocation delta.
func (s *Span) End(attrs ...Attr) {
	if s == nil || s.profiler == nil {
		return
	}
	s.once.Do(func() {
		endedAt := time.Now()
		endMem := readMemSample()
		var allocBytes, allocObjects uint64
		if endMem.allocBytes >= s.startMem.allocBytes {
			allocBytes = endMem.allocBytes - s.startMem.allocBytes
		}
		if endMem.allocObjects >= s.startMem.allocObjects {
			allocObjects = endMem.allocObjects - s.startMem.allocObjects
		}
		allAttrs := make([]Attr, 0, len(s.attrs)+len(attrs))
		allAttrs = append(allAttrs, s.attrs...)
		allAttrs = append(allAttrs, attrs...)

		startOffset := s.startedAt.Sub(s.profiler.start)
		if startOffset < 0 {
			startOffset = 0
		}
		dur := endedAt.Sub(s.startedAt)
		if dur < 0 {
			dur = 0
		}
		endOffset := endedAt.Sub(s.profiler.start)
		if endOffset < 0 {
			endOffset = 0
		}

		s.profiler.mu.Lock()
		s.profiler.events = append(s.profiler.events, Event{
			Phase:        s.phase,
			StartOffset:  startOffset,
			Duration:     dur,
			EndOffset:    endOffset,
			AllocBytes:   allocBytes,
			AllocObjects: allocObjects,
			Attrs:        allAttrs,
		})
		s.profiler.mu.Unlock()
	})
}

// MarkOnce records a named milestone once (first occurrence wins).
func (p *Profiler) MarkOnce(name string, attrs ...Attr) {
	if p == nil {
		return
	}
	offset := time.Since(p.start)
	if offset < 0 {
		offset = 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.milestoneM[name] {
		return
	}
	p.milestoneM[name] = true
	p.milestones = append(p.milestones, Milestone{
		Name:   name,
		Offset: offset,
		Attrs:  append([]Attr(nil), attrs...),
	})
}

// Emit writes the formatted startup profile report once to the configured writer.
func (p *Profiler) Emit() {
	if p == nil {
		return
	}
	mem := readMemSample()
	goroutines := runtime.NumGoroutine()

	p.mu.Lock()
	if p.emitted {
		p.mu.Unlock()
		return
	}
	p.emitted = true
	events := append([]Event(nil), p.events...)
	milestones := append([]Milestone(nil), p.milestones...)
	out := p.out
	p.mu.Unlock()

	var buf bytes.Buffer
	fmt.Fprintln(&buf, "=== Morph Console Startup Profile ===")
	fmt.Fprintf(&buf, "%-40s %10s %11s %11s %10s  %s\n", "PHASE", "DURATION", "AT", "+ALLOC", "+OBJS", "DETAIL")
	for _, ev := range events {
		fmt.Fprintf(
			&buf,
			"%-40s %10s %11s %11s %10d  %s\n",
			ev.Phase,
			formatMS(ev.Duration),
			"T+"+formatMS(ev.EndOffset),
			formatBytes(ev.AllocBytes),
			ev.AllocObjects,
			formatAttrs(ev.Attrs),
		)
	}
	if len(milestones) > 0 {
		fmt.Fprintln(&buf, "--- Readiness Milestones ---")
		for _, m := range milestones {
			detail := formatAttrs(m.Attrs)
			if detail != "" {
				fmt.Fprintf(&buf, "%-40s %11s  %s\n", m.Name, "T+"+formatMS(m.Offset), detail)
			} else {
				fmt.Fprintf(&buf, "%-40s %11s\n", m.Name, "T+"+formatMS(m.Offset))
			}
		}
	}
	fmt.Fprintln(&buf, "--- Runtime Performance ---")
	fmt.Fprintf(
		&buf,
		"heap_live=%s total_alloc=%s mallocs=%d gc_cycles=%d goroutines=%d\n",
		formatBytes(mem.liveBytes),
		formatBytes(mem.allocBytes),
		mem.allocObjects,
		mem.gcCycles,
		goroutines,
	)
	fmt.Fprintln(&buf, "=====================================")
	_, _ = out.Write(buf.Bytes())
}

func formatMS(d time.Duration) string {
	return fmt.Sprintf("%.2fms", float64(d.Microseconds())/1000.0)
}

func formatBytes(b uint64) string {
	switch {
	case b >= 1<<20:
		return fmt.Sprintf("%.2fMiB", float64(b)/float64(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.1fKiB", float64(b)/float64(1<<10))
	default:
		return fmt.Sprintf("%dB", b)
	}
}

func formatAttrs(attrs []Attr) string {
	if len(attrs) == 0 {
		return ""
	}
	parts := make([]string, 0, len(attrs))
	for _, a := range attrs {
		key := strings.TrimSpace(a.Key)
		if key == "" {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s=%v", key, a.Value))
	}
	return strings.Join(parts, " ")
}
