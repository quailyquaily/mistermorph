package builtin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
)

func TestShellStreamCapture_VerbatimWithinAndAtBudget(t *testing.T) {
	cacheDir := t.TempDir()
	for _, size := range []int{0, 1, 30, 75, 100} {
		t.Run(fmt.Sprintf("size_%d", size), func(t *testing.T) {
			cap := newShellStreamCapture(shellCaptureConfig{
				ToolName:     "bash",
				StreamName:   "stdout",
				Budget:       100,
				FileCacheDir: cacheDir,
			})
			defer cap.Close()

			input := strings.Repeat("abcdefghij\n", 10)[:size]
			// Write in small chunks across head/tail boundary.
			for i := 0; i < len(input); i += 7 {
				end := i + 7
				if end > len(input) {
					end = len(input)
				}
				if _, err := cap.Write([]byte(input[i:end])); err != nil {
					t.Fatalf("Write error: %v", err)
				}
			}

			got, truncated := cap.Finalize()
			if truncated {
				t.Fatalf("truncated = true for size %d <= budget 100", size)
			}
			if got != input {
				t.Fatalf("got %q (len %d), want verbatim %q (len %d)", got, len(got), input, len(input))
			}
			if _, err := os.Stat(filepath.Join(cacheDir, shellOverflowSubdir)); !os.IsNotExist(err) {
				t.Fatalf("expected no overflow dir when <= budget, stat err = %v", err)
			}
		})
	}
}

func TestShellStreamCapture_HeadTailSplitSpillAndReuse(t *testing.T) {
	cacheDir := t.TempDir()

	var sb strings.Builder
	for i := 1; i <= 50; i++ {
		fmt.Fprintf(&sb, "line-%03d-payload\n", i)
	}
	full := sb.String() // 50 * 17 = 850 bytes, 50 lines
	sum := sha256.Sum256([]byte(full))
	wantHash := hex.EncodeToString(sum[:])[:12]
	wantFilename := "bash-stdout-" + wantHash + ".log"
	wantAlias := "file_cache_dir/shell-output/" + wantFilename

	cap1 := newShellStreamCapture(shellCaptureConfig{
		ToolName:     "bash",
		StreamName:   "stdout",
		Budget:       200, // headBudget=60, tailBudget=140
		FileCacheDir: cacheDir,
	})
	// Feed in uneven chunks to exercise ring wraparound.
	for i := 0; i < len(full); i += 19 {
		end := i + 19
		if end > len(full) {
			end = len(full)
		}
		_, _ = cap1.Write([]byte(full[i:end]))
	}
	out1, truncated1 := cap1.Finalize()
	if !truncated1 {
		t.Fatal("expected truncated = true")
	}

	// The 60-byte head is cut back to the end of its third line, and the 140-byte tail starts
	// after the 4 bytes that end a line it holds only part of.
	wantHead := full[:51]
	wantTail := full[len(full)-136:]
	elidedBytes := len(full) - len(wantHead) - len(wantTail) // 663
	elidedLines := strings.Count(full[51:len(full)-136], "\n")

	if !strings.HasPrefix(out1, wantHead) {
		t.Fatalf("output missing expected 30%% head %q:\n%q", wantHead, out1)
	}
	if !strings.HasSuffix(out1, wantTail) {
		t.Fatalf("output missing expected 70%% tail %q:\n%q", wantTail, out1)
	}
	wantMarker := fmt.Sprintf(
		"\n\n... [%d bytes (%d lines) elided from middle; only first %d and last %d bytes shown. Full output (50 lines, %d bytes) saved to %s. Use read_file with offset/limit (or grep) on %s instead of re-running.] ...\n\n",
		elidedBytes, elidedLines, len(wantHead), len(wantTail), len(full), wantAlias, wantAlias,
	)
	if out1 != wantHead+wantMarker+wantTail {
		t.Fatalf("unexpected formatted output:\ngot:  %q\nwant: %q", out1, wantHead+wantMarker+wantTail)
	}

	spillPath := filepath.Join(cacheDir, shellOverflowSubdir, wantFilename)
	diskBytes, err := os.ReadFile(spillPath)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", spillPath, err)
	}
	if string(diskBytes) != full {
		t.Fatalf("spilled content mismatch: got %d bytes, want %d bytes", len(diskBytes), len(full))
	}

	dirInfo, err := os.Stat(filepath.Join(cacheDir, shellOverflowSubdir))
	if err != nil {
		t.Fatal(err)
	}
	if gotPerm := dirInfo.Mode().Perm(); gotPerm != 0o700 {
		t.Fatalf("dir perm = %o, want 0700", gotPerm)
	}
	fileInfo, err := os.Stat(spillPath)
	if err != nil {
		t.Fatal(err)
	}
	if gotPerm := fileInfo.Mode().Perm(); gotPerm != 0o600 {
		t.Fatalf("file perm = %o, want 0600", gotPerm)
	}

	// Set an identifiable ModTime and re-run identical content to verify content-addressed reuse without rewriting.
	sentinelTime := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(spillPath, sentinelTime, sentinelTime); err != nil {
		t.Fatal(err)
	}

	cap2 := newShellStreamCapture(shellCaptureConfig{
		ToolName:     "bash",
		StreamName:   "stdout",
		Budget:       200,
		FileCacheDir: cacheDir,
	})
	_, _ = cap2.Write([]byte(full))
	out2, truncated2 := cap2.Finalize()
	if !truncated2 || out2 != out1 {
		t.Fatalf("second run mismatch: truncated=%v out=%q", truncated2, out2)
	}
	reusedInfo, err := os.Stat(spillPath)
	if err != nil {
		t.Fatal(err)
	}
	if !reusedInfo.ModTime().Equal(sentinelTime) {
		t.Fatalf("expected existing spill file to be reused without rewriting; ModTime changed from %v to %v", sentinelTime, reusedInfo.ModTime())
	}
	entries, err := os.ReadDir(filepath.Join(cacheDir, shellOverflowSubdir))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != wantFilename {
		t.Fatalf("unexpected files in overflow dir: %+v", entries)
	}

	// Verify read_file resolves the alias path directly and paginates the spilled log.
	readTool := NewReadFileToolWithDenyPaths(4096, nil, pathroots.New("", cacheDir, ""))
	paged, err := readTool.Execute(context.Background(), map[string]any{
		"path":       wantAlias,
		"start_line": 20,
		"end_line":   22,
	})
	if err != nil {
		t.Fatalf("read_file on spilled alias failed: %v", err)
	}
	wantPaged := "Showing lines 20-22 of 50:\n20\tline-020-payload\n21\tline-021-payload\n22\tline-022-payload"
	if paged != wantPaged {
		t.Fatalf("read_file paged =\n%q\nwant:\n%q", paged, wantPaged)
	}
}

