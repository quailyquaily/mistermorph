package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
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

func ensureCompactionArchiveDirs(loc compactionArchiveLocation) error {
	if err := os.MkdirAll(loc.SlugDir, compactionArchiveDirPerm); err != nil {
		return fmt.Errorf("create compaction archive directory: %w", err)
	}
	if loc.Alias == "workspace_dir" {
		dotDir := filepath.Join(loc.BaseDir, ".mistermorph")
		_ = os.Chmod(dotDir, compactionArchiveDirPerm)
	}
	if err := os.Chmod(loc.ArchivesRootDir, compactionArchiveDirPerm); err != nil {
		return fmt.Errorf("secure compaction archives root directory: %w", err)
	}
	if err := os.Chmod(loc.SlugDir, compactionArchiveDirPerm); err != nil {
		return fmt.Errorf("secure compaction archive slug directory: %w", err)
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
func predictNextCompactionArchiveAliasPath(roots pathroots.PathRoots, slug string, now time.Time) string {
	loc, ok := resolveCompactionArchiveLocation(roots, slug)
	if !ok {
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
func writeCompactionArchive(entries []compactionArchiveEntry, opts compactionArchiveWriteOptions) (string, error) {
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
	if len(tc.Arguments) > 0 {
		sanitized := stripBinaryInJSONValue(tc.Arguments, "")
		if raw, err := json.MarshalIndent(sanitized, "", "  "); err == nil {
			return string(raw)
		}
	}
	rawArgs := strings.TrimSpace(tc.RawArguments)
	if rawArgs == "" {
		return "{}"
	}
	return stripCompactionArchiveBinaryText(rawArgs)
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
// blobs (>4000 chars) under JSON keys data, image, base64, file_data, or bytes.
func stripCompactionArchiveBinaryText(text string) string {
	if len(text) <= compactionArchiveBinaryMinChars {
		return text
	}
	trimmed := strings.TrimSpace(text)
	if len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') {
		var parsed any
		dec := json.NewDecoder(strings.NewReader(trimmed))
		dec.UseNumber()
		if err := dec.Decode(&parsed); err == nil && ensureArchiveJSONEOF(dec) {
			sanitized := stripBinaryInJSONValue(parsed, "")
			if out, marshalErr := json.Marshal(sanitized); marshalErr == nil {
				return stripInlineBase64DataURIs(string(out))
			}
		}
	}
	return stripInlineBase64DataURIs(text)
}

func ensureArchiveJSONEOF(dec *json.Decoder) bool {
	var extra any
	return dec.Decode(&extra) == io.EOF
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

func stripInlineBase64DataURIs(text string) string {
	if len(text) <= compactionArchiveBinaryMinChars {
		return text
	}
	lower := strings.ToLower(text)
	if !strings.Contains(lower, "data:") || !strings.Contains(lower, ";base64,") {
		return text
	}
	var out strings.Builder
	pos := 0
	for pos < len(text) {
		rel := strings.Index(lower[pos:], "data:")
		if rel < 0 {
			out.WriteString(text[pos:])
			break
		}
		start := pos + rel
		out.WriteString(text[pos:start])

		maxHeaderEnd := min(len(text), start+256)
		semiRel := strings.Index(lower[start:maxHeaderEnd], ";base64,")
		if semiRel < 0 {
			out.WriteString(text[start : start+len("data:")])
			pos = start + len("data:")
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
			out.WriteString(text[start : start+len("data:")])
			pos = start + len("data:")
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
			fmt.Fprintf(&out, "[binary data omitted from archive: %d chars]", uriLen)
		} else {
			out.WriteString(text[start:end])
		}
		pos = end
	}
	return out.String()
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
	keepClean := filepath.Clean(keepPath)
	var files []archiveDiskFile
	var total int64
	err := filepath.WalkDir(archivesRootDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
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
