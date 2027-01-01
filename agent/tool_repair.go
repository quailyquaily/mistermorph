package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/quailyquaily/mistermorph/internal/toolparams"
	"github.com/quailyquaily/mistermorph/tools"
)

var (
	ErrForbiddenToolParamKey = errors.New("forbidden tool parameter key")
	ErrInvalidToolJSON       = errors.New("tool arguments must be a JSON object")
)

// ToolLookup provides exact lookup and enumeration of registered tools without coupling
// tool-name normalization to a concrete registry implementation.
type ToolLookup struct {
	Get   func(name string) (tools.Tool, bool)
	Names func() []string
}

// RegistryToolLookup adapts a *tools.Registry into a ToolLookup.
func RegistryToolLookup(reg *tools.Registry) ToolLookup {
	if reg == nil {
		return ToolLookup{}
	}
	return ToolLookup{
		Get: reg.Get,
		Names: func() []string {
			all := reg.All()
			names := make([]string, 0, len(all))
			for _, t := range all {
				if t != nil {
					names = append(names, t.Name())
				}
			}
			return names
		},
	}
}

// toolNameAliases maps folded alias identifiers (lowercase with '-' and '_' stripped)
// to their canonical built-in tool name. An alias resolves only when the canonical tool
// is actually registered in lookup.
var toolNameAliases = map[string]string{
	// read_file <- read, open_file, view_file, get_file, cat
	"read":     "read_file",
	"openfile": "read_file",
	"viewfile": "read_file",
	"getfile":  "read_file",
	"cat":      "read_file",

	// write_file <- write, create_file, save_file, overwrite_file
	"write":         "write_file",
	"createfile":    "write_file",
	"savefile":      "write_file",
	"overwritefile": "write_file",

	// edit_file <- edit, replace_in_file, str_replace, patch_file
	"edit":          "edit_file",
	"multiedit":     "edit_file",
	"replaceinfile": "edit_file",
	"strreplace":    "edit_file",
	"patchfile":     "edit_file",

	// bash <- shell, terminal, exec, execute, run_command, bash_command, run_bash, run_shell, run_terminal_command
	"shell":              "bash",
	"terminal":           "bash",
	"exec":               "bash",
	"execute":            "bash",
	"runcommand":         "bash",
	"bashcommand":        "bash",
	"runbash":            "bash",
	"runshell":           "bash",
	"runterminalcommand": "bash",

	// url_fetch <- web_fetch, fetch, fetch_url, http_request
	"webfetch":    "url_fetch",
	"fetch":       "url_fetch",
	"fetchurl":    "url_fetch",
	"httprequest": "url_fetch",

	// web_search <- search_web, internet_search, google_search
	"searchweb":      "web_search",
	"internetsearch": "web_search",
	"googlesearch":   "web_search",

	// job_manage <- todo_update
	"todoupdate": "job_manage",
}

// ResolveToolName normalizes a model-emitted tool name only when an exact lookup misses.
// Resolution strictly follows:
//  1. Exact registered name
//  2. Provider-prefix-stripped full registered name (peeling one leading namespace segment at
//     a time from left to right, never chopping across an MCP "mcp_<server>__" prefix)
//  3. Case/punctuation-insensitive registered name (full name first, then progressive stripped
//     names, preserving internal ':' and '.' boundaries)
//  4. Built-in alias table (only when no registered name matched and canonical tool is registered)
func ResolveToolName(name string, lookup ToolLookup) (string, bool) {
	return resolveToolNameWithVisibility(name, lookup, lookup)
}

// resolveToolNameWithVisibility resolves name against visibleLookup and fullLookup while
// guaranteeing that a full or provider-prefix-stripped registered tool in fullLookup
// (even when currently hidden behind tool_search) is never shadowed or rerouted by a
// deeper prefix strip or a visible alias shortcut.
func resolveToolNameWithVisibility(name string, visibleLookup, fullLookup ToolLookup) (string, bool) {
	if fullLookup.Get == nil {
		fullLookup = visibleLookup
	}
	if visibleLookup.Get == nil {
		visibleLookup = fullLookup
	}
	if fullLookup.Get == nil {
		return "", false
	}

	// 1. Exact full registered name.
	if t, ok := fullLookup.Get(name); ok && t != nil {
		return name, true
	}
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", false
	}
	if trimmed != name {
		if t, ok := fullLookup.Get(trimmed); ok && t != nil {
			return trimmed, true
		}
	}

	var fullRegistered []string
	if fullLookup.Names != nil {
		fullRegistered = fullLookup.Names()
	}
	fullExact := make(map[string]bool, len(fullRegistered))
	for _, n := range fullRegistered {
		fullExact[n] = true
	}
	var visibleRegistered []string
	if visibleLookup.Names != nil {
		visibleRegistered = visibleLookup.Names()
	}

	stripped := toolNamespaceStripCandidates(trimmed)

	// 2. Provider-prefix-stripped exact full registered name (shortest prefix stripped first).
	for _, cand := range stripped {
		if fullExact[cand] {
			return cand, true
		}
		if t, ok := fullLookup.Get(cand); ok && t != nil {
			return t.Name(), true
		}
	}

	// 3. Case/punctuation-insensitive registered name (full name first, then progressive
	// prefix-stripped names, checking visible tools before hidden tools at the same prefix depth
	// and preserving ':' and '.' so multi-segment names only match matching multi-segment tools).
	allCandidates := make([]string, 0, 1+len(stripped))
	allCandidates = append(allCandidates, trimmed)
	allCandidates = append(allCandidates, stripped...)
	for _, cand := range allCandidates {
		if matched, ok := matchRegisteredFolded(cand, visibleRegistered, true); ok {
			return matched, true
		}
		if matched, ok := matchRegisteredFolded(cand, fullRegistered, true); ok {
			return matched, true
		}
	}

	// 4. Built-in alias table (only after all exact and folded registered tool checks miss).
	for _, cand := range allCandidates {
		if matched, ok := matchToolAlias(cand, visibleLookup); ok {
			return matched, true
		}
		if matched, ok := matchToolAlias(cand, fullLookup); ok {
			return matched, true
		}
	}

	return "", false
}