func TestShellStreamCapture_NoFileCacheDirFallbackAndSpillFailure(t *testing.T) {
	input := strings.Repeat("row-data\n", 30) // 270 bytes, 30 lines

	t.Run("empty_file_cache_dir", func(t *testing.T) {
		cap := newShellStreamCapture(shellCaptureConfig{
			ToolName:   "powershell",
			StreamName: "stderr",
			Budget:     100, // head=30, tail=70
		})
		_, _ = cap.Write([]byte(input))
		out, truncated := cap.Finalize()
		if !truncated {
			t.Fatal("expected truncated = true")
		}
		if !strings.Contains(out, "Re-run with narrower output or redirect to a file if the middle matters.") {
			t.Fatalf("expected non-spilled fallback marker, got %q", out)
		}
		if strings.Contains(out, "file_cache_dir/shell-output/") {
			t.Fatalf("unexpected spill path when FileCacheDir is empty: %q", out)
		}
	})

	t.Run("unwritable_file_cache_dir_never_fails_command", func(t *testing.T) {
		// Point FileCacheDir at a regular file so MkdirAll fails.
		blocker := filepath.Join(t.TempDir(), "not-a-dir")
		if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		tool := NewBashTool(true, 5*time.Second, 80, pathroots.New("", blocker, ""))
		obs, err := tool.Execute(context.Background(), map[string]any{
			"cmd": "for i in $(seq 1 30); do printf 'item-%02d\\n' \"$i\"; done",
		})
		if err != nil {
			t.Fatalf("BashTool.Execute failed when spill dir creation failed: %v", err)
		}
		res, ok := ParseShellObservation(obs, "")
		if !ok || !res.StdoutTruncated {
			t.Fatalf("ParseShellObservation = %+v, %v", res, ok)
		}
		if !strings.Contains(res.Stdout, "Re-run with narrower output or redirect to a file if the middle matters.") {
			t.Fatalf("expected fallback marker in stdout, got %q", res.Stdout)
		}
	})
}

