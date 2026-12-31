package chatcommands

import (
	"context"
	"fmt"
	"strings"
)

// HelpHandler returns a Handler that replies with a list of registered commands.
// The optional header is printed before the command list.
func HelpHandler(r *Registry, header string) Handler {
	return func(context.Context, string) (*Result, error) {
		names := r.Names()
		prefix := header
		if prefix != "" {
			prefix += "\n"
		}
		if len(names) == 0 {
			return &Result{Reply: prefix + "No commands available."}, nil
		}
		for i := range names {
			names[i] = "  " + names[i]
		}
		body := strings.Join(names, "\n")
		return &Result{Reply: prefix + body}, nil
	}
}

// ModelCommandFunc executes a /model command string and reports whether it was handled.
type ModelCommandFunc = func(text string) (output string, handled bool, err error)

// ModelCommandHandler adapts a /model command executor to the Registry Handler
// signature, whose input is only the argument tail after "/model".
func ModelCommandHandler(fn ModelCommandFunc) Handler {
	return func(ctx context.Context, args string) (*Result, error) {
		if fn == nil {
			return nil, fmt.Errorf("missing llm profile command handler")
		}
		if args != "" {
			return nil, fmt.Errorf("usage: /model")
		}
		output, handled, err := fn("/model")
		if !handled {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return &Result{Reply: output}, nil
	}
}

// SkillCommandFunc returns a snapshot of the current skill loading state.
type SkillCommandFunc = func() (output string, err error)

func SkillCommandHandler(fn SkillCommandFunc) Handler {
	return func(ctx context.Context, args string) (*Result, error) {
		if fn == nil {
			return nil, fmt.Errorf("missing skill command handler")
		}
		output, err := fn()
		if err != nil {
			return nil, err
		}
		return &Result{Reply: output}, nil
	}
}

// ContextCommandFunc returns the current topic context usage.
type ContextCommandFunc = func() (output string, err error)

func ContextCommandHandler(fn ContextCommandFunc) Handler {
	return func(ctx context.Context, args string) (*Result, error) {
		if strings.TrimSpace(args) != "" {
			return &Result{Reply: "Usage: /context"}, nil
		}
		if fn == nil {
			return nil, fmt.Errorf("missing context command handler")
		}
		output, err := fn()
		if err != nil {
			return nil, err
		}
		return &Result{Reply: output}, nil
	}
}

func CompactHandler(_ context.Context, args string) (*Result, error) {
	if args != "" {
		return &Result{Reply: "Usage: /compact"}, nil
	}
	return &Result{Action: ActionContextCompact}, nil
}

// WorkspaceCommandFunc executes a /workspace command against runtime-local state.
type WorkspaceCommandFunc = func(args string) (output string, err error)

func WorkspaceCommandHandler(fn WorkspaceCommandFunc) Handler {
	return func(ctx context.Context, args string) (*Result, error) {
		if fn == nil {
			return nil, fmt.Errorf("missing workspace command handler")
		}
		output, err := fn(args)
		if err != nil {
			return nil, err
		}
		return &Result{Reply: output}, nil
	}
}
