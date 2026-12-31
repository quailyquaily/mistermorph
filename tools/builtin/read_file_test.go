package builtin

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/quailyquaily/mistermorph/internal/pathroots"
)

func TestDenyPath(t *testing.T) {
	cases := []struct {
		name     string
		path     string
		deny     []string
		wantDeny bool
	}{
		{name: "basename_exact", path: "config.yaml", deny: []string{"config.yaml"}, wantDeny: true},
		{name: "basename_nested", path: "./sub/config.yaml", deny: []string{"config.yaml"}, wantDeny: true},
		{name: "basename_other", path: "./sub/config.yml", deny: []string{"config.yaml"}, wantDeny: false},
		{name: "basename_suffix_not_match", path: "config.yaml.bak", deny: []string{"config.yaml"}, wantDeny: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, got := denyPath(tc.path, tc.deny)
			if got != tc.wantDeny {
				t.Fatalf("denyPath(%q,%v)=%v, want %v", tc.path, tc.deny, got, tc.wantDeny)
			}
		})
	}
}

func TestReadFileTool_ExpandsTilde(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	if err := os.WriteFile(filepath.Join(home, "hello.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	tool := NewReadFileTool(1024)
	out, err := tool.Execute(context.Background(), map[string]any{"path": "~/hello.txt"})
	if err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}
	if out != "hi" {
		t.Fatalf("got %q, want %q", out, "hi")
	}
}

func TestWriteFileTool_ExpandsTildeInBaseDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	tool := NewWriteFileTool(true, 1024, pathroots.New("", "~/.morph-cache", ""))
	_, err := tool.Execute(context.Background(), map[string]any{
		"path":    "out.txt",
		"content": "ok",
	})
	if err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(home, ".morph-cache", "out.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "ok" {
		t.Fatalf("got %q, want %q", string(got), "ok")
	}
}

func TestReadFileTool_AliasToStateDir(t *testing.T) {
	cache := t.TempDir()
	state := t.TempDir()
	if err := os.WriteFile(filepath.Join(state, "note.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	tool := NewReadFileToolWithDenyPaths(1024, nil, pathroots.New("", cache, state))
	out, err := tool.Execute(context.Background(), map[string]any{"path": "file_state_dir/note.txt"})
	if err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}
	if out != "hi" {
		t.Fatalf("got %q, want %q", out, "hi")
	}
}

func TestReadFileTool_BareAliasRejected(t *testing.T) {
	cache := t.TempDir()
	state := t.TempDir()
	tool := NewReadFileToolWithDenyPaths(1024, nil, pathroots.New("", cache, state))
	_, err := tool.Execute(context.Background(), map[string]any{"path": "file_state_dir"})
	if err == nil {
		t.Fatalf("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "alias requires a relative file path") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestReadFileTool_RelativePathUsesWorkspaceDirFromContext(t *testing.T) {
	workspaceDir := t.TempDir()
	cacheDir := t.TempDir()
	stateDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workspaceDir, "note.txt"), []byte("from-workspace"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "note.txt"), []byte("from-cache"), 0o644); err != nil {
		t.Fatal(err)
	}

	tool := NewReadFileToolWithDenyPaths(1024, nil, pathroots.New("", cacheDir, stateDir))
	ctx := pathroots.WithWorkspaceDir(context.Background(), workspaceDir)
	out, err := tool.Execute(ctx, map[string]any{"path": "note.txt"})
	if err != nil {
		t.Fatalf("Execute returned error: %v", err)
	}
	if out != "from-workspace" {
		t.Fatalf("got %q, want %q", out, "from-workspace")
	}
}

func TestResolveReadPath(t *testing.T) {
	ws := t.TempDir()
	roots := pathroots.New(ws, "", "")
	cases := []struct {
		path, want string
		wantErr    bool
	}{
		{path: "notes.md", want: filepath.Join(ws, "notes.md")},
		{path: "workspace_dir/a/b.md", want: filepath.Join(ws, "a", "b.md")},
		{path: "workspace_dir/../x.md", want: filepath.Join(ws, "x.md")},
		{path: "/etc/hosts", want: "/etc/hosts"},
		{path: "../x.md", wantErr: true},
		{path: "file_cache_dir/a.png", wantErr: true},
	}
	for _, tc := range cases {
		got, err := ResolveReadPath(roots, tc.path)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("ResolveReadPath(%q) = %q, want error", tc.path, got)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Fatalf("ResolveReadPath(%q) = %q, %v; want %q", tc.path, got, err, tc.want)
		}
	}
}

