package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"

	"github.com/quailyquaily/mistermorph/llm"
)

const (
	maxCheckpointJSONBytes        = 64 * 1024
	maxCheckpointStringBytes      = 16 * 1024
	maxCheckpointConstraintsCount = 20
	maxCheckpointConstraintsBytes = 2048
	checkpointContinueInstruction = "Continue from this checkpoint. Do not repeat completed work."

	contextCheckpointOpenTag   = "<context_checkpoint>"
	contextCheckpointCloseTag  = "</context_checkpoint>"
	compactionArchivesOpenTag  = "<compaction_archives>"
	compactionArchivesCloseTag = "</compaction_archives>"
)

type checkpointReferences struct {
	Files       []string `json:"files"`
	Directories []string `json:"directories"`
	URLs        []string `json:"urls"`
}

type checkpointProgress struct {
	Completed  []string `json:"completed"`
	InProgress []string `json:"in_progress"`
	Pending    []string `json:"pending"`
}

type checkpointContent struct {
	// RawMarkdown holds the LLM-authored Markdown body when the checkpoint was produced
	// directly in Markdown (Alma-style). Backstopped constraints, references, and identifiers
	// not already verbatim in RawMarkdown are rendered alongside it.
	RawMarkdown         string               `json:"-"`
	Summary             string               `json:"summary"`
	UserIntent          []string             `json:"user_intent"`
	Constraints         []string             `json:"constraints,omitempty"`
	References          checkpointReferences `json:"references"`
	Progress            checkpointProgress   `json:"progress"`
	IntermediateResults []string             `json:"intermediate_results"`
}

type checkpointRuntimeContext struct {
	Kind string `json:"kind"`
	checkpointContent
}

type checkpointValidationOptions struct {
	RequireUserIntent      bool
	RequiredFileReferences []string
}

type llmCheckpointRepairOptions struct {
	RequireUserIntent      bool
	FallbackUserIntents    []string
	RequiredFileReferences []string
}

// checkpointMessageEnvelope is retained solely to decode legacy JSON checkpoints persisted
// on disk by older versions of Mister Morph. New checkpoints are persisted as Markdown
// (<context_checkpoint>...</context_checkpoint>).
type checkpointMessageEnvelope struct {
	RuntimeContext     checkpointRuntimeContext `json:"runtime_context"`
	CompactionArchives string                   `json:"compaction_archives,omitempty"`
	Instruction        string                   `json:"instruction"`
}

// parseLLMCheckpointResponse parses an LLM checkpoint summarization response in structured
// Markdown (primary format, without ForceJSON), while also accepting valid JSON checkpoint
// payloads for backward compatibility with legacy mocks/models. Empty responses and
// syntactically truncated JSON fragments (e.g. `{"summary":`) return an error.
func parseLLMCheckpointResponse(raw []byte, opts llmCheckpointRepairOptions) (checkpointContent, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return checkpointContent{}, fmt.Errorf("context checkpoint result is empty")
	}
	if len(trimmed) > maxCheckpointJSONBytes*4 {
		return checkpointContent{}, fmt.Errorf("checkpoint response is too large: %d bytes", len(trimmed))
	}

	// If the output begins with '{' (or a ```json fence), treat it as JSON so legacy JSON mocks
	// continue to work and truncated JSON fragments like `{"summary":` still fail cleanly.
	lowerTrimmed := strings.ToLower(string(trimmed))
	if trimmed[0] == '{' || strings.HasPrefix(lowerTrimmed, "```json") {
		repaired := repairLLMCheckpointJSON(trimmed, opts)
		return parseCheckpointContent(repaired, checkpointValidationOptions{
			RequireUserIntent:      opts.RequireUserIntent,
			RequiredFileReferences: opts.RequiredFileReferences,
		})
	}

	body := unwrapMarkdownCheckpointBody(string(trimmed))
	if !markdownHasSubstantiveContent(body) {
		return checkpointContent{}, fmt.Errorf("checkpoint markdown summary is empty")
	}

	content := parseCheckpointMarkdownBody(body)
	if opts.RequireUserIntent && !hasNonEmptyString(content.UserIntent) {
		for _, fb := range opts.FallbackUserIntents {
			if fb = strings.TrimSpace(fb); fb != "" {
				content.UserIntent = appendUniqueString(content.UserIntent, truncateUTF8ToBytes(fb, maxCheckpointStringBytes))
			}
		}
		if !hasNonEmptyString(content.UserIntent) && strings.TrimSpace(content.Summary) != "" {
			content.UserIntent = []string{truncateUTF8ToBytes(strings.TrimSpace(content.Summary), fallbackIntentMaxStringBytes)}
		}
	}
	for _, req := range opts.RequiredFileReferences {
		if req = strings.TrimSpace(req); req != "" {
			content.References.Files = appendUniqueString(content.References.Files, req)
		}
	}
	normalizeCheckpointContent(&content)
	return content, nil
}

func unwrapMarkdownCheckpointBody(s string) string {
	s = strings.TrimSpace(s)
	// Strip a single outer markdown code fence (```markdown ... ``` or ``` ... ```) if the model wrapped its entire answer.
	if strings.HasPrefix(s, "```") {
		if nl := strings.IndexByte(s, '\n'); nl >= 0 {
			firstFenceTag := strings.ToLower(strings.TrimSpace(s[3:nl]))
			if firstFenceTag == "" || firstFenceTag == "markdown" || firstFenceTag == "md" || firstFenceTag == "text" {
				rest := strings.TrimSpace(s[nl+1:])
				if strings.HasSuffix(rest, "```") && strings.Count(rest[:len(rest)-3], "```") == 0 {
					s = strings.TrimSpace(rest[:len(rest)-3])
				}
			}
		}
	}
	// If on a 2nd+ compaction the model echoed <context_checkpoint>...</context_checkpoint>, unwrap it.
	if openIdx := strings.Index(s, contextCheckpointOpenTag); openIdx >= 0 {
		afterOpen := s[openIdx+len(contextCheckpointOpenTag):]
		if closeIdx := strings.LastIndex(afterOpen, contextCheckpointCloseTag); closeIdx >= 0 {
			s = strings.TrimSpace(afterOpen[:closeIdx])
		}
	}
	// Strip echoed <compaction_archives>...</compaction_archives> or trailing continue instruction if copied.
	if archOpen := strings.Index(s, compactionArchivesOpenTag); archOpen >= 0 {
		if archClose := strings.Index(s[archOpen:], compactionArchivesCloseTag); archClose >= 0 {
			end := archOpen + archClose + len(compactionArchivesCloseTag)
			s = strings.TrimSpace(s[:archOpen] + "\n" + s[end:])
		}
	}
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), checkpointContinueInstruction))
	return strings.TrimSpace(s)
}