func TestShellStreamCapture_MultibyteUTF8Boundaries(t *testing.T) {
	// Test both 3-byte CJK ('中' = 3 bytes) and 4-byte emoji ('😀' = 4 bytes) across every
	// possible cut alignment by varying budget across 4 consecutive values.
	patterns := []struct {
		name string
		text string
	}{
		{name: "cjk_3byte", text: strings.Repeat("中", 120)},
		{name: "emoji_4byte", text: strings.Repeat("😀", 100)},
		{name: "mixed_multibyte_lines", text: strings.Repeat("错误😀详情\n", 40)},
	}

	reMarker := regexp.MustCompile(`\.\.\. \[(\d+) bytes \(\d+ lines\) elided from middle; only first (\d+) and last (\d+) bytes shown\.`)

	for _, pat := range patterns {
		for budget := 50; budget <= 57; budget++ {
			t.Run(fmt.Sprintf("%s_budget_%d", pat.name, budget), func(t *testing.T) {
				cap := newShellStreamCapture(shellCaptureConfig{
					ToolName:   "bash",
					StreamName: "stdout",
					Budget:     budget,
				})
				// Write 1 byte at a time to stress chunk boundaries as well.
				raw := []byte(pat.text)
				for i := range raw {
					_, _ = cap.Write(raw[i : i+1])
				}
				out, truncated := cap.Finalize()
				if !truncated {
					t.Fatal("expected truncated = true")
				}
				if !utf8.ValidString(out) {
					t.Fatalf("output is not valid UTF-8")
				}
				if strings.ContainsRune(out, utf8.RuneError) || strings.Contains(out, "[non-utf8 output]") {
					t.Fatalf("output contains UTF-8 corruption marker: %q", out)
				}
				m := reMarker.FindStringSubmatch(out)
				if m == nil {
					t.Fatalf("marker not matched in %q", out)
				}
				var elided, headLen, tailLen int
				_, _ = fmt.Sscanf(m[1]+" "+m[2]+" "+m[3], "%d %d %d", &elided, &headLen, &tailLen)
				if headLen+elided+tailLen != len(raw) {
					t.Fatalf("inconsistent byte accounting: head(%d) + elided(%d) + tail(%d) != total(%d)", headLen, elided, tailLen, len(raw))
				}
			})
		}
	}
}

func TestShellStreamWriter_LiveStreamingContinuesAndPreservesSplitUTF8(t *testing.T) {
	var emitted strings.Builder
	var chunkCount int
	cap := newShellStreamCapture(shellCaptureConfig{
		ToolName:   "bash",
		StreamName: "stdout",
		Budget:     30, // tiny budget so capture starts eliding very early
	})
	defer cap.Close()

	w := &shellStreamWriter{
		stream: "stdout",
		dst:    cap,
		emit: func(stream, text string) {
			if stream != "stdout" {
				t.Errorf("unexpected stream %q", stream)
			}
			if !utf8.ValidString(text) || strings.ContainsRune(text, utf8.RuneError) || strings.Contains(text, "[non-utf8 output]") {
				t.Errorf("corrupted UTF-8 chunk emitted: %q", text)
			}
			chunkCount++
			emitted.WriteString(text)
		},
	}

	// Build payload larger than budget containing 3-byte and 4-byte runes, plus trailing incomplete UTF-8 at EOF.
	fullValid := strings.Repeat("编译😀通过!", 20)
	raw := []byte(fullValid)
	// Write 2 bytes at a time so multi-byte runes are constantly split across Write calls.
	for i := 0; i < len(raw); i += 2 {
		end := i + 2
		if end > len(raw) {
			end = len(raw)
		}
		n, err := w.Write(raw[i:end])
		if err != nil || n != end-i {
			t.Fatalf("Write() = %d, %v", n, err)
		}
	}
	// Write 2 trailing incomplete bytes of '😀' (0xF0, 0x9F) then Flush at EOF.
	if _, err := w.Write([]byte{0xF0, 0x9F}); err != nil {
		t.Fatal(err)
	}
	w.Flush()

	if emitted.String() != fullValid {
		t.Fatalf("combined live stream mismatch:\ngot:  %q\nwant: %q", emitted.String(), fullValid)
	}
	if chunkCount < 20 {
		t.Fatalf("expected live streaming to continue emitting past inline budget, got only %d chunks", chunkCount)
	}
}

