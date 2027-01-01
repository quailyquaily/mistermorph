package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/pathroots"
)

type editFileResult struct {
	Path          string `json:"path"`
	AbsPath       string `json:"abs_path"`
	BaseDir       string `json:"base_dir"`
	Bytes         int    `json:"bytes"`
	Edits         int    `json:"edits"`
	Replacements  int    `json:"replacements"`
	MaxBytes      int    `json:"max_bytes"`
	Diff          string `json:"diff"`
	DiffTruncated bool   `json:"diff_truncated"`
}

func edit(old, new string) map[string]any { return map[string]any{"old": old, "new": new} }

func editAll(old, new string) map[string]any {
	return map[string]any{"old": old, "new": new, "replace_all": true}
}

// editFileFixture is a workspace holding one file, and an edit_file tool over it.
func editFileFixture(t *testing.T, content string) (*EditFileTool, string) {
	t.Helper()
	workspace := t.TempDir()
	path := filepath.Join(workspace, "notes.txt")
	if err := os.WriteFile(path, []byte(content), 0o640); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	// Whatever the umask made of it.
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}
	return NewEditFileTool(true, 0, pathroots.New(workspace, t.TempDir(), t.TempDir())), path
}

func runEditFile(t *testing.T, tool *EditFileTool, path string, edits ...any) (editFileResult, error) {
	t.Helper()
	out, err := tool.Execute(context.Background(), map[string]any{"file_path": path, "edits": edits})
	if err != nil {
		return editFileResult{}, err
	}
	var res editFileResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("result is not JSON: %v\n%s", err, out)
	}
	return res, nil
}

func mustReadFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	return string(data)
}

func numberedLines(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	return b.String()
}

func TestEditFileSingleReplacementReturnsLineNumberedDiff(t *testing.T) {
	tool, path := editFileFixture(t, numberedLines(10))

	res, err := runEditFile(t, tool, "notes.txt", edit("line 5\n", "line five\n"))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	want := strings.Replace(numberedLines(10), "line 5\n", "line five\n", 1)
	if got := mustReadFile(t, path); got != want {
		t.Fatalf("file = %q, want %q", got, want)
	}
	wantDiff := "@@ -2,7 +2,7 @@\n line 2\n line 3\n line 4\n-line 5\n+line five\n line 6\n line 7\n line 8\n"
	if res.Diff != wantDiff {
		t.Fatalf("diff =\n%s\nwant\n%s", res.Diff, wantDiff)
	}
	if res.Path != path || res.AbsPath != path || res.BaseDir != filepath.Dir(path) {
		t.Fatalf("paths = %q %q %q, want file %q in its workspace", res.Path, res.AbsPath, res.BaseDir, path)
	}
	if res.Bytes != len(want) || res.Edits != 1 || res.Replacements != 1 || res.MaxBytes != 512*1024 || res.DiffTruncated {
		t.Fatalf("result = %+v", res)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if got := info.Mode().Perm(); got != 0o640 {
		t.Fatalf("file mode = %o, want the 640 it had", got)
	}
}

func TestEditFileDiffHunks(t *testing.T) {
	tests := []struct {
		name   string
		before string
		edits  []any
		after  string
		diff   string
	}{
		{
			name:   "first line",
			before: numberedLines(6),
			edits:  []any{edit("line 1\n", "first\n")},
			after:  "first\nline 2\nline 3\nline 4\nline 5\nline 6\n",
			diff:   "@@ -1,4 +1,4 @@\n-line 1\n+first\n line 2\n line 3\n line 4\n",
		},
		{
			name:   "last line",
			before: numberedLines(6),
			edits:  []any{edit("line 6\n", "last\nand more\n")},
			after:  "line 1\nline 2\nline 3\nline 4\nline 5\nlast\nand more\n",
			diff:   "@@ -3,4 +3,5 @@\n line 3\n line 4\n line 5\n-line 6\n+last\n+and more\n",
		},
		{
			name:   "lines removed",
			before: numberedLines(6),
			edits:  []any{edit("line 3\nline 4\n", "")},
			after:  "line 1\nline 2\nline 5\nline 6\n",
			diff:   "@@ -1,6 +1,4 @@\n line 1\n line 2\n-line 3\n-line 4\n line 5\n line 6\n",
		},
		{
			name:   "part of a line",
			before: "alpha beta gamma\n",
			edits:  []any{edit("beta", "BETA")},
			after:  "alpha BETA gamma\n",
			diff:   "@@ -1 +1 @@\n-alpha beta gamma\n+alpha BETA gamma\n",
		},
		{
			name:   "whole file emptied",
			before: "only\n",
			edits:  []any{edit("only\n", "")},
			after:  "",
			diff:   "@@ -1 +0,0 @@\n-only\n",
		},
		{
			name:   "no newline at the end",
			before: "a\nb",
			edits:  []any{edit("b", "c")},
			after:  "a\nc",
			diff:   "@@ -1,2 +1,2 @@\n a\n-b\n\\ No newline at end of file\n+c\n\\ No newline at end of file\n",
		},
		{
			name:   "far apart changes get a hunk each",
			before: numberedLines(20),
			edits:  []any{edit("line 2\n", "two\n"), edit("line 18\n", "eighteen\nextra\n")},
			after:  strings.Replace(strings.Replace(numberedLines(20), "line 2\n", "two\n", 1), "line 18\n", "eighteen\nextra\n", 1),
			diff: "@@ -1,5 +1,5 @@\n line 1\n-line 2\n+two\n line 3\n line 4\n line 5\n" +
				"@@ -15,6 +15,7 @@\n line 15\n line 16\n line 17\n-line 18\n+eighteen\n+extra\n line 19\n line 20\n",
		},
		{
			name:   "near changes share a hunk",
			before: numberedLines(9),
			edits:  []any{edit("line 2\n", "two\n"), edit("line 6\n", "six\n")},
			after:  "line 1\ntwo\nline 3\nline 4\nline 5\nsix\nline 7\nline 8\nline 9\n",
			diff:   "@@ -1,9 +1,9 @@\n line 1\n-line 2\n+two\n line 3\n line 4\n line 5\n-line 6\n+six\n line 7\n line 8\n line 9\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tool, path := editFileFixture(t, tt.before)
			res, err := runEditFile(t, tool, path, tt.edits...)
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			if got := mustReadFile(t, path); got != tt.after {
				t.Fatalf("file = %q, want %q", got, tt.after)
			}
			if res.Diff != tt.diff {
				t.Fatalf("diff =\n%s\nwant\n%s", res.Diff, tt.diff)
			}
			if got := applyUnifiedDiff(t, tt.before, res.Diff); got != tt.after {
				t.Fatalf("diff applied to the old text = %q, want %q", got, tt.after)
			}
		})
	}
}

