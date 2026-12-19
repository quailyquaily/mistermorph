// Package rolesets holds the role sets the agent's helpers take their roles from
// (docs/feat/feat_20261206_roles_system.html): the avatars at work in its topics take one set, and
// its subagents and coders take one, each in place of a name set (internal/namesets) when the owner
// picks one (avatars.role_set, tools.agent_role_set).
//
// A role is a name with instructions of its own. The agent picks it by its "use when" line each
// time it starts a helper, and the helper then goes by the role's name, reads the role's prompt and,
// when the role names one, runs on its model profile.
//
// Sets come from two places. Templates ship in the binary (templates/*.yaml) and are used as they
// are; nothing of them is stored. The owner's sets are in agent.db (tables role_sets and roles): the
// ones made from nothing, and each template the owner changed, saved under the template's ID so
// that a later template never overwrites it. A template the owner deleted leaves a row that says so.
package rolesets

import (
	"embed"
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/quailyquaily/mistermorph/internal/namesets"
	"github.com/quailyquaily/mistermorph/internal/plugins"
)

// Role is one role of a set.
type Role struct {
	// ID is what the agent passes to assign the role. It is made from the name when the role is
	// created and never changes after.
	ID string `json:"id" yaml:"id"`
	// Name is what a helper with the role is called.
	Name string `json:"name" yaml:"name"`
	// UseWhen is one line on the work the role suits; the agent chooses by it.
	UseWhen string `json:"use_when" yaml:"use_when"`
	// Prompt is added to the helper's instructions. The agent never sees it.
	Prompt string `json:"prompt" yaml:"prompt"`
	// ModelProfile, when set, names one of llm.profiles.
	ModelProfile string `json:"model_profile,omitempty" yaml:"model_profile,omitempty"`
	// Tools, when set, are the only tools a helper with the role may use, by their names here
	// (read_file, bash, ...); none means any. A subagent gets no tool outside the list, and a
	// role that has one is not given to a coder, whose tools are its own.
	Tools []string `json:"tools,omitempty" yaml:"tools,omitempty"`
}

// Set is a named list of roles.
type Set struct {
	ID   string `json:"id" yaml:"id"`
	Name string `json:"name" yaml:"name"`
	// Template is the template the set came from, "" for one made from nothing.
	Template string `json:"template,omitempty" yaml:"-"`
	// Builtin marks a template the owner has not changed: nothing of it is stored.
	Builtin bool `json:"builtin,omitempty" yaml:"-"`
	// Plugin names the installed plugin whose agent files make the set (plugins.go). Such a set
	// is read from the plugin each time: it is never stored, and a save neither changes nor
	// removes it.
	Plugin string `json:"plugin,omitempty" yaml:"-"`
	Roles  []Role `json:"roles" yaml:"roles"`
}

const (
	// MaxSets and MaxRoles bound what a save may hold.
	MaxSets  = 50
	MaxRoles = 50

	maxNameRunes    = 80
	maxUseWhenRunes = 300
	maxPromptRunes  = 20000
	maxIDLen        = 48
	maxRoleTools    = 64
	maxToolNameLen  = 128
)

//go:embed templates/*.yaml
var templateFiles embed.FS

var loadTemplates = sync.OnceValue(func() []Set {
	entries, err := templateFiles.ReadDir("templates")
	if err != nil {
		panic(err)
	}
	var out []Set
	for _, entry := range entries {
		raw, err := templateFiles.ReadFile(path.Join("templates", entry.Name()))
		if err != nil {
			panic(err)
		}
		var set Set
		if err := yaml.Unmarshal(raw, &set); err != nil {
			panic(fmt.Errorf("role set template %s: %w", entry.Name(), err))
		}
		normalized, err := normalizeSet(set)
		if err != nil {
			panic(fmt.Errorf("role set template %s: %w", entry.Name(), err))
		}
		normalized.Template, normalized.Builtin = normalized.ID, true
		out = append(out, normalized)
	}
	// Engineering first, then the others by name.
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].ID == "engineering") != (out[j].ID == "engineering") {
			return out[i].ID == "engineering"
		}
		return out[i].Name < out[j].Name
	})
	return out
})

// Templates are the sets that ship with the runtime, in the order they are offered.
func Templates() []Set {
	return cloneSets(loadTemplates())
}

func template(id string) (Set, bool) {
	for _, set := range loadTemplates() {
		if set.ID == id {
			return set.clone(), true
		}
	}
	return Set{}, false
}

// Role is the set's role with id.
func (s Set) Role(id string) (Role, bool) {
	id = strings.TrimSpace(id)
	for _, role := range s.Roles {
		if role.ID == id {
			return role, true
		}
	}
	return Role{}, false
}

func (s Set) clone() Set {
	out := s
	out.Roles = make([]Role, len(s.Roles))
	for i, role := range s.Roles {
		role.Tools = slices.Clone(role.Tools)
		out.Roles[i] = role
	}
	return out
}

func sameRole(a, b Role) bool {
	return a.ID == b.ID && a.Name == b.Name && a.UseWhen == b.UseWhen && a.Prompt == b.Prompt &&
		a.ModelProfile == b.ModelProfile && slices.Equal(a.Tools, b.Tools)
}

func cloneSets(sets []Set) []Set {
	out := make([]Set, len(sets))
	for i, set := range sets {
		out[i] = set.clone()
	}
	return out
}

// sameContent reports whether two sets have the same name and the same roles in the same order.
func sameContent(a, b Set) bool {
	return a.Name == b.Name && slices.EqualFunc(a.Roles, b.Roles, sameRole)
}

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// ValidID reports whether id can be a set's or a role's ID.
func ValidID(id string) bool {
	return len(id) <= maxIDLen && idPattern.MatchString(id)
}