// toolNamespaceStripCandidates returns progressive suffixes obtained by peeling one leading
// provider-prefix segment ("<ident>:" or "<ident>.") at a time from left to right.
// It stops before peeling any MCP namespaced segment ("mcp_<server>__...") so an MCP tool
// whose tool name contains '.' or ':' (e.g. "mcp_srv__files.write") is never reduced to "write".
func toolNamespaceStripCandidates(trimmed string) []string {
	var out []string
	rest := trimmed
	for {
		sepIdx := strings.IndexAny(rest, ":.")
		if sepIdx <= 0 || sepIdx >= len(rest)-1 {
			break
		}
		seg := rest[:sepIdx]
		if !isToolNamespacePrefixSegment(seg) {
			break
		}
		rest = rest[sepIdx+1:]
		out = append(out, rest)
	}
	return out
}

func isToolNamespacePrefixSegment(seg string) bool {
	if seg == "" {
		return false
	}
	for i := 0; i < len(seg); i++ {
		c := seg[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	normalized := strings.ReplaceAll(strings.ToLower(seg), "-", "_")
	if strings.Contains(seg, "__") || strings.HasPrefix(normalized, "mcp_") {
		return false
	}
	return true
}

func matchRegisteredFolded(candidate string, registered []string, keepNamespaceSep bool) (string, bool) {
	if len(registered) == 0 {
		return "", false
	}
	// Exact case-fold match takes priority over punctuation stripping.
	var ciMatch string
	ciCount := 0
	for _, regName := range registered {
		if strings.EqualFold(regName, candidate) {
			ciMatch = regName
			ciCount++
		}
	}
	if ciCount == 1 {
		return ciMatch, true
	}

	target := foldToolIdent(candidate, keepNamespaceSep)
	if target == "" {
		return "", false
	}
	var foldedMatch string
	foldedCount := 0
	for _, regName := range registered {
		if foldToolIdent(regName, keepNamespaceSep) == target {
			foldedMatch = regName
			foldedCount++
		}
	}
	if foldedCount == 1 {
		return foldedMatch, true
	}
	return "", false
}

func matchToolAlias(candidate string, lookup ToolLookup) (string, bool) {
	if strings.ContainsAny(candidate, ":.") {
		return "", false
	}
	folded := foldToolIdent(candidate, false)
	if folded == "" {
		return "", false
	}
	canonical, ok := toolNameAliases[folded]
	if !ok {
		return "", false
	}
	t, exists := lookup.Get(canonical)
	if !exists || t == nil {
		return "", false
	}
	return t.Name(), true
}

func foldToolIdent(s string, keepNamespaceSep bool) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '-' || r == '_':
			continue
		case (r == ':' || r == '.') && keepNamespaceSep:
			b.WriteRune(r)
		default:
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

func isForbiddenToolKey(key string) bool {
	switch key {
	case "__proto__", "constructor", "prototype":
		return true
	default:
		return false
	}
}

// RejectForbiddenToolKeys rejects "__proto__", "constructor", and "prototype" anywhere
// in a decoded JSON value (top-level or nested objects/arrays).
func RejectForbiddenToolKeys(v any) error {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if isForbiddenToolKey(k) {
				return fmt.Errorf("%w: %q", ErrForbiddenToolParamKey, k)
			}
			if err := RejectForbiddenToolKeys(val); err != nil {
				return err
			}
		}
	case []any:
		for _, item := range x {
			if err := RejectForbiddenToolKeys(item); err != nil {
				return err
			}
		}
	}
	return nil
}

func rejectRawJSONForbiddenKeys(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	var checkValue func() error
	var checkArray func() error
	checkObject := func() error {
		for {
			tok, err := dec.Token()
			if err != nil {
				return err
			}
			if delim, ok := tok.(json.Delim); ok && delim == '}' {
				return nil
			}
			key, ok := tok.(string)
			if !ok {
				return ErrInvalidToolJSON
			}
			if isForbiddenToolKey(key) {
				return fmt.Errorf("%w: %q", ErrForbiddenToolParamKey, key)
			}
			if err := checkValue(); err != nil {
				return err
			}
		}
	}
	checkArray = func() error {
		for {
			tok, err := dec.Token()
			if err != nil {
				return err
			}
			if delim, ok := tok.(json.Delim); ok {
				switch delim {
				case ']':
					return nil
				case '{':
					if err := checkObject(); err != nil {
						return err
					}
				case '[':
					if err := checkArray(); err != nil {
						return err
					}
				}
			}
		}
	}
	checkValue = func() error {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		if delim, ok := tok.(json.Delim); ok {
			switch delim {
			case '{':
				return checkObject()
			case '[':
				return checkArray()
			}
		}
		return nil
	}
	return checkValue()
}

// RepairToolJSON parses or repairs raw tool-call JSON arguments into a JSON object map.
// When direct unmarshaling fails, it handles empty inputs, markdown code fences, double-encoded
// JSON strings, unescaped control bytes (<0x20) inside string literals, excess trailing '}',
// and up to 2 missing closing '}' when truncated cleanly after a complete value outside a string.
// Any occurrence of "__proto__", "constructor", or "prototype" keys is rejected.
func RepairToolJSON(raw string) (map[string]any, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return map[string]any{}, nil
	}
	if obj, ok, err := tryDecodeToolJSONObject(s); err != nil {
		return nil, err
	} else if ok {
		return obj, nil
	}

	// Recovery pass: fences -> double-encoded unwrap (up to 2 layers) -> control byte escaping -> brace repair.
	s = stripToolJSONFence(s)
	if s == "" {
		return map[string]any{}, nil
	}
	for range 2 {
		candidate := s
		if strings.HasPrefix(candidate, `"`) {
			var unwrapped string
			if err := json.Unmarshal([]byte(candidate), &unwrapped); err != nil {
				escapedCandidate := escapeControlBytesInJSONStrings(candidate)
				if err2 := json.Unmarshal([]byte(escapedCandidate), &unwrapped); err2 != nil {
					break
				}
			}
			s = stripToolJSONFence(strings.TrimSpace(unwrapped))
			if s == "" {
				return map[string]any{}, nil
			}
			continue
		}
		break
	}

	if obj, ok, err := tryDecodeToolJSONObject(s); err != nil {
		return nil, err
	} else if ok {
		return obj, nil
	}

	s = escapeControlBytesInJSONStrings(s)
	if obj, ok, err := tryDecodeToolJSONObject(s); err != nil {
		return nil, err
	} else if ok {
		return obj, nil
	}

	if repaired, changed := repairToolJSONBraces(s); changed {
		if obj, ok, err := tryDecodeToolJSONObject(repaired); err != nil {
			return nil, err
		} else if ok {
			return obj, nil
		}
	}

	return nil, fmt.Errorf("%w: unable to parse tool arguments", ErrInvalidToolJSON)
}

