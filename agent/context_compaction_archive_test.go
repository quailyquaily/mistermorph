package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/topiccontext"
	"github.com/quailyquaily/mistermorph/llm"
)

func TestWriteCompactionArchiveWorkspaceAndCacheFallbackAndNoRoots(t *testing.T) {
	now := time.Date(2026, 12, 27, 1, 2, 3, 0, time.UTC)
	entries := []compactionArchiveEntry{
		{Index: 1, Message: llm.Message{Role: "user", Content: "check commit 9c02ea241"}},
		{
			Index: 2,
			Message: llm.Message{
				Role: "assistant",
				ToolCalls: []llm.ToolCall{{
					ID:        "call_42",
					Name:      "bash",
					Arguments: map[string]any{"cmd": "git show 9c02ea241"},
				}},
			},
		},
		{
			Index: 3,
			Message: llm.Message{
				Role:       "tool",
				ToolCallID: "call_42",
				Content:    "commit 9c02ea241\nAuthor: Lyric\n```go\nfmt.Println(`hi`)\n```",
			},
		},
	}

	t.Run("no roots skips gracefully without error or log", func(t *testing.T) {
		var logs bytes.Buffer
		aliasPath, err := writeCompactionArchive(entries, compactionArchiveWriteOptions{
			Roots: pathroots.PathRoots{},
			Slug:  "topic-1",
			Now:   now,
			Log:   slog.New(slog.NewTextHandler(&logs, nil)),
		})
		if err != nil || aliasPath != "" {
			t.Fatalf("got (%q, %v), want empty skip", aliasPath, err)
		}
		if logs.Len() != 0 {
			t.Fatalf("unexpected log on empty roots: %s", logs.String())
		}
	})

	t.Run("workspace_dir takes precedence and increments monotonic 4-digit seq", func(t *testing.T) {
		wsDir := t.TempDir()
		cacheDir := t.TempDir()
		roots := pathroots.New(wsDir, cacheDir, "")

		firstAlias, err := writeCompactionArchive(entries, compactionArchiveWriteOptions{
			Roots: roots,
			Slug:  "console:topic-alpha",
			Now:   now,
		})
		if err != nil {
			t.Fatalf("first archive: %v", err)
		}
		wantFirst := "workspace_dir/.mistermorph/compaction-archives/console-topic-alpha/0001-20261227T010203Z.md"
		if firstAlias != wantFirst {
			t.Fatalf("first alias = %q, want %q", firstAlias, wantFirst)
		}

		secondAlias, err := writeCompactionArchive(entries, compactionArchiveWriteOptions{
			Roots:            roots,
			Slug:             "console:topic-alpha",
			PreviousArchives: []string{firstAlias},
			Now:              now.Add(time.Minute),
		})
		if err != nil {
			t.Fatalf("second archive: %v", err)
		}
		wantSecond := "workspace_dir/.mistermorph/compaction-archives/console-topic-alpha/0002-20261227T010303Z.md"
		if secondAlias != wantSecond {
			t.Fatalf("second alias = %q, want %q", secondAlias, wantSecond)
		}

		diskPath := filepath.Join(wsDir, filepath.FromSlash(strings.TrimPrefix(secondAlias, "workspace_dir/")))
		fileInfo, err := os.Stat(diskPath)
		if err != nil {
			t.Fatalf("stat archive file: %v", err)
		}
		if fileInfo.Mode().Perm() != 0o600 {
			t.Fatalf("file perm = %o, want 0600", fileInfo.Mode().Perm())
		}
		dirInfo, err := os.Stat(filepath.Dir(diskPath))
		if err != nil {
			t.Fatalf("stat slug dir: %v", err)
		}
		if dirInfo.Mode().Perm() != 0o700 {
			t.Fatalf("dir perm = %o, want 0700", dirInfo.Mode().Perm())
		}

		raw, err := os.ReadFile(diskPath)
		if err != nil {
			t.Fatalf("read archive: %v", err)
		}
		text := string(raw)
		for _, want := range []string{
			"- seq: 0002",
			"- timestamp: 2026-12-27T01:03:03Z",
			"- message_count: 3",
			firstAlias,
			"read_file",
			"start_line",
			"grep",
			"name=bash tool_call_id=call_42",
			"Tool Result (tool_call_id: call_42)",
			"````text\ncommit 9c02ea241",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("archive markdown missing %q:\n%s", want, text)
			}
		}
	})

	t.Run("file_cache_dir fallback when workspace_dir is empty", func(t *testing.T) {
		cacheDir := t.TempDir()
		aliasPath, err := writeCompactionArchive(entries, compactionArchiveWriteOptions{
			Roots: pathroots.New("", cacheDir, ""),
			Slug:  "tg:99",
			Now:   now,
		})
		if err != nil {
			t.Fatalf("cache archive: %v", err)
		}
		want := "file_cache_dir/compaction-archives/tg-99/0001-20261227T010203Z.md"
		if aliasPath != want {
			t.Fatalf("alias = %q, want %q", aliasPath, want)
		}
		diskPath := filepath.Join(cacheDir, filepath.FromSlash(strings.TrimPrefix(aliasPath, "file_cache_dir/")))
		if _, err := os.Stat(diskPath); err != nil {
			t.Fatalf("archive missing on disk: %v", err)
		}
	})
}

