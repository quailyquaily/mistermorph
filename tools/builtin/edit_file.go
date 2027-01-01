package builtin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/quailyquaily/mistermorph/internal/fsstore"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/toolparams"
)

const (
	// EditFileMaxEdits caps the edits of one edit_file call.
	EditFileMaxEdits = 100
	// EditFileMaxDiffBytes caps the diff an edit_file call returns; a longer one is cut at a line
	// end and says so.
	EditFileMaxDiffBytes = 32 * 1024
	// editFileDiffContext is the number of unchanged lines shown around each change.
	editFileDiffContext = 3
	// editFileMaxDiffCells bounds the line-by-line comparison of the changed region; a larger one
	// is shown as one block of removed lines and one of added lines.
	editFileMaxDiffCells = 4_000_000
	// editFileMaxReportedLines caps the line numbers an ambiguous-match error lists.
	editFileMaxReportedLines = 10
)

// EditFileTool replaces exact pieces of text in an existing file and returns a diff of the change.
type EditFileTool struct {
	Enabled  bool
	MaxBytes int
	Roots    pathroots.PathRoots
	// DenyPaths are the files edit_file refuses (as tools.read_file.deny_paths, since its diff and
	// its errors show what a file holds). The protected state files are refused with any list.
	DenyPaths []string
}

func NewEditFileTool(enabled bool, maxBytes int, roots pathroots.PathRoots) *EditFileTool {
	if maxBytes <= 0 {
		maxBytes = 512 * 1024
	}
	return &EditFileTool{
		Enabled:  enabled,
		MaxBytes: maxBytes,
		Roots:    pathroots.New(roots.WorkspaceDir, roots.FileCacheDir, roots.FileStateDir),
	}
}

// NewEditFileToolWithDenyPaths is NewEditFileTool with the files the tool refuses to touch.
func NewEditFileToolWithDenyPaths(enabled bool, maxBytes int, denyPaths []string, roots pathroots.PathRoots) *EditFileTool {
	tool := NewEditFileTool(enabled, maxBytes, roots)
	tool.DenyPaths = append([]string(nil), denyPaths...)
	return tool
}

func (t *EditFileTool) Name() string { return "edit_file" }

func (t *EditFileTool) Description() string {
	return "Edits an existing local text file by exact string replacement and returns a line-numbered diff of the change. " +
		"Each edit replaces `old` with `new`; `old` must match the file's current text exactly (including whitespace, treating LF and CRLF as equivalent) and exactly once, unless `replace_all` is true. " +
		"Edits apply in order, each to the result of the one before, and the file is written only if every edit succeeds and the final content changes. " +
		"It never creates a file (use write_file for that). Edits are restricted to workspace_dir, file_cache_dir, or file_state_dir."
}

func (t *EditFileTool) ParameterSchema() string {
	s := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"file_path": map[string]any{
				"type":        "string",
				"description": "Path of the existing file to edit. Relative paths are resolved under workspace_dir when attached, otherwise under file_cache_dir. Absolute paths are allowed only if they resolve within workspace_dir, file_cache_dir, or file_state_dir. Prefix with workspace_dir/ or file_state_dir/ to force a base dir.",
			},
			"edits": map[string]any{
				"type":        "array",
				"description": fmt.Sprintf("Replacements to make, in order (1 to %d). A later edit sees the text the earlier ones left.", EditFileMaxEdits),
				"minItems":    1,
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"old": map[string]any{
							"type":        "string",
							"description": "Exact text to replace; must not be empty. It must occur exactly once in the file unless replace_all is true, so include enough surrounding text to make it unique.",
						},
						"new": map[string]any{
							"type":        "string",
							"description": "Text to put in its place. An empty string deletes the old text.",
						},
						"replace_all": map[string]any{
							"type":        "boolean",
							"description": "Replace every occurrence of old instead of requiring exactly one (default: false).",
						},
					},
					"required": []string{"old", "new"},
				},
			},
		},
		"required": []string{"file_path", "edits"},
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	return string(b)
}

type fileEdit struct {
	Old        string
	New        string
	ReplaceAll bool
}