func tryDecodeToolJSONObject(s string) (map[string]any, bool, error) {
	trimmed := strings.TrimSpace(s)
	if !strings.HasPrefix(trimmed, "{") {
		return nil, false, nil
	}
	data := []byte(trimmed)
	var obj map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&obj); err != nil {
		return nil, false, nil
	}
	// Reject trailing tokens after the JSON object.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, false, nil
	}
	if obj == nil {
		return nil, false, nil
	}
	if err := rejectRawJSONForbiddenKeys(data); err != nil {
		if errors.Is(err, ErrForbiddenToolParamKey) {
			return nil, false, err
		}
		return nil, false, nil
	}
	if err := RejectForbiddenToolKeys(obj); err != nil {
		return nil, false, err
	}
	return obj, true, nil
}

func stripToolJSONFence(s string) string {
	trimmed := strings.TrimSpace(s)
	if !strings.HasPrefix(trimmed, "```") {
		return trimmed
	}
	rest := trimmed[3:]
	// Strip optional language tag such as "json" or "JSON" up to newline or opening brace/quote.
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			continue
		}
		rest = rest[i:]
		break
	}
	rest = strings.TrimSpace(rest)
	if strings.HasSuffix(rest, "```") {
		rest = strings.TrimSpace(rest[:len(rest)-3])
	}
	return rest
}

func escapeControlBytesInJSONStrings(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 16)
	inString := false
	escaped := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inString {
			if escaped {
				escaped = false
				b.WriteByte(c)
				continue
			}
			if c == '\\' {
				escaped = true
				b.WriteByte(c)
				continue
			}
			if c == '"' {
				inString = false
				b.WriteByte(c)
				continue
			}
			if c < 0x20 {
				switch c {
				case '\n':
					b.WriteString(`\n`)
				case '\r':
					b.WriteString(`\r`)
				case '\t':
					b.WriteString(`\t`)
				case '\b':
					b.WriteString(`\b`)
				case '\f':
					b.WriteString(`\f`)
				default:
					fmt.Fprintf(&b, `\u%04x`, c)
				}
				continue
			}
			b.WriteByte(c)
			continue
		}
		if c == '"' {
			inString = true
		}
		b.WriteByte(c)
	}
	return b.String()
}

func repairToolJSONBraces(s string) (string, bool) {
	trimmed := strings.TrimSpace(s)
	if !strings.HasPrefix(trimmed, "{") {
		return s, false
	}

	inString := false
	escaped := false
	braceDepth := 0
	bracketDepth := 0
	rootClosedAt := -1
	// Track per-brace-depth whether we have seen ':' for the current member so truncated keys
	// like `{"key"` are never treated as complete values.
	var seenColonStack []bool

	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == '"' {
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case '{':
			braceDepth++
			seenColonStack = append(seenColonStack, false)
		case '}':
			braceDepth--
			if len(seenColonStack) > 0 {
				seenColonStack = seenColonStack[:len(seenColonStack)-1]
			}
			if braceDepth == 0 && bracketDepth == 0 && rootClosedAt < 0 {
				rootClosedAt = i
			}
		case '[':
			bracketDepth++
		case ']':
			bracketDepth--
			if bracketDepth < 0 {
				return s, false
			}
		case ':':
			if len(seenColonStack) > 0 && bracketDepth == 0 {
				seenColonStack[len(seenColonStack)-1] = true
			}
		case ',':
			if len(seenColonStack) > 0 && bracketDepth == 0 {
				seenColonStack[len(seenColonStack)-1] = false
			}
		}
	}

	if inString || escaped {
		return s, false
	}

	// Case 1: Root object closed and only excess trailing '}' (plus whitespace) follow.
	if rootClosedAt >= 0 && rootClosedAt < len(trimmed)-1 {
		onlyBracesAndSpace := true
		for i := rootClosedAt + 1; i < len(trimmed); i++ {
			switch trimmed[i] {
			case '}', ' ', '\t', '\n', '\r':
			default:
				onlyBracesAndSpace = false
			}
		}
		if onlyBracesAndSpace {
			return trimmed[:rootClosedAt+1], true
		}
		return s, false
	}

	// Case 2: Missing 1 or 2 closing '}' after a complete value outside any string or open array.
	if rootClosedAt < 0 && bracketDepth == 0 && braceDepth >= 1 && braceDepth <= 2 {
		if len(seenColonStack) != braceDepth {
			return s, false
		}
		for _, seenColon := range seenColonStack {
			if !seenColon {
				return s, false
			}
		}
		if !endsWithCompleteJSONValue(trimmed) {
			return s, false
		}
		return trimmed + strings.Repeat("}", braceDepth), true
	}

	return s, false
}

func endsWithCompleteJSONValue(trimmed string) bool {
	if len(trimmed) == 0 {
		return false
	}
	last := trimmed[len(trimmed)-1]
	switch {
	case last == '"' || last == '}' || last == ']':
		return true
	case last >= '0' && last <= '9':
		return true
	case hasLiteralTokenSuffix(trimmed, "true"),
		hasLiteralTokenSuffix(trimmed, "false"),
		hasLiteralTokenSuffix(trimmed, "null"):
		return true
	default:
		return false
	}
}

func hasLiteralTokenSuffix(s, lit string) bool {
	if len(s) <= len(lit) || !strings.HasSuffix(s, lit) {
		return false
	}
	prev := s[len(s)-len(lit)-1]
	switch prev {
	case ':', ',', '[', ' ', '\t', '\n', '\r':
		return true
	default:
		return false
	}
}

