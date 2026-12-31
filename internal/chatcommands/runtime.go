package chatcommands

import (
	"context"

	"github.com/quailyquaily/mistermorph/internal/workspace"
)

type RuntimeRegistryOptions struct {
	ModelCommand        ModelCommandFunc
	SkillCommand        SkillCommandFunc
	ContextCommand      ContextCommandFunc
	WorkspaceCommand    WorkspaceCommandFunc
	WorkspaceStore      *workspace.Store
	WorkspaceKey        string
	DefaultWorkspaceDir string
	HelpHeader          string
}

func NewRuntimeRegistry(opts RuntimeRegistryOptions) *Registry {
	reg := NewRegistry()
	header := opts.HelpHeader
	if header == "" {
		header = "Available commands:"
	}
	reg.Bind("/help", HelpHandler(reg, header))
	reg.Bind("/model", ModelCommandHandler(opts.ModelCommand))
	reg.Bind("/think", nil)
	if opts.SkillCommand != nil {
		reg.Bind("/skills", SkillCommandHandler(opts.SkillCommand))
	}
	if opts.ContextCommand != nil {
		reg.Bind("/context", ContextCommandHandler(opts.ContextCommand))
		reg.Bind("/compact", CompactHandler)
	}
	if opts.WorkspaceCommand != nil {
		reg.Bind("/workspace", WorkspaceCommandHandler(opts.WorkspaceCommand))
	} else {
		reg.Bind("/workspace", WorkspaceHandler(opts.WorkspaceStore, opts.WorkspaceKey, opts.DefaultWorkspaceDir))
	}
	return reg
}

func WorkspaceHandler(store *workspace.Store, workspaceKey string, defaultWorkspaceDir string) Handler {
	return func(ctx context.Context, args string) (*Result, error) {
		result, err := workspace.ExecuteStoreCommand(store, workspaceKey, args, defaultWorkspaceDir, nil)
		if err != nil {
			return nil, err
		}
		return &Result{Reply: result.Reply}, nil
	}
}
