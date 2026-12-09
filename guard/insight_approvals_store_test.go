package guard

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func newInsightApprovalStore(t *testing.T) (*FileApprovalStore, string) {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, "approvals", "guard_approvals.json")
	store, err := NewFileApprovalStore(path, filepath.Join(root, ".fslocks"))
	if err != nil {
		t.Fatalf("NewFileApprovalStore() error = %v", err)
	}
	return store, path
}

// An approval past its ExpiresAt can never be consumed, so it cannot be approved: Resolve stores
// it as expired and returns ErrApprovalExpired. Denying or expiring it still works.
func TestInsight_ResolveApprovesExpiredApproval(t *testing.T) {
	store, _ := newInsightApprovalStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	create := func() string {
		t.Helper()
		id, err := store.Create(ctx, ApprovalRecord{
			ActionType: ActionToolCallPre,
			ToolName:   "bash",
			ActionHash: "hash",
			CreatedAt:  now.Add(-10 * time.Minute),
			ExpiresAt:  now.Add(-5 * time.Minute),
		})
		if err != nil {
			t.Fatalf("Create() error = %v", err)
		}
		return id
	}

	t.Run("approve", func(t *testing.T) {
		id := create()
		if err := store.Resolve(ctx, id, ApprovalApproved, "late approver", ""); !errors.Is(err, ErrApprovalExpired) {
			t.Fatalf("Resolve(approved) error = %v, want ErrApprovalExpired", err)
		}
		rec, _, err := store.Get(ctx, id)
		if err != nil {
			t.Fatalf("Get() error = %v", err)
		}
		if rec.Status != ApprovalExpired || rec.ResolvedAt == nil || rec.Actor != "late approver" {
			t.Fatalf("record = status %q resolved_at %v actor %q, want expired by the late approver", rec.Status, rec.ResolvedAt, rec.Actor)
		}
		if _, err := store.ConsumeApproved(ctx, id); !errors.Is(err, ErrApprovalNotApproved) {
			t.Fatalf("ConsumeApproved() error = %v, want ErrApprovalNotApproved", err)
		}
		if err := store.Resolve(ctx, id, ApprovalApproved, "again", ""); !errors.Is(err, ErrApprovalNotPending) {
			t.Fatalf("second Resolve() error = %v, want ErrApprovalNotPending", err)
		}
	})
	for _, status := range []ApprovalStatus{ApprovalDenied, ApprovalExpired} {
		t.Run(string(status), func(t *testing.T) {
			id := create()
			if err := store.Resolve(ctx, id, status, "tester", ""); err != nil {
				t.Fatalf("Resolve(%s) error = %v", status, err)
			}
			if rec, _, _ := store.Get(ctx, id); rec.Status != status {
				t.Fatalf("status = %q, want %q", rec.Status, status)
			}
		})
	}
}

// An approval that passes its expiry after it was approved is not consumed.
func TestInsight_ConsumeExpiredApprovalReturnsExpiredError(t *testing.T) {
	store, _ := newInsightApprovalStore(t)
	ctx := context.Background()
	id, err := store.Create(ctx, ApprovalRecord{ActionType: ActionToolCallPre, ToolName: "bash", ActionHash: "hash", ExpiresAt: time.Now().UTC().Add(200 * time.Millisecond)})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := store.Resolve(ctx, id, ApprovalApproved, "tester", ""); err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	time.Sleep(250 * time.Millisecond)
	if _, err := store.ConsumeApproved(ctx, id); !errors.Is(err, ErrApprovalExpired) {
		t.Fatalf("ConsumeApproved() error = %v, want ErrApprovalExpired", err)
	}
}

