package builtin

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/toolparams"
)

const maxPagedReadLines = 2000

type ReadFileTool struct {
	MaxBytes  int64
	DenyPaths []string
	Roots     pathroots.PathRoots
}

func (t *ReadFileTool) ParallelSafe() bool { return true }

func NewReadFileTool(maxBytes int64) *ReadFileTool {
	return &ReadFileTool{MaxBytes: maxBytes}
}

func NewReadFileToolWithDenyPaths(maxBytes int64, denyPaths []string, roots pathroots.PathRoots) *ReadFileTool {
	tool := &ReadFileTool{MaxBytes: maxBytes, DenyPaths: denyPaths}
	tool.Roots = pathroots.New(roots.WorkspaceDir, roots.FileCacheDir, roots.FileStateDir)
	return tool
}

func (t *ReadFileTool) Name() string { return "read_file" }

func (t *ReadFileTool) Description() string {
	return "Reads a local file from disk and returns its content (truncated to a maximum size), or a range of lines via one-based offset and limit."
}

func (t *ReadFileTool) ParameterSchema() string {
	s := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"file_path": map[string]any{
				"type":        "string",
				"description": "File path to read. Supports aliases `workspace_dir/<path>`, `file_cache_dir/<path>`, and `file_state_dir/<path>`. Relative paths resolve under workspace_dir when attached, otherwise under file_cache_dir.",
			},
			"offset": map[string]any{
				"type":        "integer",
				"description": "First line to read, counting from 1 (default 1).",
				"minimum":     0,
			},
			"limit": map[string]any{
				"type":        "integer",
				"description": "Number of lines to read, capped at 2000.",
				"minimum":     1,
			},
		},
		"required": []string{"file_path"},
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	return string(b)
}

func (t *ReadFileTool) Execute(ctx context.Context, params map[string]any) (string, error) {
	params, paramErr := toolparams.Normalize(t.Name(), params, nil)
	if paramErr != nil {
		return "", paramErr
	}

	path, _ := params["file_path"].(string)
	path = strings.TrimSpace(path)
	if path == "" {
		return "", fmt.Errorf("missing required param: file_path")
	}

	offset, hasOffset, err := toolparams.OptionalInt(params, "offset")
	if err != nil {
		return "", err
	}
	limit, hasLimit, err := toolparams.OptionalInt(params, "limit")
	if err != nil {
		return "", err
	}
	if offset < 0 || offset > math.MaxInt-maxPagedReadLines {
		return "", fmt.Errorf("invalid offset %d: must be non-negative and leave room for a page", offset)
	}
	if hasLimit && limit < 1 {
		return "", fmt.Errorf("invalid limit %d: must be >= 1", limit)
	}
	if !hasLimit {
		limit = maxPagedReadLines
	}

	path, err = t.resolvePath(ctx, path)
	if err != nil {
		return "", err
	}

	denied := EffectiveDenyPaths(t.DenyPaths)
	if offending, ok := denyPath(path, denied); ok {
		return "", fmt.Errorf("read_file denied for path %q (matched %q)", path, offending)
	}
	// A symlink to a denied file is denied too.
	if real, err := filepath.EvalSymlinks(path); err == nil && real != path {
		if offending, ok := denyPath(real, denied); ok {
			return "", fmt.Errorf("read_file denied for path %q (it resolves to %q, which matched %q)", path, real, offending)
		}
	}

	if hasOffset || hasLimit {
		startLine := max(1, offset) // Accept 0 as an alias for the first line.
		return t.readPaged(path, startLine, startLine-1+min(limit, maxPagedReadLines))
	}
	return t.readUnpaged(path)
}

func (t *ReadFileTool) readUnpaged(path string) (string, error) {
	if t.MaxBytes <= 0 {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		return string(data), nil
	}

	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, t.MaxBytes+1))
	if err != nil {
		return "", err
	}
	if int64(len(data)) <= t.MaxBytes {
		return string(data), nil
	}

	totalBytes := int64(len(data))
	if info, statErr := f.Stat(); statErr == nil && info.Mode().IsRegular() && info.Size() >= totalBytes {
		totalBytes = info.Size()
	} else if rest, copyErr := io.Copy(io.Discard, f); copyErr == nil {
		totalBytes += rest
	}

	trimmed := trimUTF8Tail(data[:t.MaxBytes])
	return string(trimmed) + fmt.Sprintf(
		"\n... [truncated at %d bytes of %d; pass offset and limit to read specific ranges]",
		t.MaxBytes, totalBytes,
	), nil
}

