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

// pngHeader is the start of a PNG file: the signature and the length and type of its first chunk.
const pngHeader = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"

func TestReadFileTool_RefusesBinaryContent(t *testing.T) {
	dir := t.TempDir()
	textLines := strings.Repeat("a line of text\n", 40)

	cases := []struct {
		name     string
		file     string
		content  string
		wantKind string
	}{
		{name: "png", file: "pixel.png", content: pngHeader + strings.Repeat("\x00\x01\xfe", 50), wantKind: "image/png"},
		// The name says text; the content decides.
		{name: "png_renamed_to_txt", file: "notes.txt", content: pngHeader + strings.Repeat("\x00\x01\xfe", 50), wantKind: "image/png"},
		{name: "png_signature_without_nul", file: "short.png", content: "\x89PNG\r\n\x1a\n", wantKind: "image/png"},
		{name: "jpeg", file: "photo.jpg", content: "\xff\xd8\xff\xe0\x10JFIF\x01\x01", wantKind: "image/jpeg"},
		{name: "gif", file: "anim.gif", content: "GIF89a\x01\x00\x01\x00\x80\x00\x00", wantKind: "image/gif"},
		{name: "pdf", file: "paper.pdf", content: "%PDF-1.7\n%\xe2\xe3\xcf\xd3\n1 0 obj\n", wantKind: "application/pdf"},
		{name: "zip", file: "bundle.zip", content: "PK\x03\x04\x14\x00\x08\x00data", wantKind: "application/zip"},
		{name: "nul_in_text", file: "data.log", content: "line one\nline\x00two\n", wantKind: "binary"},
		{name: "nul_after_many_lines", file: "late.log", content: textLines + "\x00\n", wantKind: "binary"},
		{name: "elf", file: "tool", content: "\x7fELF\x02\x01\x01\x00\x00\x00\x00\x00", wantKind: "binary"},
		{name: "control_bytes_without_nul", file: "blob.dat", content: "\x01\x02\x03\x04\x05\x06\xff\xfe", wantKind: "binary"},
		{name: "utf16_text", file: "wide.txt", content: "\xff\xfeh\x00i\x00\n\x00", wantKind: "binary"},
	}

	modes := []struct {
		name   string
		params map[string]any
	}{
		{name: "unpaged", params: map[string]any{}},
		{name: "paged_first_page", params: map[string]any{"offset": 1, "limit": 5}},
		// A page that starts after the binary bytes is refused as well.
		{name: "paged_later_page", params: map[string]any{"offset": 30, "limit": 5}},
		{name: "paged_limit_only", params: map[string]any{"limit": 1}},
	}

	for _, maxBytes := range []int64{0, 64, 256 * 1024} {
		for _, tc := range cases {
			path := filepath.Join(dir, tc.file)
			if err := os.WriteFile(path, []byte(tc.content), 0o644); err != nil {
				t.Fatal(err)
			}
			for _, mode := range modes {
				t.Run(fmt.Sprintf("%s/%s/max_%d", tc.name, mode.name, maxBytes), func(t *testing.T) {
					params := map[string]any{"file_path": path}
					for k, v := range mode.params {
						params[k] = v
					}
					out, err := NewReadFileTool(maxBytes).Execute(context.Background(), params)
					if err == nil {
						t.Fatalf("expected a refusal, got output %q", out)
					}
					if out != "" {
						t.Fatalf("refusal returned content %q", out)
					}
					msg := err.Error()
					for _, want := range []string{
						fmt.Sprintf("%q", path),
						"detected " + tc.wantKind,
						fmt.Sprintf("%d bytes", len(tc.content)),
						"image or attachment tools",
						"bash",
					} {
						if !strings.Contains(msg, want) {
							t.Fatalf("error %q does not contain %q", msg, want)
						}
					}
					if !utf8.ValidString(msg) || strings.ContainsAny(msg, "\x00\x01\x1a") || strings.Contains(msg, "IHDR") {
						t.Fatalf("error carries bytes of the file: %q", msg)
					}
				})
			}
		}
	}
}

