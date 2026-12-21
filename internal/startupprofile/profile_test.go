package startupprofile

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
)

func TestProfilerRecordsSpansMilestonesAndEmitsOnce(t *testing.T) {
	var buf bytes.Buffer
	p := New(time.Now().Add(-5*time.Millisecond), &buf)
	ctx := WithContext(context.Background(), p)

	p.RecordBootSpan("cli.init")
	span := StartContext(ctx, "console.store_load", KV("tasks", 42))
	bufAlloc := make([]byte, 64<<10)
	_ = bufAlloc
	span.End(KV("replayed", 0))
	p.MarkOnce("http_listening", KV("addr", "127.0.0.1:9080"))
	p.MarkOnce("local_endpoint_ready", KV("ref", "ep_console_local"))
	p.MarkOnce("local_endpoint_ready", KV("ref", "duplicate_ignored"))

	p.Emit()
	first := buf.String()
	p.Emit()
	if buf.String() != first {
		t.Fatal("Emit() wrote report more than once")
	}

	for _, want := range []string{
		"=== Morph Console Startup Profile ===",
		"cli.init",
		"console.store_load",
		"tasks=42 replayed=0",
		"http_listening",
		"local_endpoint_ready",
		"ref=ep_console_local",
		"heap_live=",
	} {
		if !strings.Contains(first, want) {
			t.Fatalf("report missing %q:\n%s", want, first)
		}
	}
	if strings.Contains(first, "duplicate_ignored") {
		t.Fatalf("MarkOnce did not ignore duplicate milestone:\n%s", first)
	}
}

func TestNilProfilerIsNoOp(t *testing.T) {
	var p *Profiler
	span := StartContext(context.Background(), "noop")
	span.End(KV("ok", true))
	p.MarkOnce("ready")
	p.Emit()
}