type pagedReadLine struct {
	num  int
	text string
}

func (t *ReadFileTool) readPaged(path string, startLine, effectiveEnd int) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	var maxLineKeep int64
	if t.MaxBytes > 0 {
		maxLineKeep = t.MaxBytes
	}

	reader := bufio.NewReaderSize(f, 32*1024)
	var selected []pagedReadLine
	var collectedBytes int64
	totalLines := 0

	for {
		wantLine := totalLines+1 >= startLine && totalLines+1 <= effectiveEnd
		if wantLine && t.MaxBytes > 0 && collectedBytes >= t.MaxBytes {
			wantLine = false
		}
		text, ok, readErr := readNextFileLine(reader, wantLine, maxLineKeep)
		if readErr != nil {
			return "", readErr
		}
		if !ok {
			break
		}
		totalLines++
		if wantLine {
			selected = append(selected, pagedReadLine{num: totalLines, text: text})
			collectedBytes += int64(len(text)) + 8
		}
	}

	if len(selected) == 0 {
		header := fmt.Sprintf("Showing lines 0-0 of %d:", totalLines)
		if t.MaxBytes > 0 && int64(len(header)) > t.MaxBytes {
			return string(trimUTF8Tail([]byte(header)[:t.MaxBytes])), nil
		}
		return header, nil
	}

	firstShown := selected[0].num
	if t.MaxBytes <= 0 {
		lastShown := selected[len(selected)-1].num
		var out strings.Builder
		fmt.Fprintf(&out, "Showing lines %d-%d of %d:", firstShown, lastShown, totalLines)
		for _, item := range selected {
			fmt.Fprintf(&out, "\n%d\t%s", item.num, item.text)
		}
		return out.String(), nil
	}

	entries := make([]string, 0, len(selected))
	lastShown := firstShown
	var bodyBytes int64

	for i, item := range selected {
		entry := fmt.Sprintf("%d\t%s", item.num, item.text)
		hdr := fmt.Sprintf("Showing lines %d-%d of %d:", firstShown, item.num, totalLines)
		if i == 0 {
			avail := t.MaxBytes - int64(len(hdr))
			if avail <= 1 {
				rawHdr := []byte(hdr)
				if int64(len(rawHdr)) > t.MaxBytes {
					rawHdr = trimUTF8Tail(rawHdr[:t.MaxBytes])
				}
				return string(rawHdr), nil
			}
			if int64(1+len(entry)) > avail {
				entry = string(trimUTF8Tail([]byte(entry)[:avail-1]))
			}
			entries = append(entries, entry)
			lastShown = item.num
			bodyBytes = int64(1 + len(entry))
			if int64(len(hdr))+bodyBytes >= t.MaxBytes {
				break
			}
			continue
		}
		nextBody := bodyBytes + int64(1+len(entry))
		if int64(len(hdr))+nextBody > t.MaxBytes {
			break
		}
		entries = append(entries, entry)
		lastShown = item.num
		bodyBytes = nextBody
	}

	var out strings.Builder
	fmt.Fprintf(&out, "Showing lines %d-%d of %d:", firstShown, lastShown, totalLines)
	for _, entry := range entries {
		out.WriteByte('\n')
		out.WriteString(entry)
	}
	return out.String(), nil
}