// applyUnifiedDiff applies a diff by its hunk headers' line numbers, and fails when a context or
// removed line is not the line of before the header puts it on.
func applyUnifiedDiff(t *testing.T, before, diff string) string {
	t.Helper()
	old := splitDiffLines(before)
	var out []string
	next := 0 // index in old of the next line not yet copied
	lines := strings.SplitAfter(diff, "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "@@") {
			var oldStart, oldCount, newStart, newCount int
			oldCount, newCount = 1, 1
			fields := strings.Fields(line)
			if len(fields) != 4 || fields[3] != "@@" {
				t.Fatalf("bad hunk header %q", line)
			}
			if n, _ := fmt.Sscanf(fields[1], "-%d,%d", &oldStart, &oldCount); n < 1 {
				t.Fatalf("bad hunk header %q", line)
			}
			if n, _ := fmt.Sscanf(fields[2], "+%d,%d", &newStart, &newCount); n < 1 {
				t.Fatalf("bad hunk header %q", line)
			}
			at := oldStart - 1
			if oldCount == 0 {
				at = oldStart
			}
			if at < next {
				t.Fatalf("hunk %q overlaps the one before", line)
			}
			out = append(out, old[next:at]...)
			next = at
			wantNew := newStart - 1
			if newCount == 0 {
				wantNew = newStart
			}
			if len(out) != wantNew {
				t.Fatalf("hunk %q starts at new line %d, want %d", line, len(out)+1, wantNew+1)
			}
			continue
		}
		text := line[1:]
		if i+1 < len(lines) && strings.HasPrefix(lines[i+1], "\\") {
			text = strings.TrimSuffix(text, "\n")
			i++
		}
		switch line[0] {
		case ' ', '-':
			if next >= len(old) || old[next] != text {
				t.Fatalf("diff line %q is not old line %d", line, next+1)
			}
			next++
			if line[0] == ' ' {
				out = append(out, text)
			}
		case '+':
			out = append(out, text)
		default:
			t.Fatalf("unexpected diff line %q", line)
		}
	}
	out = append(out, old[next:]...)
	return strings.Join(out, "")
}

