package plugins

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
)

// What a manifest's `canvas` may hold.
const (
	maxCanvasInstructionsBytes = 8 * 1024
	maxCanvasActions           = 32
	maxCanvasCommandBytes      = 4 * 1024
	maxCanvasCommandSeconds    = 120
	// canvasRunTask is the one value an action's `run` may have: a task in the chat the page is
	// open beside, which is also what an action without a `command` does.
	canvasRunTask = "task"
	// CapabilityVoice lets a plugin (and its canvas) use the Console's host-proxied voice turn bridge.
	CapabilityVoice = "voice"
	// CanvasCapabilityVoice is kept as an alias for CapabilityVoice.
	CanvasCapabilityVoice = CapabilityVoice
	// CapabilityWorkspace tells a plugin's page and its actions' commands about the workspace of the
	// chat the page is open beside (workspace.go).
	CapabilityWorkspace = "workspace"
)

var canvasActionNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// canvasClaim is a manifest's `canvas` as written, before the page it names was looked at.
type canvasClaim struct {
	Entry        string
	Instructions string
	Capabilities []string
	Actions      []CanvasAction
	// StartExpanded is `start_expanded`; false when the manifest leaves it out.
	StartExpanded bool
}

// parseCanvasClaim reads the decoded `canvas` value of a manifest. A value that does not read is
// an error that says what is wrong.
func parseCanvasClaim(raw any) (canvasClaim, error) {
	fields, ok := raw.(map[string]any)
	if !ok {
		return canvasClaim{}, fmt.Errorf("canvas must be a mapping with `entry` and `actions`")
	}
	entry, err := cleanCanvasEntry(fields["entry"])
	if err != nil {
		return canvasClaim{}, err
	}
	claim := canvasClaim{Entry: entry}
	if fields["instructions"] != nil {
		text, ok := fields["instructions"].(string)
		if !ok || len(text) > maxCanvasInstructionsBytes {
			return canvasClaim{}, fmt.Errorf("canvas.instructions must be text of at most %d KB", maxCanvasInstructionsBytes/1024)
		}
		claim.Instructions = strings.TrimSpace(text)
	}
	if fields["capabilities"] != nil {
		caps, err := parseCapabilityList(fields["capabilities"], "canvas.capabilities")
		if err != nil {
			return canvasClaim{}, err
		}
		claim.Capabilities = caps
	}
	if value, ok := fields["start_expanded"].(bool); ok {
		claim.StartExpanded = value
	} else if fields["start_expanded"] != nil {
		return canvasClaim{}, fmt.Errorf("canvas.start_expanded must be true or false")
	}
	rawActions, _ := fields["actions"].([]any)
	if fields["actions"] != nil && rawActions == nil {
		return canvasClaim{}, fmt.Errorf("canvas.actions must be a list")
	}
	if len(rawActions) > maxCanvasActions {
		return canvasClaim{}, fmt.Errorf("canvas.actions has more than %d actions", maxCanvasActions)
	}
	seen := make(map[string]bool, len(rawActions))
	for i, item := range rawActions {
		action, err := parseCanvasAction(item)
		if err != nil {
			return canvasClaim{}, fmt.Errorf("canvas.actions[%d]: %w", i, err)
		}
		if seen[action.Name] {
			return canvasClaim{}, fmt.Errorf("canvas.actions[%d]: action %q is declared twice", i, action.Name)
		}
		seen[action.Name] = true
		claim.Actions = append(claim.Actions, action)
	}
	return claim, nil
}

func parseCapabilityList(raw any, field string) ([]string, error) {
	rawCaps, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("%s must be a list", field)
	}
	seenCaps := make(map[string]bool, len(rawCaps))
	var out []string
	for i, item := range rawCaps {
		capName, ok := item.(string)
		capName = strings.TrimSpace(capName)
		if !ok || capName == "" {
			return nil, fmt.Errorf("%s[%d]: capability must be a non-empty string", field, i)
		}
		if capName != CapabilityVoice && capName != CapabilityWorkspace {
			return nil, fmt.Errorf("%s[%d]: unknown capability %q", field, i, capName)
		}
		if seenCaps[capName] {
			return nil, fmt.Errorf("%s[%d]: capability %q is declared twice", field, i, capName)
		}
		seenCaps[capName] = true
		out = append(out, capName)
	}
	return out, nil
}

