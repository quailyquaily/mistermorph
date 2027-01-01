package builtin

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/quailyquaily/mistermorph/internal/pathutil"
)

const (
	// DefaultShellMaxOutputBytes is the default per-stream inline output budget returned to the model.
	DefaultShellMaxOutputBytes = 30000

	defaultShellMaxSpillBytes         int64 = 8 * 1024 * 1024   // 8 MiB per stream
	defaultShellMaxOverflowFiles      int   = 200               // max .log files under shell-output/
	defaultShellMaxOverflowTotalBytes int64 = 100 * 1024 * 1024 // 100 MiB total under shell-output/
	shellOverflowSubdir                     = "shell-output"
)

var (
	shellMaxSpillBytes         = defaultShellMaxSpillBytes
	shellMaxOverflowFiles      = defaultShellMaxOverflowFiles
	shellMaxOverflowTotalBytes = defaultShellMaxOverflowTotalBytes
)

type shellCaptureConfig struct {
	ToolName              string
	StreamName            string
	Budget                int
	FileCacheDir          string
	MaxSpillBytes         int64
	MaxOverflowFiles      int
	MaxOverflowTotalBytes int64
}

// shellStreamCapture bounds in-memory capture to a 30% head + 70% ring tail of Budget while
// counting total bytes/lines and optionally spilling up to MaxSpillBytes to a content-addressed
// file under <file_cache_dir>/shell-output/ once output exceeds Budget.
type shellStreamCapture struct {
	toolName     string
	streamName   string
	fileCacheDir string

	budget     int
	headBudget int
	tailBudget int

	maxSpillBytes         int64
	maxOverflowFiles      int
	maxOverflowTotalBytes int64

	head      []byte
	tailBuf   []byte
	tailRing  bool
	tailStart int
	tailLen   int

	totalBytes    int64
	totalNewlines int64
	lastByte      byte

	spillStarted   bool
	spillFailed    bool
	spillTruncated bool
	spillWritten   int64
	spillDir       string
	spillFile      *os.File
	spillTmpPath   string
	spillHasher    hash.Hash
}

func newShellStreamCapture(cfg shellCaptureConfig) *shellStreamCapture {
	budget := cfg.Budget
	if budget <= 0 {
		budget = DefaultShellMaxOutputBytes
	}
	headBudget := int(float64(budget) * 0.30)
	if headBudget < 0 {
		headBudget = 0
	}
	tailBudget := budget - headBudget

	maxSpill := cfg.MaxSpillBytes
	if maxSpill <= 0 {
		maxSpill = shellMaxSpillBytes
	}
	maxFiles := cfg.MaxOverflowFiles
	if maxFiles <= 0 {
		maxFiles = shellMaxOverflowFiles
	}
	maxTotal := cfg.MaxOverflowTotalBytes
	if maxTotal <= 0 {
		maxTotal = shellMaxOverflowTotalBytes
	}

	cacheDir := strings.TrimSpace(cfg.FileCacheDir)
	if cacheDir != "" {
		if abs, err := filepath.Abs(pathutil.ExpandHomePath(cacheDir)); err == nil {
			cacheDir = abs
		}
	}

	return &shellStreamCapture{
		toolName:              sanitizeOverflowLabel(cfg.ToolName, "shell"),
		streamName:            sanitizeOverflowLabel(cfg.StreamName, "output"),
		fileCacheDir:          cacheDir,
		budget:                budget,
		headBudget:            headBudget,
		tailBudget:            tailBudget,
		maxSpillBytes:         maxSpill,
		maxOverflowFiles:      maxFiles,
		maxOverflowTotalBytes: maxTotal,
	}
}

func (c *shellStreamCapture) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}

	prevTotal := c.totalBytes
	newTotal := prevTotal + int64(len(p))

	// Lazily initialize overflow spill only when the stream actually crosses budget.
	// While prevTotal <= budget, all previously received bytes live verbatim in head + tail.
	if newTotal > int64(c.budget) {
		if !c.spillStarted {
			c.startSpill()
			c.writeSpillBytes(c.head)
			c.writeSpillBytes(c.tailBytes())
		}
		c.writeSpillBytes(p)
	}

	c.totalBytes = newTotal
	c.totalNewlines += int64(bytes.Count(p, []byte{'\n'}))
	c.lastByte = p[len(p)-1]

	rest := p
	if len(c.head) < c.headBudget {
		need := c.headBudget - len(c.head)
		if len(rest) <= need {
			c.head = append(c.head, rest...)
			return len(p), nil
		}
		c.head = append(c.head, rest[:need]...)
		rest = rest[need:]
	}

	if len(rest) > 0 && c.tailBudget > 0 {
		c.appendTail(rest)
	}
	return len(p), nil
}

