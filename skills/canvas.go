package skills

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"gopkg.in/yaml.v3"
)

// Canvas is the page a skill shows in the Console: one HTML file, and the actions that page may
// send. The page runs in a sandboxed frame and reaches the agent only through these actions, each
// of which starts a task in the chat the canvas is open in.
//
// A skill's author declares it under `canvas` in the frontmatter of SKILL.md. A skill that ships
// none can be given one: an overlay, kept beside the skills folder (CanvasOverlayFile), so that
// the skill's own files stay as they were installed and an update leaves the canvas alone.
type Canvas struct {
	// Entry is the page's path inside Dir, slash-separated.
	Entry string
	// Instructions say, in the author's words, how a task handles the actions. They go into the
	// task an action starts, beside the skill itself.
	Instructions string
	Actions      []CanvasAction
	// Source is CanvasSourceSkill or CanvasSourceOverlay; Dir the folder Entry is in.
	Source string
	Dir    string
}

// Where a canvas is declared.
const (
	CanvasSourceSkill   = "skill"
	CanvasSourceOverlay = "overlay"
	// CanvasSourcePlugin is a page a plugin's manifest claims (internal/plugins).
	CanvasSourcePlugin = "plugin"
)

const (
	// DataDirName is the folder beside the skills folder that holds what skills keep: a skill at
	// <state>/skills/<id> keeps its data in <state>/skill_data/<id>.
	DataDirName = "skill_data"
	// CanvasOverlayDirName is the folder of a skill's data that holds a canvas made for it, and
	// CanvasOverlayFile the file there that declares it, shaped as the frontmatter's `canvas`.
	CanvasOverlayDirName = "canvas"
	CanvasOverlayFile    = "canvas.yaml"
)

const maxCanvasOverlayBytes = 64 * 1024

// CanvasAction is one message the Console accepts from a skill's canvas page.
type CanvasAction struct {
	Name string
	// Schema is the JSON Schema the action's arguments must match; nil accepts any object.
	Schema map[string]any
	// Confirm is false only when the frontmatter says `confirm: false`: the Console then sends
	// the action without asking first.
	Confirm bool
	// Command is set only for an action of a plugin's canvas: the shell command that carries the
	// action out, in place of a task. TimeoutSeconds is 0 for the default.
	Command        string
	TimeoutSeconds float64
}

// CanvasRunTask is the one way an action runs: as a task in the chat the canvas is open in.
const CanvasRunTask = "task"

const maxCanvasInstructionsBytes = 8 * 1024

const maxCanvasActions = 32

var canvasActionNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// Action finds a declared action by its exact name.
func (c *Canvas) Action(name string) (CanvasAction, bool) {
	if c == nil {
		return CanvasAction{}, false
	}
	for _, action := range c.Actions {
		if action.Name == name {
			return action, true
		}
	}
	return CanvasAction{}, false
}

// ParseCanvas reads the frontmatter's `canvas` value. A missing value is no canvas and no error;
// a value that does not read is an error that says what is wrong, and no canvas.
func ParseCanvas(raw any) (*Canvas, error) { return parseCanvas(raw, false) }

// ParsePluginCanvas reads the `canvas` value of a plugin's manifest: the same keys, and an action
// may name the `command` that carries it out (a plugin's commands run as its hooks do).
func ParsePluginCanvas(raw any) (*Canvas, error) {
	canvas, err := parseCanvas(raw, true)
	if canvas != nil {
		canvas.Source = CanvasSourcePlugin
	}
	return canvas, err
}

func parseCanvas(raw any, plugin bool) (*Canvas, error) {
	if raw == nil {
		return nil, nil
	}
	fields, ok := stringKeyed(raw)
	if !ok {
		return nil, fmt.Errorf("canvas must be a mapping with `entry` and `actions`")
	}
	entry, err := cleanCanvasEntry(fields["entry"])
	if err != nil {
		return nil, err
	}
	canvas := &Canvas{Entry: entry, Source: CanvasSourceSkill}
	if fields["instructions"] != nil {
		text, ok := fields["instructions"].(string)
		if !ok || len(text) > maxCanvasInstructionsBytes {
			return nil, fmt.Errorf("canvas.instructions must be text of at most %d KB", maxCanvasInstructionsBytes/1024)
		}
		canvas.Instructions = strings.TrimSpace(text)
	}
	rawActions, _ := fields["actions"].([]any)
	if fields["actions"] != nil && rawActions == nil {
		return nil, fmt.Errorf("canvas.actions must be a list")
	}
	if len(rawActions) > maxCanvasActions {
		return nil, fmt.Errorf("canvas.actions has more than %d actions", maxCanvasActions)
	}
	seen := make(map[string]bool, len(rawActions))
	for i, item := range rawActions {
		action, err := parseCanvasAction(item, plugin)
		if err != nil {
			return nil, fmt.Errorf("canvas.actions[%d]: %w", i, err)
		}
		if seen[action.Name] {
			return nil, fmt.Errorf("canvas.actions[%d]: action %q is declared twice", i, action.Name)
		}
		seen[action.Name] = true
		canvas.Actions = append(canvas.Actions, action)
	}
	return canvas, nil
}

