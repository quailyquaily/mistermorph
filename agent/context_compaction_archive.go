package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/topiccontext"
	"github.com/quailyquaily/mistermorph/llm"
)

const (
	compactionArchiveFieldMaxBytes   = 2 * 1024 * 1024
	compactionArchiveFileMaxBytes    = 32 * 1024 * 1024
	compactionArchiveTotalMaxBytes   = int64(512 * 1024 * 1024)
	compactionArchiveMaxReferences   = 10
	compactionArchiveBinaryMinChars  = 4000
	compactionArchiveCreateMaxTries  = 32
	compactionArchiveDirPerm         = os.FileMode(0o700)
	compactionArchiveFilePerm        = os.FileMode(0o600)
	compactionArchiveMaxSlugRunes    = 64
	compactionArchiveFileTruncFooter = "\n\n...[archive truncated at 32 MiB file cap]\n"
)

type compactionArchiveEntry struct {
	Index   int
	Message llm.Message
}

type compactionArchiveWriteOptions struct {
	Roots            pathroots.PathRoots
	Slug             string
	PreviousArchives []string
	Now              time.Time
	Log              *slog.Logger
}

type compactionArchiveLocation struct {
	BaseDir         string
	Alias           string
	RelRoot         string
	ArchivesRootDir string
	Slug            string
	SlugDir         string
}

func resolveCompactionArchiveSlug(ctx context.Context, sessionID string, runID string) string {
	raw := ""
	if scope, ok := topiccontext.ScopeFromContext(ctx); ok {
		if strings.TrimSpace(scope.TopicID) != "" {
			raw = strings.TrimSpace(scope.TopicID)
		} else if strings.TrimSpace(scope.ConversationKey) != "" {
			raw = strings.TrimSpace(scope.ConversationKey)
		}
	}
	if raw == "" {
		raw = firstNonEmptyArchiveString(sessionID, runID, "default")
	}
	return sanitizeCompactionArchiveSlug(raw)
}

func sanitizeCompactionArchiveSlug(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "default"
	}
	var b strings.Builder
	lastDash := false
	for _, r := range raw {
		safe := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-'
		if safe {
			b.WriteRune(r)
			lastDash = r == '-'
			continue
		}
		if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	slug := strings.Trim(b.String(), ".-")
	if slug == "" || slug == "." || slug == ".." {
		sum := sha256.Sum256([]byte(raw))
		return "run-" + hex.EncodeToString(sum[:6])
	}
	if len(slug) > compactionArchiveMaxSlugRunes {
		sum := sha256.Sum256([]byte(raw))
		suffix := "-" + hex.EncodeToString(sum[:4])
		cut := compactionArchiveMaxSlugRunes - len(suffix)
		slug = strings.Trim(slug[:cut], ".-") + suffix
	}
	return slug
}

func resolveCompactionArchiveLocation(roots pathroots.PathRoots, slug string) (compactionArchiveLocation, bool) {
	roots = pathroots.New(roots.WorkspaceDir, roots.FileCacheDir, roots.FileStateDir)
	baseDir := ""
	alias := ""
	relRoot := ""
	if strings.TrimSpace(roots.WorkspaceDir) != "" {
		baseDir = roots.WorkspaceDir
		alias = "workspace_dir"
		relRoot = filepath.Join(".mistermorph", "compaction-archives")
	} else if strings.TrimSpace(roots.FileCacheDir) != "" {
		baseDir = roots.FileCacheDir
		alias = "file_cache_dir"
		relRoot = "compaction-archives"
	} else {
		return compactionArchiveLocation{}, false
	}
	cleanSlug := sanitizeCompactionArchiveSlug(slug)
	archivesRootDir := filepath.Join(baseDir, relRoot)
	return compactionArchiveLocation{
		BaseDir:         baseDir,
		Alias:           alias,
		RelRoot:         relRoot,
		ArchivesRootDir: archivesRootDir,
		Slug:            cleanSlug,
		SlugDir:         filepath.Join(archivesRootDir, cleanSlug),
	}, true
}

func archiveLocationRelativeComponents(loc compactionArchiveLocation) []string {
	if loc.Alias == "workspace_dir" {
		return []string{".mistermorph", "compaction-archives", loc.Slug}
	}
	return []string{"compaction-archives", loc.Slug}
}

