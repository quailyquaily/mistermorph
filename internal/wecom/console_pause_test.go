package wecom

import (
	"context"
	"testing"
	"time"
)

// Hold the callback inside receive (and, for save, inside the state commit).
// The pause must win without waiting for the receiving goroutine to drop mu.
func TestConsolePauseDuringReceive(t *testing.T) {
	for _, stage := range []string{"validation", "save"} {
		t.Run(stage, func(t *testing.T) {
			r := consoleFixture(t)
			q := chatMessage(t, "overlap", "Check the board")
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			entered, resume := make(chan struct{}), make(chan struct{})
			wait := func() {
				close(entered)
				select {
				case <-resume:
				case <-ctx.Done():
					t.Error("receive barrier timed out")
				}
			}
			if stage == "validation" {
				r.config.Console.Valid = func(string) bool { wait(); return true }
			} else {
				save := r.store.save
				r.store.save = func(path string, state installationState) error {
					r.store.save = save
					wait()
					return save(path, state)
				}
			}
			received, paused := make(chan struct{}), make(chan struct{})
			go func() { defer close(received); r.receive(ctx, "session", q) }()
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal("callback never reached barrier")
			}
			go func() { defer close(paused); r.SuspendOwner() }()
			for !r.OwnerSuspended() && ctx.Err() == nil {
				time.Sleep(time.Millisecond)
			}
			close(resume)
			<-received
			<-paused
			r.workers.Wait()
			state := loadState(t, r.store)
			if ctx.Err() != nil || !r.blocked || hasPendingDelivery(t, r) || state.DirectReceipts[messageReceipt(state.Key, q)].IsZero() {
				t.Fatal("pause did not fence receipt")
			}
			if stage == "validation" && len(state.Tasks) != 0 {
				t.Fatal("created task after pause")
			}
			for _, task := range state.Tasks {
				if task.State != "interrupted" {
					t.Fatalf("committed claim left %s", task.State)
				}
			}
			r.config.Console.Valid = func(string) bool { return true }
			r = restartDirect(t, r)
			if r.console == nil || r.OwnerSuspended() {
				t.Fatal("lost authorization on valid rebuild")
			}
			q.RequestID += "-retry"
			r.receive(ctx, r.generation, q)
			r.workers.Wait()
			if len(loadState(t, r.store).Tasks) != len(state.Tasks) {
				t.Fatal("replayed paused callback")
			}
		})
	}
}
