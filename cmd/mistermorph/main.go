//go:build !morph_cli_schema

package main

import (
	"context"
	"fmt"
	"github.com/quailyquaily/mistermorph/cmd/mistermorph/pluginscmd"
	"os"

	"github.com/quailyquaily/mistermorph/internal/elevate"
	"github.com/quailyquaily/mistermorph/internal/processrestart"
	"github.com/quailyquaily/mistermorph/internal/processsignal"
	"github.com/quailyquaily/mistermorph/internal/startupprofile"
	"github.com/quailyquaily/mistermorph/internal/systemproxy"
)

func main() {
	startupprofile.MarkProcessStart()
	// Started by sudo as the askpass helper for an elevated command: show the approval dialog and
	// print the password for sudo, nothing else. Otherwise this binary is marked as the helper
	// elevated commands may use.
	elevate.HandleAskpass()
	systemproxy.Install()
	ctx, stop := processsignal.NotifyContext(context.Background())
	err := ExecuteContext(ctx)
	stop()
	// A restart requested from the Console runs after the command has shut down cleanly.
	if processrestart.Requested() {
		if execErr := processrestart.Exec(); execErr != nil {
			fmt.Fprintf(os.Stderr, "restart failed: %v\n", execErr)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if err != nil {
		if code := pluginscmd.ExitCode(err); code != 0 {
			os.Exit(code)
		}
		os.Exit(1)
	}
}