func verifyCompactionArchiveSubpathNoSymlink(baseDir string, parts []string, allowMissing bool) error {
	if strings.TrimSpace(baseDir) == "" {
		return fmt.Errorf("empty compaction archive base directory")
	}
	baseInfo, err := os.Stat(baseDir)
	if err != nil {
		if allowMissing && errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if !baseInfo.IsDir() {
		return fmt.Errorf("compaction archive base %q is not a directory", baseDir)
	}
	cur := baseDir
	for _, part := range parts {
		cur = filepath.Join(cur, part)
		fi, lstatErr := os.Lstat(cur)
		if lstatErr != nil {
			if allowMissing && errors.Is(lstatErr, os.ErrNotExist) {
				return nil
			}
			return lstatErr
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("compaction archive path %q must not be a symlink", cur)
		}
		if !fi.IsDir() {
			return fmt.Errorf("compaction archive path %q is not a directory", cur)
		}
	}
	return nil
}

func ensureCompactionArchiveDirs(loc compactionArchiveLocation) error {
	if err := os.MkdirAll(loc.BaseDir, compactionArchiveDirPerm); err != nil {
		return fmt.Errorf("ensure compaction archive base directory: %w", err)
	}
	realBase, err := filepath.EvalSymlinks(loc.BaseDir)
	if err != nil {
		return fmt.Errorf("resolve compaction archive base directory: %w", err)
	}

	cur := loc.BaseDir
	for _, part := range archiveLocationRelativeComponents(loc) {
		cur = filepath.Join(cur, part)
		created := false
		fi, lstatErr := os.Lstat(cur)
		if errors.Is(lstatErr, os.ErrNotExist) {
			if mkErr := os.Mkdir(cur, compactionArchiveDirPerm); mkErr != nil {
				if !errors.Is(mkErr, os.ErrExist) {
					return fmt.Errorf("create compaction archive directory: %w", mkErr)
				}
			} else {
				created = true
			}
			fi, lstatErr = os.Lstat(cur)
		}
		if lstatErr != nil {
			return fmt.Errorf("inspect compaction archive directory: %w", lstatErr)
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("compaction archive directory %q must not be a symlink", cur)
		}
		if !fi.IsDir() {
			return fmt.Errorf("compaction archive path %q is not a directory", cur)
		}
		// Only enforce 0700 on newly created parent directories or on our dedicated archive dirs;
		// never mutate permissions of a pre-existing parent such as workspace_dir/.mistermorph.
		if created || cur == loc.ArchivesRootDir || cur == loc.SlugDir {
			if chmodErr := os.Chmod(cur, compactionArchiveDirPerm); chmodErr != nil {
				return fmt.Errorf("secure compaction archive directory: %w", chmodErr)
			}
		}
	}

	realSlug, err := filepath.EvalSymlinks(loc.SlugDir)
	if err != nil {
		return fmt.Errorf("resolve compaction archive slug directory: %w", err)
	}
	rel, err := filepath.Rel(realBase, realSlug)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("compaction archive directory %q escapes root %q", loc.SlugDir, loc.BaseDir)
	}
	return nil
}

func nextCompactionArchiveSeq(slugDir string) (int, error) {
	entries, err := os.ReadDir(slugDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 1, nil
		}
		return 0, err
	}
	maxSeq := 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(strings.ToLower(name), ".md") {
			continue
		}
		dash := strings.IndexByte(name, '-')
		if dash <= 0 {
			continue
		}
		seq, parseErr := strconv.Atoi(name[:dash])
		if parseErr == nil && seq > maxSeq {
			maxSeq = seq
		}
	}
	return maxSeq + 1, nil
}