func TestReadFileTool_ReadsTextAsBefore(t *testing.T) {
	dir := t.TempDir()
	big := strings.Repeat("0123456789abcdef0123456789abcde\n", 4096) // 128 KiB, 32-byte lines

	cases := []struct {
		name    string
		content string
		// wantPaged is the result of offset=1, limit=2.
		wantPaged string
	}{
		{name: "empty", content: "", wantPaged: "Showing lines 0-0 of 0:"},
		{name: "ascii", content: "one\ntwo\nthree\n", wantPaged: "Showing lines 1-2 of 3:\n1\tone\n2\ttwo"},
		{name: "no_trailing_newline", content: "one\ntwo", wantPaged: "Showing lines 1-2 of 2:\n1\tone\n2\ttwo"},
		{name: "single_byte", content: "x", wantPaged: "Showing lines 1-1 of 1:\n1\tx"},
		{name: "crlf", content: "one\r\ntwo\r\nthree\r\n", wantPaged: "Showing lines 1-2 of 3:\n1\tone\n2\ttwo"},
		{name: "utf8", content: "标题\n错误😀详情\nfin\n", wantPaged: "Showing lines 1-2 of 3:\n1\t标题\n2\t错误😀详情"},
		{name: "utf8_bom", content: "\xef\xbb\xbfone\ntwo\n", wantPaged: "Showing lines 1-2 of 2:\n1\t\xef\xbb\xbfone\n2\ttwo"},
		{name: "latin1", content: "caf\xe9\nna\xefve\n", wantPaged: "Showing lines 1-2 of 2:\n1\tcaf\xe9\n2\tna\xefve"},
		{name: "tabs_form_feed_and_escape", content: "a\tb\n\f\x1b[31mred\x1b[0m\n", wantPaged: "Showing lines 1-2 of 2:\n1\ta\tb\n2\t\f\x1b[31mred\x1b[0m"},
		{name: "html", content: "<!DOCTYPE html>\n<html><body>hi</body></html>\n", wantPaged: "Showing lines 1-2 of 2:\n1\t<!DOCTYPE html>\n2\t<html><body>hi</body></html>"},
		{name: "svg", content: "<?xml version=\"1.0\"?>\n<svg xmlns=\"http://www.w3.org/2000/svg\"/>\n", wantPaged: "Showing lines 1-2 of 2:\n1\t<?xml version=\"1.0\"?>\n2\t<svg xmlns=\"http://www.w3.org/2000/svg\"/>"},
		{name: "json", content: "{\"a\": 1}\n", wantPaged: "Showing lines 1-1 of 1:\n1\t{\"a\": 1}"},
		{name: "shell_script", content: "#!/bin/sh\necho hi\n", wantPaged: "Showing lines 1-2 of 2:\n1\t#!/bin/sh\n2\techo hi"},
		// Text that begins with the bytes of a file signature is still text.
		{name: "starts_like_bmp", content: "BMW sold more cars\nthan last year\n", wantPaged: "Showing lines 1-2 of 2:\n1\tBMW sold more cars\n2\tthan last year"},
		{name: "starts_like_mp3", content: "ID3 tags explained\nsecond\n", wantPaged: "Showing lines 1-2 of 2:\n1\tID3 tags explained\n2\tsecond"},
		{name: "postscript", content: "%!PS-Adobe-3.0\n%%Pages: 1\n", wantPaged: "Showing lines 1-2 of 2:\n1\t%!PS-Adobe-3.0\n2\t%%Pages: 1"},
		{name: "large", content: big, wantPaged: "Showing lines 1-2 of 4096:\n1\t0123456789abcdef0123456789abcde\n2\t0123456789abcdef0123456789abcde"},
		// A multi-byte rune lies across the end of the sniffed prefix.
		{name: "rune_across_sniff_boundary", content: strings.Repeat("a", readFileSniffBytes-1) + "中\nend\n", wantPaged: "Showing lines 1-2 of 2:\n1\t" + strings.Repeat("a", readFileSniffBytes-1) + "中\n2\tend"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, tc.name+".bin") // The extension plays no part.
			if err := os.WriteFile(path, []byte(tc.content), 0o644); err != nil {
				t.Fatal(err)
			}
			for _, maxBytes := range []int64{0, 256 * 1024} {
				out, err := NewReadFileTool(maxBytes).Execute(context.Background(), map[string]any{"file_path": path})
				if err != nil {
					t.Fatalf("unpaged (max %d): %v", maxBytes, err)
				}
				if out != tc.content {
					t.Fatalf("unpaged (max %d): got %d bytes, want the %d bytes of the file", maxBytes, len(out), len(tc.content))
				}
				out, err = NewReadFileTool(maxBytes).Execute(context.Background(), map[string]any{"file_path": path, "offset": 1, "limit": 2})
				if err != nil {
					t.Fatalf("paged (max %d): %v", maxBytes, err)
				}
				if out != tc.wantPaged {
					t.Fatalf("paged (max %d): got %q, want %q", maxBytes, out, tc.wantPaged)
				}
			}
		})
	}

	t.Run("large_truncates_as_before", func(t *testing.T) {
		path := filepath.Join(dir, "big.txt")
		if err := os.WriteFile(path, []byte(big), 0o644); err != nil {
			t.Fatal(err)
		}
		// Limits below, at, and above the sniffed prefix.
		for _, maxBytes := range []int64{100, readFileSniffBytes, 3*readFileSniffBytes + 5} {
			out, err := NewReadFileTool(maxBytes).Execute(context.Background(), map[string]any{"file_path": path})
			if err != nil {
				t.Fatalf("max %d: %v", maxBytes, err)
			}
			want := big[:maxBytes] + fmt.Sprintf(
				"\n... [truncated at %d bytes of %d; pass offset and limit to read specific ranges]", maxBytes, len(big),
			)
			if out != want {
				t.Fatalf("max %d: got %d bytes, want %d", maxBytes, len(out), len(want))
			}
		}
		out, err := NewReadFileTool(256*1024).Execute(context.Background(), map[string]any{"file_path": path, "offset": 4095, "limit": 10})
		if err != nil {
			t.Fatal(err)
		}
		want := "Showing lines 4095-4096 of 4096:\n4095\t0123456789abcdef0123456789abcde\n4096\t0123456789abcdef0123456789abcde"
		if out != want {
			t.Fatalf("last page: got %q, want %q", out, want)
		}
	})

	t.Run("missing_file_error_unchanged", func(t *testing.T) {
		_, err := NewReadFileTool(1024).Execute(context.Background(), map[string]any{"file_path": filepath.Join(dir, "absent.txt")})
		if !os.IsNotExist(err) {
			t.Fatalf("err = %v, want a not-exist error", err)
		}
	})
}