func markdownHasSubstantiveContent(body string) bool {
	for _, rawLine := range strings.Split(body, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimLeft(line, "-*• \t")
		lower := strings.ToLower(strings.TrimSpace(line))
		if lower == "" || lower == "none" || lower == "n/a" || lower == "(none)" || lower == "无" {
			continue
		}
		for _, r := range line {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				return true
			}
		}
	}
	// Also accept single-paragraph summaries with no headings/bullets.
	if !strings.HasPrefix(strings.TrimSpace(body), "#") {
		for _, r := range body {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				return true
			}
		}
	}
	return false
}

func parseCheckpointMarkdownBody(body string) checkpointContent {
	body = strings.TrimSpace(body)
	content := checkpointContent{
		RawMarkdown:         body,
		UserIntent:          []string{},
		References:          checkpointReferences{Files: []string{}, Directories: []string{}, URLs: []string{}},
		Progress:            checkpointProgress{Completed: []string{}, InProgress: []string{}, Pending: []string{}},
		IntermediateResults: []string{},
	}
	if body == "" {
		return content
	}

	type mdSection struct {
		heading string
		lines   []string
	}
	var sections []mdSection
	cur := mdSection{}
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "## ") || strings.HasPrefix(trimmed, "### ") || strings.HasPrefix(trimmed, "# ") {
			if cur.heading != "" || len(cur.lines) > 0 {
				sections = append(sections, cur)
			}
			h := strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
			cur = mdSection{heading: strings.ToLower(h)}
			continue
		}
		cur.lines = append(cur.lines, line)
	}
	if cur.heading != "" || len(cur.lines) > 0 {
		sections = append(sections, cur)
	}

	var summaryParts []string
	for _, sec := range sections {
		h := sec.heading
		blockText := strings.TrimSpace(strings.Join(sec.lines, "\n"))
		if blockText == "" {
			continue
		}
		switch {
		case h == "" || strings.Contains(h, "summary") || strings.Contains(h, "overview") || strings.Contains(h, "context") || strings.Contains(h, "摘要") || strings.Contains(h, "概述"):
			summaryParts = append(summaryParts, blockText)
		case strings.Contains(h, "intent") || strings.Contains(h, "goal") || strings.Contains(h, "request") || strings.Contains(h, "意图") || strings.Contains(h, "目标"):
			for _, item := range extractMarkdownListOrLines(sec.lines) {
				content.UserIntent = appendUniqueString(content.UserIntent, truncateUTF8ToBytes(item, maxCheckpointStringBytes))
			}
		case strings.Contains(h, "constraint") || strings.Contains(h, "rule") || strings.Contains(h, "preference") || strings.Contains(h, "约束") || strings.Contains(h, "规则"):
			for _, item := range extractMarkdownListOrLines(sec.lines) {
				content.Constraints = appendUniqueString(content.Constraints, truncateUTF8ToBytes(item, maxCheckpointStringBytes))
			}
		case strings.Contains(h, "in progress") || strings.Contains(h, "in_progress") || strings.Contains(h, "进行中"):
			for _, item := range extractMarkdownListOrLines(sec.lines) {
				content.Progress.InProgress = appendUniqueString(content.Progress.InProgress, truncateUTF8ToBytes(item, maxCheckpointStringBytes))
			}
		case strings.Contains(h, "pending") || strings.Contains(h, "next") || strings.Contains(h, "todo") || strings.Contains(h, "待办"):
			for _, item := range extractMarkdownListOrLines(sec.lines) {
				content.Progress.Pending = appendUniqueString(content.Progress.Pending, truncateUTF8ToBytes(item, maxCheckpointStringBytes))
			}
		case strings.Contains(h, "completed") || strings.Contains(h, "done") || strings.Contains(h, "已完成"):
			for _, item := range extractMarkdownListOrLines(sec.lines) {
				content.Progress.Completed = appendUniqueString(content.Progress.Completed, truncateUTF8ToBytes(item, maxCheckpointStringBytes))
			}
		case strings.Contains(h, "progress") || strings.Contains(h, "status") || strings.Contains(h, "进度"):
			for _, item := range extractMarkdownListOrLines(sec.lines) {
				lower := strings.ToLower(item)
				switch {
				case strings.HasPrefix(lower, "completed:") || strings.HasPrefix(lower, "[x]"):
					val := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(item, "[x]"), "[X]"))
					if idx := strings.IndexByte(val, ':'); idx >= 0 && strings.EqualFold(strings.TrimSpace(val[:idx]), "completed") {
						val = strings.TrimSpace(val[idx+1:])
					}
					if !isPlaceholderNone(val) {
						content.Progress.Completed = appendUniqueString(content.Progress.Completed, truncateUTF8ToBytes(val, maxCheckpointStringBytes))
					}
				case strings.HasPrefix(lower, "in progress:") || strings.HasPrefix(lower, "in_progress:") || strings.HasPrefix(lower, "[-]"):
					val := strings.TrimSpace(strings.TrimPrefix(item, "[-]"))
					if idx := strings.IndexByte(val, ':'); idx >= 0 {
						val = strings.TrimSpace(val[idx+1:])
					}
					if !isPlaceholderNone(val) {
						content.Progress.InProgress = appendUniqueString(content.Progress.InProgress, truncateUTF8ToBytes(val, maxCheckpointStringBytes))
					}
				case strings.HasPrefix(lower, "pending:") || strings.HasPrefix(lower, "next:") || strings.HasPrefix(lower, "todo:") || strings.HasPrefix(lower, "[ ]"):
					val := strings.TrimSpace(strings.TrimPrefix(item, "[ ]"))
					if idx := strings.IndexByte(val, ':'); idx >= 0 {
						val = strings.TrimSpace(val[idx+1:])
					}
					if !isPlaceholderNone(val) {
						content.Progress.Pending = appendUniqueString(content.Progress.Pending, truncateUTF8ToBytes(val, maxCheckpointStringBytes))
					}
				default:
					content.Progress.Completed = appendUniqueString(content.Progress.Completed, truncateUTF8ToBytes(item, maxCheckpointStringBytes))
				}
			}
		case strings.Contains(h, "reference") || strings.Contains(h, "finding") || strings.Contains(h, "result") || strings.Contains(h, "file") || strings.Contains(h, "identifier") || strings.Contains(h, "参考") || strings.Contains(h, "结果"):
			for _, item := range extractMarkdownListOrLines(sec.lines) {
				parseMarkdownReferenceOrFindingItem(&content, item)
			}
		default:
			summaryParts = append(summaryParts, blockText)
		}
	}

	if len(summaryParts) > 0 {
		content.Summary = truncateUTF8ToBytes(strings.TrimSpace(strings.Join(summaryParts, "\n\n")), maxCheckpointStringBytes)
	} else {
		content.Summary = truncateUTF8ToBytes(body, maxCheckpointStringBytes)
	}
	content.Constraints = normalizeCheckpointConstraints(content.Constraints)
	return content
}