func (c *shellStreamCapture) appendTail(p []byte) {
	if !c.tailRing {
		if len(c.tailBuf)+len(p) <= c.tailBudget {
			c.tailBuf = append(c.tailBuf, p...)
			c.tailLen = len(c.tailBuf)
			return
		}
		ring := make([]byte, c.tailBudget)
		copy(ring, c.tailBuf)
		c.tailLen = len(c.tailBuf)
		c.tailBuf = ring
		c.tailStart = 0
		c.tailRing = true
	}

	if len(p) >= c.tailBudget {
		copy(c.tailBuf, p[len(p)-c.tailBudget:])
		c.tailStart = 0
		c.tailLen = c.tailBudget
		return
	}

	writePos := (c.tailStart + c.tailLen) % c.tailBudget
	n1 := copy(c.tailBuf[writePos:], p)
	if n1 < len(p) {
		copy(c.tailBuf[:len(p)-n1], p[n1:])
	}
	if c.tailLen+len(p) <= c.tailBudget {
		c.tailLen += len(p)
	} else {
		overflow := (c.tailLen + len(p)) - c.tailBudget
		c.tailStart = (c.tailStart + overflow) % c.tailBudget
		c.tailLen = c.tailBudget
	}
}

func (c *shellStreamCapture) tailBytes() []byte {
	if c.tailLen == 0 {
		return nil
	}
	if !c.tailRing {
		return c.tailBuf[:c.tailLen]
	}
	out := make([]byte, c.tailLen)
	n1 := copy(out, c.tailBuf[c.tailStart:])
	if n1 < c.tailLen {
		copy(out[n1:], c.tailBuf[:c.tailLen-n1])
	}
	return out
}

func (c *shellStreamCapture) startSpill() {
	c.spillStarted = true
	if c.fileCacheDir == "" || c.maxSpillBytes <= 0 {
		c.spillFailed = true
		return
	}
	c.spillDir = filepath.Join(c.fileCacheDir, shellOverflowSubdir)
	if err := os.MkdirAll(c.spillDir, 0o700); err != nil {
		c.spillFailed = true
		return
	}
	_ = os.Chmod(c.spillDir, 0o700)
	f, err := os.CreateTemp(c.spillDir, ".spill-*")
	if err != nil {
		c.spillFailed = true
		return
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		c.spillFailed = true
		return
	}
	c.spillFile = f
	c.spillTmpPath = f.Name()
	c.spillHasher = sha256.New()
}

func (c *shellStreamCapture) writeSpillBytes(chunk []byte) {
	if c.spillFailed || c.spillFile == nil || c.spillTruncated || len(chunk) == 0 {
		return
	}
	remaining := c.maxSpillBytes - c.spillWritten
	if int64(len(chunk)) <= remaining {
		if _, err := c.spillFile.Write(chunk); err != nil {
			c.failSpill()
			return
		}
		_, _ = c.spillHasher.Write(chunk)
		c.spillWritten += int64(len(chunk))
		return
	}
	if remaining > 0 {
		part := chunk[:remaining]
		if _, err := c.spillFile.Write(part); err != nil {
			c.failSpill()
			return
		}
		_, _ = c.spillHasher.Write(part)
		c.spillWritten += remaining
	}
	notice := fmt.Sprintf("\n[OVERFLOW ARCHIVE TRUNCATED at %d bytes]\n", c.maxSpillBytes)
	if _, err := c.spillFile.WriteString(notice); err != nil {
		c.failSpill()
		return
	}
	_, _ = c.spillHasher.Write([]byte(notice))
	c.spillTruncated = true
}

func (c *shellStreamCapture) failSpill() {
	c.spillFailed = true
	c.cleanupTemp()
}

func (c *shellStreamCapture) cleanupTemp() {
	if c.spillFile != nil {
		_ = c.spillFile.Close()
		c.spillFile = nil
	}
	if c.spillTmpPath != "" {
		_ = os.Remove(c.spillTmpPath)
		c.spillTmpPath = ""
	}
}