func TestEditFileAppliesEditsInOrder(t *testing.T) {
	tool, path := editFileFixture(t, "one\ntwo\nthree\n")

	// The second edit matches only the text the first one leaves.
	res, err := runEditFile(t, tool, path, edit("two", "2"), edit("one\n2\n", "1 and 2\n"), edit("three", "3"))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := mustReadFile(t, path); got != "1 and 2\n3\n" {
		t.Fatalf("file = %q", got)
	}
	if res.Edits != 3 || res.Replacements != 3 {
		t.Fatalf("result = %+v", res)
	}
	wantDiff := "@@ -1,3 +1,2 @@\n-one\n-two\n-three\n+1 and 2\n+3\n"
	if res.Diff != wantDiff {
		t.Fatalf("diff =\n%s\nwant\n%s", res.Diff, wantDiff)
	}
}

func TestEditFileReplaceAll(t *testing.T) {
	tool, path := editFileFixture(t, "foo bar\nbaz\nfoo foo\n")

	res, err := runEditFile(t, tool, path, editAll("foo", "qux"))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := mustReadFile(t, path); got != "qux bar\nbaz\nqux qux\n" {
		t.Fatalf("file = %q", got)
	}
	if res.Replacements != 3 {
		t.Fatalf("replacements = %d, want 3", res.Replacements)
	}
	wantDiff := "@@ -1,3 +1,3 @@\n-foo bar\n+qux bar\n baz\n-foo foo\n+qux qux\n"
	if res.Diff != wantDiff {
		t.Fatalf("diff =\n%s\nwant\n%s", res.Diff, wantDiff)
	}
}

func TestEditFileFailuresLeaveTheFileUntouched(t *testing.T) {
	const content = "alpha\nbeta\nalpha\ngamma\nalpha\n"
	tests := []struct {
		name  string
		edits any
		want  []string
	}{
		{name: "old not found", edits: []any{edit("delta", "x")},
			want: []string{"edit 1 of 1", "not found", "found 0 occurrences", "expected exactly 1", "notes.txt", "nothing was written"}},
		{name: "old ambiguous", edits: []any{edit("alpha", "x")},
			want: []string{"edit 1 of 1", "ambiguous", "found 3 occurrences", "expected exactly 1", "lines 1, 3, 5", "replace_all=true", "notes.txt"}},
		{name: "second edit fails", edits: []any{edit("beta", "BETA"), edit("beta", "again")},
			want: []string{"edit 2 of 2", "found 0 occurrences", "after edit 1", "nothing was written"}},
		{name: "second edit ambiguous after the first", edits: []any{edit("beta", "gamma"), edit("gamma", "x")},
			want: []string{"edit 2 of 2", "found 2 occurrences", "lines 2, 4"}},
		{name: "replace_all not found", edits: []any{editAll("delta", "x")},
			want: []string{"edit 1 of 1", "found 0 occurrences", "expected at least 1"}},
		{name: "empty old", edits: []any{edit("", "x")}, want: []string{"edit 1 of 1", "old is empty"}},
		{name: "empty old in a later edit", edits: []any{edit("beta", "b"), edit("", "x")}, want: []string{"edit 2 of 2", "old is empty"}},
		{name: "missing old", edits: []any{map[string]any{"new": "x"}}, want: []string{"edit 1 of 1", "old is empty"}},
		{name: "missing new", edits: []any{map[string]any{"old": "beta"}}, want: []string{"edit 1 of 1", "new is missing"}},
		{name: "old not a string", edits: []any{map[string]any{"old": 3.0, "new": "x"}}, want: []string{"edit 1 of 1", "old must be a string", "a number"}},
		{name: "new not a string", edits: []any{map[string]any{"old": "beta", "new": nil}}, want: []string{"edit 1 of 1", "new must be a string"}},
		{name: "replace_all not a boolean", edits: []any{map[string]any{"old": "beta", "new": "x", "replace_all": "yes"}}, want: []string{"edit 1 of 1", "replace_all must be true or false"}},
		{name: "same old and new", edits: []any{edit("beta", "beta")}, want: []string{"edit 1 of 1", "identical"}},
		{name: "edit not an object", edits: []any{"beta"}, want: []string{"edit 1 of 1", "must be an object"}},
		{name: "empty edits", edits: []any{}, want: []string{"edits is empty"}},
		{name: "missing edits", edits: nil, want: []string{"missing required param: edits"}},
		{name: "edits not an array", edits: map[string]any{"old": "beta", "new": "x"}, want: []string{"edits must be an array", "an object"}},
		{name: "edits a string that is no array", edits: "beta", want: []string{"edits must be an array"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tool, path := editFileFixture(t, content)
			params := map[string]any{"file_path": "notes.txt"}
			if tt.edits != nil {
				params["edits"] = tt.edits
			}
			out, err := tool.Execute(context.Background(), params)
			if err == nil {
				t.Fatalf("Execute() = %s, want an error", out)
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want it to contain %q", err, want)
				}
			}
			if got := mustReadFile(t, path); got != content {
				t.Fatalf("file changed to %q after a failed edit", got)
			}
		})
	}
}