// readNextFileLine reads one logical line from r without failing on arbitrarily long lines.
// When keep is false, bytes of the line are discarded without allocating. When keep is true and
// maxKeepBytes > 0, at most maxKeepBytes of the line text are buffered.
func readNextFileLine(r *bufio.Reader, keep bool, maxKeepBytes int64) (string, bool, error) {
	frag, err := r.ReadSlice('\n')
	if err == nil {
		if !keep {
			return "", true, nil
		}
		frag = stripLineEnding(frag)
		if maxKeepBytes > 0 && int64(len(frag)) > maxKeepBytes {
			frag = trimUTF8Tail(frag[:maxKeepBytes])
		}
		return string(frag), true, nil
	}
	if errors.Is(err, io.EOF) {
		if len(frag) == 0 {
			return "", false, nil
		}
		if !keep {
			return "", true, nil
		}
		if maxKeepBytes > 0 && int64(len(frag)) > maxKeepBytes {
			frag = trimUTF8Tail(frag[:maxKeepBytes])
		}
		return string(frag), true, nil
	}
	if !errors.Is(err, bufio.ErrBufferFull) {
		return "", false, err
	}

	if !keep {
		for errors.Is(err, bufio.ErrBufferFull) {
			_, err = r.ReadSlice('\n')
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return "", false, err
		}
		return "", true, nil
	}

	var capLimit int64
	if maxKeepBytes > 0 {
		capLimit = maxKeepBytes + 2
	}
	var buf []byte
	appendFrag := func(chunk []byte) {
		if capLimit <= 0 {
			buf = append(buf, chunk...)
			return
		}
		rem := capLimit - int64(len(buf))
		if rem <= 0 {
			return
		}
		if int64(len(chunk)) > rem {
			chunk = chunk[:rem]
		}
		buf = append(buf, chunk...)
	}

	appendFrag(frag)
	var totalRawLen int64 = int64(len(frag))
	for errors.Is(err, bufio.ErrBufferFull) {
		frag, err = r.ReadSlice('\n')
		totalRawLen += int64(len(frag))
		appendFrag(frag)
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return "", false, err
	}
	if err == nil && (capLimit <= 0 || totalRawLen <= capLimit) {
		buf = stripLineEnding(buf)
	}
	if maxKeepBytes > 0 && int64(len(buf)) > maxKeepBytes {
		buf = trimUTF8Tail(buf[:maxKeepBytes])
	}
	return string(buf), true, nil
}

func stripLineEnding(b []byte) []byte {
	if len(b) > 0 && b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
		if len(b) > 0 && b[len(b)-1] == '\r' {
			b = b[:len(b)-1]
		}
	}
	return b
}

// ResolveReadPath resolves a read_file path against roots as read_file does (aliases, relative
// paths in the default dir, absolute paths as they are), without reading anything.
func ResolveReadPath(roots pathroots.PathRoots, rawPath string) (string, error) {
	tool := &ReadFileTool{Roots: pathroots.New(roots.WorkspaceDir, roots.FileCacheDir, roots.FileStateDir)}
	return tool.resolvePath(context.Background(), rawPath)
}

func (t *ReadFileTool) resolvePath(ctx context.Context, rawPath string) (string, error) {
	roots := pathroots.Resolve(ctx, t.Roots)
	rawPath = strings.TrimSpace(rawPath)
	rawPath = pathutil.ExpandHomePath(rawPath)
	alias, rest := detectPathAlias(rawPath)
	if alias != "" {
		return resolveAliasedPath(roots, alias, rest, true)
	}
	if filepath.IsAbs(rawPath) {
		return filepath.Abs(filepath.Clean(rawPath))
	}
	base := strings.TrimSpace(roots.DefaultFileDir())
	if strings.TrimSpace(base) == "" {
		return filepath.Abs(filepath.Clean(rawPath))
	}
	defaultAlias := "file_cache_dir"
	if strings.TrimSpace(roots.WorkspaceDir) != "" {
		defaultAlias = "workspace_dir"
	}
	baseAbs, err := filepath.Abs(pathutil.ExpandHomePath(base))
	if err != nil {
		return "", err
	}
	candidate := filepath.Join(baseAbs, rawPath)
	candAbs, err := filepath.Abs(candidate)
	if err != nil {
		return "", err
	}
	if !pathutil.IsWithinDir(baseAbs, candAbs) {
		return "", fmt.Errorf("refusing to read outside allowed base dir %s", defaultAlias)
	}
	return candAbs, nil
}

// DeniedPath reports whether path matches one of denyPaths, as tools.read_file.deny_paths are
// matched (with the protected state files and SQLite sidecars of EffectiveDenyPaths), and returns
// the entry that matched. Other tools that read files apply the same list.
func DeniedPath(path string, denyPaths []string) (string, bool) {
	return denyPath(path, EffectiveDenyPaths(denyPaths))
}

func denyPath(path string, denyPaths []string) (string, bool) {
	if len(denyPaths) == 0 {
		return "", false
	}
	p := filepath.ToSlash(filepath.Clean(strings.TrimSpace(path)))
	base := filepath.Base(p)

	for _, d := range denyPaths {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		dClean := filepath.ToSlash(filepath.Clean(d))

		// If user provided a basename (common), deny any file with that basename.
		if !strings.Contains(dClean, "/") {
			if base == dClean {
				return d, true
			}
			continue
		}

		// If a full path was provided, deny exact match or path-suffix match.
		if p == dClean || strings.HasSuffix(p, "/"+dClean) {
			return d, true
		}

		// Also deny by basename of the deny path.
		if b := filepath.Base(dClean); b != "" && base == b {
			return d, true
		}
	}
	return "", false
}