// predictNextCompactionArchiveAliasPath computes the alias path the next archive write would use
// when a storage root is configured, or "" when neither workspace_dir nor file_cache_dir exists.
func predictNextCompactionArchiveAliasPath(roots pathroots.PathRoots, slug string, now time.Time) (alias string) {
	defer func() {
		if recover() != nil {
			alias = ""
		}
	}()
	loc, ok := resolveCompactionArchiveLocation(roots, slug)
	if !ok {
		return ""
	}
	if err := verifyCompactionArchiveSubpathNoSymlink(loc.BaseDir, archiveLocationRelativeComponents(loc), true); err != nil {
		return ""
	}
	seq, err := nextCompactionArchiveSeq(loc.SlugDir)
	if err != nil || seq < 1 {
		seq = 1
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	filename := fmt.Sprintf("%04d-%s.md", seq, now.Format("20060102T150405Z"))
	return filepath.ToSlash(filepath.Join(loc.Alias, loc.RelRoot, loc.Slug, filename))
}

// writeCompactionArchive writes a lossless Markdown archive for entries before folding or tool
// output clearing. When neither workspace_dir nor file_cache_dir is configured, it skips disk
// writes gracefully and returns ("", nil). When a filesystem error occurs, it logs a warning (if
// opts.Log != nil) and returns ("", err) so callers can continue compaction without failing.
func writeCompactionArchive(entries []compactionArchiveEntry, opts compactionArchiveWriteOptions) (retAlias string, retErr error) {
	defer func() {
		if r := recover(); r != nil {
			retAlias = ""
			retErr = fmt.Errorf("compaction archive internal error: %v", r)
			if opts.Log != nil {
				opts.Log.Warn("compaction_archive_recovered_panic", "slug", opts.Slug, "error", retErr.Error())
			}
		}
	}()
	if len(entries) == 0 {
		return "", nil
	}
	loc, ok := resolveCompactionArchiveLocation(opts.Roots, opts.Slug)
	if !ok {
		return "", nil
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	if err := ensureCompactionArchiveDirs(loc); err != nil {
		if opts.Log != nil {
			opts.Log.Warn("compaction_archive_dir_failed", "slug", loc.Slug, "error", err.Error())
		}
		return "", err
	}
	seq, err := nextCompactionArchiveSeq(loc.SlugDir)
	if err != nil {
		if opts.Log != nil {
			opts.Log.Warn("compaction_archive_seq_failed", "slug", loc.Slug, "error", err.Error())
		}
		return "", err
	}

	stamp := now.Format("20060102T150405Z")
	prev := latestArchivePaths(opts.PreviousArchives, compactionArchiveMaxReferences)

	var file *os.File
	var fullPath string
	var aliasPath string
	var rawContent []byte
	for attempt := 0; attempt < compactionArchiveCreateMaxTries; attempt++ {
		filename := fmt.Sprintf("%04d-%s.md", seq, stamp)
		fullPath = filepath.Join(loc.SlugDir, filename)
		aliasPath = filepath.ToSlash(filepath.Join(loc.Alias, loc.RelRoot, loc.Slug, filename))
		f, openErr := os.OpenFile(fullPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, compactionArchiveFilePerm)
		if openErr != nil {
			if errors.Is(openErr, os.ErrExist) {
				seq++
				continue
			}
			if opts.Log != nil {
				opts.Log.Warn("compaction_archive_open_failed", "slug", loc.Slug, "error", openErr.Error())
			}
			return "", openErr
		}
		file = f
		rawContent = renderCompactionArchiveMarkdown(seq, now, entries, prev)
		break
	}
	if file == nil {
		err := fmt.Errorf("exhausted sequence retries creating compaction archive")
		if opts.Log != nil {
			opts.Log.Warn("compaction_archive_open_failed", "slug", loc.Slug, "error", err.Error())
		}
		return "", err
	}

	writeOK := false
	defer func() {
		_ = file.Close()
		if !writeOK {
			_ = os.Remove(fullPath)
		}
	}()
	if err := file.Chmod(compactionArchiveFilePerm); err != nil {
		if opts.Log != nil {
			opts.Log.Warn("compaction_archive_chmod_failed", "slug", loc.Slug, "error", err.Error())
		}
		return "", err
	}
	if _, err := file.Write(rawContent); err != nil {
		if opts.Log != nil {
			opts.Log.Warn("compaction_archive_write_failed", "slug", loc.Slug, "error", err.Error())
		}
		return "", err
	}
	if err := file.Sync(); err != nil {
		if opts.Log != nil {
			opts.Log.Warn("compaction_archive_sync_failed", "slug", loc.Slug, "error", err.Error())
		}
		return "", err
	}
	if err := file.Close(); err != nil {
		if opts.Log != nil {
			opts.Log.Warn("compaction_archive_close_failed", "slug", loc.Slug, "error", err.Error())
		}
		return "", err
	}
	writeOK = true

	if pruneErr := pruneCompactionArchives(loc.ArchivesRootDir, fullPath, compactionArchiveTotalMaxBytes); pruneErr != nil && opts.Log != nil {
		opts.Log.Warn("compaction_archive_prune_failed", "slug", loc.Slug, "error", pruneErr.Error())
	}
	return aliasPath, nil
}

func renderCompactionArchiveMarkdown(seq int, now time.Time, entries []compactionArchiveEntry, prevArchives []string) []byte {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "# Context Compaction Archive\n\n")
	fmt.Fprintf(&buf, "- seq: %04d\n", seq)
	fmt.Fprintf(&buf, "- timestamp: %s\n", now.UTC().Format(time.RFC3339))
	fmt.Fprintf(&buf, "- message_count: %d\n", len(entries))
	if len(prevArchives) == 0 {
		buf.WriteString("- previous_archives: none\n")
	} else {
		buf.WriteString("- previous_archives:\n")
		for _, p := range prevArchives {
			fmt.Fprintf(&buf, "  - %s\n", p)
		}
	}
	buf.WriteString("\n> Usage: Do not load the entire archive at once. Search with `grep`/`bash` (for example by `tool_call_id`, git SHA, file path, or error text) and inspect ranges with `read_file` (`start_line`/`end_line`).\n")

	fileCap := compactionArchiveFileMaxBytes
	footerBytes := len(compactionArchiveFileTruncFooter)
	bodyLimit := fileCap - footerBytes

	for ordinal, entry := range entries {
		section := renderCompactionArchiveMessage(ordinal, entry)
		if buf.Len()+len(section) > bodyLimit {
			remaining := bodyLimit - buf.Len()
			if remaining > 0 {
				cut := truncateUTF8ToBytes(section, remaining)
				buf.WriteString(cut)
			}
			buf.WriteString(compactionArchiveFileTruncFooter)
			return buf.Bytes()
		}
		buf.WriteString(section)
	}
	return buf.Bytes()
}

func renderCompactionArchiveMessage(ordinal int, entry compactionArchiveEntry) string {
	msg := entry.Message
	role := normalizedMessageRole(msg.Role)
	if role == "" {
		role = "unknown"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n## Message %d (index: %d, role: %s)\n\n", ordinal+1, entry.Index, role)
	if id := strings.TrimSpace(msg.ToolCallID); id != "" {
		fmt.Fprintf(&b, "- tool_result: true\n- tool_call_id: %s\n\n", id)
	}
	if len(msg.ToolCalls) > 0 {
		b.WriteString("### Tool Calls\n\n")
		for i, tc := range msg.ToolCalls {
			id := strings.TrimSpace(tc.ID)
			name := strings.TrimSpace(tc.Name)
			fmt.Fprintf(&b, "- call %d: name=%s tool_call_id=%s\n\n", i+1, name, id)
			argsText := renderCompactionArchiveToolArgs(tc)
			argsText = capCompactionArchiveField(argsText, compactionArchiveFieldMaxBytes)
			writeDynamicFencedBlock(&b, "json", argsText)
		}
	}
	if reasoning := strings.TrimSpace(msg.ReasoningContent); reasoning != "" {
		b.WriteString("### Reasoning\n\n")
		sanitized := capCompactionArchiveField(stripCompactionArchiveBinaryText(msg.ReasoningContent), compactionArchiveFieldMaxBytes)
		writeDynamicFencedBlock(&b, "text", sanitized)
	}

	contentText := renderCompactionArchiveBody(msg)
	if contentText != "" {
		if strings.TrimSpace(msg.ToolCallID) != "" {
			fmt.Fprintf(&b, "### Tool Result (tool_call_id: %s)\n\n", strings.TrimSpace(msg.ToolCallID))
		} else {
			b.WriteString("### Content\n\n")
		}
		contentText = capCompactionArchiveField(contentText, compactionArchiveFieldMaxBytes)
		writeDynamicFencedBlock(&b, "text", contentText)
	}
	return b.String()
}

func renderCompactionArchiveToolArgs(tc llm.ToolCall) string {
	if rawArgs := strings.TrimSpace(tc.RawArguments); rawArgs != "" {
		return stripCompactionArchiveBinaryText(rawArgs)
	}
	if len(tc.Arguments) > 0 {
		sanitized := stripBinaryInJSONValue(tc.Arguments, "")
		if raw, err := json.MarshalIndent(sanitized, "", "  "); err == nil {
			return string(raw)
		}
	}
	return "{}"
}

func renderCompactionArchiveBody(msg llm.Message) string {
	if len(msg.Parts) == 0 {
		return stripCompactionArchiveBinaryText(msg.Content)
	}
	var sections []string
	hasTextPart := false
	for _, part := range msg.Parts {
		switch strings.ToLower(strings.TrimSpace(part.Type)) {
		case llm.PartTypeImageBase64:
			n := len(part.DataBase64)
			if n > compactionArchiveBinaryMinChars {
				sections = append(sections, fmt.Sprintf("[binary data omitted from archive: %d chars]", n))
			} else if n > 0 {
				sections = append(sections, fmt.Sprintf("[image_base64 mime=%s data=%s]", strings.TrimSpace(part.MIMEType), part.DataBase64))
			}
		case llm.PartTypeImageURL:
			sections = append(sections, stripCompactionArchiveBinaryText(part.URL))
		default:
			if part.Text != "" {
				hasTextPart = true
				sections = append(sections, stripCompactionArchiveBinaryText(part.Text))
			}
		}
	}
	if !hasTextPart && msg.Content != "" {
		sections = append([]string{stripCompactionArchiveBinaryText(msg.Content)}, sections...)
	}
	return strings.Join(sections, "\n")
}

func writeDynamicFencedBlock(b *strings.Builder, info string, content string) {
	fence := markdownFenceForContent(content)
	b.WriteString(fence)
	if info != "" {
		b.WriteString(info)
	}
	b.WriteByte('\n')
	b.WriteString(content)
	if !strings.HasSuffix(content, "\n") {
		b.WriteByte('\n')
	}
	b.WriteString(fence)
	b.WriteString("\n\n")
}

// markdownFenceForContent returns a backtick fence strictly longer than any contiguous backtick
// run inside content (at least 3 backticks).
func markdownFenceForContent(content string) string {
	maxRun := maxBacktickRun(content)
	fenceLen := max(3, maxRun+1)
	return strings.Repeat("`", fenceLen)
}

func maxBacktickRun(content string) int {
	maxRun := 0
	cur := 0
	for i := 0; i < len(content); i++ {
		if content[i] == '`' {
			cur++
			if cur > maxRun {
				maxRun = cur
			}
		} else {
			cur = 0
		}
	}
	return maxRun
}

// stripCompactionArchiveBinaryText strips data:...;base64, blobs (>4000 chars) and base64-alphabet
// blobs (>4000 chars) under JSON keys data, image, base64, file_data, or bytes in-place on text,
// preserving all other bytes verbatim (whitespace, indentation, key order, escapes, duplicate keys).
func stripCompactionArchiveBinaryText(text string) string {
	return stripCompactionArchiveBinaryTextDepth(text, 0)
}

type archiveJSONContainerFrame struct {
	kind       byte
	binaryElem bool
}

type archiveReplacementSpan struct {
	start       int
	end         int
	replacement string
}

func stripCompactionArchiveBinaryTextDepth(text string, depth int) string {
	spans := findCompactionArchiveBinarySpans(text, depth)
	if len(spans) == 0 {
		return text
	}
	var out strings.Builder
	copiedThrough := 0
	for _, sp := range spans {
		if sp.start < copiedThrough || sp.end < sp.start || sp.end > len(text) {
			continue
		}
		out.WriteString(text[copiedThrough:sp.start])
		out.WriteString(sp.replacement)
		copiedThrough = sp.end
	}
	if copiedThrough == 0 {
		return text
	}
	out.WriteString(text[copiedThrough:])
	return out.String()
}

func findCompactionArchiveBinarySpans(text string, depth int) []archiveReplacementSpan {
	if len(text) <= compactionArchiveBinaryMinChars || depth > 4 {
		return nil
	}

	var spans []archiveReplacementSpan
	unscannedStart := 0
	flushInline := func(limit int) {
		if limit > unscannedStart {
			spans = append(spans, findInlineBase64DataURISpans(text[unscannedStart:limit], unscannedStart)...)
		}
	}

	var stack []archiveJSONContainerFrame
	pendingBinaryValue := false
	pos := 0
	for pos < len(text) {
		c := text[pos]
		switch c {
		case ' ', '\t', '\n', '\r':
			pos++
		case '{':
			pendingBinaryValue = false
			stack = append(stack, archiveJSONContainerFrame{kind: '{'})
			pos++
		case '[':
			isBin := pendingBinaryValue
			pendingBinaryValue = false
			stack = append(stack, archiveJSONContainerFrame{kind: '[', binaryElem: isBin})
			pos++
		case '}', ']':
			pendingBinaryValue = false
			if len(stack) > 0 {
				top := stack[len(stack)-1].kind
				if (c == '}' && top == '{') || (c == ']' && top == '[') {
					stack = stack[:len(stack)-1]
				}
			}
			pos++
		case ',':
			pendingBinaryValue = false
			pos++
		case '"':
			sEnd, ok := scanArchiveJSONStringLiteral(text, pos)
			if !ok {
				pendingBinaryValue = false
				pos++
				continue
			}
			afterWS := skipArchiveJSONWhitespace(text, sEnd)
			if afterWS < len(text) && text[afterWS] == ':' {
				flushInline(pos)
				unscannedStart = sEnd
				pendingBinaryValue = isBinaryArchiveJSONKeyLiteral(text[pos:sEnd])
				pos = afterWS + 1
				continue
			}
			underBinaryKey := pendingBinaryValue ||
				(len(stack) > 0 && stack[len(stack)-1].kind == '[' && stack[len(stack)-1].binaryElem)
			pendingBinaryValue = false

			if sEnd-pos <= compactionArchiveBinaryMinChars {
				flushInline(pos)
				unscannedStart = sEnd
				pos = sEnd
				continue
			}

			valStr, decToRaw, decOK := decodeArchiveJSONStringWithMap(text[pos+1 : sEnd-1])
			if !decOK {
				// Not a valid JSON string literal (e.g. plain prose containing quotes and raw backslashes);
				// leave unscannedStart untouched so plain-text inline data URI scanning covers it.
				pos = sEnd
				continue
			}
			flushInline(pos)
			unscannedStart = sEnd
			if len(valStr) > compactionArchiveBinaryMinChars {
				if isDataBase64URIWhole(valStr) || (underBinaryKey && isBase64AlphabetBlob(valStr)) {
					marker := fmt.Sprintf("[binary data omitted from archive: %d chars]", len(valStr))
					spans = append(spans, archiveReplacementSpan{
						start:       pos + 1,
						end:         sEnd - 1,
						replacement: marker,
					})
				} else {
					childSpans := findCompactionArchiveBinarySpans(valStr, depth+1)
					for _, cs := range childSpans {
						rawChildStart, okStart := mapDecodedArchiveOffset(decToRaw, cs.start)
						rawChildEnd, okEnd := mapDecodedArchiveOffset(decToRaw, cs.end)
						if okStart && okEnd && rawChildStart >= 0 && rawChildEnd >= rawChildStart && pos+1+rawChildEnd <= sEnd-1 {
							spans = append(spans, archiveReplacementSpan{
								start:       pos + 1 + rawChildStart,
								end:         pos + 1 + rawChildEnd,
								replacement: cs.replacement,
							})
						}
					}
				}
			}
			pos = sEnd
		default:
			pendingBinaryValue = false
			pos++
		}
	}

	flushInline(len(text))
	return spans
}

func mapDecodedArchiveOffset(decToRaw []int, decOffset int) (int, bool) {
	if decOffset < 0 {
		return 0, false
	}
	if decToRaw == nil {
		return decOffset, true
	}
	if decOffset >= len(decToRaw) {
		return 0, false
	}
	raw := decToRaw[decOffset]
	if raw < 0 {
		return 0, false
	}
	return raw, true
}

func decodeArchiveJSONStringWithMap(interior string) (string, []int, bool) {
	if strings.IndexByte(interior, '\\') < 0 {
		for i := 0; i < len(interior); i++ {
			if interior[i] < 0x20 {
				return "", nil, false
			}
		}
		return interior, nil, true
	}
	var buf strings.Builder
	buf.Grow(len(interior))
	decToRaw := make([]int, 0, len(interior)+1)
	r := 0
	for r < len(interior) {
		c := interior[r]
		if c != '\\' {
			if c < 0x20 {
				return "", nil, false
			}
			decToRaw = append(decToRaw, r)
			buf.WriteByte(c)
			r++
			continue
		}
		if r+1 >= len(interior) {
			return "", nil, false
		}
		esc := interior[r+1]
		switch esc {
		case '"', '\\', '/':
			decToRaw = append(decToRaw, r)
			buf.WriteByte(esc)
			r += 2
		case 'b':
			decToRaw = append(decToRaw, r)
			buf.WriteByte('\b')
			r += 2
		case 'f':
			decToRaw = append(decToRaw, r)
			buf.WriteByte('\f')
			r += 2
		case 'n':
			decToRaw = append(decToRaw, r)
			buf.WriteByte('\n')
			r += 2
		case 'r':
			decToRaw = append(decToRaw, r)
			buf.WriteByte('\r')
			r += 2
		case 't':
			decToRaw = append(decToRaw, r)
			buf.WriteByte('\t')
			r += 2
		case 'u':
			if r+6 > len(interior) {
				return "", nil, false
			}
			u1, ok := parseArchiveHex4(interior[r+2 : r+6])
			if !ok {
				return "", nil, false
			}
			rawStep := 6
			rn := rune(u1)
			if utf16.IsSurrogate(rn) {
				if u1 >= 0xD800 && u1 <= 0xDBFF && r+12 <= len(interior) && interior[r+6] == '\\' && interior[r+7] == 'u' {
					if u2, ok2 := parseArchiveHex4(interior[r+8 : r+12]); ok2 && u2 >= 0xDC00 && u2 <= 0xDFFF {
						rn = utf16.DecodeRune(rune(u1), rune(u2))
						rawStep = 12
					} else {
						rn = utf8.RuneError
					}
				} else {
					rn = utf8.RuneError
				}
			}
			var tmp [utf8.UTFMax]byte
			n := utf8.EncodeRune(tmp[:], rn)
			for k := 0; k < n; k++ {
				if k == 0 {
					decToRaw = append(decToRaw, r)
				} else {
					decToRaw = append(decToRaw, -1)
				}
			}
			buf.Write(tmp[:n])
			r += rawStep
		default:
			return "", nil, false
		}
	}
	decToRaw = append(decToRaw, len(interior))
	return buf.String(), decToRaw, true
}

func parseArchiveHex4(s string) (uint16, bool) {
	if len(s) != 4 {
		return 0, false
	}
	var v uint16
	for i := 0; i < 4; i++ {
		c := s[i]
		var nib uint16
		switch {
		case c >= '0' && c <= '9':
			nib = uint16(c - '0')
		case c >= 'a' && c <= 'f':
			nib = uint16(c-'a') + 10
		case c >= 'A' && c <= 'F':
			nib = uint16(c-'A') + 10
		default:
			return 0, false
		}
		v = (v << 4) | nib
	}
	return v, true
}

func skipArchiveJSONWhitespace(text string, pos int) int {
	for pos < len(text) {
		switch text[pos] {
		case ' ', '\t', '\n', '\r':
			pos++
		default:
			return pos
		}
	}
	return pos
}

func scanArchiveJSONStringLiteral(text string, start int) (int, bool) {
	if start < 0 || start >= len(text) || text[start] != '"' {
		return 0, false
	}
	i := start + 1
	for i < len(text) {
		c := text[i]
		if c == '\\' {
			if i+1 >= len(text) {
				return 0, false
			}
			i += 2
			continue
		}
		if c == '"' {
			return i + 1, true
		}
		if c < 0x20 {
			return 0, false
		}
		i++
	}
	return 0, false
}

func isBinaryArchiveJSONKeyLiteral(quoted string) bool {
	if len(quoted) < 2 || len(quoted) > 64 {
		return false
	}
	key, ok := decodeArchiveJSONStringFast(quoted)
	if !ok {
		return false
	}
	return isBinaryArchiveJSONKey(key)
}

func decodeArchiveJSONStringFast(quoted string) (string, bool) {
	if len(quoted) < 2 || quoted[0] != '"' || quoted[len(quoted)-1] != '"' {
		return "", false
	}
	interior := quoted[1 : len(quoted)-1]
	if strings.IndexByte(interior, '\\') < 0 {
		return interior, true
	}
	var decoded string
	if err := json.Unmarshal([]byte(quoted), &decoded); err != nil {
		return "", false
	}
	return decoded, true
}

func stripBinaryInJSONValue(value any, parentKey string) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for k, v := range typed {
			out[k] = stripBinaryInJSONValue(v, k)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, v := range typed {
			out[i] = stripBinaryInJSONValue(v, parentKey)
		}
		return out
	case string:
		if len(typed) > compactionArchiveBinaryMinChars {
			if isDataBase64URIWhole(typed) || (isBinaryArchiveJSONKey(parentKey) && isBase64AlphabetBlob(typed)) {
				return fmt.Sprintf("[binary data omitted from archive: %d chars]", len(typed))
			}
			// Nested JSON strings (e.g. stringified tool payloads) or inline data URIs.
			inner := strings.TrimSpace(typed)
			if len(inner) > compactionArchiveBinaryMinChars && (inner[0] == '{' || inner[0] == '[') {
				return stripCompactionArchiveBinaryText(typed)
			}
			return stripInlineBase64DataURIs(typed)
		}
		return typed
	default:
		return value
	}
}

func isBinaryArchiveJSONKey(key string) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "data", "image", "base64", "file_data", "bytes":
		return true
	default:
		return false
	}
}

