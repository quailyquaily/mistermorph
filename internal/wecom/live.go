package wecom

import (
	"context"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/livesend"
)

func (r *Runtime) Owners() []string {
	if r.ConfirmedOwner() || !r.config.Heartbeat || r.proactiveLimit() == 0 {
		return nil
	}
	var owners []string
	_ = r.store.view(context.Background(), func(state *installationState) error {
		if state.Enabled && state.Binding != nil && state.Binding.Eligible {
			owners = []string{state.Binding.Handle}
		}
		return nil
	})
	return owners
}

func (r *Runtime) NotifyTargets() []string { return r.Owners() }

func (r *Runtime) SendText(context.Context, string, string) error                 { return errScope }
func (r *Runtime) SendFile(context.Context, string, string, string, string) error { return errScope }

func (r *Runtime) Capture(ctx context.Context, source, operation string) (livesend.ScopedSend, error) {
	if source != "heartbeat" || !r.config.Heartbeat {
		return nil, errScope
	}
	return r.captureSend(ctx, source, operation, "")
}

func (r *Runtime) Direct(ctx context.Context, operation, target, text string) error {
	if !strings.HasPrefix(target, "wecom:") {
		return errScope
	}
	deliver, err := r.captureSend(ctx, "owner_send", operation, target)
	if err != nil {
		return err
	}
	return deliver(ctx, text)
}

func (r *Runtime) captureSend(ctx context.Context, source, operation, target string) (livesend.ScopedSend, error) {
	r.mu.Lock()
	lifetime := r.lifetime
	r.mu.Unlock()
	if r.ConfirmedOwner() || lifetime == nil || lifetime.Err() != nil || r.proactiveLimit() == 0 || !identifier(operation) {
		return nil, errScope
	}
	var scope authorization
	var id string
	err := r.store.view(ctx, func(state *installationState) error {
		b := state.Binding
		if !state.Enabled || b == nil || !b.Eligible || (target != "" && target != "wecom:"+b.Handle) {
			return errScope
		}
		scope = authorization{Binding: b.Handle, Epoch: state.Epoch}
		id = "wcom-" + fingerprint(state.Key, source+"\x00"+operation+"\x00"+scope.Binding+"\x00"+scope.Epoch)
		return nil
	})
	if err != nil {
		return nil, err
	}
	expiry := time.Now().Add(time.Hour)
	return func(ctx context.Context, text string) error {
		now := time.Now()
		if lifetime.Err() != nil || !now.Before(expiry) || (source == "heartbeat" && !r.config.Heartbeat) {
			return errScope
		}
		if r.config.CheckOutput == nil {
			return errScope
		}
		text, err := r.config.CheckOutput(ctx, text)
		if err != nil {
			return err
		}
		parts, err := planParts(taskLabel(id), text, r.proactiveLimit())
		if err != nil {
			return err
		}
		return r.store.update(ctx, func(state *installationState) error {
			if !state.authorized(scope) || !state.Binding.Eligible {
				return errScope
			}
			if state.Sends == nil {
				state.Sends = make(map[string]time.Time)
			}
			if _, exists := state.Sends[id]; exists {
				return errNoChange
			}
			if len(state.Tasks) >= 1024 || len(state.Sends) >= 4096 {
				return errState
			}
			state.Sends[id] = now.Add(7 * 24 * time.Hour)
			state.Tasks[id] = task{ID: id, Scope: scope, Created: now, State: "completed"}
			state.Deliveries[id] = delivery{
				Scope: scope, Final: randomToken(), Content: text, State: "pending", Parts: parts,
				Expires: now.Add(24 * time.Hour), NoHistory: true, Purpose: source,
			}
			return nil
		}, nil)
	}, nil
}

// CaptureContactSend accepts an explicit, canonical contact and conversation
// copied from the authenticated owner's current binding.
func (r *Runtime) CaptureContactSend(ctx context.Context, operation, contact, target string) (livesend.ScopedSend, error) {
	handle, ok := strings.CutPrefix(target, "wecom:")
	if !ok || handle == "" || contact != "wecom_user:"+handle {
		return nil, errScope
	}
	return r.captureSend(ctx, "contacts_send", operation, target)
}