// Close cleans up any unfinalized temporary spill file.
func (c *shellStreamCapture) Close() error {
	c.cleanupTemp()
	return nil
}

func (c *shellStreamCapture) finalizeSpill() string {
	if c.spillFailed || c.spillFile == nil || c.spillHasher == nil {
		c.cleanupTemp()
		return ""
	}
	tmpPath := c.spillTmpPath
	err := c.spillFile.Close()
	c.spillFile = nil
	c.spillTmpPath = ""
	if err != nil {
		_ = os.Remove(tmpPath)
		return ""
	}

	hashHex := hex.EncodeToString(c.spillHasher.Sum(nil))[:12]
	filename := fmt.Sprintf("%s-%s-%s.log", c.toolName, c.streamName, hashHex)
	targetPath := filepath.Join(c.spillDir, filename)

	// Reuse existing content-addressed archive without rewriting when the hash matches.
	if info, statErr := os.Stat(targetPath); statErr == nil && info.Mode().IsRegular() {
		_ = os.Remove(tmpPath)
	} else {
		if err := os.Rename(tmpPath, targetPath); err != nil {
			_ = os.Remove(tmpPath)
			return ""
		}
	}

	pruneShellOverflowDir(c.spillDir, c.maxOverflowFiles, c.maxOverflowTotalBytes, filename)
	return "file_cache_dir/" + shellOverflowSubdir + "/" + filename
}

// Finalize builds the inline output string for the stream and reports whether it was truncated.
func (c *shellStreamCapture) Finalize() (string, bool) {
	defer c.cleanupTemp()

	if c.totalBytes <= int64(c.budget) {
		var raw []byte
		tail := c.tailBytes()
		if len(tail) == 0 {
			raw = c.head
		} else if len(c.head) == 0 {
			raw = tail
		} else {
			raw = make([]byte, 0, len(c.head)+len(tail))
			raw = append(raw, c.head...)
			raw = append(raw, tail...)
		}
		return shellInlineText(raw), false
	}

	aliasPath := c.finalizeSpill()

	// The kept head ends at the end of a line and the kept tail starts at the start of one, where
	// they hold a line break to cut at. The counts in the marker are of the raw output: the bytes
	// the head and the tail cover, before carriage returns are folded, and what lies between.
	head := trimUTF8Tail(c.head)
	if i := bytes.LastIndexByte(head, '\n'); i >= 0 {
		head = head[:i+1]
	}
	tail := trimUTF8Head(c.tailBytes())
	if i := bytes.IndexByte(tail, '\n'); i >= 0 && i+1 < len(tail) {
		tail = tail[i+1:]
	}
	headLen := len(head)
	tailLen := len(tail)
	elidedBytes := c.totalBytes - int64(headLen) - int64(tailLen)

	headNewlines := int64(bytes.Count(head, []byte{'\n'}))
	tailNewlines := int64(bytes.Count(tail, []byte{'\n'}))
	elidedLines := c.totalNewlines - headNewlines - tailNewlines
	if elidedLines < 0 {
		elidedLines = 0
	}

	totalLines := c.totalNewlines
	if c.totalBytes > 0 && c.lastByte != '\n' {
		totalLines++
	}

	var marker string
	if aliasPath != "" {
		marker = fmt.Sprintf(
			"\n\n... [%d bytes (%d lines) elided from middle; only first %d and last %d bytes shown. Full output (%d lines, %d bytes) saved to %s. Use read_file with offset/limit (or grep) on %s instead of re-running.] ...\n\n",
			elidedBytes, elidedLines, headLen, tailLen, totalLines, c.totalBytes, aliasPath, aliasPath,
		)
	} else {
		marker = fmt.Sprintf(
			"\n\n... [%d bytes (%d lines) elided from middle; only first %d and last %d bytes shown. Re-run with narrower output or redirect to a file if the middle matters.] ...\n\n",
			elidedBytes, elidedLines, headLen, tailLen,
		)
	}

	return shellInlineText(head) + marker + shellInlineText(tail), true
}

// shellInlineText turns captured output into the text returned to the model: carriage returns
// folded, bytes that are not UTF-8 replaced by a note.
func shellInlineText(raw []byte) string {
	return string(bytes.ToValidUTF8(foldCarriageReturns(raw), []byte("\n[non-utf8 output]\n")))
}