// Slug makes an ID from a name: its ASCII letters and digits in lower case, joined by "-". A name
// with none of them gives fallback.
func Slug(name, fallback string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
		default:
			dash = true
		}
		if b.Len() >= maxIDLen-4 {
			break
		}
	}
	if b.Len() == 0 {
		return fallback
	}
	return b.String()
}

// uniqueID is base, or base-2, base-3, … for the first one taken does not have.
func uniqueID(base string, taken map[string]bool) string {
	id := base
	for n := 2; taken[id]; n++ {
		id = fmt.Sprintf("%s-%d", base, n)
	}
	return id
}

func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func normalizeSet(set Set) (Set, error) {
	out := Set{ID: strings.TrimSpace(set.ID), Name: oneLine(set.Name), Roles: make([]Role, 0, len(set.Roles))}
	if out.Name == "" {
		return Set{}, fmt.Errorf("a role set needs a name")
	}
	if utf8.RuneCountInString(out.Name) > maxNameRunes {
		return Set{}, fmt.Errorf("role set name %q is too long (at most %d characters)", out.Name, maxNameRunes)
	}
	if out.ID != "" && !ValidID(out.ID) {
		return Set{}, fmt.Errorf("role set id %q is not valid", out.ID)
	}
	if len(set.Roles) > MaxRoles {
		return Set{}, fmt.Errorf("role set %q has too many roles (at most %d)", out.Name, MaxRoles)
	}
	taken := map[string]bool{}
	for _, role := range set.Roles {
		if id := strings.TrimSpace(role.ID); id != "" {
			if !ValidID(id) {
				return Set{}, fmt.Errorf("role id %q in %q is not valid", id, out.Name)
			}
			if taken[id] {
				return Set{}, fmt.Errorf("role id %q is used twice in %q", id, out.Name)
			}
			taken[id] = true
		}
	}
	for _, role := range set.Roles {
		next := Role{
			ID:           strings.TrimSpace(role.ID),
			Name:         oneLine(role.Name),
			UseWhen:      oneLine(role.UseWhen),
			Prompt:       strings.TrimSpace(role.Prompt),
			ModelProfile: strings.TrimSpace(role.ModelProfile),
			Tools:        plugins.NormalizeToolList(role.Tools),
		}
		if len(next.Tools) > maxRoleTools {
			return Set{}, fmt.Errorf("the tools of %q are too many (at most %d)", next.Name, maxRoleTools)
		}
		for _, tool := range next.Tools {
			if len(tool) > maxToolNameLen || strings.ContainsAny(tool, " \t\r\n,") {
				return Set{}, fmt.Errorf("%q in the tools of %q is not a tool's name", tool, next.Name)
			}
		}
		if next.Name == "" {
			return Set{}, fmt.Errorf("every role in %q needs a name", out.Name)
		}
		if utf8.RuneCountInString(next.Name) > maxNameRunes {
			return Set{}, fmt.Errorf("role name %q is too long (at most %d characters)", next.Name, maxNameRunes)
		}
		if utf8.RuneCountInString(next.UseWhen) > maxUseWhenRunes {
			return Set{}, fmt.Errorf("the \"use when\" line of %q is too long (at most %d characters)", next.Name, maxUseWhenRunes)
		}
		if utf8.RuneCountInString(next.Prompt) > maxPromptRunes {
			return Set{}, fmt.Errorf("the prompt of %q is too long (at most %d characters)", next.Name, maxPromptRunes)
		}
		if next.ID == "" {
			// A new role: its ID comes from its name, and stays.
			next.ID = uniqueID(Slug(next.Name, "role"), taken)
			taken[next.ID] = true
		}
		out.Roles = append(out.Roles, next)
	}
	return out, nil
}

// Normalize checks a whole list of sets as a save gives it, and returns it cleaned: names and
// lines trimmed, and an ID made from the name for each set and role that has none. A set's ID is
// never a name set's, so the two can be told apart wherever a set is named. A plugin's sets are
// not the owner's to save: the list is returned without them.
func Normalize(sets []Set) ([]Set, error) {
	sets = slices.DeleteFunc(slices.Clone(sets), func(set Set) bool { return IsPluginSet(set) })
	if len(sets) > MaxSets {
		return nil, fmt.Errorf("too many role sets (at most %d)", MaxSets)
	}
	taken := map[string]bool{}
	for _, set := range namesets.Sets() {
		taken[set] = true
	}
	for _, set := range sets {
		if id := strings.TrimSpace(set.ID); id != "" {
			if taken[id] {
				if slices.Contains(namesets.Sets(), id) {
					return nil, fmt.Errorf("role set id %q is a name set's", id)
				}
				return nil, fmt.Errorf("role set id %q is used twice", id)
			}
			taken[id] = true
		}
	}
	out := make([]Set, 0, len(sets))
	for _, set := range sets {
		next, err := normalizeSet(set)
		if err != nil {
			return nil, err
		}
		if next.ID == "" {
			next.ID = uniqueID(Slug(next.Name, "role-set"), taken)
			taken[next.ID] = true
		}
		if tpl, ok := template(next.ID); ok {
			next.Template = tpl.ID
			next.Builtin = sameContent(next, tpl)
		}
		out = append(out, next)
	}
	return out, nil
}

// Find is the set with id in sets.
func Find(sets []Set, id string) (Set, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return Set{}, false
	}
	for _, set := range sets {
		if set.ID == id {
			return set, true
		}
	}
	return Set{}, false
}