func TestCompactionArchiveDynamicFencesAndBinaryStripping(t *testing.T) {
	wsDir := t.TempDir()
	now := time.Date(2026, 12, 27, 2, 0, 0, 0, time.UTC)

	blobLen := 4500
	base64Blob := strings.Repeat("QUJD", blobLen/4) // 4500 base64 chars (>4000)
	dataURI := "data:image/png;base64," + base64Blob
	proseUnderDataKey := strings.Repeat("normal prose with spaces and words. ", 150) // >5000 chars, not base64

	toolJSON, err := json.Marshal(map[string]any{
		"image":     base64Blob,
		"file_data": base64Blob,
		"data":      proseUnderDataKey,
		"note":      "inline uri " + dataURI + " end",
	})
	if err != nil {
		t.Fatal(err)
	}

	fiveTicks := "`````"
	entries := []compactionArchiveEntry{
		{
			Index: 1,
			Message: llm.Message{
				Role: "assistant",
				ToolCalls: []llm.ToolCall{{
					ID:   "call_bin",
					Name: "upload",
					Arguments: map[string]any{
						"bytes": base64Blob,
						"path":  "workspace_dir/out.bin",
					},
				}},
			},
		},
		{
			Index: 2,
			Message: llm.Message{
				Role:       "tool",
				ToolCallID: "call_bin",
				Content:    string(toolJSON),
			},
		},
		{
			Index: 3,
			Message: llm.Message{
				Role:    "assistant",
				Content: "Nested fence:\n" + fiveTicks + "markdown\nhello\n" + fiveTicks,
			},
		},
	}

	aliasPath, err := writeCompactionArchive(entries, compactionArchiveWriteOptions{
		Roots: pathroots.New(wsDir, "", ""),
		Slug:  "strip-test",
		Now:   now,
	})
	if err != nil {
		t.Fatalf("write archive: %v", err)
	}
	diskPath := filepath.Join(wsDir, filepath.FromSlash(strings.TrimPrefix(aliasPath, "workspace_dir/")))
	raw, err := os.ReadFile(diskPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)

	if strings.Contains(text, base64Blob) {
		t.Fatal("archive still contains raw base64 blob")
	}
	wantBlobMarker := fmt.Sprintf("[binary data omitted from archive: %d chars]", len(base64Blob))
	wantURIMarker := fmt.Sprintf("[binary data omitted from archive: %d chars]", len(dataURI))
	if !strings.Contains(text, wantBlobMarker) {
		t.Fatalf("missing base64 omission marker %q", wantBlobMarker)
	}
	if !strings.Contains(text, wantURIMarker) {
		t.Fatalf("missing data URI omission marker %q", wantURIMarker)
	}
	if !strings.Contains(text, "normal prose with spaces and words.") {
		t.Fatal("non-binary prose under 'data' key was unexpectedly stripped")
	}
	// 5-backtick content must be wrapped in a 6-backtick fence.
	if !strings.Contains(text, "``````text\nNested fence:") {
		t.Fatalf("expected 6-backtick collision-safe fence in:\n%s", text)
	}
}