func parseMarkdownReferenceOrFindingItem(content *checkpointContent, item string) {
	lower := strings.ToLower(item)
	switch {
	case strings.HasPrefix(lower, "file:") || strings.HasPrefix(lower, "files:"):
		val := strings.TrimSpace(item[strings.IndexByte(item, ':')+1:])
		val = strings.Trim(val, "` ")
		if !isPlaceholderNone(val) {
			content.References.Files = appendUniqueString(content.References.Files, truncateUTF8ToBytes(val, maxCheckpointStringBytes))
		}
	case strings.HasPrefix(lower, "directory:") || strings.HasPrefix(lower, "directories:") || strings.HasPrefix(lower, "dir:"):
		val := strings.TrimSpace(item[strings.IndexByte(item, ':')+1:])
		val = strings.Trim(val, "` ")
		if !isPlaceholderNone(val) {
			content.References.Directories = appendUniqueString(content.References.Directories, truncateUTF8ToBytes(val, maxCheckpointStringBytes))
		}
	case strings.HasPrefix(lower, "url:") || strings.HasPrefix(lower, "urls:"):
		val := strings.TrimSpace(item[strings.IndexByte(item, ':')+1:])
		val = strings.Trim(val, "` ")
		if !isPlaceholderNone(val) {
			content.References.URLs = appendUniqueString(content.References.URLs, truncateUTF8ToBytes(val, maxCheckpointStringBytes))
		}
	default:
		trimmedTick := strings.Trim(item, "` ")
		switch {
		case strings.HasPrefix(trimmedTick, "http://") || strings.HasPrefix(trimmedTick, "https://"):
			if !strings.ContainsAny(trimmedTick, " \t") {
				content.References.URLs = appendUniqueString(content.References.URLs, truncateUTF8ToBytes(trimmedTick, maxCheckpointStringBytes))
				return
			}
		case isCompactionArchiveAliasPath(trimmedTick) || (!strings.ContainsAny(trimmedTick, " \t") && isLikelyPathHandle(trimmedTick)):
			if strings.HasSuffix(trimmedTick, "/") {
				content.References.Directories = appendUniqueString(content.References.Directories, truncateUTF8ToBytes(trimmedTick, maxCheckpointStringBytes))
			} else {
				content.References.Files = appendUniqueString(content.References.Files, truncateUTF8ToBytes(trimmedTick, maxCheckpointStringBytes))
			}
			return
		}
		content.IntermediateResults = appendUniqueString(content.IntermediateResults, truncateUTF8ToBytes(item, maxCheckpointStringBytes))
	}
}

func extractMarkdownListOrLines(lines []string) []string {
	var out []string
	for _, raw := range lines {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		for _, prefix := range []string{"- ", "* ", "• "} {
			if strings.HasPrefix(s, prefix) {
				s = strings.TrimSpace(strings.TrimPrefix(s, prefix))
				break
			}
		}
		if isPlaceholderNone(s) {
			continue
		}
		out = append(out, s)
	}
	return out
}

func isPlaceholderNone(s string) bool {
	lower := strings.ToLower(strings.TrimSpace(s))
	return lower == "" || lower == "none" || lower == "(none)" || lower == "n/a" || lower == "nil" || lower == "无"
}