func (t *EditFileTool) Execute(ctx context.Context, params map[string]any) (string, error) {
	params, paramErr := toolparams.Normalize(t.Name(), params, nil)
	if paramErr != nil {
		return "", paramErr
	}

	if !t.Enabled {
		return "", fmt.Errorf("edit_file tool is disabled (enable via config: tools.edit_file.enabled=true)")
	}

	path, _ := params["file_path"].(string)
	path = strings.TrimSpace(path)
	if path == "" {
		return "", fmt.Errorf("missing required param: file_path")
	}
	maxBytes := t.MaxBytes
	if maxBytes <= 0 {
		maxBytes = 512 * 1024
	}
	edits, err := parseFileEdits(params["edits"], maxBytes)
	if err != nil {
		return "", err
	}

	roots := pathroots.Resolve(ctx, t.Roots)
	baseDir, resolvedPath, err := ResolveWritePath(roots, path)
	if err != nil {
		return "", err
	}
	path = resolvedPath

	denied := EffectiveDenyPaths(t.DenyPaths)
	if offending, ok := denyPath(path, denied); ok {
		return "", fmt.Errorf("edit_file: editing %s is denied (matches %q)", path, offending)
	}
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("edit_file: file does not exist: %s (edit_file never creates a file; use write_file to create one)", path)
		}
		return "", fmt.Errorf("edit_file: cannot read %s: %w", path, err)
	}
	// Rename the target, keeping a symlink at the requested path intact.
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("edit_file: cannot resolve %s: %w", path, err)
	}
	if offending, ok := denyPath(real, denied); ok {
		return "", fmt.Errorf("edit_file: editing %s is denied (matches %q)", path, offending)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("edit_file: not a regular file: %s", path)
	}
	if !withinResolvedRoot(roots.WorkspaceDir, real) && !withinResolvedRoot(roots.FileCacheDir, real) && !withinResolvedRoot(roots.FileStateDir, real) {
		return "", fmt.Errorf("edit_file: resolved path outside allowed base dirs: %s", path)
	}
	if info.Size() > int64(maxBytes) {
		return "", fmt.Errorf("edit_file: file too large to edit: %s (%d bytes > %d max)", path, info.Size(), maxBytes)
	}
	raw, err := os.ReadFile(real)
	if err != nil {
		return "", fmt.Errorf("edit_file: cannot read %s: %w", path, err)
	}
	if len(raw) > maxBytes {
		return "", fmt.Errorf("edit_file: file too large to edit: %s (%d bytes > %d max)", path, len(raw), maxBytes)
	}

	original := string(raw)
	firstLF := strings.IndexByte(original, '\n')
	crlf := firstLF > 0 && original[firstLF-1] == '\r'
	current := original
	replacements := 0
	for i, edit := range edits {
		label := fmt.Sprintf("edit_file: edit %d of %d", i+1, len(edits))
		view := strings.ReplaceAll(current, "\r\n", "\n")
		count := strings.Count(view, edit.Old)
		after := ""
		if i > 0 {
			after = fmt.Sprintf(" as it stands after edit(s) 1-%d", i)
			if i == 1 {
				after = " as it stands after edit 1"
			}
		}
		switch {
		case count == 0:
			expected := "exactly 1"
			if edit.ReplaceAll {
				expected = "at least 1"
			}
			return "", fmt.Errorf("%s: old text not found in %s%s (found 0 occurrences, expected %s); check whitespace and line breaks; nothing was written%s", label, path, after, expected, editMatchHint(view, edit.Old))
		case count > 1 && !edit.ReplaceAll:
			return "", fmt.Errorf("%s: old text is ambiguous in %s%s (found %d occurrences, expected exactly 1; they start at %s); add surrounding text to old to make it unique, or set replace_all=true; nothing was written", label, path, after, count, occurrenceLines(view, edit.Old))
		}
		if crlf {
			edit.New = strings.ReplaceAll(edit.New, "\n", "\r\n")
		}
		// Keep unmatched bytes verbatim, even in a file with mixed line endings.
		var result strings.Builder
		rest := current
		var size int64
		for range count {
			before, tail, _ := strings.Cut(view, edit.Old)
			start := editRawOffset(rest, len(before))
			end := start + editRawOffset(rest[start:], len(edit.Old))
			size += int64(start) + int64(len(edit.New))
			if size <= int64(maxBytes) {
				result.WriteString(rest[:start])
				result.WriteString(edit.New)
			}
			rest, view = rest[end:], tail
		}
		size += int64(len(rest))
		if size > int64(maxBytes) {
			return "", fmt.Errorf("%s: result too large for %s (%d bytes > %d max); nothing was written", label, path, size, maxBytes)
		}
		result.WriteString(rest)
		current = result.String()
		replacements += count
	}

	if current == original {
		return "", fmt.Errorf("edit_file: edits leave %s unchanged; nothing was written", path)
	}
	// fsstore trims paths and defaults mode 0 to 0600. Never redirect a
	// resolved target or grant extra permissions through those defaults.
	if strings.TrimSpace(real) != real || info.Mode().Perm() == 0 {
		return "", fmt.Errorf("edit_file: cannot safely replace %s", path)
	}
	// Rename only requires directory access. Retain the original write permission check.
	f, err := os.OpenFile(real, os.O_WRONLY, 0)
	if err != nil {
		return "", fmt.Errorf("edit_file: cannot write %s: %w", path, err)
	}
	_ = f.Close()
	if err := fsstore.WriteTextAtomic(real, current, fsstore.FileOptions{FilePerm: info.Mode().Perm()}); err != nil {
		return "", fmt.Errorf("edit_file: cannot write %s: %w", path, err)
	}

	diff, truncated := capEditDiff(unifiedLineDiff(original, current), EditFileMaxDiffBytes)
	abs, _ := filepath.Abs(path)
	// The diff is text for the model to read: <, > and & stay as they are.
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(map[string]any{
		"path":           path,
		"abs_path":       abs,
		"base_dir":       baseDir,
		"bytes":          len(current),
		"edits":          len(edits),
		"replacements":   replacements,
		"max_bytes":      maxBytes,
		"diff":           diff,
		"diff_truncated": truncated,
	})
	return strings.TrimRight(out.String(), "\n"), nil
}