func isDataBase64URIWhole(s string) bool {
	s = strings.TrimSpace(s)
	if len(s) <= compactionArchiveBinaryMinChars {
		return false
	}
	if !strings.HasPrefix(strings.ToLower(s), "data:") {
		return false
	}
	comma := strings.IndexByte(s, ',')
	if comma <= len("data:") || comma > 256 {
		return false
	}
	header := strings.ToLower(s[:comma])
	if !strings.HasSuffix(header, ";base64") {
		return false
	}
	return isBase64AlphabetBlob(s[comma+1:])
}

func isBase64AlphabetBlob(s string) bool {
	if len(s) <= compactionArchiveBinaryMinChars {
		return false
	}
	base64Chars := 0
	spaceChars := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '+' || c == '/' || c == '-' || c == '_' || c == '=':
			base64Chars++
		case c == '\n' || c == '\r' || c == '\t':
			// Allow MIME line wrapping.
		case c == ' ':
			spaceChars++
		default:
			return false
		}
	}
	// Reject natural language sentences containing spaces; allow pure base64.
	return spaceChars == 0 && base64Chars > compactionArchiveBinaryMinChars
}

func asciiLowerCopy(s string) string {
	hasUpper := false
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			hasUpper = true
			break
		}
	}
	if !hasUpper {
		return s
	}
	b := make([]byte, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b[i] = c
	}
	return string(b)
}

