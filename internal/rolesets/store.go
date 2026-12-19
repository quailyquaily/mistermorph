package rolesets

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/agentdb"
	"github.com/quailyquaily/mistermorph/internal/statepaths"
)

// Store reads and writes the owner's role sets in agent.db. Reading never creates the database: a
// state folder without one has the templates and nothing else.
type Store struct {
	path string
}

// ForStateDir is the store on agent.db in stateDir. An empty stateDir gives a store that has only
// the templates and refuses to save.
func ForStateDir(stateDir string) *Store {
	stateDir = strings.TrimSpace(stateDir)
	if stateDir == "" {
		return &Store{}
	}
	return &Store{path: filepath.Join(filepath.Clean(stateDir), statepaths.AgentDBFilename)}
}

func (s *Store) db(ctx context.Context, create bool) (*agentdb.DB, error) {
	if s == nil || s.path == "" {
		if create {
			return nil, errors.New("role sets need a state folder")
		}
		return nil, nil
	}
	if !create {
		if _, err := os.Stat(s.path); err != nil {
			if os.IsNotExist(err) {
				return nil, nil
			}
			return nil, err
		}
	}
	return agentdb.Cached(s.path).Get(ctx)
}

type storedSet struct {
	Set
	deleted bool
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func readStored(ctx context.Context, q queryer) ([]storedSet, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, name, template, deleted FROM role_sets ORDER BY position, id`)
	if err != nil {
		return nil, err
	}
	var out []storedSet
	index := map[string]int{}
	for rows.Next() {
		var set storedSet
		var deleted int
		if err := rows.Scan(&set.ID, &set.Name, &set.Template, &deleted); err != nil {
			_ = rows.Close()
			return nil, err
		}
		set.deleted = deleted != 0
		set.Roles = []Role{}
		index[set.ID] = len(out)
		out = append(out, set)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = q.QueryContext(ctx, `SELECT set_id, id, name, use_when, prompt, model_profile, tools FROM roles ORDER BY set_id, position, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var setID, tools string
		var role Role
		if err := rows.Scan(&setID, &role.ID, &role.Name, &role.UseWhen, &role.Prompt, &role.ModelProfile, &tools); err != nil {
			return nil, err
		}
		// A list that does not read leaves the role without one; a save writes it again.
		_ = json.Unmarshal([]byte(tools), &role.Tools)
		if len(role.Tools) == 0 {
			role.Tools = nil
		}
		if i, ok := index[setID]; ok {
			out[i].Roles = append(out[i].Roles, role)
		}
	}
	return out, rows.Err()
}

// merge is the list the owner sees: the templates in their order, each as the owner changed it or
// left out when deleted, then the owner's other sets in theirs.
func merge(stored []storedSet) []Set {
	byID := map[string]storedSet{}
	for _, set := range stored {
		byID[set.ID] = set
	}
	out := []Set{}
	shown := map[string]bool{}
	for _, tpl := range loadTemplates() {
		shown[tpl.ID] = true
		own, ok := byID[tpl.ID]
		switch {
		case !ok:
			out = append(out, tpl.clone())
		case !own.deleted:
			set := own.Set.clone()
			set.Template = tpl.ID
			out = append(out, set)
		}
	}
	for _, set := range stored {
		if !shown[set.ID] && !set.deleted {
			out = append(out, set.Set.clone())
		}
	}
	return out
}

// List is every set: the templates, the owner's own, and then the installed plugins' (PluginSets).
func (s *Store) List(ctx context.Context) ([]Set, error) {
	db, err := s.db(ctx, false)
	if err != nil {
		return nil, err
	}
	if db == nil {
		return append(Templates(), s.PluginSets()...), nil
	}
	stored, err := readStored(ctx, db)
	if err != nil {
		return nil, err
	}
	return append(merge(stored), s.PluginSets()...), nil
}

// Get is the set with id, and whether there is one.
func (s *Store) Get(ctx context.Context, id string) (Set, bool, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return Set{}, false, nil
	}
	sets, err := s.List(ctx)
	if err != nil {
		return Set{}, false, err
	}
	set, ok := Find(sets, id)
	return set, ok, nil
}

// Replace makes the owner's list exactly sets, in their order, and returns it as List does. The
// plugins' sets among them are left out: they are not stored. A set that is
// a template unchanged is not stored; a template the list leaves out is recorded as deleted.
func (s *Store) Replace(ctx context.Context, sets []Set) ([]Set, error) {
	sets, err := Normalize(sets)
	if err != nil {
		return nil, err
	}
	db, err := s.db(ctx, true)
	if err != nil {
		return nil, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	created := map[string]string{}
	rows, err := tx.QueryContext(ctx, `SELECT id, created_at FROM role_sets`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, at string
		if err := rows.Scan(&id, &at); err != nil {
			_ = rows.Close()
			return nil, err
		}
		created[id] = at
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM roles`); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM role_sets`); err != nil {
		return nil, err
	}
	now := agentdb.Now()
	insert := func(position int, set Set, deleted bool) error {
		createdAt := created[set.ID]
		if createdAt == "" {
			createdAt = now
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO role_sets (id, position, name, template, deleted, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, set.ID, position, set.Name, set.Template, agentdb.Bool(deleted), createdAt, now); err != nil {
			return err
		}
		for i, role := range set.Roles {
			tools := "[]"
			if len(role.Tools) > 0 {
				raw, err := json.Marshal(role.Tools)
				if err != nil {
					return err
				}
				tools = string(raw)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO roles (set_id, id, position, name, use_when, prompt, model_profile, tools)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, set.ID, role.ID, i, role.Name, role.UseWhen, role.Prompt, role.ModelProfile, tools); err != nil {
				return err
			}
		}
		return nil
	}
	kept := map[string]bool{}
	for i, set := range sets {
		kept[set.ID] = true
		if set.Builtin {
			continue
		}
		if err := insert(i, set, false); err != nil {
			return nil, err
		}
	}
	for i, tpl := range loadTemplates() {
		if !kept[tpl.ID] {
			if err := insert(len(sets)+i, Set{ID: tpl.ID, Name: tpl.Name, Template: tpl.ID}, true); err != nil {
				return nil, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.List(ctx)
}