// editRawOffset maps an LF-normalized prefix length back to the original bytes.
func editRawOffset(raw string, n int) int {
	for i := 0; i < n; i++ {
		if raw[i] == '\r' && i+1 < len(raw) && raw[i+1] == '\n' {
			n++
		}
	}
	return n
}

// Rank candidate lines by shared character pairs. Hints never select a write target.
func editMatchHint(text, old string) string {
	var anchor string
	for line := range strings.SplitSeq(old, "\n") {
		if line = strings.TrimSpace(line); len(line) > len(anchor) {
			anchor = line
		}
	}
	if anchor == "" {
		return ""
	}
	pairs := make(map[[2]rune]bool)
	var prev rune
	for _, r := range anchor {
		pairs[[2]rune{prev, r}] = true
		prev = r
	}
	var best string
	var lineNo, bestLine int
	bestScore := 0.0
	seen := make(map[[2]rune]int)
	for line := range strings.SplitSeq(text, "\n") {
		lineNo++
		prev = 0
		hits, size := 0, 0
		for _, r := range strings.TrimSpace(line) {
			pair := [2]rune{prev, r}
			if pairs[pair] && seen[pair] != lineNo {
				hits++
				seen[pair] = lineNo
			}
			size++
			prev = r
		}
		score := float64(2*hits) / float64(len(pairs)+size)
		if score > bestScore {
			best, bestLine, bestScore = line, lineNo, score
		}
	}
	if bestLine == 0 {
		return ""
	}
	if utf8.RuneCountInString(best) > 240 {
		best = string([]rune(best)[:240]) + "…"
	}
	return fmt.Sprintf("; closest line %d: %q", bestLine, best)
}