// foldCarriageReturns keeps, of each line, what a terminal would leave on it after a program
// redraws the line with carriage returns: the text after the last one ("10%\r20%\r100%" becomes
// "100%"). Carriage returns that end a line, as in CRLF output or a redraw with nothing after it,
// overwrite nothing and stay as they are. It returns b itself when there is nothing to fold.
func foldCarriageReturns(b []byte) []byte {
	if bytes.IndexByte(b, '\r') < 0 {
		return b
	}
	out := make([]byte, 0, len(b))
	for len(b) > 0 {
		line := b
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			line = b[:i+1]
		}
		b = b[len(line):]

		// The text of the line ends before its line break and the carriage returns in front of it.
		end := len(line)
		if end > 0 && line[end-1] == '\n' {
			end--
		}
		for end > 0 && line[end-1] == '\r' {
			end--
		}
		start := bytes.LastIndexByte(line[:end], '\r') + 1
		out = append(out, line[start:]...)
	}
	return out
}

func sanitizeOverflowLabel(raw, fallback string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return fallback
	}
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '-' {
			b.WriteByte(ch)
		}
	}
	if b.Len() == 0 {
		return fallback
	}
	return b.String()
}

// trimUTF8Tail removes 1..3 trailing bytes of an incomplete UTF-8 rune at the end of b.
func trimUTF8Tail(b []byte) []byte {
	n := len(b)
	if n == 0 || b[n-1] < utf8.RuneSelf {
		return b
	}
	limit := n - 3
	if limit < 0 {
		limit = 0
	}
	for i := n - 1; i >= limit; i-- {
		if utf8.RuneStart(b[i]) {
			if !utf8.FullRune(b[i:]) {
				return b[:i]
			}
			return b
		}
	}
	return b
}

// trimUTF8Head advances past 1..3 leading UTF-8 continuation bytes at the start of b.
func trimUTF8Head(b []byte) []byte {
	i := 0
	for i < 3 && i < len(b) && !utf8.RuneStart(b[i]) {
		i++
	}
	return b[i:]
}

// splitUTF8StreamChunk separates buf into the prefix ready to emit now and up to 3 trailing
// incomplete UTF-8 bytes to hold until the next Write.
func splitUTF8StreamChunk(buf []byte) (ready, incomplete []byte) {
	trimmed := trimUTF8Tail(buf)
	return trimmed, buf[len(trimmed):]
}

type overflowFileEntry struct {
	name    string
	path    string
	modTime time.Time
	size    int64
}

// pruneShellOverflowDir enforces maxFiles and maxTotalBytes on completed .log files under dir,
// deleting oldest files by ModTime first on a best-effort basis while preserving keepFilename.
func pruneShellOverflowDir(dir string, maxFiles int, maxTotalBytes int64, keepFilename string) {
	if strings.TrimSpace(dir) == "" || (maxFiles <= 0 && maxTotalBytes <= 0) {
		return
	}
	dirEntries, err := os.ReadDir(dir)
	if err != nil {
		return
	}

	files := make([]overflowFileEntry, 0, len(dirEntries))
	var totalBytes int64
	for _, entry := range dirEntries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".log") {
			continue
		}
		info, infoErr := entry.Info()
		if infoErr != nil || !info.Mode().IsRegular() {
			continue
		}
		files = append(files, overflowFileEntry{
			name:    name,
			path:    filepath.Join(dir, name),
			modTime: info.ModTime(),
			size:    info.Size(),
		})
		totalBytes += info.Size()
	}

	exceeds := func() bool {
		return (maxFiles > 0 && len(files) > maxFiles) || (maxTotalBytes > 0 && totalBytes > maxTotalBytes)
	}
	if !exceeds() {
		return
	}

	sort.Slice(files, func(i, j int) bool {
		if files[i].modTime.Equal(files[j].modTime) {
			return files[i].name < files[j].name
		}
		return files[i].modTime.Before(files[j].modTime)
	})

	for exceeds() && len(files) > 0 {
		idx := -1
		for i := range files {
			if files[i].name != keepFilename {
				idx = i
				break
			}
		}
		if idx < 0 {
			break
		}
		victim := files[idx]
		_ = os.Remove(victim.path)
		totalBytes -= victim.size
		files = append(files[:idx], files[idx+1:]...)
	}
}
