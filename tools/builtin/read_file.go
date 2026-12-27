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
	"strconv"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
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
	return "Reads a local file from disk and returns its content (truncated to a maximum size), or a 1-indexed line range via start_line/end_line."
}

func (t *ReadFileTool) ParameterSchema() string {
	s := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"path": map[string]any{
				"type":        "string",
				"description": "File path to read. Supports aliases `workspace_dir/<path>`, `file_cache_dir/<path>`, and `file_state_dir/<path>`. Relative paths resolve under workspace_dir when attached, otherwise under file_cache_dir.",
			},
			"start_line": map[string]any{
				"type":        "integer",
				"description": "Optional 1-indexed inclusive start line for paged reading of large files.",
			},
			"end_line": map[string]any{
				"type":        "integer",
				"description": "Optional 1-indexed inclusive end line (>= start_line; capped at 2000 lines per call).",
			},
		},
		"required": []string{"path"},
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	return string(b)
}

func (t *ReadFileTool) Execute(ctx context.Context, params map[string]any) (string, error) {
	path, _ := params["path"].(string)
	path = strings.TrimSpace(path)
	if path == "" {
		return "", fmt.Errorf("missing required param: path")
	}

	startLine, hasStart, err := parseOptionalLineParam(params, "start_line")
	if err != nil {
		return "", err
	}
	endLine, hasEnd, err := parseOptionalLineParam(params, "end_line")
	if err != nil {
		return "", err
	}
	if hasStart && startLine < 1 {
		return "", fmt.Errorf("invalid start_line %d: must be >= 1", startLine)
	}
	if hasStart || hasEnd {
		if !hasStart {
			startLine = 1
		}
		if hasEnd && endLine < startLine {
			return "", fmt.Errorf("invalid end_line %d: must be >= start_line (%d)", endLine, startLine)
		}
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

	if hasStart || hasEnd {
		return t.readPaged(path, startLine, hasEnd, endLine)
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
		"\n... [truncated at %d bytes of %d; pass start_line and end_line to read specific ranges]",
		t.MaxBytes, totalBytes,
	), nil
}

type pagedReadLine struct {
	num  int
	text string
}

func (t *ReadFileTool) readPaged(path string, startLine int, hasEnd bool, endLine int) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	effectiveEnd := startLine + maxPagedReadLines - 1
	if hasEnd && endLine < effectiveEnd {
		effectiveEnd = endLine
	}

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

func parseOptionalLineParam(params map[string]any, key string) (int, bool, error) {
	raw, exists := params[key]
	if !exists || raw == nil {
		return 0, false, nil
	}
	if s, ok := raw.(string); ok && strings.TrimSpace(s) == "" {
		return 0, false, nil
	}
	val, err := parseStrictInt(raw)
	if err != nil {
		return 0, false, fmt.Errorf("invalid %s: must be an integer", key)
	}
	return val, true, nil
}

func parseStrictInt(raw any) (int, error) {
	maxInt := int64(^uint(0) >> 1)
	minInt := -maxInt - 1
	checkRange := func(n int64) (int, error) {
		if n < minInt || n > maxInt {
			return 0, fmt.Errorf("out of range")
		}
		return int(n), nil
	}

	switch x := raw.(type) {
	case int:
		return x, nil
	case int8:
		return int(x), nil
	case int16:
		return int(x), nil
	case int32:
		return int(x), nil
	case int64:
		return checkRange(x)
	case uint:
		if uint64(x) > uint64(maxInt) {
			return 0, fmt.Errorf("out of range")
		}
		return int(x), nil
	case uint8:
		return int(x), nil
	case uint16:
		return int(x), nil
	case uint32:
		return checkRange(int64(x))
	case uint64:
		if x > uint64(maxInt) {
			return 0, fmt.Errorf("out of range")
		}
		return int(x), nil
	case float32:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f || f < float64(minInt) || f > float64(maxInt) {
			return 0, fmt.Errorf("not an integer")
		}
		return int(f), nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || math.Trunc(x) != x || x < float64(minInt) || x > float64(maxInt) {
			return 0, fmt.Errorf("not an integer")
		}
		return int(x), nil
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return checkRange(n)
		}
		f, err := x.Float64()
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f || f < float64(minInt) || f > float64(maxInt) {
			return 0, fmt.Errorf("not an integer")
		}
		return int(f), nil
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		if err != nil {
			return 0, err
		}
		return checkRange(n)
	default:
		return 0, fmt.Errorf("unsupported type")
	}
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
