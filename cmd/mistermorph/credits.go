package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/clifmt"
	sharedcredits "github.com/quailyquaily/mistermorph/internal/credits"
	"github.com/spf13/cobra"
)

func newCreditsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "credits",
		Short: "Show open source and contributor credits",
		RunE: func(cmd *cobra.Command, args []string) error {
			data, err := sharedcredits.Load()
			if err != nil {
				return err
			}
			printCredits(cmd.OutOrStdout(), data)
			return nil
		},
	}
}

func printCredits(out io.Writer, data sharedcredits.Data) {
	if out == nil {
		return
	}
	printOpenSourceCredits(out, data.OpenSource)
	if len(data.Contributors) > 0 {
		fmt.Fprintln(out)
		printContributorCredits(out, data.Contributors)
	}
	if len(data.CoContributors) > 0 {
		fmt.Fprintln(out)
		printCoContributorCredits(out, data.CoContributors)
	}
}

// printCoContributorCredits lists the people whose requests were accepted and built, each with
// the requests and the commits that built them.
func printCoContributorCredits(out io.Writer, items []sharedcredits.CoContributorEntry) {
	fmt.Fprintln(out, clifmt.Headerf("Co-contributors (%d)", len(items)))
	fmt.Fprintln(out, "People whose requests were accepted and built. The code is by its commit authors.")
	fmt.Fprintln(out)
	for _, item := range items {
		fmt.Fprintln(out, clifmt.Success(item.Name))
		if link := strings.TrimSpace(item.Link); link != "" {
			fmt.Fprintf(out, "  Link: %s\n", link)
		}
		for _, request := range item.Requests {
			fmt.Fprintf(out, "  - %s [%s]\n", strings.TrimSpace(request.Summary), strings.TrimSpace(request.Scope))
			if request.FirstImplementation.Status == sharedcredits.ImplementationVerified {
				fmt.Fprintf(out, "    First built in: %s\n", sharedcredits.CommitURL(request.FirstImplementation.SHA))
			} else {
				fmt.Fprintln(out, "    First build not verified yet")
			}
			for _, sha := range request.FollowUps {
				fmt.Fprintf(out, "    Then: %s\n", sharedcredits.CommitURL(sha))
			}
		}
		fmt.Fprintln(out)
	}
}

func printOpenSourceCredits(out io.Writer, items []sharedcredits.OpenSourceEntry) {
	fmt.Fprintln(out, clifmt.Headerf("Open Source (%d)", len(items)))
	if len(items) == 0 {
		fmt.Fprintln(out, clifmt.Warn("No open source entries."))
		return
	}
	for _, item := range items {
		fmt.Fprintln(out, clifmt.Success(item.Name))
		fmt.Fprintf(out, "  License: %s\n", strings.TrimSpace(item.License))
		fmt.Fprintf(out, "  Link: %s\n", strings.TrimSpace(item.Link))
		fmt.Fprintf(out, "  %s\n\n", strings.TrimSpace(item.Summary))
	}
}

func printContributorCredits(out io.Writer, items []sharedcredits.ContributorEntry) {
	fmt.Fprintln(out, clifmt.Headerf("Contributors (%d)", len(items)))
	if len(items) == 0 {
		fmt.Fprintln(out, clifmt.Warn("No contributor entries."))
		return
	}
	for _, item := range items {
		fmt.Fprintln(out, clifmt.Success(item.Name))
		fmt.Fprintf(out, "  Link: %s\n", strings.TrimSpace(item.Link))
		fmt.Fprintf(out, "  %s\n\n", strings.TrimSpace(item.Summary))
	}
}