func cleanCanvasEntry(raw any) (string, error) {
	entry, _ := raw.(string)
	entry = strings.TrimSpace(entry)
	if entry == "" {
		return "", fmt.Errorf("canvas.entry is required: the page's path inside the skill folder")
	}
	if strings.ContainsAny(entry, "\\\x00") || strings.HasPrefix(entry, "/") || path.Clean(entry) != entry || entry == ".." || strings.HasPrefix(entry, "../") {
		return "", fmt.Errorf("canvas.entry must be a clean relative path inside the skill folder")
	}
	switch strings.ToLower(path.Ext(entry)) {
	case ".html", ".htm":
	default:
		return "", fmt.Errorf("canvas.entry must be an .html file")
	}
	return entry, nil
}

func parseCanvasAction(raw any, plugin bool) (CanvasAction, error) {
	fields, ok := stringKeyed(raw)
	if !ok {
		return CanvasAction{}, fmt.Errorf("an action must be a mapping with a `name`")
	}
	name, _ := fields["name"].(string)
	name = strings.TrimSpace(name)
	if !canvasActionNamePattern.MatchString(name) {
		return CanvasAction{}, fmt.Errorf("name must be lower-case letters, digits and underscores, starting with a letter")
	}
	action := CanvasAction{Name: name, Confirm: true}
	if value, ok := fields["confirm"].(bool); ok {
		action.Confirm = value
	} else if fields["confirm"] != nil {
		return CanvasAction{}, fmt.Errorf("confirm must be true or false")
	}
	// Every action runs as a task in the chat; `run` may say so, and nothing else.
	if fields["run"] != nil {
		if run, _ := fields["run"].(string); strings.TrimSpace(run) != CanvasRunTask {
			return CanvasAction{}, fmt.Errorf("run must be `task`: an action runs as a task in the chat the canvas is open in")
		}
	}
	for _, key := range []string{"exec", "command", "script"} {
		if fields[key] == nil || (plugin && key == "command") {
			continue
		}
		if plugin {
			return CanvasAction{}, fmt.Errorf("%s is not supported: name the action's `command`", key)
		}
		return CanvasAction{}, fmt.Errorf("%s is not supported: an action runs no code, it starts a task", key)
	}
	if plugin && fields["command"] != nil {
		command, _ := fields["command"].(string)
		if strings.TrimSpace(command) == "" || len(command) > maxCanvasCommandBytes {
			return CanvasAction{}, fmt.Errorf("command must be a shell command of at most %d KB", maxCanvasCommandBytes/1024)
		}
		if fields["run"] != nil {
			return CanvasAction{}, fmt.Errorf("an action has a `command` or runs as a task, not both")
		}
		action.Command = command
		if fields["timeout"] != nil {
			seconds, ok := canvasNumber(fields["timeout"])
			if !ok || seconds <= 0 || seconds > maxCanvasCommandSeconds {
				return CanvasAction{}, fmt.Errorf("timeout must be seconds, at most %d", maxCanvasCommandSeconds)
			}
			action.TimeoutSeconds = seconds
		}
	}
	if fields["schema"] != nil {
		schema, ok := jsonValue(fields["schema"]).(map[string]any)
		if !ok {
			return CanvasAction{}, fmt.Errorf("schema must be a JSON Schema object")
		}
		action.Schema = schema
	}
	return action, nil
}

const (
	maxCanvasCommandBytes   = 4 * 1024
	maxCanvasCommandSeconds = 120
)

func canvasNumber(raw any) (float64, bool) {
	switch value := raw.(type) {
	case float64:
		return value, true
	case int:
		return float64(value), true
	case int64:
		return float64(value), true
	}
	return 0, false
}

// CanvasArgsError says why an action's arguments were not taken. Schema is set when the fault is
// the declared schema's (it does not read), not the arguments'.
type CanvasArgsError struct {
	Schema bool
	Err    error
}

func (e *CanvasArgsError) Error() string {
	if e.Schema {
		return "the action's schema does not read: " + e.Err.Error()
	}
	return "args do not match the action's schema: " + e.Err.Error()
}

// ValidateCanvasArgs checks an action's arguments against the JSON Schema declared for it.
func ValidateCanvasArgs(schema map[string]any, args any) error {
	data, err := json.Marshal(schema)
	if err != nil {
		return &CanvasArgsError{Schema: true, Err: err}
	}
	var parsed jsonschema.Schema
	if err := json.Unmarshal(data, &parsed); err != nil {
		return &CanvasArgsError{Schema: true, Err: err}
	}
	// No loader: a schema that refers outside itself does not resolve, and is refused.
	resolved, err := parsed.Resolve(nil)
	if err != nil {
		return &CanvasArgsError{Schema: true, Err: err}
	}
	if err := resolved.Validate(args); err != nil {
		return &CanvasArgsError{Err: err}
	}
	return nil
}

