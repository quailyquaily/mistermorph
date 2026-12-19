package pluginscmd

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/quailyquaily/mistermorph/internal/clifmt"
	cronstore "github.com/quailyquaily/mistermorph/internal/cron"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/statepaths"
)

// A plugin's jobs are offers: installing adds none. `plugins jobs` lists them with whether each
// was added, and `plugins jobs add` makes one a job, the owner's from then on.

// offerTask is the job an offer becomes.
func offerTask(plugin string, offer plugins.JobOffer) cronstore.Task {
	task := cronstore.Task{
		ID:      plugins.JobID(plugin, offer.Name),
		Title:   offer.Title,
		Cron:    offer.Cron,
		TZ:      offer.TZ,
		Content: offer.Content,
	}
	if offer.Disabled {
		off := false
		task.Enabled = &off
	}
	return task
}

func jobStore() *cronstore.Store {
	return cronstore.NewStore(filepath.Join(stateDir(), statepaths.CronFilename))
}

// jobOfferView is one offer and the job it became, if it did.
type jobOfferView struct {
	Plugin      string `json:"plugin"`
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Cron        string `json:"cron"`
	TZ          string `json:"tz,omitempty"`
	JobID       string `json:"job_id"`
	Added       bool   `json:"added"`
	// Enabled is the added job's switch; for an offer not added, how it would be added.
	Enabled bool `json:"enabled"`
}

func loadForJobs(store *plugins.Store, name string) ([]*plugins.Plugin, error) {
	records, err := store.List()
	if err != nil {
		return nil, err
	}
	var out []*plugins.Plugin
	found := name == ""
	for _, record := range records {
		if name != "" && !strings.EqualFold(record.Name, name) {
			continue
		}
		found = true
		plugin, err := store.Load(record)
		if err != nil {
			if name != "" {
				return nil, err
			}
			continue
		}
		if plugin.JobsProblem != "" && name != "" {
			return nil, fmt.Errorf("plugin %q: its jobs do not read: %s", plugin.Name, plugin.JobsProblem)
		}
		out = append(out, plugin)
	}
	if !found {
		return nil, fmt.Errorf("plugin %q is not installed", name)
	}
	return out, nil
}

func offerViews(ctx context.Context, loaded []*plugins.Plugin) ([]jobOfferView, error) {
	tasks, err := jobStore().Tasks(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[string]cronstore.Task{}
	for _, task := range tasks {
		byID[strings.TrimSpace(task.ID)] = task
	}
	views := []jobOfferView{}
	for _, plugin := range loaded {
		for _, offer := range plugin.Jobs {
			view := jobOfferView{Plugin: plugin.Name, Name: offer.Name, Title: offer.Title, Description: offer.Description,
				Cron: offer.Cron, TZ: offer.TZ, JobID: plugins.JobID(plugin.Name, offer.Name), Enabled: !offer.Disabled}
			if task, ok := byID[view.JobID]; ok {
				view.Added = true
				view.Enabled = task.Enabled == nil || *task.Enabled
				// The job is the owner's: its schedule is what they left it at.
				if strings.TrimSpace(task.Cron) != "" {
					view.Cron, view.TZ = task.Cron, task.TZ
				}
			}
			views = append(views, view)
		}
	}
	return views, nil
}

func newJobsCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "jobs [plugin]",
		Short: "List the scheduled jobs plugins offer, and add one",
		Long: "A plugin can offer scheduled jobs. Installing it adds none of them: this lists the offers and\n" +
			"whether each was added, and `plugins jobs add <plugin> <job>` adds one. An added job is yours:\n" +
			"change, switch off or delete it like any other job. Removing the plugin leaves it.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := ""
			if len(args) == 1 {
				name = args[0]
			}
			loaded, err := loadForJobs(plugins.NewStore(stateDir()), name)
			if err != nil {
				return err
			}
			views, err := offerViews(cmd.Context(), loaded)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(views)
			}
			rows := make([]clifmt.NameDetailRow, 0, len(views))
			for _, view := range views {
				state := "not added"
				switch {
				case view.Added && view.Enabled:
					state = "added"
				case view.Added:
					state = "added, switched off"
				}
				detail := fmt.Sprintf("%s  cron=%q", state, view.Cron)
				if view.TZ != "" {
					detail += " tz=" + view.TZ
				}
				detail += "  " + view.Title
				if view.Description != "" {
					detail += ": " + clip(view.Description, 100)
				}
				rows = append(rows, clifmt.NameDetailRow{Name: view.Plugin + " " + view.Name, Detail: detail})
			}
			clifmt.PrintNameDetailTable(out, clifmt.NameDetailTableOptions{
				Title:          "Jobs offered by plugins",
				Rows:           rows,
				EmptyText:      "No installed plugin offers a job.",
				NameHeader:     "PLUGIN JOB",
				DetailHeader:   "DETAILS",
				MinDetailWidth: 48,
			})
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print the offers as JSON")
	cmd.AddCommand(newJobsAddCmd())
	return cmd
}