// repairLLMCheckpointJSON normalizes common non-fatal LLM JSON deviations on JSON checkpoint
// responses into canonical checkpointContent JSON before strict validation.
func repairLLMCheckpointJSON(raw []byte, opts llmCheckpointRepairOptions) []byte {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || len(trimmed) > maxCheckpointJSONBytes*2 {
		return raw
	}

	var outer map[string]any
	if err := json.Unmarshal(trimmed, &outer); err != nil {
		extracted, ok := extractFencedOrEmbeddedJSONObject(trimmed)
		if !ok {
			return raw
		}
		if err := json.Unmarshal(extracted, &outer); err != nil {
			return raw
		}
	}
	if outer == nil {
		return raw
	}

	if _, hasSummary := outer["summary"]; !hasSummary {
		if rc, ok := outer["runtime_context"].(map[string]any); ok && len(rc) > 0 {
			outer = rc
		}
	}

	summary := coerceCheckpointScalarString(firstMapValue(outer, "summary", "overview"))
	userIntent := coerceCheckpointStringSlice(firstMapValue(outer, "user_intent", "user_intents", "intent", "intents", "goals"))

	constraints := coerceCheckpointStringSlice(firstMapValue(outer, "constraints", "constraint"))
	for _, extraConstraintKey := range []string{"preferences", "rules"} {
		for _, item := range coerceCheckpointStringSlice(outer[extraConstraintKey]) {
			constraints = append(constraints, item)
		}
	}

	var refsMap map[string]any
	if r, ok := outer["references"].(map[string]any); ok {
		refsMap = r
	}
	files := coerceCheckpointStringSlice(firstNestedOrOuterValue(refsMap, outer, "files", "file"))
	dirs := coerceCheckpointStringSlice(firstNestedOrOuterValue(refsMap, outer, "directories", "dirs", "directory"))
	urls := coerceCheckpointStringSlice(firstNestedOrOuterValue(refsMap, outer, "urls", "url", "links"))

	var progMap map[string]any
	var completed, inProgress, pending []string
	switch p := outer["progress"].(type) {
	case map[string]any:
		progMap = p
	case string:
		if s := strings.TrimSpace(p); s != "" {
			completed = []string{truncateUTF8ToBytes(s, maxCheckpointStringBytes)}
		}
	case []any:
		completed = coerceCheckpointStringSlice(p)
	}
	if len(completed) == 0 {
		completed = coerceCheckpointStringSlice(firstNestedOrOuterValue(progMap, outer, "completed", "done"))
	}
	inProgress = coerceCheckpointStringSlice(firstNestedOrOuterValue(progMap, outer, "in_progress", "doing", "current"))
	pending = coerceCheckpointStringSlice(firstNestedOrOuterValue(progMap, outer, "pending", "todo", "next"))

	intermediate := coerceCheckpointStringSlice(firstMapValue(outer, "intermediate_results", "intermediate_result", "results"))
	for _, extraResultKey := range []string{"decisions", "errors", "findings", "notes"} {
		for _, item := range coerceCheckpointStringSlice(outer[extraResultKey]) {
			intermediate = append(intermediate, item)
		}
	}

	hasSubstance := strings.TrimSpace(summary) != "" ||
		hasNonEmptyString(userIntent) ||
		hasNonEmptyString(completed) ||
		hasNonEmptyString(inProgress) ||
		hasNonEmptyString(pending) ||
		hasNonEmptyString(intermediate) ||
		hasNonEmptyString(files) ||
		hasNonEmptyString(dirs) ||
		hasNonEmptyString(urls)

	if !hasSubstance {
		return raw
	}

	if opts.RequireUserIntent && !hasNonEmptyString(userIntent) {
		for _, fb := range opts.FallbackUserIntents {
			if fb = strings.TrimSpace(fb); fb != "" {
				userIntent = append(userIntent, truncateUTF8ToBytes(fb, maxCheckpointStringBytes))
			}
		}
		if !hasNonEmptyString(userIntent) && strings.TrimSpace(summary) != "" {
			userIntent = []string{truncateUTF8ToBytes(strings.TrimSpace(summary), fallbackIntentMaxStringBytes)}
		}
	}

	if len(opts.RequiredFileReferences) > 0 {
		seenFiles := make(map[string]struct{}, len(files))
		for _, f := range files {
			if trimmedFile := strings.TrimSpace(f); trimmedFile != "" {
				seenFiles[trimmedFile] = struct{}{}
			}
		}
		for _, req := range opts.RequiredFileReferences {
			req = strings.TrimSpace(req)
			if req == "" {
				continue
			}
			if _, ok := seenFiles[req]; !ok {
				files = append(files, req)
				seenFiles[req] = struct{}{}
			}
		}
	}

	repaired := checkpointContent{
		Summary:     truncateUTF8ToBytes(strings.TrimSpace(summary), maxCheckpointStringBytes),
		UserIntent:  nonNilCheckpointSlice(userIntent),
		Constraints: normalizeCheckpointConstraints(constraints),
		References: checkpointReferences{
			Files:       nonNilCheckpointSlice(files),
			Directories: nonNilCheckpointSlice(dirs),
			URLs:        nonNilCheckpointSlice(urls),
		},
		Progress: checkpointProgress{
			Completed:  nonNilCheckpointSlice(completed),
			InProgress: nonNilCheckpointSlice(inProgress),
			Pending:    nonNilCheckpointSlice(pending),
		},
		IntermediateResults: nonNilCheckpointSlice(intermediate),
	}
	encoded, err := json.Marshal(repaired)
	if err != nil || len(encoded) > maxCheckpointJSONBytes {
		return raw
	}
	return encoded
}

func firstMapValue(m map[string]any, keys ...string) any {
	if len(m) == 0 {
		return nil
	}
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			return v
		}
	}
	return nil
}

func firstNestedOrOuterValue(nested map[string]any, outer map[string]any, keys ...string) any {
	if v := firstMapValue(nested, keys...); v != nil {
		return v
	}
	return firstMapValue(outer, keys...)
}

func coerceCheckpointScalarString(v any) string {
	switch typed := v.(type) {
	case nil:
		return ""
	case string:
		return truncateUTF8ToBytes(strings.TrimSpace(typed), maxCheckpointStringBytes)
	case []any:
		parts := coerceCheckpointStringSlice(typed)
		return truncateUTF8ToBytes(strings.TrimSpace(strings.Join(parts, " ")), maxCheckpointStringBytes)
	default:
		b, err := json.Marshal(typed)
		if err != nil {
			return ""
		}
		return truncateUTF8ToBytes(strings.TrimSpace(string(b)), maxCheckpointStringBytes)
	}
}