// resolveToolCallParams recovers malformed raw JSON arguments when unmarshaling failed
// and enforces forbidden-key checks on all tool-call arguments.
func resolveToolCallParams(tc ToolCall) (map[string]any, error) {
	raw := tc.RawArguments
	unmarshalFailedPlaceholder := false
	if len(tc.Params) == 1 {
		if rawPlaceholder, ok := tc.Params["_raw"].(string); ok {
			if raw == "" || rawPlaceholder == raw {
				unmarshalFailedPlaceholder = true
				if raw == "" {
					raw = rawPlaceholder
				}
			}
		}
	}

	if unmarshalFailedPlaceholder || (tc.Params == nil && strings.TrimSpace(raw) != "") {
		return RepairToolJSON(raw)
	}
	if strings.TrimSpace(raw) != "" {
		// Even when standard json.Unmarshal succeeded upstream, check raw bytes for forbidden keys
		// so duplicate keys cannot mask a forbidden key.
		if err := rejectRawJSONForbiddenKeys([]byte(strings.TrimSpace(raw))); errors.Is(err, ErrForbiddenToolParamKey) {
			return nil, err
		}
	}
	if tc.Params == nil {
		return map[string]any{}, nil
	}
	if err := RejectForbiddenToolKeys(tc.Params); err != nil {
		return nil, err
	}
	return cloneToolParams(tc.Params), nil
}

type paramAliasRule struct {
	canonical     string
	aliases       []string
	conflictGroup []string
}

var paramAliasRules = []paramAliasRule{
	{canonical: "path", aliases: []string{"file_path", "filepath", "file", "filename", "target_file", "target_path"}},
	{canonical: "file_path", aliases: []string{"path"}, conflictGroup: []string{"filepath", "file", "filename", "target_file", "target_path"}},
	{canonical: "cmd", aliases: []string{"command", "shell_command", "bash_command", "script"}},
	{canonical: "command", aliases: []string{"cmd"}, conflictGroup: []string{"shell_command", "bash_command", "script"}},
	{canonical: "cwd", aliases: []string{"working_directory", "workdir", "dir", "directory"}},
	{canonical: "timeout_seconds", aliases: []string{"timeout", "timeout_ms"}},
	{canonical: "start_line", aliases: []string{"offset", "from_line"}},
	{canonical: "end_line", aliases: []string{"to_line"}},
	{canonical: "content", aliases: []string{"contents", "text", "body"}},
	{canonical: "url", aliases: []string{"uri", "link"}},
	{canonical: "query", aliases: []string{"q", "search_query", "keyword"}},
	{canonical: "q", aliases: []string{"query", "search_query", "keyword"}},
}

type healSchemaNode struct {
	types                   []string
	properties              map[string]*healSchemaNode
	additionalProperties    *healSchemaNode
	disallowAdditionalProps bool
	required                map[string]bool
	items                   *healSchemaNode
	tupleItems              []*healSchemaNode
	enum                    []any
	hasEnum                 bool
	anyOf                   []*healSchemaNode
	oneOf                   []*healSchemaNode
}

func parseHealSchema(schemaJSON string) *healSchemaNode {
	trimmed := strings.TrimSpace(schemaJSON)
	if trimmed == "" || trimmed == "{}" {
		return nil
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(trimmed), &raw); err != nil || len(raw) == 0 {
		return nil
	}
	return buildHealSchemaNode(raw)
}

func buildHealSchemaNode(raw map[string]any) *healSchemaNode {
	if len(raw) == 0 {
		return nil
	}
	node := &healSchemaNode{}
	switch t := raw["type"].(type) {
	case string:
		if ts := strings.ToLower(strings.TrimSpace(t)); ts != "" {
			node.types = []string{ts}
		}
	case []any:
		for _, item := range t {
			if s, ok := item.(string); ok {
				if ts := strings.ToLower(strings.TrimSpace(s)); ts != "" {
					node.types = append(node.types, ts)
				}
			}
		}
	}
	if props, ok := raw["properties"].(map[string]any); ok && len(props) > 0 {
		node.properties = make(map[string]*healSchemaNode, len(props))
		for k, v := range props {
			if m, ok := v.(map[string]any); ok {
				node.properties[k] = buildHealSchemaNode(m)
			} else {
				node.properties[k] = &healSchemaNode{}
			}
		}
	}
	switch addl := raw["additionalProperties"].(type) {
	case map[string]any:
		node.additionalProperties = buildHealSchemaNode(addl)
	case bool:
		if !addl {
			node.disallowAdditionalProps = true
		}
	}
	if reqList, ok := raw["required"].([]any); ok && len(reqList) > 0 {
		node.required = make(map[string]bool, len(reqList))
		for _, item := range reqList {
			if s, ok := item.(string); ok && s != "" {
				node.required[s] = true
			}
		}
	}
	switch it := raw["items"].(type) {
	case map[string]any:
		node.items = buildHealSchemaNode(it)
	case []any:
		for _, elem := range it {
			if m, ok := elem.(map[string]any); ok {
				node.tupleItems = append(node.tupleItems, buildHealSchemaNode(m))
			} else {
				node.tupleItems = append(node.tupleItems, nil)
			}
		}
	}
	if enumList, ok := raw["enum"].([]any); ok {
		node.hasEnum = true
		node.enum = enumList
	} else if constVal, hasConst := raw["const"]; hasConst {
		node.hasEnum = true
		node.enum = []any{constVal}
	}
	if anyOf, ok := raw["anyOf"].([]any); ok {
		for _, elem := range anyOf {
			if m, ok := elem.(map[string]any); ok {
				if child := buildHealSchemaNode(m); child != nil {
					node.anyOf = append(node.anyOf, child)
				}
			}
		}
	}
	if oneOf, ok := raw["oneOf"].([]any); ok {
		for _, elem := range oneOf {
			if m, ok := elem.(map[string]any); ok {
				if child := buildHealSchemaNode(m); child != nil {
					node.oneOf = append(node.oneOf, child)
				}
			}
		}
	}
	return node
}

func (n *healSchemaNode) acceptsType(want string) bool {
	if n == nil {
		return false
	}
	for _, t := range n.types {
		if t == want {
			return true
		}
	}
	if want == "object" && len(n.types) == 0 && len(n.properties) > 0 {
		return true
	}
	if want == "array" && len(n.types) == 0 && (n.items != nil || len(n.tupleItems) > 0) {
		return true
	}
	if want == "string" && len(n.types) == 0 && n.hasEnum && n.enumAllStrings() {
		return true
	}
	return false
}

func (n *healSchemaNode) enumAllStrings() bool {
	if !n.hasEnum || len(n.enum) == 0 {
		return false
	}
	for _, item := range n.enum {
		if _, ok := item.(string); !ok {
			return false
		}
	}
	return true
}