// stringKeyed reads a YAML mapping, whose keys the decoder may hand over as any.
func stringKeyed(raw any) (map[string]any, bool) {
	value, ok := jsonValue(raw).(map[string]any)
	return value, ok
}

// jsonValue turns what the YAML decoder made into what encoding/json would have: every mapping a
// map[string]any, all the way down.
func jsonValue(raw any) any {
	switch value := raw.(type) {
	case map[string]any:
		out := make(map[string]any, len(value))
		for key, item := range value {
			out[key] = jsonValue(item)
		}
		return out
	case map[any]any:
		out := make(map[string]any, len(value))
		for key, item := range value {
			out[fmt.Sprint(key)] = jsonValue(item)
		}
		return out
	case []any:
		out := make([]any, len(value))
		for i, item := range value {
			out[i] = jsonValue(item)
		}
		return out
	default:
		return raw
	}
}

// DataDir is the folder where a discovered skill keeps its data, beside the skills folder it was
// found in. Updating, reinstalling or removing the skill does not touch it.
func DataDir(skill Skill) (string, error) {
	id := filepath.ToSlash(strings.TrimSpace(skill.ID))
	root := strings.TrimSpace(skill.RootDir)
	if id == "" || root == "" || strings.ContainsAny(id, "\\\x00") || strings.HasPrefix(id, "/") || path.Clean(id) != id || id == "." || id == ".." || strings.HasPrefix(id, "../") {
		return "", fmt.Errorf("skill %q has no data folder", skill.ID)
	}
	return filepath.Join(filepath.Dir(filepath.Clean(root)), DataDirName, filepath.FromSlash(id)), nil
}

// CanvasOverlayDir is the folder that holds a canvas made for a skill that ships none.
func CanvasOverlayDir(skill Skill) (string, error) {
	dir, err := DataDir(skill)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, CanvasOverlayDirName), nil
}

// withCanvas sets where the skill's own canvas lives, or takes the overlay when the skill
// declares none. A problem with the overlay is reported as the skill's canvas problem.
func withCanvas(skill Skill) Skill {
	if skill.Canvas != nil {
		skill.Canvas.Dir = skill.Dir
		return skill
	}
	if skill.CanvasProblem != "" {
		return skill
	}
	dir, err := CanvasOverlayDir(skill)
	if err != nil {
		return skill
	}
	file := filepath.Join(dir, CanvasOverlayFile)
	info, err := os.Lstat(file)
	if err != nil {
		return skill
	}
	if !info.Mode().IsRegular() || info.Size() > maxCanvasOverlayBytes {
		skill.CanvasProblem = fmt.Sprintf("%s must be a file of at most %d KB", CanvasOverlayFile, maxCanvasOverlayBytes/1024)
		return skill
	}
	data, err := os.ReadFile(file)
	if err != nil {
		skill.CanvasProblem = err.Error()
		return skill
	}
	var raw any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		skill.CanvasProblem = CanvasOverlayFile + " does not read as YAML: " + err.Error()
		return skill
	}
	if fields, ok := stringKeyed(raw); ok && fields["canvas"] != nil && fields["entry"] == nil {
		// Written as the frontmatter is, under a `canvas` key: taken too.
		raw = fields["canvas"]
	}
	canvas, err := ParseCanvas(raw)
	if err != nil {
		skill.CanvasProblem = CanvasOverlayFile + ": " + err.Error()
		return skill
	}
	if canvas == nil {
		return skill
	}
	canvas.Source = CanvasSourceOverlay
	canvas.Dir = dir
	skill.Canvas = canvas
	return skill
}

// CanvasContentSecurityPolicy is the policy of a canvas page, a skill's or a plugin's. The page may
// load nothing from the network and call out to nothing: scripts, styles, images and fonts are
// the page's own, written inline or as data: URLs. What it shows comes from the Console, over the
// frame's message bridge.
func CanvasContentSecurityPolicy() string {
	return strings.Join([]string{
		"default-src 'none'",
		"script-src 'unsafe-inline'",
		"style-src 'unsafe-inline'",
		"img-src data: blob:",
		"font-src data:",
		"media-src data: blob:",
		"connect-src 'none'",
		"frame-src 'none'",
		"worker-src 'none'",
		"object-src 'none'",
		"form-action 'none'",
	}, "; ")
}

// CanvasDocument puts the policy before everything the page's author wrote, so nothing in the page
// (a comment, an early script) can come ahead of it. The page's own doctype, now second, is
// ignored by the parser.
func CanvasDocument(html string) string {
	return `<!doctype html><meta http-equiv="Content-Security-Policy" content="` + CanvasContentSecurityPolicy() + `">` + "\n" + html
}