func coerceCheckpointStringSlice(v any) []string {
	switch typed := v.(type) {
	case nil:
		return []string{}
	case []string:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if s := strings.TrimSpace(item); s != "" {
				out = append(out, truncateUTF8ToBytes(s, maxCheckpointStringBytes))
			}
		}
		return out
	case string:
		if s := strings.TrimSpace(typed); s != "" {
			return []string{truncateUTF8ToBytes(s, maxCheckpointStringBytes)}
		}
		return []string{}
	case []any:
		out := make([]string, 0, len(typed))
		for _, elem := range typed {
			if elem == nil {
				continue
			}
			switch item := elem.(type) {
			case string:
				if s := strings.TrimSpace(item); s != "" {
					out = append(out, truncateUTF8ToBytes(s, maxCheckpointStringBytes))
				}
			case map[string]any:
				if picked := coerceCheckpointObjectItem(item); picked != "" {
					out = append(out, truncateUTF8ToBytes(picked, maxCheckpointStringBytes))
				}
			default:
				if b, err := json.Marshal(item); err == nil {
					if s := strings.TrimSpace(string(b)); s != "" && s != "null" {
						out = append(out, truncateUTF8ToBytes(s, maxCheckpointStringBytes))
					}
				}
			}
		}
		return out
	case map[string]any:
		if picked := coerceCheckpointObjectItem(typed); picked != "" {
			return []string{truncateUTF8ToBytes(picked, maxCheckpointStringBytes)}
		}
		return []string{}
	default:
		return []string{}
	}
}

func coerceCheckpointObjectItem(m map[string]any) string {
	for _, key := range []string{"summary", "description", "text", "result", "value", "path", "file", "url", "title", "name"} {
		if s, ok := m[key].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	b, err := json.Marshal(m)
	if err != nil {
		return ""
	}
	s := strings.TrimSpace(string(b))
	if s == "{}" || s == "null" {
		return ""
	}
	return s
}

func nonNilCheckpointSlice(values []string) []string {
	if values == nil {
		return []string{}
	}
	out := make([]string, 0, len(values))
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			out = append(out, truncateUTF8ToBytes(trimmed, maxCheckpointStringBytes))
		}
	}
	return out
}

func extractFencedOrEmbeddedJSONObject(raw []byte) ([]byte, bool) {
	s := strings.TrimSpace(string(raw))
	if strings.HasPrefix(s, "```") {
		if nl := strings.IndexByte(s, '\n'); nl >= 0 {
			rest := strings.TrimSpace(s[nl+1:])
			if endFence := strings.LastIndex(rest, "```"); endFence >= 0 {
				candidate := strings.TrimSpace(rest[:endFence])
				if strings.HasPrefix(candidate, "{") && strings.HasSuffix(candidate, "}") {
					return []byte(candidate), true
				}
			}
		}
	}
	start := strings.IndexByte(s, '{')
	if start < 0 {
		return nil, false
	}
	depth := 0
	inString := false
	escaped := false
	for i := start; i < len(s); i++ {
		ch := s[i]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '"' {
				inString = false
			}
			continue
		}
		switch ch {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return []byte(s[start : i+1]), true
			}
		}
	}
	return nil, false
}

func parseCheckpointContent(raw []byte, opts checkpointValidationOptions) (checkpointContent, error) {
	if len(raw) == 0 {
		return checkpointContent{}, fmt.Errorf("checkpoint JSON is empty")
	}
	if len(raw) > maxCheckpointJSONBytes {
		return checkpointContent{}, fmt.Errorf("checkpoint JSON is too large: %d bytes", len(raw))
	}
	if err := validateCheckpointFieldPresence(raw); err != nil {
		return checkpointContent{}, err
	}

	var content checkpointContent
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&content); err != nil {
		return checkpointContent{}, fmt.Errorf("decode checkpoint JSON: %w", err)
	}
	if err := ensureJSONEOF(decoder); err != nil {
		return checkpointContent{}, err
	}
	normalizeCheckpointContent(&content)
	if err := validateCheckpointContent(content, opts); err != nil {
		return checkpointContent{}, err
	}
	return content, nil
}

func validateCheckpointFieldPresence(raw []byte) error {
	var outer map[string]json.RawMessage
	if err := json.Unmarshal(raw, &outer); err != nil {
		return fmt.Errorf("decode checkpoint JSON: %w", err)
	}
	for _, field := range []string{"summary", "user_intent", "references", "progress", "intermediate_results"} {
		value, ok := outer[field]
		if !ok || len(bytes.TrimSpace(value)) == 0 || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return fmt.Errorf("checkpoint field %q is required", field)
		}
	}
	if err := requireNestedCheckpointFields(outer["references"], "references", []string{"files", "directories", "urls"}); err != nil {
		return err
	}
	return requireNestedCheckpointFields(outer["progress"], "progress", []string{"completed", "in_progress", "pending"})
}

func requireNestedCheckpointFields(raw json.RawMessage, parent string, fields []string) error {
	var values map[string]json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil {
		return fmt.Errorf("checkpoint field %q must be an object: %w", parent, err)
	}
	for _, field := range fields {
		value, ok := values[field]
		if !ok || len(bytes.TrimSpace(value)) == 0 || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return fmt.Errorf("checkpoint field %q is required", parent+"."+field)
		}
	}
	return nil
}

func ensureJSONEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); err == io.EOF {
		return nil
	} else if err != nil {
		return fmt.Errorf("decode checkpoint JSON suffix: %w", err)
	}
	return fmt.Errorf("checkpoint JSON contains more than one value")
}

