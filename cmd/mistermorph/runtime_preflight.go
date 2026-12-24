package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"

	"github.com/quailyquaily/mistermorph/internal/configutil"
	"github.com/quailyquaily/mistermorph/internal/onboardingcheck"
	"github.com/quailyquaily/mistermorph/internal/secref"
	"github.com/quailyquaily/mistermorph/internal/startupprofile"
	"github.com/quailyquaily/mistermorph/internal/statepaths"
	"github.com/spf13/cobra"
)

func runRootPreflight(cmd *cobra.Command, _ []string) error {
	ctx := context.Background()
	if cmd != nil && cmd.Context() != nil {
		ctx = cmd.Context()
	}
	if cmd != nil {
		if enabled, err := cmd.Flags().GetBool("profile-startup"); err == nil && enabled {
			prof := startupprofile.FromContext(ctx)
			if prof == nil {
				prof = startupprofile.New(startupprofile.ProcessStart(), cmd.ErrOrStderr())
				prof.RecordBootSpan("cli.init")
				ctx = startupprofile.WithContext(ctx, prof)
				cmd.SetContext(ctx)
			}
		}
	}
	if store := secref.NewOSStore(); store != nil && shouldCheckOSSecretStore(cmd) {
		span := startupprofile.StartContext(ctx, "preflight.os_secret_store")
		err := secref.CheckOSStore(ctx, store)
		span.End(startupprofile.KV("ok", err == nil))
		if err != nil {
			slog.Warn("os_secret_store_unavailable", "error", err)
		}
	}
	if cmd != nil && isConsoleRepairCommand(cmd) {
		ctx = configutil.WithSecretResolver(ctx, secref.NewResolver(nil))
		cmd.SetContext(ctx)
	}
	cfgSpan := startupprofile.StartContext(ctx, "preflight.root_config")
	err := loadRootConfig(cmd)
	cfgSpan.End(startupprofile.KV("ok", err == nil))
	if err != nil {
		switch {
		case isConsoleRepairCommand(cmd):
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warn: console repair mode: %v; using defaults-only config until repaired\n", err)
		case isConfigCommand(cmd):
			// morph config reads and writes the saved config as written: it is how a config that does
			// not load is repaired.
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warn: %v\n", err)
		default:
			return err
		}
	}
	if !shouldRunRuntimeFilePreflight(cmd) {
		return nil
	}
	return runRuntimeFilePreflight(cmd.ErrOrStderr())
}

func shouldCheckOSSecretStore(cmd *cobra.Command) bool {
	if cmd == nil {
		return false
	}
	switch cmd.CommandPath() {
	case "morph", "morph run", "morph chat", "morph telegram", "morph slack", "morph line", "morph lark", "morph mixin", "morph wechat", "morph whatsapp", "morph bluesky", "morph plugins channel", "morph console", "morph console serve":
		return true
	default:
		return false
	}
}

// isConfigCommand reports whether cmd is morph config or one of its subcommands.
func isConfigCommand(cmd *cobra.Command) bool {
	for c := cmd; c != nil; c = c.Parent() {
		if c.CommandPath() == "morph config" {
			return true
		}
	}
	return false
}

func isConsoleRepairCommand(cmd *cobra.Command) bool {
	return cmd != nil && (cmd.CommandPath() == "morph console" || cmd.CommandPath() == "morph console serve")
}

func shouldRunRuntimeFilePreflight(cmd *cobra.Command) bool {
	if cmd == nil {
		return false
	}
	switch cmd.CommandPath() {
	case "morph run", "morph telegram", "morph slack", "morph line", "morph lark", "morph mixin", "morph wechat", "morph whatsapp", "morph bluesky", "morph plugins channel":
		return true
	default:
		return false
	}
}

func runRuntimeFilePreflight(stderr io.Writer) error {
	identity, soul := onboardingcheck.InspectPersona(statepaths.FileStateDir())
	for _, item := range []onboardingcheck.Item{identity, soul} {
		if !item.IsBroken() {
			continue
		}
		_, _ = fmt.Fprintf(stderr, "warn: %s is %s: %s\n", item.Name, item.Status, item.Error)
	}
	return nil
}