func stripInlineBase64DataURIs(text string) string {
	spans := findInlineBase64DataURISpans(text, 0)
	if len(spans) == 0 {
		return text
	}
	var out strings.Builder
	copiedThrough := 0
	for _, sp := range spans {
		if sp.start < copiedThrough || sp.end < sp.start || sp.end > len(text) {
			continue
		}
		out.WriteString(text[copiedThrough:sp.start])
		out.WriteString(sp.replacement)
		copiedThrough = sp.end
	}
	out.WriteString(text[copiedThrough:])
	return out.String()
}

func findInlineBase64DataURISpans(text string, baseOffset int) []archiveReplacementSpan {
	if len(text) <= compactionArchiveBinaryMinChars {
		return nil
	}
	// Use 1:1 byte-preserving ASCII lowercasing instead of strings.ToLower so multi-byte characters
	// whose Unicode lowercase changes UTF-8 byte length (e.g. 'İ' U+0130) never shift byte offsets.
	lower := asciiLowerCopy(text)
	if len(lower) != len(text) || !strings.Contains(lower, "data:") || !strings.Contains(lower, ";base64,") {
		return nil
	}
	var spans []archiveReplacementSpan
	pos := 0
	for pos < len(text) {
		rel := strings.Index(lower[pos:], "data:")
		if rel < 0 {
			break
		}
		start := pos + rel
		maxHeaderEnd := min(len(text), start+256)
		semiRel := strings.Index(lower[start:maxHeaderEnd], ";base64,")
		if semiRel < 0 {
			pos = min(len(text), start+len("data:"))
			continue
		}
		// Ensure header has no whitespace/quotes.
		header := text[start : start+semiRel]
		validHeader := true
		for i := 0; i < len(header); i++ {
			c := header[i]
			if c <= ' ' || c == '"' || c == '\'' || c == '`' || c == '<' || c == '>' {
				validHeader = false
				break
			}
		}
		if !validHeader {
			pos = min(len(text), start+len("data:"))
			continue
		}
		payloadStart := start + semiRel + len(";base64,")
		end := payloadStart
		for end < len(text) {
			c := text[end]
			if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
				c == '+' || c == '/' || c == '-' || c == '_' || c == '=' {
				end++
				continue
			}
			break
		}
		uriLen := end - start
		if uriLen > compactionArchiveBinaryMinChars {
			spans = append(spans, archiveReplacementSpan{
				start:       baseOffset + start,
				end:         baseOffset + end,
				replacement: fmt.Sprintf("[binary data omitted from archive: %d chars]", uriLen),
			})
		}
		pos = end
	}
	return spans
}