// The approvals file keeps a paused run (ResumeState) only while its approval can be resumed.
// Once the record is consumed, denied or expired, its FinishedState takes the resume state's
// place, so the file, read and rewritten whole on every approval, does not grow with every run
// ever paused.
func TestInsight_ApprovalsFileKeepsEveryResumeState(t *testing.T) {
	store, path := newInsightApprovalStore(t)
	ctx := context.Background()

	const cycles = 30
	resumeState := bytes.Repeat([]byte("m"), 64<<10) // a small paused run: 64 KiB
	finishedState := []byte(`{"pending_tool":{}}`)
	for i := 0; i < cycles; i++ {
		id, err := store.Create(ctx, ApprovalRecord{ActionType: ActionToolCallPre, ToolName: "bash", ActionHash: "hash", ResumeState: resumeState, FinishedState: finishedState})
		if err != nil {
			t.Fatalf("Create() error = %v", err)
		}
		if rec, _, _ := store.Get(ctx, id); !bytes.Equal(rec.ResumeState, resumeState) {
			t.Fatalf("pending record holds %d bytes of resume state, want the paused run", len(rec.ResumeState))
		}
		switch i % 3 {
		case 0: // approved and resumed: the resume state has been used
			if err := store.Resolve(ctx, id, ApprovalApproved, "tester", ""); err != nil {
				t.Fatalf("Resolve() error = %v", err)
			}
			if rec, _, _ := store.Get(ctx, id); !bytes.Equal(rec.ResumeState, resumeState) {
				t.Fatalf("approved record holds %d bytes of resume state, want the paused run", len(rec.ResumeState))
			}
			consumed, err := store.ConsumeApproved(ctx, id)
			if err != nil {
				t.Fatalf("ConsumeApproved() error = %v", err)
			}
			if !bytes.Equal(consumed.ResumeState, resumeState) {
				t.Fatalf("ConsumeApproved() returned %d bytes of resume state, want the run it resumes", len(consumed.ResumeState))
			}
		case 1: // denied: can never be resumed
			if err := store.Resolve(ctx, id, ApprovalDenied, "tester", ""); err != nil {
				t.Fatalf("Resolve() error = %v", err)
			}
		case 2: // expired: can never be resumed
			if err := store.Resolve(ctx, id, ApprovalExpired, "system:expiry", ""); err != nil {
				t.Fatalf("Resolve() error = %v", err)
			}
		}
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat approvals file: %v", err)
	}
	state, err := store.loadState()
	if err != nil {
		t.Fatalf("loadState() error = %v", err)
	}
	if len(state.Records) != cycles {
		t.Fatalf("records = %d, want all %d kept for the retention period", len(state.Records), cycles)
	}
	for id, rec := range state.Records {
		if !bytes.Equal(rec.ResumeState, finishedState) || len(rec.FinishedState) != 0 {
			t.Fatalf("finished record %s (%s) holds resume state of %d bytes and finished state of %d, want only its finished state", id, rec.Status, len(rec.ResumeState), len(rec.FinishedState))
		}
	}
	// With nothing pending, the file should not be larger than a few resume states.
	if limit := int64(4 * len(resumeState)); info.Size() > limit {
		t.Errorf("approvals file is %d bytes with no approval pending, want at most %d", info.Size(), limit)
	}
}

// A record created without a FinishedState (older files, other writers) keeps its resume state
// when it finishes, so its approval card still lists the invocation.
func TestInsight_FinishedApprovalWithoutFinishedStateKeepsResumeState(t *testing.T) {
	store, _ := newInsightApprovalStore(t)
	ctx := context.Background()
	id, err := store.Create(ctx, ApprovalRecord{ActionType: ActionToolCallPre, ToolName: "bash", ActionHash: "hash", ResumeState: []byte("run")})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := store.Resolve(ctx, id, ApprovalDenied, "tester", ""); err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if rec, _, _ := store.Get(ctx, id); string(rec.ResumeState) != "run" {
		t.Fatalf("resume state = %q, want it kept", rec.ResumeState)
	}
}

// Create drops the records whose expiry is more than approvalRetention ago, whatever their status,
// and cuts down those past their expiry that nobody resolved; records not yet expired stay whole.
func TestInsight_ApprovalsFilePrunesOldRecords(t *testing.T) {
	store, _ := newInsightApprovalStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	create := func(id string, expiresAt time.Time) {
		t.Helper()
		if _, err := store.Create(ctx, ApprovalRecord{ID: id, ActionType: ActionToolCallPre, ToolName: "bash", ActionHash: "hash",
			CreatedAt: expiresAt.Add(-5 * time.Minute), ExpiresAt: expiresAt, ResumeState: []byte("run"), FinishedState: []byte("card")}); err != nil {
			t.Fatalf("Create(%s) error = %v", id, err)
		}
	}
	create("old_pending", now.Add(-approvalRetention-time.Hour))
	create("old_denied", now.Add(-approvalRetention-time.Hour))
	create("recent_denied", now.Add(-approvalRetention+time.Hour))
	create("recent_unresolved", now.Add(-time.Hour))
	create("live", now.Add(5*time.Minute))
	for _, id := range []string{"old_denied", "recent_denied"} {
		// Create prunes, so old_denied may already be gone.
		if err := store.Resolve(ctx, id, ApprovalDenied, "tester", ""); err != nil && !errors.Is(err, ErrApprovalNotFound) {
			t.Fatalf("Resolve(%s) error = %v", id, err)
		}
	}
	create("trigger", now.Add(5*time.Minute))

	state, err := store.loadState()
	if err != nil {
		t.Fatalf("loadState() error = %v", err)
	}
	for _, id := range []string{"old_pending", "old_denied"} {
		if _, ok := state.Records[id]; ok {
			t.Errorf("record %s is still in the file after the retention period", id)
		}
	}
	want := map[string]string{"recent_denied": "card", "recent_unresolved": "card", "live": "run", "trigger": "run"}
	for id, resume := range want {
		rec, ok := state.Records[id]
		if !ok {
			t.Errorf("record %s was dropped", id)
			continue
		}
		if string(rec.ResumeState) != resume {
			t.Errorf("record %s resume state = %q, want %q", id, rec.ResumeState, resume)
		}
	}
	if rec := state.Records["recent_unresolved"]; rec.Status != ApprovalPending {
		t.Errorf("recent_unresolved status = %q, want it left pending", rec.Status)
	}
}