func TestCompactionArchiveFieldAndFileCapsAndTotalPruning(t *testing.T) {
	t.Run("2MiB field cap and 32MiB file cap", func(t *testing.T) {
		oversizedField := strings.Repeat("A", compactionArchiveFieldMaxBytes+500_000) + "尾"
		capped := capCompactionArchiveField(oversizedField, compactionArchiveFieldMaxBytes)
		if len(capped) > compactionArchiveFieldMaxBytes {
			t.Fatalf("capped field = %d bytes, exceeds %d", len(capped), compactionArchiveFieldMaxBytes)
		}
		if !strings.Contains(capped, "truncated in archive at 2 MiB cap") {
			t.Fatal("missing 2 MiB truncation footer")
		}

		// 20 messages * ~1.9 MiB each > 32 MiB file cap.
		chunk := strings.Repeat("x line content 1234567890\n", 75_000) // ~1.95 MiB
		entries := make([]compactionArchiveEntry, 20)
		for i := range entries {
			entries[i] = compactionArchiveEntry{
				Index:   i + 1,
				Message: llm.Message{Role: "user", Content: chunk},
			}
		}
		rendered := renderCompactionArchiveMarkdown(1, time.Now().UTC(), entries, nil)
		if len(rendered) > compactionArchiveFileMaxBytes {
			t.Fatalf("rendered archive = %d bytes, exceeds 32 MiB (%d)", len(rendered), compactionArchiveFileMaxBytes)
		}
		if !strings.Contains(string(rendered), "archive truncated at 32 MiB file cap") {
			t.Fatal("missing 32 MiB file cap footer")
		}
	})

	t.Run("prunes oldest archives by ModTime when exceeding total cap", func(t *testing.T) {
		root := t.TempDir()
		slugA := filepath.Join(root, "topic-a")
		slugB := filepath.Join(root, "topic-b")
		if err := os.MkdirAll(slugA, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(slugB, 0o700); err != nil {
			t.Fatal(err)
		}
		baseTime := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
		f1 := filepath.Join(slugA, "0001-old.md")
		f2 := filepath.Join(slugB, "0001-mid.md")
		f3 := filepath.Join(slugA, "0002-new.md")
		payload := bytes.Repeat([]byte("m"), 4000)
		for i, p := range []string{f1, f2, f3} {
			if err := os.WriteFile(p, payload, 0o600); err != nil {
				t.Fatal(err)
			}
			mt := baseTime.Add(time.Duration(i) * time.Hour)
			if err := os.Chtimes(p, mt, mt); err != nil {
				t.Fatal(err)
			}
		}
		// Total is 12000 bytes; prune to 8500 bytes keeping f3.
		if err := pruneCompactionArchives(root, f3, 8500); err != nil {
			t.Fatalf("prune: %v", err)
		}
		if _, err := os.Stat(f1); !os.IsNotExist(err) {
			t.Fatalf("oldest archive f1 should have been pruned, stat err = %v", err)
		}
		if _, err := os.Stat(f2); err != nil {
			t.Fatalf("middle archive f2 should remain: %v", err)
		}
		if _, err := os.Stat(f3); err != nil {
			t.Fatalf("newest archive f3 should remain: %v", err)
		}
	})
}

func TestArchiveRefsCappedTo10InCheckpointAndFailureNeverFailsCompaction(t *testing.T) {
	var prev []string
	for i := 1; i <= 11; i++ {
		prev = append(prev, fmt.Sprintf("workspace_dir/.mistermorph/compaction-archives/t1/%04d-20261227T000000Z.md", i))
	}
	newArchive := "workspace_dir/.mistermorph/compaction-archives/t1/0012-20261227T010000Z.md"
	merged := mergeCheckpointArchiveReferences([]string{"workspace_dir/README.md", prev[0]}, prev, newArchive)
	if merged[0] != "workspace_dir/README.md" {
		t.Fatalf("non-archive file ref lost: %v", merged)
	}
	archives := extractArchivePathsFromFiles(merged)
	if len(archives) != 10 {
		t.Fatalf("archives count = %d, want 10: %v", len(archives), archives)
	}
	if archives[0] != prev[2] || archives[9] != newArchive {
		t.Fatalf("archives = %v, want 0003..0012", archives)
	}

	content := checkpointContent{
		Summary:    "archived work",
		UserIntent: []string{"test archive envelope"},
		References: checkpointReferences{
			Files:       merged,
			Directories: []string{},
			URLs:        []string{},
		},
		Progress: checkpointProgress{
			Completed:  []string{},
			InProgress: []string{},
			Pending:    []string{},
		},
		IntermediateResults: []string{},
	}
	msg, err := buildCheckpointMessage(content)
	if err != nil {
		t.Fatalf("buildCheckpointMessage: %v", err)
	}
	var env checkpointMessageEnvelope
	if err := json.Unmarshal([]byte(msg.Content), &env); err != nil {
		t.Fatalf("unmarshal envelope: %v", err)
	}
	if !strings.Contains(env.CompactionArchives, "read_file") || !strings.Contains(env.CompactionArchives, "grep") || !strings.Contains(env.CompactionArchives, newArchive) {
		t.Fatalf("compaction_archives note = %q", env.CompactionArchives)
	}

	// Simulate archive disk failure (regular file blocking .mistermorph/compaction-archives directory creation).
	badWorkspace := t.TempDir()
	blocker := filepath.Join(badWorkspace, ".mistermorph")
	if err := os.WriteFile(blocker, []byte("not-a-dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	compactionCalls := 0
	client := &contextCompactionTestClient{handler: func(index int, req llm.Request) (llm.Result, error) {
		if strings.HasSuffix(req.Scene, "context_compact") {
			compactionCalls++
			return contextCompactionResult(), nil
		}
		return finalResponse("done"), nil
	}}
	ctx := pathroots.WithWorkspaceDir(context.Background(), badWorkspace)
	ctx = topiccontext.WithScope(ctx, topiccontext.Scope{Runtime: "console", ConversationKey: "console:bad-ws", TopicID: "bad-ws"})
	history := []llm.Message{
		{Role: "user", Content: strings.Repeat("old question ", 120)},
		{Role: "assistant", Content: strings.Repeat("old answer ", 120)},
	}
	store := newRunLocalCheckpointStore()
	final, _, err := newContextCompactionEngine(client, contextCompactionTestConfig()).Run(ctx, "continue", RunOptions{
		Model:                  "test-model",
		Scene:                  "chat.loop",
		History:                history,
		ContextWindowTokens:    500,
		ContextCheckpointStore: store,
	})
	if err != nil || final == nil || final.Output != "done" {
		t.Fatalf("compaction should succeed despite archive failure: final=%#v err=%v", final, err)
	}
	if compactionCalls != 1 {
		t.Fatalf("compactionCalls = %d, want 1", compactionCalls)
	}
	persisted, found, loadErr := store.Load(context.Background())
	if loadErr != nil || !found || persisted.Revision != 1 || persisted.CompactionCount != 1 {
		t.Fatalf("expected checkpoint to persist despite archive failure: found=%v ckpt=%+v err=%v", found, persisted, loadErr)
	}
}

func TestCompactionArchivePreservesLargeIndentedJSONVerbatimAndStripsBinaryInPlace(t *testing.T) {
	wsDir := t.TempDir()
	now := time.Date(2026, 12, 27, 3, 0, 0, 0, time.UTC)

	// >4500-byte indented JSON with custom 4-space/tab whitespace, non-sorted key order,
	// duplicate keys, custom Unicode/slash escapes, exact float formatting, and no binary blobs.
	padding := strings.Repeat("config_entry_value_0123456789 ", 150) // ~4500 bytes
	losslessJSON := "{\n" +
		"    \"zeta_first\":   1.0000,\n" +
		"\t\"alpha_second\" : \"\\u003ckept\\u003e \\/escaped\\/path\",\n" +
		"    \"dup_key\": \"first_occurrence\",\n" +
		"    \"dup_key\": \"second_occurrence\",\n" +
		"    \"data\": \"" + padding + "\"\n" +
		"}"

	// Same structure PLUS a >4000-char base64 field under "image" that must be stripped in-place
	// without reformatting any other byte of the JSON!
	base64Blob := strings.Repeat("QUJD", 1125) // 4500 chars
	withBinaryOriginal := "{\n" +
		"    \"zeta_first\":   1.0000,\n" +
		"\t\"alpha_second\" : \"\\u003ckept\\u003e \\/escaped\\/path\",\n" +
		"    \"dup_key\": \"first_occurrence\",\n" +
		"    \"image\" :   \"" + base64Blob + "\",\n" +
		"    \"dup_key\": \"second_occurrence\",\n" +
		"    \"data\": \"" + padding + "\"\n" +
		"}"
	wantWithBinaryStripped := strings.Replace(
		withBinaryOriginal,
		base64Blob,
		fmt.Sprintf("[binary data omitted from archive: %d chars]", len(base64Blob)),
		1,
	)

	// Also test multi-byte 'İ' (U+0130, byte-length-changing under strings.ToLower) around an inline data URI.
	turkishPrefix := strings.Repeat("İstanbul-İçerik-", 40)
	inlineURI := "DATA:image/png;BASE64," + base64Blob
	turkishText := turkishPrefix + " start " + inlineURI + " end " + turkishPrefix
	wantTurkishStripped := turkishPrefix + " start " +
		fmt.Sprintf("[binary data omitted from archive: %d chars]", len(inlineURI)) +
		" end " + turkishPrefix

	entries := []compactionArchiveEntry{
		{Index: 1, Message: llm.Message{Role: "tool", ToolCallID: "call_json_pure", Content: losslessJSON}},
		{Index: 2, Message: llm.Message{Role: "tool", ToolCallID: "call_json_bin", Content: withBinaryOriginal}},
		{Index: 3, Message: llm.Message{Role: "user", Content: turkishText}},
	}

	aliasPath, err := writeCompactionArchive(entries, compactionArchiveWriteOptions{
		Roots: pathroots.New(wsDir, "", ""),
		Slug:  "lossless-json",
		Now:   now,
	})
	if err != nil {
		t.Fatalf("writeCompactionArchive: %v", err)
	}
	diskPath := filepath.Join(wsDir, filepath.FromSlash(strings.TrimPrefix(aliasPath, "workspace_dir/")))
	raw, err := os.ReadFile(diskPath)
	if err != nil {
		t.Fatal(err)
	}
	archiveText := string(raw)

	if !strings.Contains(archiveText, "```text\n"+losslessJSON+"\n```") {
		t.Fatalf("pure large indented JSON did not round-trip byte-identical in archive:\nwant block:\n%s\ngot archive:\n%s", losslessJSON, archiveText)
	}
	if !strings.Contains(archiveText, "```text\n"+wantWithBinaryStripped+"\n```") {
		t.Fatalf("JSON with stripped binary field did not preserve exact formatting/duplicate keys/escapes:\nwant block:\n%s\ngot archive:\n%s", wantWithBinaryStripped, archiveText)
	}
	if !strings.Contains(archiveText, "```text\n"+wantTurkishStripped+"\n```") {
		t.Fatalf("inline data URI stripping with U+0130 'İ' corrupted offsets:\nwant:\n%s", wantTurkishStripped)
	}
}

func TestCompactionArchiveRejectsSymlinkEscapeAndPreservesPreexistingDotDirPerms(t *testing.T) {
	now := time.Date(2026, 12, 27, 4, 0, 0, 0, time.UTC)
	entries := []compactionArchiveEntry{
		{Index: 1, Message: llm.Message{Role: "user", Content: "test symlink guard"}},
	}

	t.Run("rejects symlinked archive directory escaping workspace_dir", func(t *testing.T) {
		wsDir := t.TempDir()
		outsideDir := t.TempDir()
		if err := os.Chmod(outsideDir, 0o755); err != nil {
			t.Fatal(err)
		}
		dotDir := filepath.Join(wsDir, ".mistermorph")
		if err := os.MkdirAll(dotDir, 0o755); err != nil {
			t.Fatal(err)
		}
		symlinkArchives := filepath.Join(dotDir, "compaction-archives")
		if err := os.Symlink(outsideDir, symlinkArchives); err != nil {
			t.Skipf("symlink unsupported: %v", err)
		}

		alias, err := writeCompactionArchive(entries, compactionArchiveWriteOptions{
			Roots: pathroots.New(wsDir, "", ""),
			Slug:  "escape-attempt",
			Now:   now,
		})
		if err == nil || alias != "" {
			t.Fatalf("expected symlinked compaction-archives to be rejected, got alias=%q err=%v", alias, err)
		}
		// Outside directory must remain untouched (no files written, 0755 perms intact).
		outsideEntries, err := os.ReadDir(outsideDir)
		if err != nil {
			t.Fatal(err)
		}
		if len(outsideEntries) != 0 {
			t.Fatalf("archive escaped through symlink into outsideDir: %v", outsideEntries)
		}
		info, err := os.Stat(outsideDir)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o755 {
			t.Fatalf("outsideDir perm mutated through symlink: got %o, want 0755", info.Mode().Perm())
		}
	})

	t.Run("preserves permissions of pre-existing workspace_dir/.mistermorph", func(t *testing.T) {
		wsDir := t.TempDir()
		dotDir := filepath.Join(wsDir, ".mistermorph")
		if err := os.Mkdir(dotDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dotDir, 0o755); err != nil {
			t.Fatal(err)
		}
		alias, err := writeCompactionArchive(entries, compactionArchiveWriteOptions{
			Roots: pathroots.New(wsDir, "", ""),
			Slug:  "keep-dotdir-perm",
			Now:   now,
		})
		if err != nil || alias == "" {
			t.Fatalf("writeCompactionArchive failed: alias=%q err=%v", alias, err)
		}
		dotInfo, err := os.Stat(dotDir)
		if err != nil {
			t.Fatal(err)
		}
		if dotInfo.Mode().Perm() != 0o755 {
			t.Fatalf("pre-existing .mistermorph perm mutated: got %o, want 0755", dotInfo.Mode().Perm())
		}
		archRootInfo, err := os.Stat(filepath.Join(dotDir, "compaction-archives"))
		if err != nil {
			t.Fatal(err)
		}
		if archRootInfo.Mode().Perm() != 0o700 {
			t.Fatalf("compaction-archives perm = %o, want 0700", archRootInfo.Mode().Perm())
		}
	})
}

func TestCompactionArchivePreservesEscapesAroundEmbeddedDataURIAndNestedJSONInPlace(t *testing.T) {
	wsDir := t.TempDir()
	now := time.Date(2026, 12, 27, 5, 0, 0, 0, time.UTC)

	base64Blob := strings.Repeat("QUJD", 1125) // 4500 chars (>4000)
	rawURI := "data:image/png;base64," + base64Blob
	escapedSlashURI := `data:image\/png;base64,` + base64Blob
	wantURIMarker := fmt.Sprintf("[binary data omitted from archive: %d chars]", len(rawURI))
	wantBlobMarker := fmt.Sprintf("[binary data omitted from archive: %d chars]", len(base64Blob))

	// 1. JSON string containing \u003c / \u003e, \/, BMP Unicode escape \u4e2d, surrogate pair \uD83D\uDE00,
	// AND embedded >4000-char data URIs (both plain / and escaped \/). Every non-URI escape must survive verbatim!
	embeddedJSON := "{\n" +
		`  "html_note": "\u003cdiv class=\"card\"\u003e\/static\/icon.svg \u4e2d \uD83D\uDE00 ` + rawURI + ` middle \u003cbr\/\u003e ` + escapedSlashURI + ` \u003c\/div\u003e",` + "\n" +
		`  "untouched": "\u003ckeep\u003e"` + "\n" +
		"}"
	wantEmbeddedJSON := "{\n" +
		`  "html_note": "\u003cdiv class=\"card\"\u003e\/static\/icon.svg \u4e2d \uD83D\uDE00 ` + wantURIMarker + ` middle \u003cbr\/\u003e ` + wantURIMarker + ` \u003c\/div\u003e",` + "\n" +
		`  "untouched": "\u003ckeep\u003e"` + "\n" +
		"}"

	// 2. Stringified inner JSON inside an outer JSON string: inner \\u003ctag\\u003e and \\/path must stay verbatim
	// while inner "image" base64 value is stripped in-place!
	doubleEncodedJSON := `{"payload": "{\"tag\":\"\\u003cspan\\u003e\\/a\\/b\",\"image\":\"` + base64Blob + `\",\"tail\":\"\\u003c\\/span\\u003e\"}"}`
	wantDoubleEncodedJSON := `{"payload": "{\"tag\":\"\\u003cspan\\u003e\\/a\\/b\",\"image\":\"` + wantBlobMarker + `\",\"tail\":\"\\u003c\\/span\\u003e\"}"}`

	entries := []compactionArchiveEntry{
		{Index: 1, Message: llm.Message{Role: "tool", ToolCallID: "call_emb", Content: embeddedJSON}},
		{Index: 2, Message: llm.Message{Role: "tool", ToolCallID: "call_nested", Content: doubleEncodedJSON}},
	}

	aliasPath, err := writeCompactionArchive(entries, compactionArchiveWriteOptions{
		Roots: pathroots.New(wsDir, "", ""),
		Slug:  "embedded-uri-lossless",
		Now:   now,
	})
	if err != nil {
		t.Fatalf("writeCompactionArchive: %v", err)
	}
	diskPath := filepath.Join(wsDir, filepath.FromSlash(strings.TrimPrefix(aliasPath, "workspace_dir/")))
	raw, err := os.ReadFile(diskPath)
	if err != nil {
		t.Fatal(err)
	}
	archiveText := string(raw)

	if !strings.Contains(archiveText, "```text\n"+wantEmbeddedJSON+"\n```") {
		t.Fatalf("embedded data URI inside JSON string mutated surrounding escapes:\nwant:\n%s\ngot archive:\n%s", wantEmbeddedJSON, archiveText)
	}
	if !strings.Contains(archiveText, "```text\n"+wantDoubleEncodedJSON+"\n```") {
		t.Fatalf("double-encoded JSON binary stripping mutated surrounding escapes:\nwant:\n%s\ngot archive:\n%s", wantDoubleEncodedJSON, archiveText)
	}
}