func capCompactionArchiveField(text string, maxBytes int) string {
	if maxBytes <= 0 || len(text) <= maxBytes {
		return text
	}
	footer := fmt.Sprintf("\n...[truncated in archive at 2 MiB cap; original %d bytes]", len(text))
	if len(footer) >= maxBytes {
		return truncateUTF8ToBytes(text, maxBytes)
	}
	prefix := truncateUTF8ToBytes(text, maxBytes-len(footer))
	return prefix + footer
}

func truncateUTF8ToBytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

type archiveDiskFile struct {
	Path    string
	Size    int64
	ModTime time.Time
}

func pruneCompactionArchives(archivesRootDir string, keepPath string, maxTotalBytes int64) error {
	if maxTotalBytes <= 0 || strings.TrimSpace(archivesRootDir) == "" {
		return nil
	}
	rootInfo, rootErr := os.Lstat(archivesRootDir)
	if rootErr != nil {
		return rootErr
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() {
		return fmt.Errorf("compaction archives root %q is not a regular directory", archivesRootDir)
	}
	keepClean := filepath.Clean(keepPath)
	var files []archiveDiskFile
	var total int64
	err := filepath.WalkDir(archivesRootDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || !strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
			return nil
		}
		info, statErr := d.Info()
		if statErr != nil || !info.Mode().IsRegular() {
			return nil
		}
		total += info.Size()
		if filepath.Clean(path) == keepClean {
			return nil
		}
		files = append(files, archiveDiskFile{
			Path:    path,
			Size:    info.Size(),
			ModTime: info.ModTime(),
		})
		return nil
	})
	if err != nil {
		return err
	}
	if total <= maxTotalBytes {
		return nil
	}
	sort.Slice(files, func(i, j int) bool {
		if !files[i].ModTime.Equal(files[j].ModTime) {
			return files[i].ModTime.Before(files[j].ModTime)
		}
		return files[i].Path < files[j].Path
	})
	for _, f := range files {
		if total <= maxTotalBytes {
			break
		}
		if removeErr := os.Remove(f.Path); removeErr == nil || errors.Is(removeErr, os.ErrNotExist) {
			total -= f.Size
			parent := filepath.Dir(f.Path)
			if parent != filepath.Clean(archivesRootDir) {
				_ = os.Remove(parent)
			}
		}
	}
	return nil
}