func normalizeCheckpointContent(content *checkpointContent) {
	if content == nil {
		return
	}
	content.RawMarkdown = strings.TrimSpace(content.RawMarkdown)
	content.Summary = strings.TrimSpace(content.Summary)
	if content.UserIntent == nil {
		content.UserIntent = []string{}
	}
	if content.References.Files == nil {
		content.References.Files = []string{}
	}
	if content.References.Directories == nil {
		content.References.Directories = []string{}
	}
	if content.References.URLs == nil {
		content.References.URLs = []string{}
	}
	if content.Progress.Completed == nil {
		content.Progress.Completed = []string{}
	}
	if content.Progress.InProgress == nil {
		content.Progress.InProgress = []string{}
	}
	if content.Progress.Pending == nil {
		content.Progress.Pending = []string{}
	}
	if content.IntermediateResults == nil {
		content.IntermediateResults = []string{}
	}
	trimStringSlice(content.UserIntent)
	content.Constraints = normalizeCheckpointConstraints(content.Constraints)
	trimStringSlice(content.References.Files)
	trimStringSlice(content.References.Directories)
	trimStringSlice(content.References.URLs)
	trimStringSlice(content.Progress.Completed)
	trimStringSlice(content.Progress.InProgress)
	trimStringSlice(content.Progress.Pending)
	trimStringSlice(content.IntermediateResults)
}

func normalizeCheckpointConstraints(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	out := make([]string, 0, min(len(values), maxCheckpointConstraintsCount))
	seen := make(map[string]struct{}, len(values))
	totalBytes := 0
	for _, raw := range values {
		item := strings.TrimSpace(raw)
		if item == "" {
			continue
		}
		key := strings.ToLower(item)
		if _, exists := seen[key]; exists {
			continue
		}
		if len(out) >= maxCheckpointConstraintsCount || totalBytes+len(item) > maxCheckpointConstraintsBytes {
			break
		}
		seen[key] = struct{}{}
		out = append(out, item)
		totalBytes += len(item)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func trimStringSlice(values []string) {
	for i := range values {
		values[i] = strings.TrimSpace(values[i])
	}
}

func validateCheckpointContent(content checkpointContent, opts checkpointValidationOptions) error {
	if content.UserIntent == nil || content.References.Files == nil || content.References.Directories == nil || content.References.URLs == nil ||
		content.Progress.Completed == nil || content.Progress.InProgress == nil || content.Progress.Pending == nil || content.IntermediateResults == nil {
		return fmt.Errorf("checkpoint array fields must use JSON arrays, not null")
	}
	if content.Summary == "" && content.RawMarkdown == "" && !hasNonEmptyString(content.UserIntent) {
		return fmt.Errorf("checkpoint summary and user_intent cannot both be empty")
	}
	if opts.RequireUserIntent && !hasNonEmptyString(content.UserIntent) {
		return fmt.Errorf("checkpoint user_intent is required for compacted user messages")
	}
	if err := validateCheckpointStringLengths(content); err != nil {
		return err
	}
	files := make(map[string]struct{}, len(content.References.Files))
	for _, path := range content.References.Files {
		if path != "" {
			files[path] = struct{}{}
		}
	}
	for _, required := range opts.RequiredFileReferences {
		required = strings.TrimSpace(required)
		if required == "" {
			continue
		}
		if _, ok := files[required]; !ok && !containsVerbatimToken(content.RawMarkdown, required) {
			return fmt.Errorf("checkpoint is missing required file reference %q", required)
		}
	}
	return nil
}

func validateCheckpointStringLengths(content checkpointContent) error {
	values := []string{content.Summary}
	values = append(values, content.UserIntent...)
	values = append(values, content.Constraints...)
	values = append(values, content.References.Files...)
	values = append(values, content.References.Directories...)
	values = append(values, content.References.URLs...)
	values = append(values, content.Progress.Completed...)
	values = append(values, content.Progress.InProgress...)
	values = append(values, content.Progress.Pending...)
	values = append(values, content.IntermediateResults...)
	for _, value := range values {
		if len(value) > maxCheckpointStringBytes {
			return fmt.Errorf("checkpoint string is too large: %d bytes", len(value))
		}
	}
	if len(content.Constraints) > maxCheckpointConstraintsCount {
		return fmt.Errorf("checkpoint constraints exceed %d items", maxCheckpointConstraintsCount)
	}
	constraintsBytes := 0
	for _, item := range content.Constraints {
		constraintsBytes += len(item)
	}
	if constraintsBytes > maxCheckpointConstraintsBytes {
		return fmt.Errorf("checkpoint constraints exceed %d bytes", maxCheckpointConstraintsBytes)
	}
	return nil
}

func hasNonEmptyString(values []string) bool {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return true
		}
	}
	return false
}

// buildCheckpointMessage renders the Alma-style structured Markdown checkpoint message
// (<context_checkpoint> + optional <compaction_archives> + continue instruction).
func buildCheckpointMessage(content checkpointContent) (llm.Message, error) {
	normalizeCheckpointContent(&content)
	if err := validateCheckpointContent(content, checkpointValidationOptions{}); err != nil {
		return llm.Message{}, err
	}

	archivesNote := buildCompactionArchivesEnvelopeNote(extractArchivePathsFromFiles(content.References.Files))
	body := renderCheckpointMarkdownBody(content)

	var out strings.Builder
	out.WriteString(contextCheckpointOpenTag)
	out.WriteByte('\n')
	out.WriteString(body)
	out.WriteByte('\n')
	out.WriteString(contextCheckpointCloseTag)
	if archivesNote != "" {
		out.WriteString("\n\n")
		out.WriteString(compactionArchivesOpenTag)
		out.WriteByte('\n')
		out.WriteString(archivesNote)
		out.WriteByte('\n')
		out.WriteString(compactionArchivesCloseTag)
	}
	out.WriteString("\n\n")
	out.WriteString(checkpointContinueInstruction)

	rendered := out.String()
	if len(rendered) > maxCheckpointJSONBytes {
		return llm.Message{}, fmt.Errorf("checkpoint message is too large: %d bytes", len(rendered))
	}
	return llm.Message{Role: "user", Content: rendered}, nil
}

