package cron

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/agentdb"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/stateimport"
	"github.com/quailyquaily/mistermorph/internal/statepaths"
)

type SemanticResolver interface {
	MatchTaskIndex(ctx context.Context, query string, tasks []Task) (int, error)
}

// Store is the job list (the TODO list), the jobs rows of agent.db. Path names cron.yaml, which
// the list was; agent.db is in the same folder, and the earlier stores are imported from there the
// first time the store opens it (see jobs_import.go). Each change is one transaction; the list's
// order is the rows' position.
type Store struct {
	Path      string
	Semantics SemanticResolver

	db *agentdb.Lazy
}

func NewStore(path string) *Store {
	path = pathutil.ExpandHomePath(strings.TrimSpace(path))
	store := &Store{Path: path}
	if path != "" {
		store.db = agentdb.CachedBeside(path)
	}
	return store
}

// DBPath is the agent.db that holds the job list beside the cron.yaml path cronPath.
func DBPath(cronPath string) string {
	cronPath = strings.TrimSpace(cronPath)
	if cronPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(filepath.Clean(pathutil.ExpandHomePath(cronPath))), statepaths.AgentDBFilename)
}

func (s *Store) handle(ctx context.Context) (*sql.DB, error) {
	if s == nil || strings.TrimSpace(s.Path) == "" || s.db == nil {
		return nil, fmt.Errorf("cron path is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	db, err := s.db.Get(ctx)
	if err != nil {
		return nil, err
	}
	if err := ensureJobsImported(ctx, db); err != nil {
		return nil, err
	}
	return db.DB, nil
}

// Close releases the process's handle on the store's agent.db; the next use opens the file again.
func (s *Store) Close() {
	if s != nil && s.db != nil {
		_ = s.db.Close()
	}
}

// DBPath is the agent.db the store keeps its list in, or "" without a path.
func (s *Store) DBPath() string {
	if s == nil || s.db == nil {
		return ""
	}
	return s.db.Path()
}

// Read returns the list in order. It reports exists as true: the list is always there, empty or
// not.
func (s *Store) Read() (File, bool, error) {
	db, err := s.handle(context.Background())
	if err != nil {
		return File{}, false, err
	}
	tasks, err := readTasks(context.Background(), db)
	if err != nil {
		return File{}, true, err
	}
	return File{Version: Version, Tasks: tasks}, true, nil
}

// Tasks returns the list in order, as Read does, under ctx. It is never nil: an empty list is an
// empty slice.
func (s *Store) Tasks(ctx context.Context) ([]Task, error) {
	db, err := s.handle(ctx)
	if err != nil {
		return nil, err
	}
	return readTasks(ctx, db)
}

// Snapshot returns the list in order with its revision, read at one moment.
func (s *Store) Snapshot(ctx context.Context) ([]Task, int64, error) {
	db, err := s.handle(ctx)
	if err != nil {
		return nil, 0, err
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = tx.Rollback() }()
	tasks, err := readTasks(ctx, tx)
	if err != nil {
		return nil, 0, err
	}
	revision, err := readRevision(ctx, tx)
	if err != nil {
		return nil, 0, err
	}
	return tasks, revision, nil
}

// Revision is the list's revision: it changes with every change to the jobs themselves, and not
// with the runs the scheduler records.
func (s *Store) Revision(ctx context.Context) (int64, error) {
	db, err := s.handle(ctx)
	if err != nil {
		return 0, err
	}
	return readRevision(ctx, db)
}

// Import reports what the one-time import into the store's agent.db did, running it when it has
// not run yet.
func (s *Store) Import(ctx context.Context) (ImportStatus, error) {
	db, err := s.handle(ctx)
	if err != nil {
		return ImportStatus{}, err
	}
	var mark importMark
	ok, err := getMeta(ctx, db, jobsImportDetailKey, &mark)
	if err != nil || !ok {
		return ImportStatus{}, err
	}
	rejects, err := stateimport.Rejects(ctx, db, jobsImportStore)
	if err != nil {
		return ImportStatus{}, err
	}
	return ImportStatus{Imported: true, At: mark.At, Source: mark.Source, Jobs: mark.Jobs, IgnoredYAML: mark.IgnoredYAML,
		Rejects: rejects.Rejects}, nil
}

type rowsQueryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func readTasks(ctx context.Context, q rowsQueryer) ([]Task, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, title, enabled, at, cron, tz, content, chat_id, mention, llm_profile,
		coder, workspace_dir, bash_env, last_run_at, last_run_status, triggers, uses, join_mode FROM jobs ORDER BY position, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	tasks := []Task{}
	for rows.Next() {
		var task Task
		var enabled int
		var bashEnv, triggers, uses string
		var lastRun sql.NullString
		if err := rows.Scan(&task.ID, &task.Title, &enabled, &task.At, &task.Cron, &task.TZ, &task.Content, &task.ChatID,
			&task.Mention, &task.LLMProfile, &task.Coder, &task.WorkspaceDir, &bashEnv, &lastRun, &task.LastRunStatus,
			&triggers, &uses, &task.Join); err != nil {
			return nil, err
		}
		if err := decodeTriggersAndUses(triggers, uses, &task); err != nil {
			return nil, err
		}
		if enabled == 0 {
			off := false
			task.Enabled = &off
		}
		if err := decodeBashEnv(bashEnv, &task); err != nil {
			return nil, err
		}
		task.LastRunAt = lastRun.String
		task.Title = normalizeTaskTitle(task.Title)
		tasks = append(tasks, task)
	}
	return tasks, rows.Err()
}

func decodeBashEnv(raw string, task *Task) error {
	if raw == "" || raw == "[]" {
		return nil
	}
	if err := json.Unmarshal([]byte(raw), &task.BashEnv); err != nil {
		return fmt.Errorf("task %s bash_env: %w", task.ID, err)
	}
	return nil
}

// decodeTriggersAndUses reads a row's triggers and uses into task. A row without triggers is one
// written before jobs had them: its at or cron is its one schedule trigger.
func decodeTriggersAndUses(triggers, uses string, task *Task) error {
	if triggers != "" && triggers != "[]" {
		if err := json.Unmarshal([]byte(triggers), &task.Triggers); err != nil {
			return fmt.Errorf("task %s triggers: %w", task.ID, err)
		}
	}
	task.Triggers = TriggersForTask(*task)
	if uses != "" && uses != "[]" {
		if err := json.Unmarshal([]byte(uses), &task.Uses); err != nil {
			return fmt.Errorf("task %s uses: %w", task.ID, err)
		}
	}
	return nil
}

// encodeJSONList writes a list column: "[]" for an empty one.
func encodeJSONList[T any](items []T) (string, error) {
	if len(items) == 0 {
		return "[]", nil
	}
	data, err := json.Marshal(items)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func encodeBashEnv(refs []BashEnvRef) (string, error) {
	if len(refs) == 0 {
		return "[]", nil
	}
	data, err := json.Marshal(refs)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// ErrRevisionConflict is a save of a list read at an older revision: the list changed since
// (another Console, a tool or another process). Nothing is saved.
var ErrRevisionConflict = errors.New("the job list changed since it was read; nothing was saved, reload it and try again")

// Write replaces the list with file's tasks, in their order, in one transaction. The list is
// validated first, as cron.yaml was. A task keeps its created_at and its last run. The tasks are
// normalized in place (see normalizeTask), so the caller sees them as they were stored. Leaving
// out a job that a remaining job uses is refused with ErrJobInUse.
func (s *Store) Write(file File) error {
	return s.mutate(context.Background(), func(ctx context.Context, tx *sql.Tx, _ []Task) error {
		return writeTasks(ctx, tx, file)
	})
}

// WriteAtRevision is Write for a list read at revision: when the list has changed since, nothing
// is written and ErrRevisionConflict is returned. It returns the new revision.
func (s *Store) WriteAtRevision(ctx context.Context, file File, revision int64) (int64, error) {
	var next int64
	err := s.mutate(ctx, func(ctx context.Context, tx *sql.Tx, _ []Task) error {
		current, err := readRevision(ctx, tx)
		if err != nil {
			return err
		}
		if current != revision {
			return fmt.Errorf("%w (read at revision %d, now %d)", ErrRevisionConflict, revision, current)
		}
		if err := writeTasks(ctx, tx, file); err != nil {
			return err
		}
		next = current + 1
		return nil
	})
	return next, err
}

func writeTasks(ctx context.Context, tx *sql.Tx, file File) error {
	if file.Version == 0 {
		file.Version = Version
	}
	if file.Tasks == nil {
		file.Tasks = []Task{}
	}
	stored, err := readTasks(ctx, tx)
	if err != nil {
		return err
	}
	storedByID := make(map[string]*Task, len(stored))
	for i := range stored {
		storedByID[strings.TrimSpace(stored[i].ID)] = &stored[i]
	}
	listed := make(map[string]bool, len(file.Tasks))
	for i := range file.Tasks {
		file.Tasks[i].Title = normalizeTaskTitle(file.Tasks[i].Title)
		id := strings.TrimSpace(file.Tasks[i].ID)
		file.Tasks[i] = normalizeTask(file.Tasks[i], storedByID[id])
		listed[id] = true
	}
	for _, task := range stored {
		id := strings.TrimSpace(task.ID)
		if listed[id] {
			continue
		}
		if dependents := dependentsOf(file.Tasks, id); len(dependents) > 0 {
			return jobInUseError(id, dependents)
		}
	}
	if err := ValidateFile(file); err != nil {
		return err
	}
	type kept struct {
		createdAt, lastRunStatus string
		lastRunAt                sql.NullString
	}
	existing := map[string]kept{}
	rows, err := tx.QueryContext(ctx, `SELECT id, created_at, last_run_at, last_run_status FROM jobs`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		var k kept
		if err := rows.Scan(&id, &k.createdAt, &k.lastRunAt, &k.lastRunStatus); err != nil {
			_ = rows.Close()
			return err
		}
		existing[id] = k
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM jobs`); err != nil {
		return err
	}
	now := nowText()
	for i, task := range file.Tasks {
		id := strings.TrimSpace(task.ID)
		task.LastRunAt, task.LastRunStatus = "", ""
		createdAt := now
		var lastRunAt sql.NullString
		if k, had := existing[id]; had {
			createdAt = k.createdAt
			lastRunAt = k.lastRunAt
			task.LastRunStatus = k.lastRunStatus
		}
		if err := insertJob(ctx, tx, i, task, createdAt, now, lastRunAt); err != nil {
			return fmt.Errorf("save task %s: %w", id, err)
		}
	}
	return bumpRevision(ctx, tx)
}

// mutate runs fn on the current list in one transaction.
func (s *Store) mutate(ctx context.Context, fn func(context.Context, *sql.Tx, []Task) error) error {
	db, err := s.handle(ctx)
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	tasks, err := readTasks(ctx, tx)
	if err != nil {
		return err
	}
	if err := fn(ctx, tx, tasks); err != nil {
		return err
	}
	return tx.Commit()
}

// RecordRunStart notes that the scheduler started the task now. A task that is not stored (the
// heartbeat) is ignored.
func (s *Store) RecordRunStart(id string, at time.Time) error {
	db, err := s.handle(context.Background())
	if err != nil {
		return err
	}
	_, err = db.ExecContext(context.Background(), `UPDATE jobs SET last_run_at = ?, last_run_status = '' WHERE id = ?`,
		formatTime(at), strings.TrimSpace(id))
	return err
}

// RecordRunResult notes how the task's last run ended: RunStatusDone, RunStatusFailed or
// RunStatusCanceled.
func (s *Store) RecordRunResult(id string, status string) error {
	db, err := s.handle(context.Background())
	if err != nil {
		return err
	}
	_, err = db.ExecContext(context.Background(), `UPDATE jobs SET last_run_status = ? WHERE id = ?`,
		strings.TrimSpace(status), strings.TrimSpace(id))
	return err
}

func (s *Store) AddOnceWithChatID(title, content, at, tz, id, chatID string) (AddResult, error) {
	return s.AddOnce(Task{Title: title, Content: content, At: at, TZ: tz, ID: id, ChatID: chatID})
}

func (s *Store) AddRecurringWithChatID(title, content, expr, tz, id, chatID string) (AddResult, error) {
	return s.AddRecurring(Task{Title: title, Content: content, Cron: expr, TZ: tz, ID: id, ChatID: chatID})
}

// AddOnce adds a one-time task. Only the one-time fields of task are kept, its bash_env among
// them, and its uses and join. Triggers given with it are added after its schedule.
func (s *Store) AddOnce(task Task) (AddResult, error) {
	return s.addTask("add_once", withAddExtras(task, Task{
		ID:           normalizeTaskID(task.ID),
		Title:        normalizeTaskTitle(task.Title),
		At:           strings.TrimSpace(task.At),
		TZ:           strings.TrimSpace(task.TZ),
		Content:      strings.TrimSpace(task.Content),
		ChatID:       strings.TrimSpace(task.ChatID),
		WorkspaceDir: strings.TrimSpace(task.WorkspaceDir),
		BashEnv:      normalizeBashEnvRefs(task.BashEnv),
	}))
}

// withAddExtras gives out, the task an add keeps, what asked may carry beyond its schedule: its
// uses and join, triggers that are put after the schedule's own, and its switch when the task is
// added switched off.
func withAddExtras(asked, out Task) Task {
	if asked.Enabled != nil && !*asked.Enabled {
		off := false
		out.Enabled = &off
	}
	out.Coder = strings.ToLower(strings.TrimSpace(asked.Coder))
	out.Uses = normalizeUses(asked.Uses)
	out.Join = strings.ToLower(strings.TrimSpace(asked.Join))
	if len(asked.Triggers) > 0 {
		out.Triggers = []Trigger{{ID: LegacyScheduleTriggerID, Kind: TriggerSchedule, At: out.At, Cron: out.Cron, TZ: out.TZ}}
		for _, trigger := range asked.Triggers {
			out.Triggers = append(out.Triggers, normalizeTrigger(trigger))
		}
	}
	return out
}

// AddRecurring adds a recurring task. Only the recurring fields of task are kept, its bash_env
// among them, and its uses and join. Triggers given with it are added after its schedule.
func (s *Store) AddRecurring(task Task) (AddResult, error) {
	return s.addTask("add_recurring", withAddExtras(task, Task{
		ID:           normalizeTaskID(task.ID),
		Title:        normalizeTaskTitle(task.Title),
		Cron:         strings.TrimSpace(task.Cron),
		TZ:           strings.TrimSpace(task.TZ),
		Content:      strings.TrimSpace(task.Content),
		ChatID:       strings.TrimSpace(task.ChatID),
		WorkspaceDir: strings.TrimSpace(task.WorkspaceDir),
		BashEnv:      normalizeBashEnvRefs(task.BashEnv),
	}))
}

func (s *Store) addTask(action string, task Task) (AddResult, error) {
	var result AddResult
	err := s.mutate(context.Background(), func(ctx context.Context, tx *sql.Tx, tasks []Task) error {
		if err := ValidateTask(task); err != nil {
			return err
		}
		for _, existing := range tasks {
			if strings.TrimSpace(existing.ID) == strings.TrimSpace(task.ID) {
				return fmt.Errorf("duplicate task id: %s", strings.TrimSpace(task.ID))
			}
		}
		tasks = append(tasks, task)
		if err := writeTasks(ctx, tx, File{Version: Version, Tasks: tasks}); err != nil {
			return err
		}
		// The task as it was stored, with its trigger list.
		task = tasks[len(tasks)-1]
		result = AddResult{
			OK:        true,
			Action:    action,
			TaskCount: len(tasks),
			Task:      &task,
		}
		return nil
	})
	return result, err
}

// ErrTaskNotFound is an update of an id the list does not have.
var ErrTaskNotFound = errors.New("no TODO task with that id")

// Update changes the task id in place, in one transaction: only the fields patch sets are
// written, and every other field, the id, the task's position and its last run stay as they
// were. Setting at alone makes the task one-time (its cron is cleared) and setting cron alone
// makes it recurring (its at is cleared). The changed task is validated as a whole first; an
// unknown id, an empty patch or a task that does not validate changes nothing.
func (s *Store) Update(ctx context.Context, id string, patch TaskPatch) (UpdateResult, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return UpdateResult{}, fmt.Errorf("id is required")
	}
	if patch.IsEmpty() {
		return UpdateResult{}, fmt.Errorf("update needs at least one field to change")
	}
	var result UpdateResult
	err := s.mutate(ctx, func(ctx context.Context, tx *sql.Tx, tasks []Task) error {
		idx := -1
		for i, task := range tasks {
			if strings.TrimSpace(task.ID) == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			return fmt.Errorf("%w: %s", ErrTaskNotFound, id)
		}
		updated, fields, err := patch.apply(tasks[idx])
		if err != nil {
			return err
		}
		if err := ValidateTask(updated); err != nil {
			return err
		}
		tasks[idx] = updated
		if err := writeTasks(ctx, tx, File{Version: Version, Tasks: tasks}); err != nil {
			return err
		}
		// The task as it was stored: new triggers have their IDs.
		updated = tasks[idx]
		result = UpdateResult{OK: true, Action: "update", TaskCount: len(tasks), Task: &updated, Fields: fields}
		return nil
	})
	return result, err
}

func (s *Store) Delete(ctx context.Context, id, content string) (DeleteResult, error) {
	id = strings.TrimSpace(id)
	if id != "" {
		return s.deleteByID(ctx, id)
	}
	query := strings.TrimSpace(content)
	if query == "" {
		return DeleteResult{}, fmt.Errorf("id or content is required")
	}
	// The model picks the task from the list as it is now, outside any transaction: holding the
	// write lock while it answers would stall every other writer of agent.db. The pick is then
	// deleted by id, from the list as it is when the delete commits, and only if it is still the
	// task the model saw.
	file, _, err := s.Read()
	if err != nil {
		return DeleteResult{}, err
	}
	tasks := file.Tasks
	if len(tasks) == 0 {
		return DeleteResult{}, fmt.Errorf("no matching TODO task")
	}
	if s.Semantics == nil {
		return DeleteResult{}, fmt.Errorf("cron semantic resolver is required")
	}
	idx, err := s.Semantics.MatchTaskIndex(ctx, query, tasks)
	if err != nil {
		return DeleteResult{}, err
	}
	if idx < 0 || idx >= len(tasks) {
		return DeleteResult{}, fmt.Errorf("no matching TODO task")
	}
	matched := tasks[idx]
	var result DeleteResult
	err = s.mutate(ctx, func(ctx context.Context, tx *sql.Tx, tasks []Task) error {
		idx := -1
		for i, task := range tasks {
			if strings.TrimSpace(task.ID) == strings.TrimSpace(matched.ID) {
				idx = i
				break
			}
		}
		if idx < 0 {
			return fmt.Errorf("%w: %s was deleted while the model matched it", ErrTaskChanged, matched.ID)
		}
		if !sameTaskDefinition(tasks[idx], matched) {
			return fmt.Errorf("%w: %s was edited while the model matched it", ErrTaskChanged, matched.ID)
		}
		deleted := tasks[idx]
		tasks = append(tasks[:idx], tasks[idx+1:]...)
		if err := writeTasks(ctx, tx, File{Version: Version, Tasks: tasks}); err != nil {
			return err
		}
		result = DeleteResult{OK: true, Action: "delete", TaskCount: len(tasks), Deleted: &deleted}
		return nil
	})
	return result, err
}

// ErrTaskChanged is a semantic delete whose matched task was deleted or edited while the model
// was matching it. Nothing is deleted; matching again sees the list as it is now.
var ErrTaskChanged = errors.New("the matched TODO task changed; nothing was deleted, try again")

// sameTaskDefinition reports whether a and b are the same task as clients wrote it. The last run,
// which the scheduler records on its own, does not count.
func sameTaskDefinition(a, b Task) bool {
	normalize := func(t Task) Task {
		t.LastRunAt, t.LastRunStatus = "", ""
		t.LLMProfile = strings.TrimSpace(t.LLMProfile)
		t.Coder = strings.ToLower(strings.TrimSpace(t.Coder))
		enabled := TaskEnabled(t)
		t.Enabled = &enabled
		triggers := TriggersForTask(t)
		if len(triggers) == 0 {
			t.Triggers = nil
		} else {
			t.Triggers = triggers
		}
		if len(t.BashEnv) == 0 {
			t.BashEnv = nil
		}
		if len(t.Uses) == 0 {
			t.Uses = nil
		}
		return t
	}
	return reflect.DeepEqual(normalize(a), normalize(b))
}

func (s *Store) DeleteByID(id string) (DeleteResult, error) {
	return s.deleteByID(context.Background(), id)
}

func (s *Store) deleteByID(ctx context.Context, id string) (DeleteResult, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return DeleteResult{}, fmt.Errorf("id is required")
	}
	var result DeleteResult
	err := s.mutate(ctx, func(ctx context.Context, tx *sql.Tx, tasks []Task) error {
		idx := -1
		for i, task := range tasks {
			if strings.TrimSpace(task.ID) == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			return fmt.Errorf("no matching TODO task")
		}
		deleted := tasks[idx]
		tasks = append(tasks[:idx], tasks[idx+1:]...)
		if err := writeTasks(ctx, tx, File{Version: Version, Tasks: tasks}); err != nil {
			return err
		}
		result = DeleteResult{OK: true, Action: "delete", TaskCount: len(tasks), Deleted: &deleted}
		return nil
	})
	return result, err
}

// ConsumeOnceTrigger retires the one-time ("at") trigger triggerID of job id after it ran. A job
// that had nothing else to start it and that no job uses is deleted, as one-time jobs always
// were (deleted is then true); otherwise only the trigger is removed and the job stays. A job or
// trigger that is no longer there changes nothing.
func (s *Store) ConsumeOnceTrigger(ctx context.Context, id, triggerID string) (deleted bool, err error) {
	id, triggerID = strings.TrimSpace(id), strings.TrimSpace(triggerID)
	err = s.mutate(ctx, func(ctx context.Context, tx *sql.Tx, tasks []Task) error {
		idx := -1
		for i, task := range tasks {
			if strings.TrimSpace(task.ID) == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			return nil
		}
		trigger, ok := FindTrigger(tasks[idx], triggerID)
		if !ok || trigger.Kind != TriggerSchedule || strings.TrimSpace(trigger.At) == "" {
			return nil
		}
		if len(tasks[idx].Triggers) == 1 && len(dependentsOf(tasks, id)) == 0 {
			deleted = true
			tasks = append(tasks[:idx], tasks[idx+1:]...)
		} else {
			kept := make([]Trigger, 0, len(tasks[idx].Triggers))
			for _, other := range tasks[idx].Triggers {
				if other.ID != triggerID {
					kept = append(kept, other)
				}
			}
			tasks[idx].Triggers = kept
		}
		return writeTasks(ctx, tx, File{Version: Version, Tasks: tasks})
	})
	if err != nil {
		deleted = false
	}
	return deleted, err
}

// ConsumeOnceTriggerIfMatching retires the one-time ("at") trigger only when the stored job still
// matches expected (ignoring last_run_at and last_run_status) and still carries the exact
// expectedTrigger. When the job was deleted, edited, or rescheduled, nothing is changed and
// matched is false. When the trigger is removed from a job that keeps other triggers or
// dependents, after holds the updated job definition.
func (s *Store) ConsumeOnceTriggerIfMatching(ctx context.Context, expected Task, expectedTrigger Trigger) (deleted bool, matched bool, after *Task, err error) {
	id := strings.TrimSpace(expected.ID)
	triggerID := strings.TrimSpace(expectedTrigger.ID)
	if id == "" || triggerID == "" {
		return false, false, nil, nil
	}
	err = s.mutate(ctx, func(ctx context.Context, tx *sql.Tx, tasks []Task) error {
		idx := -1
		for i, task := range tasks {
			if strings.TrimSpace(task.ID) == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			return nil
		}
		if !sameTaskDefinition(tasks[idx], expected) {
			return nil
		}
		trigger, ok := FindTrigger(tasks[idx], triggerID)
		if !ok || trigger != expectedTrigger || trigger.Kind != TriggerSchedule || strings.TrimSpace(trigger.At) == "" {
			return nil
		}
		matched = true
		if len(tasks[idx].Triggers) == 1 && len(dependentsOf(tasks, id)) == 0 {
			deleted = true
			tasks = append(tasks[:idx], tasks[idx+1:]...)
		} else {
			kept := make([]Trigger, 0, len(tasks[idx].Triggers))
			for _, other := range tasks[idx].Triggers {
				if other.ID != triggerID {
					kept = append(kept, other)
				}
			}
			tasks[idx].Triggers = kept
		}
		if err := writeTasks(ctx, tx, File{Version: Version, Tasks: tasks}); err != nil {
			return err
		}
		if !deleted {
			updated := tasks[idx]
			after = &updated
		}
		return nil
	})
	if err != nil {
		return false, false, nil, err
	}
	return deleted, matched, after, nil
}

func (s *Store) FindByID(id string) (Task, bool, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return Task{}, false, fmt.Errorf("id is required")
	}
	file, _, err := s.Read()
	if err != nil {
		return Task{}, false, err
	}
	for _, task := range file.Tasks {
		if strings.TrimSpace(task.ID) == id {
			return task, true, nil
		}
	}
	return Task{}, false, nil
}

func (s *Store) DueLenient(now time.Time) ([]DueTask, []error, error) {
	file, _, err := s.Read()
	if err != nil {
		return nil, nil, err
	}
	now = now.UTC()
	out := make([]DueTask, 0, len(file.Tasks))
	var taskErrs []error
	seen := map[string]bool{}
	for _, task := range file.Tasks {
		id := strings.TrimSpace(task.ID)
		if seen[id] {
			taskErrs = append(taskErrs, fmt.Errorf("duplicate task id: %s", id))
			continue
		}
		seen[id] = true
		if !TaskEnabled(task) {
			continue
		}
		if err := ValidateTask(task); err != nil {
			taskErrs = append(taskErrs, err)
			continue
		}
		trigger, due, scheduledAt, err := dueTrigger(task, now, func(trigger Trigger, at time.Time) bool {
			if strings.TrimSpace(trigger.At) == "" {
				return s.occurrenceAlreadyRan(task, trigger, at)
			}
			return s.stoppedOnceAfter(task, trigger, at) || s.onceHeldBack(task, trigger, at, now)
		})
		if err != nil {
			taskErrs = append(taskErrs, err)
			continue
		}
		if due {
			out = append(out, DueTask{Task: task, ScheduledAtUTC: scheduledAt,
				Cause: RunCause{Kind: CauseSchedule, TriggerID: trigger.ID}})
		}
	}
	return out, taskErrs, nil
}

// stoppedOnceAfter reports whether the run of a one-time trigger at or after its time scheduledAt
// was stopped by a person. That was its one execution, so the past time does not fire it again (a
// failed one does); the task is kept as it is, and a new time or a manual run runs it again.
//
// It is read from the trigger's own runs, not from the job's last run: a later run of the same job
// (another trigger's, a manual one) overwrites last_run_status and would fire the stopped time
// again.
func (s *Store) stoppedOnceAfter(task Task, trigger Trigger, scheduledAt time.Time) bool {
	if strings.TrimSpace(trigger.At) == "" || strings.TrimSpace(task.LastRunAt) == "" {
		return false
	}
	if status, ok, err := s.lastScheduleRunStatus(context.Background(), task.ID, trigger.ID, scheduledAt); err == nil && ok {
		return status == RunStatusCanceled
	}
	// No run of this trigger in the history (or none to read): what the job row says of its last
	// run is the best there is.
	last, err := time.Parse(time.RFC3339, strings.TrimSpace(task.LastRunAt))
	return strings.TrimSpace(task.LastRunStatus) == RunStatusCanceled && err == nil && !last.Before(scheduledAt)
}

// occurrenceAlreadyRan reports whether the recurring trigger already started a run for the
// occurrence at scheduledAt (the start of the matching minute). A loop ticks once a minute, but a
// loop that starts ticks at once: after a restart, or when another runtime takes the scheduler
// lock over, inside a minute that already ran. A run dropped for a full queue never ran and does
// not count.
func (s *Store) occurrenceAlreadyRan(task Task, trigger Trigger, scheduledAt time.Time) bool {
	_, ok, err := s.lastScheduleRunStatus(context.Background(), task.ID, trigger.ID, scheduledAt)
	return err == nil && ok
}

// SchedulerLockFilename is the lock one process holds while it schedules the TODO list, in the
// state folder's locks folder.
const SchedulerLockFilename = "cron.scheduler.lck"

// SchedulerLockPath is the scheduler's lock for the list whose cron.yaml path is path:
// <state>/locks/cron.scheduler.lck. It stays a file lock: a process holds it for its lifetime, and
// the kernel releases it when the process dies.
func SchedulerLockPath(path string) (string, error) {
	path = pathutil.ExpandHomePath(strings.TrimSpace(path))
	if path == "" {
		return "", fmt.Errorf("cron path is not configured")
	}
	return filepath.Join(filepath.Dir(path), "locks", SchedulerLockFilename), nil
}

func normalizeTaskID(raw string) string {
	id := strings.TrimSpace(raw)
	if id != "" {
		return id
	}
	return NewJobID()
}