func (n *healSchemaNode) allowsNull() bool {
	if n == nil {
		return false
	}
	if len(n.types) == 0 && len(n.properties) == 0 && n.items == nil && len(n.tupleItems) == 0 &&
		!n.hasEnum && len(n.anyOf) == 0 && len(n.oneOf) == 0 {
		return true
	}
	if n.acceptsType("null") {
		return true
	}
	if n.hasEnum {
		for _, item := range n.enum {
			if item == nil {
				return true
			}
		}
	}
	for _, branch := range n.anyOf {
		if branch.allowsNull() {
			return true
		}
	}
	for _, branch := range n.oneOf {
		if branch.allowsNull() {
			return true
		}
	}
	return false
}

func (n *healSchemaNode) isNullOnly() bool {
	if n == nil {
		return false
	}
	return len(n.types) == 1 && n.types[0] == "null" && len(n.anyOf) == 0 && len(n.oneOf) == 0
}

func (n *healSchemaNode) valueMatchesWithoutCoercion(v any) bool {
	if n == nil {
		return true
	}
	if len(n.anyOf) > 0 || len(n.oneOf) > 0 {
		branches := append(append([]*healSchemaNode(nil), n.anyOf...), n.oneOf...)
		for _, b := range branches {
			if b.valueMatchesWithoutCoercion(v) {
				return true
			}
		}
		if len(n.types) == 0 && len(n.properties) == 0 && !n.hasEnum {
			return false
		}
	}
	if n.hasEnum {
		matched := false
		for _, item := range n.enum {
			if enumValuesEqual(v, item) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	if len(n.types) == 0 && len(n.properties) == 0 && n.items == nil && len(n.tupleItems) == 0 {
		return true
	}
	switch x := v.(type) {
	case nil:
		return n.allowsNull()
	case string:
		return n.acceptsType("string")
	case bool:
		return n.acceptsType("boolean")
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return n.acceptsType("integer") || n.acceptsType("number")
	case float32:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return false
		}
		if n.acceptsType("number") {
			return true
		}
		return n.acceptsType("integer") && math.Trunc(f) == f
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return false
		}
		if n.acceptsType("number") {
			return true
		}
		return n.acceptsType("integer") && math.Trunc(x) == f64Whole(x)
	case json.Number:
		if _, err := x.Int64(); err == nil {
			return n.acceptsType("integer") || n.acceptsType("number")
		}
		if f, err := x.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			if n.acceptsType("number") {
				return true
			}
			return n.acceptsType("integer") && math.Trunc(f) == f
		}
		return false
	case map[string]any:
		if !n.acceptsType("object") {
			return false
		}
		for req := range n.required {
			if _, ok := x[req]; !ok {
				return false
			}
		}
		if n.disallowAdditionalProps && len(n.properties) > 0 {
			for k := range x {
				if _, ok := n.properties[k]; !ok {
					return false
				}
			}
		}
		for k, val := range x {
			if propSchema, ok := n.properties[k]; ok {
				if propSchema != nil && !propSchema.valueMatchesWithoutCoercion(val) {
					return false
				}
			} else if n.additionalProperties != nil {
				if !n.additionalProperties.valueMatchesWithoutCoercion(val) {
					return false
				}
			}
		}
		return true
	case []any:
		if !n.acceptsType("array") {
			return false
		}
		for i, elem := range x {
			var elemSchema *healSchemaNode
			if i < len(n.tupleItems) && n.tupleItems[i] != nil {
				elemSchema = n.tupleItems[i]
			} else {
				elemSchema = n.items
			}
			if elemSchema != nil && !elemSchema.valueMatchesWithoutCoercion(elem) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func f64Whole(x float64) float64 { return x }

func healToolCallParams(tool tools.Tool, params map[string]any) (map[string]any, error) {
	root := parseHealSchema(tool.ParameterSchema())
	if root == nil {
		return healSchemaObject(nil, params), nil
	}
	args, err := toolparams.Normalize(tool.Name(), params, func(key string) bool { return root.properties[key] != nil })
	if err != nil {
		return nil, err
	}
	return healSchemaObject(root, cloneToolParams(args)), nil
}

// HealToolParams repairs parameter key aliases, strips non-required non-nullable nil values,
// and recursively coerces parameter types against a JSON Schema (both built-in Tool.ParameterSchema()
// and MCP ToolAdapter InputSchema). It never mutates params in place.
func HealToolParams(schemaJSON string, params map[string]any) map[string]any {
	return healSchemaObject(parseHealSchema(schemaJSON), cloneToolParams(params))
}

func healSchemaObject(node *healSchemaNode, obj map[string]any) map[string]any {
	if obj == nil {
		return map[string]any{}
	}
	if node == nil {
		return cloneToolParams(obj)
	}

	// If top-level/nested object schema delegates purely to anyOf/oneOf without direct properties,
	// pick the best matching object branch by structural validation and property/discriminator affinity.
	if len(node.properties) == 0 && (len(node.anyOf) > 0 || len(node.oneOf) > 0) {
		branches := append(append([]*healSchemaNode(nil), node.anyOf...), node.oneOf...)
		if healed, ok := healUnionBranches(branches, obj); ok {
			if healedObj, ok := healed.(map[string]any); ok {
				return healedObj
			}
		}
		return cloneToolParams(obj)
	}

	out := make(map[string]any, len(obj))
	for k, v := range obj {
		out[k] = cloneToolValue(v)
	}

	// 1. Key aliases: only when canonical property exists in schema, is absent from params,
	// and a single unambiguous alias (not itself declared in the schema) is present.
	if len(node.properties) > 0 {
		for _, rule := range paramAliasRules {
			canonicalSchema, hasCanonicalProp := node.properties[rule.canonical]
			if !hasCanonicalProp {
				continue
			}
			if _, alreadyPresent := out[rule.canonical]; alreadyPresent {
				continue
			}
			if aliasRuleAmbiguousInSchema(rule, node, out) {
				continue
			}
			matchedAlias := ""
			var matchedVal any
			matchedCount := 0
			for _, alias := range rule.aliases {
				if _, aliasDeclaredInSchema := node.properties[alias]; aliasDeclaredInSchema {
					continue
				}
				val, hasAlias := out[alias]
				if !hasAlias {
					continue
				}
				matchedAlias = alias
				matchedVal = val
				matchedCount++
			}
			if matchedCount != 1 {
				continue
			}
			if rule.canonical == "timeout_seconds" && matchedAlias == "timeout_ms" && matchedVal != nil {
				if converted, ok := convertTimeoutMillisToSeconds(matchedVal, canonicalSchema); ok {
					matchedVal = converted
				}
			}
			out[rule.canonical] = matchedVal
			delete(out, matchedAlias)
		}
		foldUndeclaredParamKeys(node, out)
	}

	// 2. Null-strip nil values only for schema-declared optional properties whose schema disallows null.
	// Undeclared fields inside open objects are preserved.
	for k, v := range out {
		if v != nil {
			continue
		}
		if node.required[k] {
			continue
		}
		propSchema, declared := node.properties[k]
		if !declared || propSchema == nil || propSchema.allowsNull() {
			continue
		}
		delete(out, k)
	}

	// 3. Coerce property values recursively.
	for k, v := range out {
		propSchema := node.properties[k]
		if propSchema == nil {
			propSchema = node.additionalProperties
		}
		if propSchema != nil {
			out[k] = healSchemaValue(propSchema, v)
		}
	}

	return out
}

// aliasRuleAmbiguousInSchema reports whether the schema declares a sibling of the rule's canonical
// property that the params leave out: an alias could then mean either of them.
func aliasRuleAmbiguousInSchema(rule paramAliasRule, node *healSchemaNode, params map[string]any) bool {
	for _, sibling := range rule.conflictGroup {
		if _, siblingDeclared := node.properties[sibling]; siblingDeclared {
			if _, siblingProvided := params[sibling]; !siblingProvided {
				return true
			}
		}
	}
	return false
}

// foldParamKey is a parameter key without its case and its word separators: "timeoutSeconds",
// "timeout_seconds", "timeout-seconds" and "TimeoutSeconds" all fold to "timeoutseconds".
func foldParamKey(key string) string {
	var b strings.Builder
	b.Grow(len(key))
	for _, r := range key {
		if r == '_' || r == '-' {
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// foldUndeclaredParamKeys renames keys the schema does not declare to the declared property they
// spell in another case style (timeoutSeconds -> timeout_seconds, filePath -> file_path), or whose
// alias (paramAliasRules) they spell that way (filePath -> path, timeoutMs -> timeout_seconds).
// It works on any schema: the declared properties say what a key may fold to.
//
// A key is renamed only when there is nothing to guess: it folds to exactly one declared property,
// no other undeclared key folds to that property, and the params do not hold that property yet.
// Anything else (the canonical key is present, two declared properties fold alike, two keys want
// the same property) is left as it came, for the tool or the schema check to judge. Declared keys
// are never touched. It runs after the exact alias rules, so a property they filled is taken.
func foldUndeclaredParamKeys(node *healSchemaNode, out map[string]any) {
	var undeclared []string
	for key := range out {
		if _, declared := node.properties[key]; !declared {
			undeclared = append(undeclared, key)
		}
	}
	if len(undeclared) == 0 {
		return
	}
	sort.Strings(undeclared)

	declaredByFold := make(map[string][]string, len(node.properties))
	for prop := range node.properties {
		folded := foldParamKey(prop)
		declaredByFold[folded] = append(declaredByFold[folded], prop)
	}

	type foldTarget struct {
		// exactAlias: the key is the alias as written; the alias rules above already decided on it.
		exactAlias bool
		// blocked: the alias rule may not be applied for this schema (aliasRuleAmbiguousInSchema).
		blocked bool
		// millis: the key spells timeout_ms, whose value is converted to seconds.
		millis bool
	}
	targets := make(map[string]map[string]foldTarget, len(undeclared))
	claims := make(map[string]int)
	for _, key := range undeclared {
		folded := foldParamKey(key)
		if folded == "" {
			continue
		}
		found := map[string]foldTarget{}
		for _, prop := range declaredByFold[folded] {
			found[prop] = foldTarget{}
		}
		for _, rule := range paramAliasRules {
			if _, declared := node.properties[rule.canonical]; !declared {
				continue
			}
			if _, direct := found[rule.canonical]; direct {
				continue
			}
			for _, alias := range rule.aliases {
				if _, aliasDeclared := node.properties[alias]; aliasDeclared || foldParamKey(alias) != folded {
					continue
				}
				found[rule.canonical] = foldTarget{
					exactAlias: alias == key,
					blocked:    aliasRuleAmbiguousInSchema(rule, node, out),
					millis:     rule.canonical == "timeout_seconds" && alias == "timeout_ms",
				}
				break
			}
		}
		targets[key] = found
		for prop := range found {
			claims[prop]++
		}
	}

	for _, key := range undeclared {
		found := targets[key]
		if len(found) != 1 {
			continue
		}
		for prop, target := range found {
			if claims[prop] != 1 || target.exactAlias || target.blocked {
				continue
			}
			if _, present := out[prop]; present {
				continue
			}
			val := out[key]
			if target.millis && val != nil {
				if converted, ok := convertTimeoutMillisToSeconds(val, node.properties[prop]); ok {
					val = converted
				}
			}
			out[prop] = val
			delete(out, key)
		}
	}
}

func (n *healSchemaNode) objectHasAllRequired(obj map[string]any) bool {
	for req := range n.required {
		if _, ok := obj[req]; !ok {
			return false
		}
	}
	return true
}

func healUnionBranches(branches []*healSchemaNode, v any) (any, bool) {
	// 1. Prefer branches where v already matches recursively without coercion,
	// breaking ties among multiple matching branches by structural specificity.
	var bestExact *healSchemaNode
	bestExactScore := math.MinInt
	for _, b := range branches {
		if b == nil || !b.valueMatchesWithoutCoercion(v) {
			continue
		}
		score := scoreUnionBranch(b, v)
		if bestExact == nil || score > bestExactScore {
			bestExact = b
			bestExactScore = score
		}
	}
	if bestExact != nil {
		return healSchemaValue(bestExact, v), true
	}

	// 2. Try coercing against each non-null branch and pick the highest-scoring branch
	// whose coerced output recursively satisfies that branch's schema.
	var bestCoerced any
	hasValidCoerced := false
	bestCoercedScore := math.MinInt
	for _, b := range branches {
		if b == nil || b.isNullOnly() {
			continue
		}
		coerced := healSchemaValue(b, v)
		if !b.valueMatchesWithoutCoercion(coerced) {
			continue
		}
		score := scoreUnionBranch(b, coerced)
		if !hasValidCoerced || score > bestCoercedScore {
			hasValidCoerced = true
			bestCoerced = coerced
			bestCoercedScore = score
		}
	}
	if hasValidCoerced {
		return bestCoerced, true
	}

	// 3. For object values that partially satisfy an object union (e.g. one required key omitted,
	// while a discriminator enum/const or known properties uniquely identify a single branch),
	// heal using that uniquely highest-affinity branch rather than picking the first object branch.
	if obj, ok := v.(map[string]any); ok {
		var bestPartial map[string]any
		bestScore := 0
		tied := false
		for _, b := range branches {
			if b == nil || len(b.properties) == 0 {
				continue
			}
			healedObj := healSchemaObject(b, obj)
			score := scoreObjectBranchAffinity(b, healedObj)
			if score <= 0 {
				continue
			}
			if score > bestScore {
				bestScore = score
				bestPartial = healedObj
				tied = false
			} else if score == bestScore {
				tied = true
			}
		}
		if bestScore > 0 && !tied && bestPartial != nil {
			return bestPartial, true
		}
	}

	return nil, false
}

func scoreUnionBranch(b *healSchemaNode, v any) int {
	if b == nil {
		return math.MinInt
	}
	if len(b.anyOf) > 0 || len(b.oneOf) > 0 {
		subBranches := append(append([]*healSchemaNode(nil), b.anyOf...), b.oneOf...)
		best := math.MinInt
		for _, sb := range subBranches {
			if sb != nil && sb.valueMatchesWithoutCoercion(v) {
				if s := scoreUnionBranch(sb, v); s > best {
					best = s
				}
			}
		}
		if best > math.MinInt {
			return best
		}
	}
	switch x := v.(type) {
	case map[string]any:
		return scoreObjectBranchAffinity(b, x)
	case []any:
		score := 0
		if b.items != nil || len(b.tupleItems) > 0 {
			score += 5
		}
		for i, elem := range x {
			var elemSchema *healSchemaNode
			if i < len(b.tupleItems) && b.tupleItems[i] != nil {
				elemSchema = b.tupleItems[i]
			} else {
				elemSchema = b.items
			}
			if elemSchema != nil {
				elemScore := scoreUnionBranch(elemSchema, elem)
				if elemScore > math.MinInt/4 {
					score += elemScore
				}
			}
		}
		return score
	default:
		score := 0
		if b.hasEnum {
			score += 50
		}
		switch {
		case b.acceptsType("integer"):
			score += 12
		case b.acceptsType("number"):
			score += 10
		case b.acceptsType("boolean"):
			score += 8
		case b.acceptsType("string"):
			score += 2
		}
		return score
	}
}

func scoreObjectBranchAffinity(b *healSchemaNode, obj map[string]any) int {
	if b == nil {
		return -1
	}
	score := 0
	for k, propSchema := range b.properties {
		val, present := obj[k]
		if !present || propSchema == nil || !propSchema.hasEnum {
			continue
		}
		matchedEnum := false
		for _, item := range propSchema.enum {
			if enumValuesEqual(val, item) {
				matchedEnum = true
				break
			}
		}
		if !matchedEnum {
			return -1
		}
		score += 100
	}
	for k, val := range obj {
		if propSchema, declared := b.properties[k]; declared {
			score += 10
			if propSchema != nil && propSchema.valueMatchesWithoutCoercion(val) {
				score += 4
			}
		} else if b.disallowAdditionalProps && len(b.properties) > 0 {
			return -1
		} else if b.additionalProperties == nil && len(b.properties) > 0 {
			score -= 2
		}
	}
	if len(b.required) > 0 && b.objectHasAllRequired(obj) {
		score += 5 + len(b.required)
	}
	return score
}

func convertTimeoutMillisToSeconds(val any, targetSchema *healSchemaNode) (any, bool) {
	var ms float64
	switch x := val.(type) {
	case int:
		ms = float64(x)
	case int64:
		ms = float64(x)
	case float64:
		ms = x
	case float32:
		ms = float64(x)
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			return nil, false
		}
		ms = f
	case string:
		f, ok := parseFiniteFloat64(x)
		if !ok {
			return nil, false
		}
		ms = f
	default:
		return nil, false
	}
	if math.IsNaN(ms) || math.IsInf(ms, 0) {
		return nil, false
	}
	secs := ms / 1000.0
	if targetSchema != nil && targetSchema.acceptsType("integer") && !targetSchema.acceptsType("number") {
		if math.Trunc(secs) == secs && secs >= math.MinInt && secs <= math.MaxInt {
			return int(secs), true
		}
	}
	return secs, true
}

func healSchemaArray(node *healSchemaNode, arr []any) []any {
	out := make([]any, len(arr))
	for i, elem := range arr {
		var elemSchema *healSchemaNode
		if i < len(node.tupleItems) && node.tupleItems[i] != nil {
			elemSchema = node.tupleItems[i]
		} else {
			elemSchema = node.items
		}
		if elemSchema != nil {
			out[i] = healSchemaValue(elemSchema, elem)
		} else {
			out[i] = cloneToolValue(elem)
		}
	}
	return out
}

func healSchemaValue(node *healSchemaNode, v any) any {
	if node == nil || v == nil {
		return cloneToolValue(v)
	}

	// Handle union schemas (anyOf / oneOf): preserve already-valid branch first, else pick the
	// best matching coerced branch using full recursive validation and property/discriminator scoring.
	if len(node.anyOf) > 0 || len(node.oneOf) > 0 {
		branches := append(append([]*healSchemaNode(nil), node.anyOf...), node.oneOf...)
		if healed, ok := healUnionBranches(branches, v); ok {
			return healed
		}
		if len(node.types) == 0 && len(node.properties) == 0 && node.items == nil && len(node.tupleItems) == 0 && !node.hasEnum {
			return cloneToolValue(v)
		}
	}

	// Recurse into already-structured objects and arrays.
	switch typed := v.(type) {
	case map[string]any:
		if node.acceptsType("object") || len(node.properties) > 0 || node.additionalProperties != nil {
			return healSchemaObject(node, typed)
		}
		return cloneToolParams(typed)
	case []any:
		if node.acceptsType("array") || node.items != nil || len(node.tupleItems) > 0 {
			return healSchemaArray(node, typed)
		}
		return cloneToolValue(typed)
	}

	cur := v
	switch typed := cur.(type) {
	case string:
		if !node.acceptsType("string") {
			trimmed := strings.TrimSpace(typed)
			switch {
			case node.acceptsType("object") && strings.HasPrefix(trimmed, "{"):
				var m map[string]any
				if err := json.Unmarshal([]byte(trimmed), &m); err == nil && m != nil && RejectForbiddenToolKeys(m) == nil {
					return healSchemaObject(node, m)
				}
			case node.acceptsType("array") && strings.HasPrefix(trimmed, "["):
				var arr []any
				if err := json.Unmarshal([]byte(trimmed), &arr); err == nil && arr != nil && RejectForbiddenToolKeys(arr) == nil {
					return healSchemaArray(node, arr)
				}
			case node.acceptsType("integer"):
				if n, ok := parseCoercedInteger(trimmed); ok {
					cur = n
				} else if node.acceptsType("number") {
					if f, ok := parseFiniteFloat64(trimmed); ok {
						cur = f
					}
				}
			case node.acceptsType("number"):
				if f, ok := parseFiniteFloat64(trimmed); ok {
					cur = f
				}
			case node.acceptsType("boolean"):
				if b, ok := parseCoercedBool(trimmed); ok {
					cur = b
				}
			}
		}
	case bool:
		if node.acceptsType("string") && !node.acceptsType("boolean") {
			cur = strconv.FormatBool(typed)
		}
	case int:
		if node.acceptsType("string") && !node.acceptsType("integer") && !node.acceptsType("number") {
			cur = strconv.Itoa(typed)
		}
	case int8:
		if node.acceptsType("string") && !node.acceptsType("integer") && !node.acceptsType("number") {
			cur = strconv.FormatInt(int64(typed), 10)
		}
	case int16:
		if node.acceptsType("string") && !node.acceptsType("integer") && !node.acceptsType("number") {
			cur = strconv.FormatInt(int64(typed), 10)
		}
	case int32:
		if node.acceptsType("string") && !node.acceptsType("integer") && !node.acceptsType("number") {
			cur = strconv.FormatInt(int64(typed), 10)
		}
	case int64:
		if node.acceptsType("string") && !node.acceptsType("integer") && !node.acceptsType("number") {
			cur = strconv.FormatInt(typed, 10)
		}
	case uint:
		if node.acceptsType("string") && !node.acceptsType("integer") && !node.acceptsType("number") {
			cur = strconv.FormatUint(uint64(typed), 10)
		}
	case uint8:
		if node.acceptsType("string") && !node.acceptsType("integer") && !node.acceptsType("number") {
			cur = strconv.FormatUint(uint64(typed), 10)
		}
	case uint16:
		if node.acceptsType("string") && !node.acceptsType("integer") && !node.acceptsType("number") {
			cur = strconv.FormatUint(uint64(typed), 10)
		}
	case uint32:
		if node.acceptsType("string") && !node.acceptsType("integer") && !node.acceptsType("number") {
			cur = strconv.FormatUint(uint64(typed), 10)
		}
	case uint64:
		if node.acceptsType("string") && !node.acceptsType("integer") && !node.acceptsType("number") {
			cur = strconv.FormatUint(typed, 10)
		}
	case float32:
		if node.acceptsType("string") && !node.acceptsType("integer") && !node.acceptsType("number") {
			if s, ok := formatFloatForStringSchema(float64(typed)); ok {
				cur = s
			}
		}
	case float64:
		if node.acceptsType("string") && !node.acceptsType("integer") && !node.acceptsType("number") {
			if s, ok := formatFloatForStringSchema(typed); ok {
				cur = s
			}
		}
	case json.Number:
		if node.acceptsType("string") && !node.acceptsType("integer") && !node.acceptsType("number") {
			cur = typed.String()
		}
	}

	// Enum case-insensitive matching (exact match wins first).
	if node.hasEnum && len(node.enum) > 0 {
		for _, item := range node.enum {
			if enumValuesEqual(cur, item) {
				return item
			}
		}
		if s, ok := cur.(string); ok {
			for _, item := range node.enum {
				if es, ok := item.(string); ok && strings.EqualFold(s, es) {
					return es
				}
			}
			trimmed := strings.TrimSpace(s)
			for _, item := range node.enum {
				if es, ok := item.(string); ok && strings.EqualFold(trimmed, es) {
					return es
				}
			}
		}
	}

	return cur
}

func parseCoercedInteger(trimmed string) (any, bool) {
	if trimmed == "" || strings.ContainsAny(trimmed, ".eE") {
		return nil, false
	}
	n, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil {
		return nil, false
	}
	if n >= int64(math.MinInt) && n <= int64(math.MaxInt) {
		return int(n), true
	}
	return n, true
}

func parseFiniteFloat64(s string) (float64, bool) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return 0, false
	}
	f, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

func parseCoercedBool(trimmed string) (bool, bool) {
	switch strings.ToLower(trimmed) {
	case "true", "1", "yes":
		return true, true
	case "false", "0", "no":
		return false, true
	default:
		return false, false
	}
}

func formatFloatForStringSchema(f float64) (string, bool) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return "", false
	}
	if math.Trunc(f) == f && f >= -9007199254740992 && f <= 9007199254740992 {
		return strconv.FormatInt(int64(f), 10), true
	}
	return strconv.FormatFloat(f, 'f', -1, 64), true
}

func enumValuesEqual(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	if sa, ok := a.(string); ok {
		sb, ok := b.(string)
		return ok && sa == sb
	}
	if ba, ok := a.(bool); ok {
		bb, ok := b.(bool)
		return ok && ba == bb
	}
	fa, okA := numericAsFloat64(a)
	fb, okB := numericAsFloat64(b)
	if okA && okB {
		return fa == fb
	}
	return false
}

func numericAsFloat64(v any) (float64, bool) {
	switch x := v.(type) {
	case int:
		return float64(x), true
	case int8:
		return float64(x), true
	case int16:
		return float64(x), true
	case int32:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint:
		return float64(x), true
	case uint8:
		return float64(x), true
	case uint16:
		return float64(x), true
	case uint32:
		return float64(x), true
	case uint64:
		return float64(x), true
	case float32:
		return float64(x), true
	case float64:
		return x, true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}
