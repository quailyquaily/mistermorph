package pluginscmd

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	cronstore "github.com/quailyquaily/mistermorph/internal/cron"
	"github.com/quailyquaily/mistermorph/internal/plugins"
)

// validatePlugin is plugins.Validate with the checks that need the job store's rules: each job a
// plugin offers must be one the store would take.
func validatePlugin(root string) plugins.Report {
	report := plugins.Validate(root)
	if report.Plugin == nil {
		return report
	}
	for _, offer := range report.Plugin.Jobs {
		if err := cronstore.ValidateTask(offerTask(report.Plugin.Name, offer)); err != nil {
			report.Problems = append(report.Problems, fmt.Sprintf("jobs: %q cannot be added: %v", offer.Name, err))
		}
	}
	return report
}

func newValidateCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "validate [folder]",
		Short: "Check a plugin's folder without installing it",
		Long: "Reads the plugin in a folder (the current one by default) as an install would, prints what it\n" +
			"brings, and lists the problems that keep a part of it from working. Nothing is installed or run.\n" +
			"Exits with 1 when there is a problem, so it can gate a commit or a CI job.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root := "."
			if len(args) == 1 {
				root = args[0]
			}
			report := validatePlugin(root)
			out := cmd.OutOrStdout()
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				if err := enc.Encode(report); err != nil {
					return err
				}
			} else {
				if report.Plugin != nil {
					printPreview(out, *report.Plugin)
				}
				for _, text := range report.Problems {
					fmt.Fprintf(out, "problem: %s\n", text)
				}
				for _, text := range report.Notes {
					fmt.Fprintf(out, "note: %s\n", text)
				}
				if report.OK() {
					fmt.Fprintln(out, "OK: the plugin loads.")
				}
			}
			if !report.OK() {
				return &exitError{code: 1, msg: fmt.Sprintf("%d problem(s)", len(report.Problems))}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print the report as JSON")
	return cmd
}