func TestEditFileTooManyEdits(t *testing.T) {
	tool, path := editFileFixture(t, "alpha\n")
	edits := make([]any, EditFileMaxEdits+1)
	for i := range edits {
		edits[i] = edit("alpha", "beta")
	}
	_, err := runEditFile(t, tool, path, edits...)
	if err == nil || !strings.Contains(err.Error(), "too many edits (101 > 100 max)") {
		t.Fatalf("Execute() error = %v, want too many edits", err)
	}
	if got := mustReadFile(t, path); got != "alpha\n" {
		t.Fatalf("file changed to %q", got)
	}
}

func TestEditFileNeverCreatesAFile(t *testing.T) {
	tool, path := editFileFixture(t, "alpha\n")
	missing := filepath.Join(filepath.Dir(path), "sub", "missing.txt")

	_, err := runEditFile(t, tool, "sub/missing.txt", edit("a", "b"))
	if err == nil || !strings.Contains(err.Error(), "file does not exist: "+missing) {
		t.Fatalf("Execute() error = %v, want file does not exist", err)
	}
	if _, statErr := os.Stat(filepath.Dir(missing)); !os.IsNotExist(statErr) {
		t.Fatalf("Stat(sub) error = %v, want nothing created", statErr)
	}

	_, err = runEditFile(t, tool, filepath.Dir(path), edit("a", "b"))
	if err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("Execute(directory) error = %v, want not a regular file", err)
	}
}

func TestEditFileRefusesPathsWriteFileRefuses(t *testing.T) {
	workspace, cache, state := t.TempDir(), t.TempDir(), t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("alpha\n"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	roots := pathroots.New(workspace, cache, state)
	editTool := NewEditFileTool(true, 0, roots)
	writeTool := NewWriteFileTool(true, 0, roots)

	for _, path := range []string{outside, "../outside.txt", "workspace_dir/../../outside.txt", "file_cache_dir/", ""} {
		t.Run(path, func(t *testing.T) {
			_, writeErr := writeTool.Execute(context.Background(), map[string]any{"file_path": path, "content": ""})
			_, editErr := editTool.Execute(context.Background(), map[string]any{"file_path": path, "edits": []any{edit("alpha", "beta")}})
			if writeErr == nil {
				t.Fatalf("write_file accepted %q", path)
			}
			if editErr == nil || editErr.Error() != writeErr.Error() {
				t.Fatalf("edit_file error = %v, want write_file's %q", editErr, writeErr)
			}
		})
	}
	if got := mustReadFile(t, outside); got != "alpha\n" {
		t.Fatalf("outside file changed to %q", got)
	}

	noRoots := NewEditFileTool(true, 0, pathroots.PathRoots{})
	if _, err := noRoots.Execute(context.Background(), map[string]any{"file_path": "a.txt", "edits": []any{edit("a", "b")}}); err == nil || !strings.Contains(err.Error(), "is not configured") {
		t.Fatalf("Execute() without roots error = %v", err)
	}
}

func TestEditFileResolvesAliasesAndAbsolutePathsAsWriteFile(t *testing.T) {
	workspace, cache, state := t.TempDir(), t.TempDir(), t.TempDir()
	tool := NewEditFileTool(true, 0, pathroots.New(workspace, cache, state))
	for name, tc := range map[string]struct{ path, file string }{
		"relative":       {"a.txt", filepath.Join(workspace, "a.txt")},
		"workspace_dir":  {"workspace_dir/b.txt", filepath.Join(workspace, "b.txt")},
		"file_cache_dir": {"file_cache_dir/c.txt", filepath.Join(cache, "c.txt")},
		"file_state_dir": {"file_state_dir/d.txt", filepath.Join(state, "d.txt")},
		"absolute":       {filepath.Join(state, "e.txt"), filepath.Join(state, "e.txt")},
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(tc.file, []byte("alpha\n"), 0o600); err != nil {
				t.Fatalf("WriteFile() error = %v", err)
			}
			// "path" is the parameter name write_file also takes for file_path.
			out, err := tool.Execute(context.Background(), map[string]any{"path": tc.path, "edits": []any{edit("alpha", "beta")}})
			if err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			if got := mustReadFile(t, tc.file); got != "beta\n" {
				t.Fatalf("file = %q", got)
			}
			if !strings.Contains(out, `"base_dir": "`+filepath.Dir(tc.file)+`"`) {
				t.Fatalf("result names another base dir:\n%s", out)
			}
		})
	}
}

