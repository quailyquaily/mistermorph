package codersessions

import (
	"slices"
	"testing"
)

func TestSessionsActiveCWDs(t *testing.T) {
	var nilSessions *Sessions
	if got := nilSessions.ActiveCWDs(); len(got) != 0 {
		t.Fatalf("nil ActiveCWDs = %v, want empty", got)
	}

	drainingBusy := &session{cwd: "/work/c", busy: true}
	drainingIdle := &session{cwd: "/work/d", busy: false}
	s := &Sessions{
		items: map[key]*session{
			{scope: "s1", backend: "codex"}:  {cwd: "/work/b", busy: true},
			{scope: "s2", backend: "claude"}: {cwd: "/work/a", busy: true},
			{scope: "s3", backend: "agy"}:    {cwd: "/work/b", busy: true},
			{scope: "s4", backend: "grok"}:   {cwd: "/work/idle", busy: false},
		},
		draining: map[*session]string{
			drainingBusy: "s5",
			drainingIdle: "s6",
		},
	}

	want := []string{"/work/a", "/work/b", "/work/c"}
	if got := s.ActiveCWDs(); !slices.Equal(got, want) {
		t.Fatalf("ActiveCWDs() = %v, want %v", got, want)
	}
}