func TestReadFileTool_UnpagedTruncationPreservesUTF8Boundary(t *testing.T) {
	dir := t.TempDir()
	// 10 multi-byte runes ('中' = 3 bytes each -> 30 bytes total).
	content := strings.Repeat("中", 10)
	file := filepath.Join(dir, "cjk.txt")
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	// MaxBytes = 10 cuts right inside the 4th 3-byte rune (bytes 9..11), so it must trim cleanly to 9 bytes (3 runes).
	tool := NewReadFileTool(10)
	out, err := tool.Execute(context.Background(), map[string]any{"path": file})
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if !utf8.ValidString(out) || strings.ContainsRune(out, utf8.RuneError) {
		t.Fatalf("invalid UTF-8 in truncated output: %q", out)
	}
	want := "中中中\n... [truncated at 10 bytes of 30; pass offset and limit to read specific ranges]"
	if out != want {
		t.Fatalf("got %q, want %q", out, want)
	}

	// File <= MaxBytes remains raw with no truncation notice.
	fullTool := NewReadFileTool(30)
	rawOut, err := fullTool.Execute(context.Background(), map[string]any{"path": file})
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if rawOut != content {
		t.Fatalf("got %q, want %q", rawOut, content)
	}
}

func TestReadFileTool_LinePagination(t *testing.T) {
	dir := t.TempDir()
	var sb strings.Builder
	for i := 1; i <= 2500; i++ {
		fmt.Fprintf(&sb, "line %04d content\n", i)
	}
	bigFile := filepath.Join(dir, "big.log")
	if err := os.WriteFile(bigFile, []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	// Small MaxBytes (much smaller than the ~45 KB file) to verify streaming works on files > MaxBytes.
	tool := NewReadFileTool(4096)

	t.Run("one_based_offset", func(t *testing.T) {
		for offset, first := range map[int]int{0: 1, 1: 1, 10: 10} {
			out, err := tool.Execute(context.Background(), map[string]any{"file_path": bigFile, "offset": offset, "limit": 2})
			if err != nil || !strings.HasPrefix(out, fmt.Sprintf("Showing lines %d-%d of 2500:", first, first+1)) {
				t.Fatalf("offset %d: %q, %v", offset, out, err)
			}
		}
	})
	t.Run("explicit_range", func(t *testing.T) {
		out, err := tool.Execute(context.Background(), map[string]any{
			"path":       bigFile,
			"start_line": 1500,
			"end_line":   1502,
		})
		if err != nil {
			t.Fatalf("Execute error: %v", err)
		}
		want := "Showing lines 1500-1502 of 2500:\n1500\tline 1500 content\n1501\tline 1501 content\n1502\tline 1502 content"
		if out != want {
			t.Fatalf("got:\n%q\nwant:\n%q", out, want)
		}
	})

	t.Run("end_line_only_defaults_start_to_1", func(t *testing.T) {
		out, err := tool.Execute(context.Background(), map[string]any{
			"path":     bigFile,
			"end_line": 2,
		})
		if err != nil {
			t.Fatalf("Execute error: %v", err)
		}
		want := "Showing lines 1-2 of 2500:\n1\tline 0001 content\n2\tline 0002 content"
		if out != want {
			t.Fatalf("got:\n%q\nwant:\n%q", out, want)
		}
	})

	t.Run("start_line_only_reads_to_eof", func(t *testing.T) {
		out, err := tool.Execute(context.Background(), map[string]any{
			"path":       bigFile,
			"start_line": 2499,
		})
		if err != nil {
			t.Fatalf("Execute error: %v", err)
		}
		want := "Showing lines 2499-2500 of 2500:\n2499\tline 2499 content\n2500\tline 2500 content"
		if out != want {
			t.Fatalf("got:\n%q\nwant:\n%q", out, want)
		}
	})

	t.Run("caps_at_2000_lines_per_call", func(t *testing.T) {
		wideTool := NewReadFileTool(1 << 20)
		out, err := wideTool.Execute(context.Background(), map[string]any{
			"path":   bigFile,
			"offset": 100,
			"limit":  2401,
		})
		if err != nil {
			t.Fatalf("Execute error: %v", err)
		}
		lines := strings.Split(out, "\n")
		if lines[0] != "Showing lines 100-2099 of 2500:" {
			t.Fatalf("header = %q, want Showing lines 100-2099 of 2500:", lines[0])
		}
		if len(lines) != 2001 {
			t.Fatalf("returned lines = %d, want 2001 (header + 2000 lines)", len(lines))
		}
	})

	t.Run("caps_by_max_bytes_cleanly", func(t *testing.T) {
		cappedTool := NewReadFileTool(90)
		out, err := cappedTool.Execute(context.Background(), map[string]any{
			"path":       bigFile,
			"start_line": 10,
			"end_line":   50,
		})
		if err != nil {
			t.Fatalf("Execute error: %v", err)
		}
		if len(out) > 90 {
			t.Fatalf("len(out) = %d > MaxBytes 90: %q", len(out), out)
		}
		want := "Showing lines 10-12 of 2500:\n10\tline 0010 content\n11\tline 0011 content\n12\tline 0012 content"
		if out != want && !strings.HasPrefix(out, "Showing lines 10-11 of 2500:\n10\tline 0010 content\n11\tline 0011 content") {
			t.Fatalf("unexpected MaxBytes capped output: %q", out)
		}
	})

	t.Run("start_line_past_eof", func(t *testing.T) {
		out, err := tool.Execute(context.Background(), map[string]any{
			"path":       bigFile,
			"start_line": 3000,
		})
		if err != nil {
			t.Fatalf("Execute error: %v", err)
		}
		if out != "Showing lines 0-0 of 2500:" {
			t.Fatalf("got %q", out)
		}
	})

	t.Run("long_lines_over_64kb_do_not_fail", func(t *testing.T) {
		longFile := filepath.Join(dir, "longline.log")
		hugeLine := strings.Repeat("x", 120*1024)
		data := hugeLine + "\nsecond-line\nthird-line"
		if err := os.WriteFile(longFile, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := tool.Execute(context.Background(), map[string]any{
			"path":       longFile,
			"start_line": 2,
			"end_line":   3,
		})
		if err != nil {
			t.Fatalf("Execute failed on >64KB line file: %v", err)
		}
		want := "Showing lines 2-3 of 3:\n2\tsecond-line\n3\tthird-line"
		if out != want {
			t.Fatalf("got %q, want %q", out, want)
		}
	})

	t.Run("invalid_line_ranges_return_error", func(t *testing.T) {
		badCases := []map[string]any{
			{"file_path": bigFile, "offset": -1},
			{"file_path": bigFile, "limit": 0},
			{"file_path": bigFile, "start_line": 1, "offset": 0},
			{"path": bigFile, "start_line": 0},
			{"path": bigFile, "start_line": -2},
			{"path": bigFile, "start_line": 10, "end_line": 9},
			{"path": bigFile, "end_line": 0},
			{"path": bigFile, "start_line": "abc"},
			{"path": bigFile, "end_line": 2.5},
		}
		for _, params := range badCases {
			if out, err := tool.Execute(context.Background(), params); err == nil {
				t.Fatalf("expected error for params %v, got output %q", params, out)
			}
		}
	})

	t.Run("deny_paths_enforced_with_pagination", func(t *testing.T) {
		secret := filepath.Join(dir, "config.yaml")
		if err := os.WriteFile(secret, []byte("api_key: secret\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		denyTool := NewReadFileToolWithDenyPaths(4096, []string{"config.yaml"}, pathroots.PathRoots{})
		if _, err := denyTool.Execute(context.Background(), map[string]any{
			"path":       secret,
			"start_line": 1,
			"end_line":   1,
		}); err == nil || !strings.Contains(err.Error(), "read_file denied") {
			t.Fatalf("expected deny error, got %v", err)
		}
	})
}