func TestEditFileRefusesDeniedFiles(t *testing.T) {
	state := t.TempDir()
	for _, name := range []string{"agent.db", "agent.db-wal", "secrets.env"} {
		if err := os.WriteFile(filepath.Join(state, name), []byte("token=abc\n"), 0o600); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
	}
	if err := os.Symlink(filepath.Join(state, "agent.db"), filepath.Join(state, "link.txt")); err != nil {
		t.Fatalf("Symlink() error = %v", err)
	}
	tool := NewEditFileToolWithDenyPaths(true, 0, []string{"secrets.env"}, pathroots.New("", "", state))
	for _, name := range []string{"agent.db", "agent.db-wal", "secrets.env", "link.txt"} {
		_, err := runEditFile(t, tool, "file_state_dir/"+name, edit("token", "x"))
		if err == nil || !strings.Contains(err.Error(), "is denied") {
			t.Fatalf("Execute(%s) error = %v, want denied", name, err)
		}
		if strings.Contains(err.Error(), "abc") {
			t.Fatalf("error shows the file's text: %v", err)
		}
	}
	if got := mustReadFile(t, filepath.Join(state, "agent.db")); got != "token=abc\n" {
		t.Fatalf("denied file changed to %q", got)
	}
}

func TestEditFileByteLimits(t *testing.T) {
	workspace := t.TempDir()
	path := filepath.Join(workspace, "notes.txt")
	tool := NewEditFileTool(true, 64, pathroots.New(workspace, "", ""))

	content := strings.Repeat("ab", 30) // 60 bytes
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	_, err := runEditFile(t, tool, path, editAll("ab", "abc"))
	if err == nil || !strings.Contains(err.Error(), "result too large") || !strings.Contains(err.Error(), "(90 bytes > 64 max)") {
		t.Fatalf("Execute() error = %v, want result too large", err)
	}
	if got := mustReadFile(t, path); got != content {
		t.Fatalf("file changed after an oversize edit")
	}
	if _, err := runEditFile(t, tool, path, edit(strings.Repeat("x", 65), "y")); err == nil || !strings.Contains(err.Error(), "text too large") {
		t.Fatalf("Execute() error = %v, want text too large", err)
	}
	if _, err := runEditFile(t, tool, path, editAll("ab", "a"), edit(strings.Repeat("a", 30), "done")); err != nil {
		t.Fatalf("Execute() within the limit error = %v", err)
	}
	if got := mustReadFile(t, path); got != "done" {
		t.Fatalf("file = %q", got)
	}

	if err := os.WriteFile(path, []byte(strings.Repeat("a", 65)), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	_, err = runEditFile(t, tool, path, editAll("a", ""))
	if err == nil || !strings.Contains(err.Error(), "file too large to edit") || !strings.Contains(err.Error(), "(65 bytes > 64 max)") {
		t.Fatalf("Execute() error = %v, want file too large", err)
	}
}

func TestEditFileTruncatesAHugeDiff(t *testing.T) {
	before := numberedLines(20000)
	tool, path := editFileFixture(t, before)

	res, err := runEditFile(t, tool, path, editAll("line", "row"))
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := mustReadFile(t, path); got != strings.ReplaceAll(before, "line", "row") {
		t.Fatalf("file was not edited whole")
	}
	if !res.DiffTruncated {
		t.Fatalf("diff_truncated = false for a %d byte diff", len(res.Diff))
	}
	body, note, _ := strings.Cut(res.Diff, "… diff truncated")
	if len(body) > EditFileMaxDiffBytes || !strings.HasSuffix(body, "\n") || !strings.HasPrefix(body, "@@ -1,20000 +1,20000 @@\n-line 1\n") {
		t.Fatalf("truncated diff body is %d bytes, ends %q", len(body), body[max(len(body)-20, 0):])
	}
	if !strings.Contains(note, fmt.Sprintf("%d of ", len(body))) || !strings.Contains(note, "bytes shown") {
		t.Fatalf("truncation note = %q", note)
	}
}

func TestCapEditDiffCutsALongLineAtACharacter(t *testing.T) {
	diff := "+" + strings.Repeat("é", 100) + "\n"
	got, truncated := capEditDiff(diff, 10)
	if !truncated || !strings.HasPrefix(got, "+éééé\n… diff truncated: 10 of 202 bytes shown") {
		t.Fatalf("capEditDiff() = %q, %v", got, truncated)
	}
	if got, truncated := capEditDiff("+a\n", 10); truncated || got != "+a\n" {
		t.Fatalf("capEditDiff() of a short diff = %q, %v", got, truncated)
	}
}

func TestUnifiedLineDiffCoarseFallbackForHugeChanges(t *testing.T) {
	var a, b strings.Builder
	for i := 0; i < 2100; i++ {
		fmt.Fprintf(&a, "old %d\n", i)
		fmt.Fprintf(&b, "new %d\n", i)
	}
	before, after := "head\n"+a.String()+"tail\n", "head\n"+b.String()+"tail\n"
	diff := unifiedLineDiff(before, after)
	if !strings.HasPrefix(diff, "@@ -1,2102 +1,2102 @@\n head\n-old 0\n") || !strings.HasSuffix(diff, "+new 2099\n tail\n") {
		t.Fatalf("diff starts %q ends %q", diff[:40], diff[len(diff)-40:])
	}
	if got := applyUnifiedDiff(t, before, diff); got != after {
		t.Fatalf("coarse diff does not give the new text")
	}
}

func TestEditFileAcceptsStringEncodedEditsAndClaudeKeys(t *testing.T) {
	tool, path := editFileFixture(t, "alpha\nbeta\n")
	_, err := tool.Execute(context.Background(), map[string]any{
		"file_path": path,
		"edits":     `[{"old_string": "alpha", "new_string": "ALPHA"}, {"old": "beta", "new": ""}]`,
	})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if got := mustReadFile(t, path); got != "ALPHA\n\n" {
		t.Fatalf("file = %q", got)
	}
}

func TestEditFileDiffKeepsCodeCharactersReadable(t *testing.T) {
	tool, path := editFileFixture(t, "if a < b && c > d {\n")
	out, err := tool.Execute(context.Background(), map[string]any{"file_path": path, "edits": []any{edit("a < b", "a <= b")}})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !strings.Contains(out, `-if a < b && c > d {\n+if a <= b && c > d {\n`) {
		t.Fatalf("result escapes the diff's text:\n%s", out)
	}
}

func TestEditFileDisabled(t *testing.T) {
	workspace := t.TempDir()
	path := filepath.Join(workspace, "notes.txt")
	if err := os.WriteFile(path, []byte("alpha\n"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	tool := NewEditFileTool(false, 0, pathroots.New(workspace, "", ""))
	_, err := runEditFile(t, tool, path, edit("alpha", "beta"))
	if err == nil || !strings.Contains(err.Error(), "tools.edit_file.enabled=true") {
		t.Fatalf("Execute() error = %v, want the disabled error", err)
	}
	if got := mustReadFile(t, path); got != "alpha\n" {
		t.Fatalf("file changed to %q", got)
	}
}

func TestEditFileSchemaIsValidJSON(t *testing.T) {
	tool := NewEditFileTool(true, 0, pathroots.PathRoots{})
	var schema struct {
		Required   []string `json:"required"`
		Properties map[string]struct {
			Type  string `json:"type"`
			Items struct {
				Required []string `json:"required"`
			} `json:"items"`
		} `json:"properties"`
	}
	if err := json.Unmarshal([]byte(tool.ParameterSchema()), &schema); err != nil {
		t.Fatalf("schema is not JSON: %v", err)
	}
	if strings.Join(schema.Required, ",") != "file_path,edits" || schema.Properties["edits"].Type != "array" ||
		strings.Join(schema.Properties["edits"].Items.Required, ",") != "old,new" {
		t.Fatalf("schema = %+v", schema)
	}
	if tool.Name() != "edit_file" {
		t.Fatalf("Name() = %q", tool.Name())
	}
}

func TestEditFileLineEndings(t *testing.T) {
	for _, tc := range []struct{ name, input, old, replacement, want string }{
		{"CRLF", "a\r\nb\r\nc\r\n", "a\nb", "one\ntwo", "one\r\ntwo\r\nc\r\n"},
		{"LF", "a\nb\n", "a\r\nb", "one\r\ntwo", "one\ntwo\n"},
		{"mixed", "a\r\nb\nx\na\nb\r\n", "a\nb", "one\ntwo", "one\r\ntwo\nx\none\r\ntwo\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tool, path := editFileFixture(t, tc.input)
			res, err := runEditFile(t, tool, path, editAll(tc.old, tc.replacement))
			if err != nil {
				t.Fatal(err)
			}
			if got := mustReadFile(t, path); got != tc.want || res.Bytes != len(tc.want) {
				t.Fatalf("got %q (%d bytes), want %q", got, res.Bytes, tc.want)
			}
		})
	}
}

func TestEditFileHintAndNoChange(t *testing.T) {
	const original = "first\r\n    return value\r\nlast\n"
	tool, path := editFileFixture(t, original)
	for _, tc := range []struct {
		edits []any
		want  string
	}{
		{[]any{edit("  return value\nlast\nx", "x")}, "closest line 2: \"    return value\""},
		{[]any{edit("first", "changed"), edit("changed", "first")}, "unchanged"},
		{[]any{edit("first\n", "first\r\n")}, "identical"},
	} {
		if _, err := runEditFile(t, tool, path, tc.edits...); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("got %v, want %q", err, tc.want)
		}
		if got := mustReadFile(t, path); got != original {
			t.Fatalf("unexpected write: %q", got)
		}
	}
}

func TestEditFileMixedEndingsStillRequireUniqueMatch(t *testing.T) {
	const original = "a\r\nb\na\nb\n"
	tool, path := editFileFixture(t, original)
	_, err := runEditFile(t, tool, path, edit("a\nb", "x"))
	if err == nil || !strings.Contains(err.Error(), "found 2 occurrences") {
		t.Fatalf("expected ambiguous match, got %v", err)
	}
	if got := mustReadFile(t, path); got != original {
		t.Fatalf("unexpected write: %q", got)
	}
}

func TestEditFileAtomicSymlink(t *testing.T) {
	tool, path := editFileFixture(t, "before")
	link := filepath.Join(filepath.Dir(path), "alias")
	if err := os.Symlink(path, link); err != nil {
		t.Skip(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runEditFile(t, tool, link, edit("before", "after")); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(before, after) || mustReadFile(t, link) != "after" || after.Mode() != before.Mode() {
		t.Fatal("expected target replacement preserving mode")
	}
	if _, err := os.Readlink(link); err != nil {
		t.Fatal(err)
	}
	_, outside := editFileFixture(t, "outside")
	escape := filepath.Join(filepath.Dir(path), "escape")
	if err := os.Symlink(outside, escape); err != nil {
		t.Fatal(err)
	}
	if _, err := runEditFile(t, tool, escape, edit("outside", "changed")); err == nil || mustReadFile(t, outside) != "outside" {
		t.Fatal("expected refusal to edit a target outside the allowed roots")
	}
}