// parseFileEdits reads the edits parameter: a non-empty array of {old, new, replace_all} objects.
// A JSON string holding that array is read as the array. old_string and new_string are read as old
// and new.
func parseFileEdits(raw any, maxBytes int) ([]fileEdit, error) {
	if raw == nil {
		return nil, fmt.Errorf("missing required param: edits (a non-empty array of {\"old\": string, \"new\": string} objects)")
	}
	var items []any
	switch v := raw.(type) {
	case []any:
		items = v
	case []map[string]any:
		for _, item := range v {
			items = append(items, item)
		}
	case string:
		if err := json.Unmarshal([]byte(v), &items); err != nil {
			return nil, fmt.Errorf("edit_file: edits must be an array of {\"old\": string, \"new\": string} objects, got a string")
		}
	default:
		return nil, fmt.Errorf("edit_file: edits must be an array of {\"old\": string, \"new\": string} objects, got %s", jsonTypeName(raw))
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("edit_file: edits is empty; give at least one {\"old\": string, \"new\": string} object")
	}
	if len(items) > EditFileMaxEdits {
		return nil, fmt.Errorf("edit_file: too many edits (%d > %d max); split them over several calls", len(items), EditFileMaxEdits)
	}
	edits := make([]fileEdit, 0, len(items))
	for i, item := range items {
		label := fmt.Sprintf("edit_file: edit %d of %d", i+1, len(items))
		obj, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s: must be an object {\"old\": string, \"new\": string}, got %s", label, jsonTypeName(item))
		}
		var edit fileEdit
		var err error
		if edit.Old, _, err = editString(obj, "old", "old_string"); err != nil {
			return nil, fmt.Errorf("%s: %w", label, err)
		}
		if edit.Old == "" {
			return nil, fmt.Errorf("%s: old is empty; give the exact text to replace", label)
		}
		var hasNew bool
		if edit.New, hasNew, err = editString(obj, "new", "new_string"); err != nil {
			return nil, fmt.Errorf("%s: %w", label, err)
		}
		if !hasNew {
			return nil, fmt.Errorf("%s: new is missing; give the replacement text (\"\" deletes old)", label)
		}
		edit.Old = strings.ReplaceAll(edit.Old, "\r\n", "\n")
		edit.New = strings.ReplaceAll(edit.New, "\r\n", "\n")
		if edit.Old == edit.New {
			return nil, fmt.Errorf("%s: old and new are identical; nothing to change", label)
		}
		if len(edit.Old) > maxBytes || len(edit.New) > maxBytes {
			return nil, fmt.Errorf("%s: text too large (old %d bytes, new %d bytes > %d max)", label, len(edit.Old), len(edit.New), maxBytes)
		}
		if v, ok := obj["replace_all"]; ok && v != nil {
			b, ok := v.(bool)
			if !ok {
				return nil, fmt.Errorf("%s: replace_all must be true or false, got %s", label, jsonTypeName(v))
			}
			edit.ReplaceAll = b
		}
		edits = append(edits, edit)
	}
	return edits, nil
}

func editString(obj map[string]any, key, alias string) (string, bool, error) {
	v, ok := obj[key]
	if !ok {
		key = alias
		if v, ok = obj[key]; !ok {
			return "", false, nil
		}
	}
	s, isString := v.(string)
	if !isString {
		return "", true, fmt.Errorf("%s must be a string, got %s", key, jsonTypeName(v))
	}
	return s, true, nil
}

func jsonTypeName(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "a string"
	case bool:
		return "a boolean"
	case float64, float32, int, int64, json.Number:
		return "a number"
	case []any, []map[string]any:
		return "an array"
	case map[string]any:
		return "an object"
	default:
		return fmt.Sprintf("%T", v)
	}
}

// occurrenceLines lists the 1-based lines the (non-overlapping) occurrences of old start on.
func occurrenceLines(text, old string) string {
	var lines []string
	line, pos, more := 1, 0, false
	for {
		i := strings.Index(text[pos:], old)
		if i < 0 {
			break
		}
		if len(lines) == editFileMaxReportedLines {
			more = true
			break
		}
		line += strings.Count(text[pos:pos+i], "\n")
		lines = append(lines, strconv.Itoa(line))
		line += strings.Count(old, "\n")
		pos += i + len(old)
	}
	out := "line"
	if len(lines) != 1 {
		out = "lines"
	}
	out += " " + strings.Join(lines, ", ")
	if more {
		out += ", …"
	}
	return out
}

type diffLine struct {
	kind byte // ' ', '-' or '+'
	text string
}

