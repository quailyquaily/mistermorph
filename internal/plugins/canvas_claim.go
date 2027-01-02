package plugins

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
)

// What a manifest's `canvas` may hold.
const (
	CanvasTypeHTML             = "html"
	CanvasTypeNative           = "native"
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
	// Where the Console shows a plugin's canvas (`canvas.surface`).
	CanvasSurfaceTopic = "topic"
	CanvasSurfaceNav   = "nav"
	CanvasSurfaceBoth  = "both"
	// CapabilityOrchestration lets a plugin create, message, read and stop Console conversations
	// through the host orchestration API.
	CapabilityOrchestration = "orchestration"
	// CapabilityModels lets a plugin read the active priced model catalog (pricing, context windows,
	// and latest-generation metadata) through `host.models.catalog()`.
	CapabilityModels = "models"
	// CapabilityImage lets a plugin generate and edit images through the runtime's configured LLM
	// image route and inspect studio gallery history via `host.image`.
	CapabilityImage = "image"
)

var canvasActionNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// maxCanvasMedia is how many media sources a canvas may declare.
const maxCanvasMedia = 8

// CanvasMedia is one place a plugin's page may load audio and video from, beside what it carries
// itself: an origin written in the manifest, or the origin of the address a setting of the plugin
// holds (a service whose address the person gives). The page's own <audio> or <video> element
// plays from it; the page can still fetch nothing and connect to nothing.
type CanvasMedia struct {
	// Origin is scheme://host[:port], https or loopback http.
	Origin string `json:"origin,omitempty"`
	// Config is the key of a string setting of the plugin whose value names the origin.
	Config string `json:"config,omitempty"`
}

var canvasMediaOriginPattern = regexp.MustCompile(`^(https?)://([a-z0-9](?:[a-z0-9.-]{0,251}[a-z0-9])?|\[::1\])(?::([0-9]{1,5}))?$`)

// canvasMediaOrigin reads an address as a media origin: https to any host, plain http to this
// machine only (localhost, 127.0.0.1, [::1]). A path, a query and a trailing slash are dropped;
// credentials, other schemes and anything a policy could misread are refused.
func canvasMediaOrigin(address string) (string, error) {
	text := strings.ToLower(strings.TrimSpace(address))
	if at := strings.Index(text, "://"); at > 0 {
		if cut := strings.IndexAny(text[at+3:], "/?#"); cut >= 0 {
			text = text[:at+3+cut]
		}
	}
	m := canvasMediaOriginPattern.FindStringSubmatch(text)
	if m == nil {
		return "", fmt.Errorf("must be an origin such as https://media.example.com")
	}
	scheme, host, port := m[1], m[2], m[3]
	if port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return "", fmt.Errorf("has a port outside 1 to 65535")
		}
	}
	if scheme == "http" && host != "localhost" && host != "127.0.0.1" && host != "[::1]" {
		return "", fmt.Errorf("must use https (plain http is for localhost only)")
	}
	return text, nil
}

func parseCanvasMedia(raw any) ([]CanvasMedia, error) {
	items, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("canvas.media must be a list")
	}
	if len(items) > maxCanvasMedia {
		return nil, fmt.Errorf("canvas.media has more than %d entries", maxCanvasMedia)
	}
	seen := make(map[CanvasMedia]bool, len(items))
	var out []CanvasMedia
	for i, item := range items {
		var entry CanvasMedia
		switch value := item.(type) {
		case string:
			origin, err := canvasMediaOrigin(value)
			if err != nil {
				return nil, fmt.Errorf("canvas.media[%d]: %w", i, err)
			}
			// The manifest names an origin and nothing more: what a setting holds may be a longer address.
			if origin != strings.ToLower(strings.TrimSpace(value)) {
				return nil, fmt.Errorf("canvas.media[%d]: must be an origin without a path", i)
			}
			entry.Origin = origin
		case map[string]any:
			key, _ := value["config"].(string)
			key = strings.TrimSpace(key)
			if key == "" || len(value) != 1 {
				return nil, fmt.Errorf("canvas.media[%d]: must be an origin, or {\"config\": \"<key>\"} naming a setting", i)
			}
			entry.Config = key
		default:
			return nil, fmt.Errorf("canvas.media[%d]: must be an origin, or {\"config\": \"<key>\"} naming a setting", i)
		}
		if seen[entry] {
			return nil, fmt.Errorf("canvas.media[%d]: declared twice", i)
		}
		seen[entry] = true
		out = append(out, entry)
	}
	return out, nil
}