func newJobsAddCmd() *cobra.Command {
	var (
		chatID    string
		tz        string
		cronExpr  string
		workspace string
		disabled  bool
	)
	cmd := &cobra.Command{
		Use:   "add <plugin> <job>",
		Short: "Add a job a plugin offers",
		Long: "Adds the job as the plugin offers it: its prompt, its schedule, switched on unless the offer or\n" +
			"--disabled says otherwise. Its results go to the Console unless --chat-id names a chat\n" +
			"(tg:-100123, slack:#channel, ...). Adding it twice fails: the job is there already.",
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			loaded, err := loadForJobs(plugins.NewStore(stateDir()), args[0])
			if err != nil {
				return err
			}
			plugin := loaded[0]
			var offer *plugins.JobOffer
			var names []string
			for i := range plugin.Jobs {
				names = append(names, plugin.Jobs[i].Name)
				if plugin.Jobs[i].Name == strings.TrimSpace(args[1]) {
					offer = &plugin.Jobs[i]
				}
			}
			if offer == nil {
				if len(names) == 0 {
					return fmt.Errorf("plugin %q offers no jobs", plugin.Name)
				}
				return fmt.Errorf("plugin %q offers no job %q; it offers: %s", plugin.Name, args[1], strings.Join(names, ", "))
			}
			task := offerTask(plugin.Name, *offer)
			if v := strings.TrimSpace(cronExpr); v != "" {
				task.Cron = v
			}
			if v := strings.TrimSpace(tz); v != "" {
				task.TZ = v
			}
			task.ChatID = strings.TrimSpace(chatID)
			if task.ChatID == "" {
				task.ChatID = cronstore.ConsoleNotificationChatID
			}
			task.WorkspaceDir = strings.TrimSpace(workspace)
			store := jobStore()
			if existing, ok, err := store.FindByID(task.ID); err != nil {
				return err
			} else if ok {
				return fmt.Errorf("the job is added already (%s, %q); change it with the jobs page or the agent", existing.ID, existing.Title)
			}
			off := offer.Disabled || disabled
			if off {
				enabled := false
				task.Enabled = &enabled
			}
			result, err := store.AddRecurring(task)
			if err != nil {
				return err
			}
			state := "switched on"
			if off {
				state = "switched off"
			}
			id := task.ID
			if result.Task != nil {
				id = result.Task.ID
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Added %s (%s): cron %q, %s, results to %s.\n", id, task.Title, task.Cron, state, task.ChatID)
			return nil
		},
	}
	cmd.Flags().StringVar(&chatID, "chat-id", "", "Where the job's results go (default: the Console)")
	cmd.Flags().StringVar(&cronExpr, "cron", "", "A schedule in place of the offer's (five fields)")
	cmd.Flags().StringVar(&tz, "tz", "", "A time zone in place of the offer's")
	cmd.Flags().StringVar(&workspace, "workspace", "", "The folder the job's runs work in (default: the runtime's)")
	cmd.Flags().BoolVar(&disabled, "disabled", false, "Add the job switched off")
	return cmd
}