// unifiedLineDiff is the change from before to after as unified-diff hunks: `@@ -a,b +c,d @@`
// headers with 1-based line numbers, unchanged lines after a space, removed after `-`, added
// after `+`. It is empty when the texts are equal.
func unifiedLineDiff(before, after string) string {
	if before == after {
		return ""
	}
	a, b := splitDiffLines(before), splitDiffLines(after)

	prefix := 0
	for prefix < len(a) && prefix < len(b) && a[prefix] == b[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(a)-prefix && suffix < len(b)-prefix && a[len(a)-1-suffix] == b[len(b)-1-suffix] {
		suffix++
	}

	ops := make([]diffLine, 0, len(a)+len(b)-prefix-suffix)
	for _, line := range a[:prefix] {
		ops = append(ops, diffLine{' ', line})
	}
	ops = append(ops, diffMiddle(a[prefix:len(a)-suffix], b[prefix:len(b)-suffix])...)
	for _, line := range a[len(a)-suffix:] {
		ops = append(ops, diffLine{' ', line})
	}

	var out strings.Builder
	oldLine, newLine := 1, 1 // line numbers of ops[i]
	for i := 0; i < len(ops); {
		if ops[i].kind == ' ' {
			oldLine++
			newLine++
			i++
			continue
		}
		// A hunk: from up to editFileDiffContext lines before this change, through every change
		// no more than twice the context after the one before, to the context after the last.
		start := max(i-editFileDiffContext, 0)
		end, last := i, i
		for end < len(ops) && end-last <= 2*editFileDiffContext+1 {
			if ops[end].kind != ' ' {
				last = end
			}
			end++
		}
		end = min(last+1+editFileDiffContext, len(ops))

		oldStart, newStart := oldLine-(i-start), newLine-(i-start)
		oldCount, newCount := 0, 0
		for _, op := range ops[start:end] {
			if op.kind != '+' {
				oldCount++
			}
			if op.kind != '-' {
				newCount++
			}
		}
		fmt.Fprintf(&out, "@@ -%s +%s @@\n", hunkRange(oldStart, oldCount), hunkRange(newStart, newCount))
		for _, op := range ops[start:end] {
			out.WriteByte(op.kind)
			if strings.HasSuffix(op.text, "\n") {
				out.WriteString(op.text)
			} else {
				out.WriteString(op.text)
				out.WriteString("\n\\ No newline at end of file\n")
			}
		}
		oldLine, newLine = oldStart+oldCount, newStart+newCount
		i = end
	}
	return out.String()
}

// hunkRange writes a hunk's line range as diff does: `start,count`, the count left out when it is
// 1, and the line before the hunk as the start when the count is 0.
func hunkRange(start, count int) string {
	switch count {
	case 0:
		return fmt.Sprintf("%d,0", start-1)
	case 1:
		return strconv.Itoa(start)
	default:
		return fmt.Sprintf("%d,%d", start, count)
	}
}

// splitDiffLines splits text into lines that keep their line break, so a last line without one
// differs from the same line with one.
func splitDiffLines(text string) []string {
	if text == "" {
		return nil
	}
	lines := strings.SplitAfter(text, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// diffMiddle compares two runs of lines by their longest common subsequence. Runs too long for
// that are given as all of a removed and all of b added.
func diffMiddle(a, b []string) []diffLine {
	ops := make([]diffLine, 0, len(a)+len(b))
	if len(a) == 0 || len(b) == 0 || len(a)*len(b) > editFileMaxDiffCells {
		for _, line := range a {
			ops = append(ops, diffLine{'-', line})
		}
		for _, line := range b {
			ops = append(ops, diffLine{'+', line})
		}
		return ops
	}
	// lcs[i][j] is the length of the longest common subsequence of a[i:] and b[j:].
	width := len(b) + 1
	lcs := make([]int32, (len(a)+1)*width)
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			switch {
			case a[i] == b[j]:
				lcs[i*width+j] = lcs[(i+1)*width+j+1] + 1
			case lcs[(i+1)*width+j] >= lcs[i*width+j+1]:
				lcs[i*width+j] = lcs[(i+1)*width+j]
			default:
				lcs[i*width+j] = lcs[i*width+j+1]
			}
		}
	}
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] == b[j]:
			ops = append(ops, diffLine{' ', a[i]})
			i++
			j++
		case lcs[(i+1)*width+j] >= lcs[i*width+j+1]:
			ops = append(ops, diffLine{'-', a[i]})
			i++
		default:
			ops = append(ops, diffLine{'+', b[j]})
			j++
		}
	}
	for ; i < len(a); i++ {
		ops = append(ops, diffLine{'-', a[i]})
	}
	for ; j < len(b); j++ {
		ops = append(ops, diffLine{'+', b[j]})
	}
	return ops
}

// capEditDiff cuts a diff longer than limit bytes at a line end (or, within one long line, at a
// character) and ends it with a line that says so.
func capEditDiff(diff string, limit int) (string, bool) {
	if limit <= 0 || len(diff) <= limit {
		return diff, false
	}
	cut := diff[:limit]
	if i := strings.LastIndexByte(cut, '\n'); i >= 0 {
		cut = cut[:i+1]
	} else {
		for len(cut) > 0 && !utf8.RuneStart(diff[len(cut)]) {
			cut = cut[:len(cut)-1]
		}
		cut += "\n"
	}
	return cut + fmt.Sprintf("… diff truncated: %d of %d bytes shown; the file holds the whole change (read_file shows it)\n", len(cut), len(diff)), true
}