// canvasClaim is a manifest's `canvas` as written, before the page it names was looked at.
type canvasClaim struct {
	Entry        string
	Type         string
	Surface      string
	Instructions string
	Media        []CanvasMedia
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
	kind := CanvasTypeHTML
	if value, present := fields["type"]; present {
		if value != CanvasTypeHTML && value != CanvasTypeNative {
			return canvasClaim{}, fmt.Errorf("canvas.type must be %q or %q", CanvasTypeHTML, CanvasTypeNative)
		}
		kind = value.(string)
	}
	entry, err := cleanCanvasEntry(fields["entry"], kind)
	if err != nil {
		return canvasClaim{}, err
	}
	claim := canvasClaim{Entry: entry, Type: kind, Surface: CanvasSurfaceTopic}
	if rawSurface, present := fields["surface"]; present {
		surface, ok := rawSurface.(string)
		if !ok || (surface != CanvasSurfaceTopic && surface != CanvasSurfaceNav && surface != CanvasSurfaceBoth) {
			return canvasClaim{}, fmt.Errorf("canvas.surface must be %q, %q or %q", CanvasSurfaceTopic, CanvasSurfaceNav, CanvasSurfaceBoth)
		}
		claim.Surface = surface
	}
	if fields["instructions"] != nil {
		text, ok := fields["instructions"].(string)
		if !ok || len(text) > maxCanvasInstructionsBytes {
			return canvasClaim{}, fmt.Errorf("canvas.instructions must be text of at most %d KB", maxCanvasInstructionsBytes/1024)
		}
		claim.Instructions = strings.TrimSpace(text)
	}
	if fields["media"] != nil {
		media, err := parseCanvasMedia(fields["media"])
		if err != nil {
			return canvasClaim{}, err
		}
		claim.Media = media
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
		if capName != CapabilityVoice && capName != CapabilityWorkspace && capName != CapabilityOrchestration && capName != CapabilityModels && capName != CapabilityImage {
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

func cleanCanvasEntry(raw any, kind string) (string, error) {
	entry, _ := raw.(string)
	// "./canvas/index.html" is the same path as "canvas/index.html".
	entry = strings.TrimPrefix(strings.TrimSpace(entry), "./")
	if entry == "" {
		return "", fmt.Errorf("canvas.entry is required: the page's path inside the plugin's folder")
	}
	if strings.ContainsAny(entry, "\\\x00") || strings.HasPrefix(entry, "/") || path.Clean(entry) != entry || entry == ".." || strings.HasPrefix(entry, "../") {
		return "", fmt.Errorf("canvas.entry must be a clean relative path inside the plugin's folder")
	}
	ext := strings.ToLower(path.Ext(entry))
	if kind == CanvasTypeNative {
		if ext != ".tsx" {
			return "", fmt.Errorf("canvas.entry must be a .tsx file for a native page")
		}
	} else if ext != ".html" && ext != ".htm" {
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
			return CanvasAction{}, fmt.Errorf("%s is not supported: name the action's `command` or `entry`", key)
		}
	}
	if fields["command"] != nil && fields["entry"] != nil {
		return CanvasAction{}, fmt.Errorf("an action cannot have both `command` and `entry`")
	}
	if fields["export"] != nil && fields["entry"] == nil {
		return CanvasAction{}, fmt.Errorf("export requires `entry`")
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
		action.HasCommand = true
	}
	if fields["entry"] != nil {
		rawEntry, ok := fields["entry"].(string)
		trimmedEntry := strings.TrimPrefix(strings.TrimSpace(rawEntry), "./")
		if !ok || trimmedEntry == "" {
			return CanvasAction{}, fmt.Errorf("entry must be a relative .js or .mjs module path")
		}
		if fields["run"] != nil {
			return CanvasAction{}, fmt.Errorf("an action has an `entry` or runs as a task, not both")
		}
		entryRel, err := validateManifestFilePath(trimmedEntry)
		if err != nil {
			return CanvasAction{}, fmt.Errorf("entry: %w", err)
		}
		if ext := strings.ToLower(path.Ext(entryRel)); ext != ".js" && ext != ".mjs" {
			return CanvasAction{}, fmt.Errorf("entry %q must be a .js or .mjs module", entryRel)
		}
		action.Entry = entryRel
		action.HasEntry = true
		if fields["export"] != nil {
			exp, ok := fields["export"].(string)
			exp = strings.TrimSpace(exp)
			if !ok || exp == "" || !validJSExportName(exp) {
				return CanvasAction{}, fmt.Errorf("export must be a valid JavaScript identifier")
			}
			action.Export = exp
		}
	}
	if fields["timeout"] != nil && (action.Command != "" || action.Entry != "") {
		seconds, ok := fields["timeout"].(float64)
		if !ok || seconds <= 0 || seconds > maxCanvasCommandSeconds {
			return CanvasAction{}, fmt.Errorf("timeout must be seconds, at most %d", maxCanvasCommandSeconds)
		}
		action.TimeoutSeconds = seconds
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
// The one thing it may take from elsewhere is audio and video, from the origins its plugin
// declared (`canvas.media`), given here already checked (canvasMediaOrigin).
func CanvasContentSecurityPolicy(media ...string) string {
	mediaSrc := "media-src data: blob:"
	for _, origin := range media {
		mediaSrc += " " + origin
	}
	return strings.Join([]string{
		"default-src 'none'",
		"script-src 'unsafe-inline'",
		"style-src 'unsafe-inline'",
		"img-src data: blob:",
		"font-src data:",
		mediaSrc,
		"connect-src 'none'",
		"frame-src 'none'",
		"worker-src 'none'",
		"object-src 'none'",
		"form-action 'none'",
	}, "; ")
}

// canvasDocument puts the policy before everything the page's author wrote, so nothing in the page
// (a comment, an early script) can come ahead of it. The page's own doctype, now second, is
// ignored by the parser. The page comes without `viewport-fit=cover` (canvas_viewport.go); its
// revision is of the file as the plugin wrote it.
func canvasDocument(page string, media ...string) string {
	return `<!doctype html><meta http-equiv="Content-Security-Policy" content="` + CanvasContentSecurityPolicy(media...) + `">` + "\n" + withoutViewportFitCover(page)
}