func renderCheckpointMarkdownBody(content checkpointContent) string {
	if content.RawMarkdown != "" {
		var b strings.Builder
		b.WriteString(content.RawMarkdown)

		var missingConstraints []string
		for _, c := range content.Constraints {
			c = strings.TrimSpace(c)
			if c != "" && !strings.Contains(content.RawMarkdown, c) {
				missingConstraints = append(missingConstraints, c)
			}
		}
		if len(missingConstraints) > 0 {
			b.WriteString("\n\n## Constraints\n")
			for _, c := range missingConstraints {
				b.WriteString("- ")
				b.WriteString(c)
				b.WriteByte('\n')
			}
		}

		var missingRefs []string
		for _, f := range content.References.Files {
			f = strings.TrimSpace(f)
			if f == "" || isCompactionArchiveAliasPath(f) {
				continue
			}
			if !containsVerbatimToken(content.RawMarkdown, f) {
				missingRefs = append(missingRefs, "File: "+f)
			}
		}
		for _, d := range content.References.Directories {
			d = strings.TrimSpace(d)
			if d != "" && !containsVerbatimToken(content.RawMarkdown, d) {
				missingRefs = append(missingRefs, "Directory: "+d)
			}
		}
		for _, u := range content.References.URLs {
			u = strings.TrimSpace(u)
			if u != "" && !containsVerbatimToken(content.RawMarkdown, u) {
				missingRefs = append(missingRefs, "URL: "+u)
			}
		}
		for _, ir := range content.IntermediateResults {
			ir = strings.TrimSpace(ir)
			if ir == "" {
				continue
			}
			probe := strings.TrimSpace(strings.TrimPrefix(ir, "Preserved identifier:"))
			if probe != "" && !containsVerbatimToken(content.RawMarkdown, probe) {
				missingRefs = append(missingRefs, ir)
			}
		}
		if len(missingRefs) > 0 {
			if !strings.HasSuffix(b.String(), "\n") {
				b.WriteByte('\n')
			}
			b.WriteString("\n## Preserved References\n")
			for _, ref := range missingRefs {
				b.WriteString("- ")
				b.WriteString(ref)
				b.WriteByte('\n')
			}
		}
		return strings.TrimSpace(b.String())
	}

	var b strings.Builder
	if content.Summary != "" {
		b.WriteString("## Summary\n")
		b.WriteString(content.Summary)
		b.WriteByte('\n')
	}
	if hasNonEmptyString(content.UserIntent) {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("## User Intent\n")
		for _, item := range content.UserIntent {
			if item = strings.TrimSpace(item); item != "" {
				b.WriteString("- ")
				b.WriteString(item)
				b.WriteByte('\n')
			}
		}
	}
	if hasNonEmptyString(content.Constraints) {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("## Constraints\n")
		for _, item := range content.Constraints {
			if item = strings.TrimSpace(item); item != "" {
				b.WriteString("- ")
				b.WriteString(item)
				b.WriteByte('\n')
			}
		}
	}
	if hasNonEmptyString(content.Progress.Completed) || hasNonEmptyString(content.Progress.InProgress) || hasNonEmptyString(content.Progress.Pending) {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("## Progress\n")
		for _, item := range content.Progress.Completed {
			if item = strings.TrimSpace(item); item != "" {
				b.WriteString("- Completed: ")
				b.WriteString(item)
				b.WriteByte('\n')
			}
		}
		for _, item := range content.Progress.InProgress {
			if item = strings.TrimSpace(item); item != "" {
				b.WriteString("- In Progress: ")
				b.WriteString(item)
				b.WriteByte('\n')
			}
		}
		for _, item := range content.Progress.Pending {
			if item = strings.TrimSpace(item); item != "" {
				b.WriteString("- Pending: ")
				b.WriteString(item)
				b.WriteByte('\n')
			}
		}
	}

	var nonArchiveFiles []string
	for _, f := range content.References.Files {
		if f = strings.TrimSpace(f); f != "" && !isCompactionArchiveAliasPath(f) {
			nonArchiveFiles = append(nonArchiveFiles, f)
		}
	}
	if len(nonArchiveFiles) > 0 || hasNonEmptyString(content.References.Directories) || hasNonEmptyString(content.References.URLs) || hasNonEmptyString(content.IntermediateResults) {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("## References & Findings\n")
		for _, f := range nonArchiveFiles {
			b.WriteString("- File: ")
			b.WriteString(f)
			b.WriteByte('\n')
		}
		for _, d := range content.References.Directories {
			if d = strings.TrimSpace(d); d != "" {
				b.WriteString("- Directory: ")
				b.WriteString(d)
				b.WriteByte('\n')
			}
		}
		for _, u := range content.References.URLs {
			if u = strings.TrimSpace(u); u != "" {
				b.WriteString("- URL: ")
				b.WriteString(u)
				b.WriteByte('\n')
			}
		}
		for _, item := range content.IntermediateResults {
			if item = strings.TrimSpace(item); item != "" {
				b.WriteString("- ")
				b.WriteString(item)
				b.WriteByte('\n')
			}
		}
	}
	return strings.TrimSpace(b.String())
}

