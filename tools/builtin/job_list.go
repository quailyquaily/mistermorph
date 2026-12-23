package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	cronstore "github.com/quailyquaily/mistermorph/internal/cron"
	"github.com/quailyquaily/mistermorph/internal/jobconfig"
)

// JobListTool lists the scheduled jobs in agent.db, enabled and disabled alike.
// It only reads: it never changes or runs a job.
type JobListTool struct {
	cronPath string
}

// TodoListTool is an alias kept for compatibility with callers predating the job_list rename.
type TodoListTool = JobListTool

// NewJobListTool returns the read-only list tool for the scheduled jobs whose cron.yaml path is
// cronPath, the same list job_manage changes.
func NewJobListTool(cronPath string) *JobListTool {
	return &JobListTool{cronPath: strings.TrimSpace(cronPath)}
}

// NewTodoListTool is an alias for NewJobListTool.
func NewTodoListTool(cronPath string) *JobListTool {
	return NewJobListTool(cronPath)
}

func (t *JobListTool) Name() string { return jobconfig.ListToolName }

func (t *JobListTool) Description() string {
	return "Lists every scheduled job (one-time and recurring, enabled and disabled). " +
		"Each job has its id, title, content, schedule (at or cron, and tz) and an `enabled` boolean. " +
		"Read-only: it never changes or runs a job. Use it to find a job's id or to check which jobs are on or off."
}

func (t *JobListTool) ParameterSchema() string {
	schema := map[string]any{
		"type":                 "object",
		"properties":           map[string]any{},
		"additionalProperties": false,
	}
	raw, _ := json.Marshal(schema)
	return string(raw)
}

// jobListTaskOutput is one job of the list. Enabled is always present. bash_env values are
// left out, since they may be secrets; only the variable names are listed.
type jobListTaskOutput struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Enabled       bool     `json:"enabled"`
	At            string   `json:"at,omitempty"`
	Cron          string   `json:"cron,omitempty"`
	TZ            string   `json:"tz,omitempty"`
	Content       string   `json:"content"`
	ChatID        string   `json:"chat_id,omitempty"`
	WorkspaceDir  string   `json:"workspace_dir,omitempty"`
	BashEnvNames  []string `json:"bash_env_names,omitempty"`
	LastRunAt     string   `json:"last_run_at,omitempty"`
	LastRunStatus string   `json:"last_run_status,omitempty"`
}

type jobListOutput struct {
	Count int                 `json:"count"`
	Tasks []jobListTaskOutput `json:"tasks"`
}

func (t *JobListTool) Execute(ctx context.Context, _ map[string]any) (string, error) {
	if t == nil || t.cronPath == "" {
		return "", fmt.Errorf("job_list is not configured")
	}
	tasks, err := cronstore.NewStore(t.cronPath).Tasks(ctx)
	if err != nil {
		return "", fmt.Errorf("job_list: read the TODO list: %w", err)
	}
	out := jobListOutput{Count: len(tasks), Tasks: make([]jobListTaskOutput, 0, len(tasks))}
	for _, task := range tasks {
		item := jobListTaskOutput{
			ID:            task.ID,
			Title:         task.Title,
			Enabled:       cronstore.TaskEnabled(task),
			At:            task.At,
			Cron:          task.Cron,
			TZ:            task.TZ,
			Content:       task.Content,
			ChatID:        task.ChatID,
			WorkspaceDir:  task.WorkspaceDir,
			LastRunAt:     task.LastRunAt,
			LastRunStatus: task.LastRunStatus,
		}
		for _, ref := range task.BashEnv {
			item.BashEnvNames = append(item.BashEnvNames, strings.TrimSpace(ref.Name))
		}
		out.Tasks = append(out.Tasks, item)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}