func isCompactionArchiveAliasPath(path string) bool {
	normalized := filepath.ToSlash(strings.TrimSpace(path))
	return strings.HasPrefix(normalized, "workspace_dir/.mistermorph/compaction-archives/") ||
		strings.HasPrefix(normalized, "file_cache_dir/compaction-archives/")
}

func extractArchivePathsFromFiles(files []string) []string {
	var out []string
	seen := make(map[string]struct{})
	for _, f := range files {
		f = strings.TrimSpace(f)
		if !isCompactionArchiveAliasPath(f) {
			continue
		}
		if _, ok := seen[f]; ok {
			continue
		}
		seen[f] = struct{}{}
		out = append(out, f)
	}
	return out
}

func latestArchivePaths(paths []string, limit int) []string {
	var deduped []string
	seen := make(map[string]struct{}, len(paths))
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		deduped = append(deduped, p)
	}
	if limit > 0 && len(deduped) > limit {
		deduped = deduped[len(deduped)-limit:]
	}
	return deduped
}

// mergeCheckpointArchiveReferences preserves non-archive file references while merging previous
// archive paths, archive paths already in contentFiles, and newArchivePath (deduped in order and
// capped to the latest 10 archive alias paths).
func mergeCheckpointArchiveReferences(contentFiles []string, prevArchivePaths []string, newArchivePath string) []string {
	var nonArchives []string
	seenNonArchive := make(map[string]struct{}, len(contentFiles))
	var archives []string
	archives = append(archives, prevArchivePaths...)
	for _, f := range contentFiles {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if isCompactionArchiveAliasPath(f) {
			archives = append(archives, f)
			continue
		}
		if _, ok := seenNonArchive[f]; ok {
			continue
		}
		seenNonArchive[f] = struct{}{}
		nonArchives = append(nonArchives, f)
	}
	if strings.TrimSpace(newArchivePath) != "" {
		archives = append(archives, strings.TrimSpace(newArchivePath))
	}
	latestArchives := latestArchivePaths(archives, compactionArchiveMaxReferences)
	out := make([]string, 0, len(nonArchives)+len(latestArchives))
	out = append(out, nonArchives...)
	out = append(out, latestArchives...)
	return out
}

func buildCompactionArchivesEnvelopeNote(archivePaths []string) string {
	latest := latestArchivePaths(archivePaths, compactionArchiveMaxReferences)
	if len(latest) == 0 {
		return ""
	}
	return fmt.Sprintf(
		"Lossless Markdown transcripts of compacted messages and cleared tool outputs are saved in: %s. For exact lines, identifiers, SHAs, stack traces, or full tool outputs, search with grep/bash (e.g. by tool_call_id) or inspect line ranges with read_file(start_line, end_line) instead of reading whole archives at once.",
		strings.Join(latest, ", "),
	)
}

func firstNonEmptyArchiveString(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