// parseCheckpointEnvelope parses either a Markdown <context_checkpoint> message (current format)
// or a legacy JSON runtime_context checkpoint message persisted by older runs.
func parseCheckpointEnvelope(message llm.Message) (checkpointContent, bool) {
	raw := strings.TrimSpace(message.Content)
	if raw == "" {
		return checkpointContent{}, false
	}

	// 1. Current Markdown <context_checkpoint> envelope.
	if openIdx := strings.Index(raw, contextCheckpointOpenTag); openIdx >= 0 {
		afterOpen := raw[openIdx+len(contextCheckpointOpenTag):]
		closeIdx := strings.LastIndex(afterOpen, contextCheckpointCloseTag)
		if closeIdx < 0 {
			return checkpointContent{}, false
		}
		body := strings.TrimSpace(afterOpen[:closeIdx])
		content := parseCheckpointMarkdownBody(body)

		// Extract archive alias paths from <compaction_archives>...</compaction_archives> if present.
		if archOpen := strings.Index(raw, compactionArchivesOpenTag); archOpen >= 0 {
			afterArch := raw[archOpen+len(compactionArchivesOpenTag):]
			if archClose := strings.Index(afterArch, compactionArchivesCloseTag); archClose >= 0 {
				archBlock := afterArch[:archClose]
				for _, match := range compactionPathRegex.FindAllString(archBlock, -1) {
					candidate := strings.TrimRight(strings.TrimSpace(match), ".,;)")
					if isCompactionArchiveAliasPath(candidate) && !slices.Contains(content.References.Files, candidate) {
						content.References.Files = append(content.References.Files, candidate)
					}
				}
			}
		}
		normalizeCheckpointContent(&content)
		return content, true
	}

	// 2. Legacy JSON envelope compatibility ({"runtime_context":{"kind":"context_checkpoint",...}}).
	var envelope checkpointMessageEnvelope
	if err := json.Unmarshal([]byte(raw), &envelope); err == nil && envelope.RuntimeContext.Kind == "context_checkpoint" {
		content := envelope.RuntimeContext.checkpointContent
		if envelope.CompactionArchives != "" {
			for _, match := range compactionPathRegex.FindAllString(envelope.CompactionArchives, -1) {
				candidate := strings.TrimRight(strings.TrimSpace(match), ".,;)")
				if isCompactionArchiveAliasPath(candidate) && !slices.Contains(content.References.Files, candidate) {
					content.References.Files = append(content.References.Files, candidate)
				}
			}
		}
		normalizeCheckpointContent(&content)
		return content, true
	}
	return checkpointContent{}, false
}

func previousArchivePathsFromCheckpoint(checkpoint ContextCheckpoint, hasCheckpoint bool) []string {
	if !hasCheckpoint {
		return nil
	}
	content, ok := parseCheckpointEnvelope(checkpoint.Message)
	if !ok {
		return nil
	}
	return extractArchivePathsFromFiles(content.References.Files)
}

// FormatContextCheckpointDisplay extracts a human-readable Markdown summary from a persisted
// checkpoint message (unwrapping <context_checkpoint> / <compaction_archives> tags or rendering
// legacy JSON checkpoints without trailing system continuation instructions).
func FormatContextCheckpointDisplay(message llm.Message) string {
	raw := strings.TrimSpace(message.Content)
	if raw == "" {
		return ""
	}
	if openIdx := strings.Index(raw, contextCheckpointOpenTag); openIdx >= 0 {
		afterOpen := raw[openIdx+len(contextCheckpointOpenTag):]
		if closeIdx := strings.LastIndex(afterOpen, contextCheckpointCloseTag); closeIdx >= 0 {
			body := strings.TrimSpace(afterOpen[:closeIdx])
			var archBody string
			if archOpen := strings.Index(raw, compactionArchivesOpenTag); archOpen >= 0 {
				afterArch := raw[archOpen+len(compactionArchivesOpenTag):]
				if archClose := strings.Index(afterArch, compactionArchivesCloseTag); archClose >= 0 {
					archBody = strings.TrimSpace(afterArch[:archClose])
				}
			}
			if archBody != "" {
				return strings.TrimSpace(body + "\n\n## Compaction Archives\n" + archBody)
			}
			return body
		}
	}
	if content, ok := parseCheckpointEnvelope(message); ok {
		body := strings.TrimSpace(renderCheckpointMarkdownBody(content))
		if archivesNote := strings.TrimSpace(buildCompactionArchivesEnvelopeNote(extractArchivePathsFromFiles(content.References.Files))); archivesNote != "" {
			return strings.TrimSpace(body + "\n\n## Compaction Archives\n" + archivesNote)
		}
		return body
	}
	return strings.TrimSpace(strings.TrimSuffix(raw, checkpointContinueInstruction))
}

func replaceMessagesWithCheckpoint(messages []llm.Message, fixedMessageCount int, selection transcriptSelection, checkpoint llm.Message) ([]llm.Message, error) {
	if fixedMessageCount < 0 || fixedMessageCount > len(messages) {
		return nil, fmt.Errorf("fixed message count %d is out of range", fixedMessageCount)
	}
	if selection.Start < fixedMessageCount || selection.Start < 0 || selection.End > len(messages) || selection.End <= selection.Start {
		return nil, fmt.Errorf("invalid compaction selection [%d,%d)", selection.Start, selection.End)
	}
	if normalizedMessageRole(checkpoint.Role) != "user" || strings.TrimSpace(checkpoint.Content) == "" || checkpoint.ToolCallID != "" || len(checkpoint.ToolCalls) > 0 {
		return nil, fmt.Errorf("checkpoint must be one non-empty user message")
	}

	out := make([]llm.Message, 0, len(messages)-(selection.End-selection.Start)+1)
	out = append(out, messages[:selection.Start]...)
	out = append(out, checkpoint)
	for _, index := range selection.Kept {
		out = append(out, messages[index])
	}
	out = append(out, messages[selection.End:]...)
	if err := validateCompleteToolExchanges(out, fixedMessageCount); err != nil {
		return nil, err
	}
	return out, nil
}

func validateCompleteToolExchanges(messages []llm.Message, fixedMessageCount int) error {
	blocks := buildTranscriptBlocks(messages, transcriptBlockOptions{FixedMessageCount: fixedMessageCount})
	for _, block := range blocks {
		if block.Reason == transcriptBlockReasonInvalidTool {
			return fmt.Errorf("incomplete tool exchange at messages [%d,%d)", block.Start, block.End)
		}
	}
	return nil
}