func TestShellStreamCapture_SpillCap8MiBTruncatesArchiveAndKeepsTrueTotalsAndTail(t *testing.T) {
	cacheDir := t.TempDir()
	cap := newShellStreamCapture(shellCaptureConfig{
		ToolName:     "bash",
		StreamName:   "stdout",
		Budget:       1000,
		FileCacheDir: cacheDir,
		// Uses default 8 MiB (8388608 bytes) spill cap!
	})
	defer cap.Close()

	// Stream > 8 MiB in 64 KiB chunks, followed by a distinct final summary line.
	chunk := bytes.Repeat([]byte("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\n"), 1024) // 65 * 1024 = 66560 bytes, 1024 lines
	const numChunks = 130                                                                                     // 130 * 66560 = 8,652,800 bytes (> 8,388,608)
	for i := 0; i < numChunks; i++ {
		if _, err := cap.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	ending := "FINAL_COMPILER_SUMMARY: 3 errors generated.\n"
	_, _ = cap.Write([]byte(ending))

	totalBytes := int64(numChunks*len(chunk) + len(ending))
	totalLines := int64(numChunks*1024 + 1)

	out, truncated := cap.Finalize()
	if !truncated {
		t.Fatal("expected truncated = true")
	}
	if !strings.HasSuffix(out, ending) {
		t.Fatalf("expected inline output to retain true tail %q, got tail %q", ending, out[len(out)-80:])
	}
	wantTotals := fmt.Sprintf("Full output (%d lines, %d bytes) saved to file_cache_dir/shell-output/bash-stdout-", totalLines, totalBytes)
	if !strings.Contains(out, wantTotals) {
		t.Fatalf("expected true total lines/bytes %q in marker, got:\n%s", wantTotals, out)
	}

	entries, err := os.ReadDir(filepath.Join(cacheDir, shellOverflowSubdir))
	if err != nil || len(entries) != 1 {
		t.Fatalf("ReadDir overflow = %+v, %v", entries, err)
	}
	archiveBytes, err := os.ReadFile(filepath.Join(cacheDir, shellOverflowSubdir, entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	wantNotice := "\n[OVERFLOW ARCHIVE TRUNCATED at 8388608 bytes]\n"
	if int64(len(archiveBytes)) != defaultShellMaxSpillBytes+int64(len(wantNotice)) {
		t.Fatalf("archive size = %d, want %d", len(archiveBytes), defaultShellMaxSpillBytes+int64(len(wantNotice)))
	}
	if !strings.HasSuffix(string(archiveBytes), wantNotice) {
		t.Fatalf("archive missing truncation suffix %q", wantNotice)
	}
}

func TestPruneShellOverflowDir_EnforcesFileCountAndTotalBytesCaps(t *testing.T) {
	t.Run("max_files_oldest_first", func(t *testing.T) {
		dir := t.TempDir()
		base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		for i := 0; i < 6; i++ {
			name := fmt.Sprintf("bash-stdout-%012d.log", i)
			p := filepath.Join(dir, name)
			if err := os.WriteFile(p, []byte("log-content"), 0o600); err != nil {
				t.Fatal(err)
			}
			mt := base.Add(time.Duration(i) * time.Minute)
			if err := os.Chtimes(p, mt, mt); err != nil {
				t.Fatal(err)
			}
		}
		// Active dot-prefixed temp file should not be counted or deleted as a .log file.
		tmpActive := filepath.Join(dir, ".spill-active")
		if err := os.WriteFile(tmpActive, []byte("in-flight"), 0o600); err != nil {
			t.Fatal(err)
		}

		pruneShellOverflowDir(dir, 3, 100*1024*1024, "bash-stdout-000000000005.log")

		for i := 0; i < 6; i++ {
			name := fmt.Sprintf("bash-stdout-%012d.log", i)
			_, err := os.Stat(filepath.Join(dir, name))
			wantExist := i >= 3
			if (err == nil) != wantExist {
				t.Fatalf("file %s exists=%v, want %v", name, err == nil, wantExist)
			}
		}
		if _, err := os.Stat(tmpActive); err != nil {
			t.Fatalf("active temp file should not be removed: %v", err)
		}
	})

	t.Run("max_total_bytes_oldest_first_preserving_keep", func(t *testing.T) {
		dir := t.TempDir()
		base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		for i := 0; i < 5; i++ {
			name := fmt.Sprintf("bash-stderr-%012d.log", i)
			p := filepath.Join(dir, name)
			if err := os.WriteFile(p, bytes.Repeat([]byte("x"), 100), 0o600); err != nil {
				t.Fatal(err)
			}
			mt := base.Add(time.Duration(i) * time.Minute)
			if err := os.Chtimes(p, mt, mt); err != nil {
				t.Fatal(err)
			}
		}

		// Keep file 0 (even though oldest, e.g. reused by current command) and cap total at 250 bytes (at most 2 files).
		pruneShellOverflowDir(dir, 200, 250, "bash-stderr-000000000000.log")

		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		gotNames := make([]string, 0, len(entries))
		for _, e := range entries {
			gotNames = append(gotNames, e.Name())
		}
		want := "bash-stderr-000000000000.log,bash-stderr-000000000004.log"
		if strings.Join(gotNames, ",") != want {
			t.Fatalf("kept files = %v, want %s", gotNames, want)
		}
	})
}

func TestBashTool_TruncatedObservationAndSubtaskRoundTrip(t *testing.T) {
	cacheDir := t.TempDir()
	tool := NewBashTool(true, 5*time.Second, 160, pathroots.New("", cacheDir, ""))
	cmd := "for i in $(seq 1 40); do printf 'out-%02d\\n' \"$i\"; done; printf 'ERR_SUMMARY_TAIL\\n' >&2; exit 2"

	t.Run("direct_observation", func(t *testing.T) {
		obs, err := tool.Execute(context.Background(), map[string]any{"cmd": cmd})
		if err == nil {
			t.Fatal("expected non-zero exit error")
		}
		parsed, ok := ParseShellObservation(obs, err.Error())
		if !ok {
			t.Fatalf("ParseShellObservation failed on:\n%s", obs)
		}
		if parsed.ExitCode != 2 || !parsed.StdoutTruncated || parsed.StderrTruncated {
			t.Fatalf("parsed = %+v", parsed)
		}
		if !strings.HasPrefix(parsed.Stdout, "out-01\n") || !strings.HasSuffix(parsed.Stdout, "out-40\n") {
			t.Fatalf("stdout missing head or tail:\n%s", parsed.Stdout)
		}
		if !strings.Contains(parsed.Stdout, "saved to file_cache_dir/shell-output/bash-stdout-") {
			t.Fatalf("stdout missing overflow alias path:\n%s", parsed.Stdout)
		}
		if parsed.Stderr != "ERR_SUMMARY_TAIL\n" {
			t.Fatalf("stderr = %q", parsed.Stderr)
		}
	})

	t.Run("subtask_envelope", func(t *testing.T) {
		ctx := agent.WithSubtaskDepth(context.Background(), 0)
		obs, err := tool.Execute(ctx, map[string]any{
			"cmd":            cmd,
			"run_in_subtask": true,
		})
		if err == nil {
			t.Fatal("expected non-zero exit error")
		}
		parsed, ok := ParseShellObservation(obs, err.Error())
		if !ok {
			t.Fatalf("ParseShellObservation failed on subtask envelope:\n%s", obs)
		}
		if parsed.ExitCode != 2 || !parsed.StdoutTruncated || parsed.StderrTruncated {
			t.Fatalf("parsed = %+v", parsed)
		}
		if !strings.HasPrefix(parsed.Stdout, "out-01\n") || !strings.HasSuffix(parsed.Stdout, "out-40\n") {
			t.Fatalf("subtask stdout missing head or tail:\n%s", parsed.Stdout)
		}
		if parsed.Stderr != "ERR_SUMMARY_TAIL\n" {
			t.Fatalf("subtask stderr = %q", parsed.Stderr)
		}
	})
}

func TestFoldCarriageReturns(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "", want: ""},
		{name: "no_carriage_return", in: "one\ntwo\n", want: "one\ntwo\n"},
		{name: "overwrite", in: "a\rb\n", want: "b\n"},
		{name: "progress_bar", in: "10%\r20%\r100%", want: "100%"},
		{name: "progress_then_lines", in: "start\n10%\r20%\r100%\ndone\n", want: "start\n100%\ndone\n"},
		{name: "crlf_kept", in: "one\r\ntwo\r\n", want: "one\r\ntwo\r\n"},
		{name: "crlf_after_progress", in: "10%\r100%\r\nnext\r\n", want: "100%\r\nnext\r\n"},
		{name: "trailing_carriage_return", in: "10%\r20%\r", want: "20%\r"},
		{name: "repeated_carriage_returns", in: "a\r\rb\n", want: "b\n"},
		{name: "leading_carriage_return", in: "\rready\n", want: "ready\n"},
		{name: "only_line_breaks", in: "\r\n\r\n", want: "\r\n\r\n"},
		{name: "shorter_overwrite_replaces_whole_segment", in: "abcdef\rxy\n", want: "xy\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := string(foldCarriageReturns([]byte(tc.in))); got != tc.want {
				t.Fatalf("foldCarriageReturns(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestShellStreamCapture_FoldsCarriageReturnsWithinBudget(t *testing.T) {
	cacheDir := t.TempDir()
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "overwrite", in: "a\rb\n", want: "b\n"},
		{name: "progress", in: "fetching\n10%\r20%\r100%\ndone\n", want: "fetching\n100%\ndone\n"},
		{name: "crlf_untouched", in: "one\r\ntwo\r\n", want: "one\r\ntwo\r\n"},
		{name: "plain_untouched", in: "  one \n\n\ttwo", want: "  one \n\n\ttwo"},
		// Head budget is 30: the carriage returns are on both sides of the head/tail seam.
		{name: "across_head_and_tail", in: strings.Repeat("0123456789\r", 5) + "end\n", want: "end\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cap := newShellStreamCapture(shellCaptureConfig{
				ToolName:     "bash",
				StreamName:   "stdout",
				Budget:       100,
				FileCacheDir: cacheDir,
			})
			defer cap.Close()
			for i := 0; i < len(tc.in); i += 3 {
				_, _ = cap.Write([]byte(tc.in[i:min(i+3, len(tc.in))]))
			}
			got, truncated := cap.Finalize()
			if truncated {
				t.Fatal("truncated = true for output within budget")
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(cacheDir, shellOverflowSubdir)); !os.IsNotExist(err) {
		t.Fatalf("expected no overflow dir when <= budget, stat err = %v", err)
	}
}

var shellElisionMarkerRE = regexp.MustCompile(
	`\n\n\.\.\. \[(\d+) bytes \((\d+) lines\) elided from middle; only first (\d+) and last (\d+) bytes shown\.(?: Full output \((\d+) lines, (\d+) bytes\) saved to (\S+)\.)?[^\n]*\] \.\.\.\n\n`,
)

// splitShellElision takes a truncated inline result apart: the kept head, the kept tail, and the
// numbers of its marker (elided bytes, elided lines, head bytes, tail bytes).
func splitShellElision(t *testing.T, out string) (head, tail string, nums [4]int, m []string) {
	t.Helper()
	loc := shellElisionMarkerRE.FindStringSubmatchIndex(out)
	if loc == nil {
		t.Fatalf("no elision marker in %q", out)
	}
	m = shellElisionMarkerRE.FindStringSubmatch(out)
	for i := range nums {
		if _, err := fmt.Sscanf(m[i+1], "%d", &nums[i]); err != nil {
			t.Fatalf("marker number %q: %v", m[i+1], err)
		}
	}
	return out[:loc[0]], out[loc[1]:], nums, m
}

func TestShellStreamCapture_TruncatedCutsAtLineBoundaries(t *testing.T) {
	var sb strings.Builder
	for i := 1; i <= 120; i++ {
		// Lines of different lengths, so that the budgets do not end on a line break by chance.
		fmt.Fprintf(&sb, "row %03d %s\n", i, strings.Repeat("x", i%13))
	}
	full := sb.String()

	for budget := 200; budget <= 230; budget++ {
		t.Run(fmt.Sprintf("budget_%d", budget), func(t *testing.T) {
			cap := newShellStreamCapture(shellCaptureConfig{ToolName: "bash", StreamName: "stdout", Budget: budget})
			for i := 0; i < len(full); i += 11 {
				_, _ = cap.Write([]byte(full[i:min(i+11, len(full))]))
			}
			out, truncated := cap.Finalize()
			if !truncated {
				t.Fatal("expected truncated = true")
			}
			head, tail, nums, _ := splitShellElision(t, out)
			elidedBytes, elidedLines, headLen, tailLen := nums[0], nums[1], nums[2], nums[3]

			if head == "" || tail == "" {
				t.Fatalf("a side is empty: head %q, tail %q", head, tail)
			}
			if !strings.HasPrefix(full, head) || !strings.HasSuffix(head, "\n") {
				t.Fatalf("head is not whole lines from the start of the output: %q", head)
			}
			if !strings.HasSuffix(full, tail) {
				t.Fatalf("tail is not the end of the output: %q", tail)
			}
			if before := full[:len(full)-len(tail)]; !strings.HasSuffix(before, "\n") {
				t.Fatalf("tail does not start at the start of a line: %q", tail)
			}
			headBudget := int(float64(budget) * 0.30)
			if len(head) > headBudget || len(tail) > budget-headBudget {
				t.Fatalf("kept more than the budget: head %d of %d, tail %d of %d", len(head), headBudget, len(tail), budget-headBudget)
			}
			if headLen != len(head) || tailLen != len(tail) {
				t.Fatalf("marker says first %d and last %d bytes, kept %d and %d", headLen, tailLen, len(head), len(tail))
			}
			if headLen+elidedBytes+tailLen != len(full) {
				t.Fatalf("bytes do not add up: %d + %d + %d != %d", headLen, elidedBytes, tailLen, len(full))
			}
			middle := full[len(head) : len(full)-len(tail)]
			if elidedLines != strings.Count(middle, "\n") {
				t.Fatalf("marker says %d lines elided, the middle holds %d", elidedLines, strings.Count(middle, "\n"))
			}
			if got := strings.Count(head, "\n") + elidedLines + strings.Count(tail, "\n"); got != 120 {
				t.Fatalf("lines do not add up: %d, want 120", got)
			}
		})
	}
}

func TestShellStreamCapture_TruncatedKeepsSidesWithoutLineBreaks(t *testing.T) {
	cases := []struct {
		name     string
		in       string
		wantHead string
		wantTail string
	}{
		{
			// Neither side holds a line break: both stay as they were cut.
			name:     "no_line_breaks",
			in:       strings.Repeat("abcdefghij", 30),
			wantHead: strings.Repeat("abcdefghij", 3),
			wantTail: strings.Repeat("abcdefghij", 7),
		},
		{
			// The only line break of the tail is its last byte: moving past it would empty the tail.
			name:     "tail_ends_with_its_only_line_break",
			in:       strings.Repeat("abcdefghij", 30) + "\n",
			wantHead: strings.Repeat("abcdefghij", 3),
			wantTail: strings.Repeat("abcdefghij", 7)[1:] + "\n",
		},
		{
			name:     "head_line_break_only",
			in:       "first\n" + strings.Repeat("abcdefghij", 30),
			wantHead: "first\n",
			wantTail: strings.Repeat("abcdefghij", 7),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cap := newShellStreamCapture(shellCaptureConfig{ToolName: "bash", StreamName: "stdout", Budget: 100})
			_, _ = cap.Write([]byte(tc.in))
			out, truncated := cap.Finalize()
			if !truncated {
				t.Fatal("expected truncated = true")
			}
			head, tail, nums, _ := splitShellElision(t, out)
			if head != tc.wantHead {
				t.Fatalf("head = %q, want %q", head, tc.wantHead)
			}
			if tail != tc.wantTail {
				t.Fatalf("tail = %q, want %q", tail, tc.wantTail)
			}
			if nums[2] != len(head) || nums[3] != len(tail) || nums[0]+nums[2]+nums[3] != len(tc.in) {
				t.Fatalf("marker numbers %v do not match head %d, tail %d, total %d", nums, len(head), len(tail), len(tc.in))
			}
		})
	}
}

func TestShellStreamCapture_TruncatedFoldsInlineAndSpillsRaw(t *testing.T) {
	cacheDir := t.TempDir()

	var sb strings.Builder
	sb.WriteString("download started\n")
	for i := 1; i <= 100; i++ {
		fmt.Fprintf(&sb, "%3d%%\r", i)
	}
	sb.WriteString("download done\n")
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&sb, "unpack %02d\n", i)
		fmt.Fprintf(&sb, "step %02d: 0%%\rstep %02d: 50%%\rstep %02d: ok\r\n", i, i, i)
	}
	full := sb.String()
	totalLines := strings.Count(full, "\n")

	cap := newShellStreamCapture(shellCaptureConfig{
		ToolName:     "bash",
		StreamName:   "stdout",
		Budget:       400, // head 120, tail 280
		FileCacheDir: cacheDir,
	})
	for i := 0; i < len(full); i += 17 {
		_, _ = cap.Write([]byte(full[i:min(i+17, len(full))]))
	}
	out, truncated := cap.Finalize()
	if !truncated {
		t.Fatal("expected truncated = true")
	}
	head, tail, nums, m := splitShellElision(t, out)
	elidedBytes, elidedLines, headLen, tailLen := nums[0], nums[1], nums[2], nums[3]

	// The head is cut back to the one line break it holds: the progress line after it is dropped,
	// not shown half-way.
	if head != "download started\n" {
		t.Fatalf("head = %q", head)
	}
	if headLen != len(head) {
		t.Fatalf("marker says first %d bytes, head is %d", headLen, len(head))
	}

	// The tail covers tailLen raw bytes from a line start; what is shown is those lines folded.
	if tailLen <= 0 || tailLen > 280 {
		t.Fatalf("tail covers %d raw bytes, want 1..280", tailLen)
	}
	rawTail := full[len(full)-tailLen:]
	if !strings.HasSuffix(full[:len(full)-tailLen], "\n") {
		t.Fatalf("raw tail does not start at the start of a line: %q", rawTail)
	}
	if want := string(foldCarriageReturns([]byte(rawTail))); tail != want {
		t.Fatalf("tail = %q, want the raw tail folded %q", tail, want)
	}
	if !strings.HasSuffix(tail, "unpack 40\nstep 40: ok\r\n") {
		t.Fatalf("tail does not end with the folded last lines: %q", tail)
	}
	if strings.Contains(tail, "50%") || strings.Contains(head, "%") {
		t.Fatalf("overwritten progress text is shown: head %q, tail %q", head, tail)
	}

	// The marker counts raw output.
	if headLen+elidedBytes+tailLen != len(full) {
		t.Fatalf("bytes do not add up: %d + %d + %d != %d", headLen, elidedBytes, tailLen, len(full))
	}
	if got := strings.Count(head, "\n") + elidedLines + strings.Count(rawTail, "\n"); got != totalLines {
		t.Fatalf("lines do not add up: %d, want %d", got, totalLines)
	}
	if m[5] != fmt.Sprint(totalLines) || m[6] != fmt.Sprint(len(full)) {
		t.Fatalf("marker totals = %s lines, %s bytes; want %d lines, %d bytes", m[5], m[6], totalLines, len(full))
	}

	// The archive is the raw output, carriage returns and all.
	if !strings.HasPrefix(m[7], "file_cache_dir/"+shellOverflowSubdir+"/") {
		t.Fatalf("spill alias = %q", m[7])
	}
	disk, err := os.ReadFile(filepath.Join(cacheDir, strings.TrimPrefix(m[7], "file_cache_dir/")))
	if err != nil {
		t.Fatal(err)
	}
	if string(disk) != full {
		t.Fatalf("spill file is not the raw output: %d bytes, want %d", len(disk), len(full))
	}
}