func mergeCapabilities(base, extra []string) []string {
	if len(extra) == 0 {
		return base
	}
	out := append([]string(nil), base...)
	for _, capName := range extra {
		found := false
		for _, existing := range out {
			if existing == capName {
				found = true
				break
			}
		}
		if !found {
			out = append(out, capName)
		}
	}
	return out
}

func cleanCanvasEntry(raw any) (string, error) {
	entry, _ := raw.(string)
	// "./canvas/index.html" is the same path as "canvas/index.html".
	entry = strings.TrimPrefix(strings.TrimSpace(entry), "./")
	if entry == "" {
		return "", fmt.Errorf("canvas.entry is required: the page's path inside the plugin's folder")
	}
	if strings.ContainsAny(entry, "\\\x00") || strings.HasPrefix(entry, "/") || path.Clean(entry) != entry || entry == ".." || strings.HasPrefix(entry, "../") {
		return "", fmt.Errorf("canvas.entry must be a clean relative path inside the plugin's folder")
	}
	switch strings.ToLower(path.Ext(entry)) {
	case ".html", ".htm":
	default:
		return "", fmt.Errorf("canvas.entry must be an .html file")
	}
	return entry, nil
}

func parseCanvasAction(raw any) (CanvasAction, error) {
	fields, ok := raw.(map[string]any)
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
	if fields["run"] != nil {
		if run, _ := fields["run"].(string); strings.TrimSpace(run) != canvasRunTask {
			return CanvasAction{}, fmt.Errorf("run must be `task`: an action without a `command` runs as a task in the chat the page is open beside")
		}
	}
	for _, key := range []string{"exec", "script"} {
		if fields[key] != nil {
			return CanvasAction{}, fmt.Errorf("%s is not supported: name the action's `command`", key)
		}
	}
	if fields["command"] != nil {
		command, _ := fields["command"].(string)
		if strings.TrimSpace(command) == "" || len(command) > maxCanvasCommandBytes {
			return CanvasAction{}, fmt.Errorf("command must be a shell command of at most %d KB", maxCanvasCommandBytes/1024)
		}
		if fields["run"] != nil {
			return CanvasAction{}, fmt.Errorf("an action has a `command` or runs as a task, not both")
		}
		action.Command = command
		if fields["timeout"] != nil {
			seconds, ok := fields["timeout"].(float64)
			if !ok || seconds <= 0 || seconds > maxCanvasCommandSeconds {
				return CanvasAction{}, fmt.Errorf("timeout must be seconds, at most %d", maxCanvasCommandSeconds)
			}
			action.TimeoutSeconds = seconds
		}
	}
	if fields["schema"] != nil {
		schema, ok := fields["schema"].(map[string]any)
		if !ok {
			return CanvasAction{}, fmt.Errorf("schema must be a JSON Schema object")
		}
		action.Schema = schema
	}
	return action, nil
}

// canvasArgsError says why an action's arguments were not taken. Schema is set when the fault is
// the declared schema's (it does not read), not the arguments'.
type canvasArgsError struct {
	Schema bool
	Err    error
}

func (e *canvasArgsError) Error() string {
	if e.Schema {
		return "the action's schema does not read: " + e.Err.Error()
	}
	return "args do not match the action's schema: " + e.Err.Error()
}

// validateCanvasArgs checks an action's arguments against the JSON Schema declared for it.
func validateCanvasArgs(schema map[string]any, args any) error {
	data, err := json.Marshal(schema)
	if err != nil {
		return &canvasArgsError{Schema: true, Err: err}
	}
	var parsed jsonschema.Schema
	if err := json.Unmarshal(data, &parsed); err != nil {
		return &canvasArgsError{Schema: true, Err: err}
	}
	// No loader: a schema that refers outside itself does not resolve, and is refused.
	resolved, err := parsed.Resolve(nil)
	if err != nil {
		return &canvasArgsError{Schema: true, Err: err}
	}
	if err := resolved.Validate(args); err != nil {
		return &canvasArgsError{Err: err}
	}
	return nil
}

// CanvasContentSecurityPolicy is the policy of a plugin's page. The page may load nothing from the
// network and call out to nothing: scripts, styles, images and fonts are the page's own, written
// inline or as data: URLs. What it shows comes from the Console, over the frame's message bridge.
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

// canvasDocument puts the policy before everything the page's author wrote, so nothing in the page
// (a comment, an early script) can come ahead of it. The page's own doctype, now second, is
// ignored by the parser.
func canvasDocument(html string) string {
	return `<!doctype html><meta http-equiv="Content-Security-Policy" content="` + CanvasContentSecurityPolicy() + `">` + "\n" + html
}
