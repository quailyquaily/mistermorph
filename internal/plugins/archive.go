package plugins

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	// maxArchiveBytes caps the compressed .zip archive size (32 MiB).
	maxArchiveBytes = 32 << 20
	// maxExtractedBytes caps total extracted or downloaded plugin file bytes (64 MiB).
	maxExtractedBytes = 64 << 20
	// maxArchiveEntries caps the number of entries in a .zip archive or HTTP manifest tree.
	maxArchiveEntries = 500
	// maxManifestBytes caps a single plugin.json manifest fetched over HTTP.
	maxManifestBytes = 1 << 20
)

var zipMagic = []byte{'P', 'K', 0x03, 0x04}

// extractZip validates and extracts a ZIP archive into destDir, enforcing safety and size limits.
// If all entries live under a single top-level wrapper directory and destDir itself contains no
// manifest, skills, or hooks, it unwraps that directory and returns its path.
func extractZip(data []byte, destDir string) (string, error) {
	if len(data) == 0 {
		return "", errors.New("zip archive is empty")
	}
	if len(data) > maxArchiveBytes {
		return "", fmt.Errorf("zip archive exceeds maximum size of %d MiB", maxArchiveBytes>>20)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", fmt.Errorf("invalid zip archive: %w", err)
	}
	if len(zr.File) == 0 {
		return "", errors.New("zip archive contains no entries")
	}
	if len(zr.File) > maxArchiveEntries {
		return "", fmt.Errorf("zip archive contains %d entries (maximum %d)", len(zr.File), maxArchiveEntries)
	}
	if err := validateArchive(zr.File); err != nil {
		return "", err
	}
	if err := os.MkdirAll(destDir, 0o700); err != nil {
		return "", err
	}

	var totalBytes int64
	seenFiles := make(map[string]bool, len(zr.File))
	for _, f := range zr.File {
		rel, isDir, err := cleanZipEntryPath(f.Name)
		if err != nil {
			return "", fmt.Errorf("zip entry %q: %w", f.Name, err)
		}
		target, ok := insideRootExact(destDir, rel)
		if !ok {
			return "", fmt.Errorf("zip entry %q escapes extraction root", f.Name)
		}
		if isDir {
			if err := os.MkdirAll(target, 0o700); err != nil {
				return "", err
			}
			continue
		}
		if seenFiles[rel] {
			return "", fmt.Errorf("zip archive contains duplicate file %q", rel)
		}
		seenFiles[rel] = true

		if f.UncompressedSize64 > uint64(maxExtractedBytes) {
			return "", fmt.Errorf("zip entry %q exceeds maximum extracted size of %d MiB", rel, maxExtractedBytes>>20)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return "", err
		}
		perm := filePermForMode(rel, f.Mode())
		n, err := extractZipFile(f, target, perm, maxExtractedBytes-totalBytes)
		if err != nil {
			return "", err
		}
		totalBytes += n
	}

	return unwrapSingleTopDir(destDir), nil
}

func validateArchive(files []*zip.File) error {
	var declaredTotal uint64
	seenFiles := make(map[string]bool, len(files))
	for _, f := range files {
		rel, isDir, err := cleanZipEntryPath(f.Name)
		if err != nil {
			return fmt.Errorf("zip entry %q: %w", f.Name, err)
		}
		mode := f.Mode()
		if mode&os.ModeSymlink != 0 {
			return fmt.Errorf("zip entry %q is a symlink, which is not allowed", f.Name)
		}
		if mode.Type() != 0 && !mode.IsDir() {
			return fmt.Errorf("zip entry %q is a special file, which is not allowed", f.Name)
		}
		if !isDir && !f.FileInfo().IsDir() {
			if seenFiles[rel] {
				return fmt.Errorf("zip archive contains duplicate file %q", rel)
			}
			seenFiles[rel] = true
			if f.UncompressedSize64 > uint64(maxExtractedBytes) || declaredTotal+f.UncompressedSize64 > uint64(maxExtractedBytes) {
				return fmt.Errorf("zip archive exceeds maximum extracted size of %d MiB", maxExtractedBytes>>20)
			}
			declaredTotal += f.UncompressedSize64
		}
	}
	return nil
}

func cleanZipEntryPath(raw string) (string, bool, error) {
	if raw == "" {
		return "", false, errors.New("empty path")
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return "", false, errors.New("contains control characters")
		}
	}
	if strings.ContainsRune(raw, '\\') {
		return "", false, errors.New("backslashes are not allowed")
	}
	if strings.HasPrefix(raw, "/") {
		return "", false, errors.New("absolute paths are not allowed")
	}
	isDir := strings.HasSuffix(raw, "/")
	trimmed := strings.TrimSuffix(raw, "/")
	if trimmed == "" {
		return "", false, errors.New("invalid path")
	}
	parts := strings.Split(trimmed, "/")
	for i, seg := range parts {
		if seg == "" {
			return "", false, errors.New("contains empty path segment")
		}
		if seg != strings.TrimSpace(seg) {
			return "", false, fmt.Errorf("path segment %q cannot have leading or trailing whitespace", seg)
		}
		if seg == "." || seg == ".." {
			return "", false, fmt.Errorf("contains %q segment", seg)
		}
		if i == 0 && len(seg) >= 2 && seg[1] == ':' && ((seg[0] >= 'a' && seg[0] <= 'z') || (seg[0] >= 'A' && seg[0] <= 'Z')) {
			return "", false, errors.New("drive-prefixed paths are not allowed")
		}
	}
	clean := path.Clean(trimmed)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return "", false, errors.New("path escapes archive root")
	}
	return clean, isDir, nil
}

func filePermForMode(rel string, mode fs.FileMode) os.FileMode {
	if strings.HasSuffix(strings.ToLower(rel), ".sh") || mode&0o100 != 0 {
		return 0o700
	}
	return 0o600
}

func extractZipFile(f *zip.File, target string, perm os.FileMode, remaining int64) (int64, error) {
	if remaining < 0 {
		return 0, fmt.Errorf("zip archive exceeds maximum extracted size of %d MiB", maxExtractedBytes>>20)
	}
	rc, err := f.Open()
	if err != nil {
		return 0, err
	}
	defer rc.Close()

	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return 0, err
	}
	n, copyErr := io.Copy(out, io.LimitReader(rc, remaining+1))
	closeErr := out.Close()
	if copyErr != nil {
		return 0, copyErr
	}
	if closeErr != nil {
		return 0, closeErr
	}
	if n > remaining {
		return 0, fmt.Errorf("zip archive exceeds maximum extracted size of %d MiB", maxExtractedBytes>>20)
	}
	if err := os.Chmod(target, perm); err != nil {
		return 0, err
	}
	return n, nil
}

func unwrapSingleTopDir(destDir string) string {
	if dirHasPluginRoot(destDir) {
		return destDir
	}
	entries, err := os.ReadDir(destDir)
	if err != nil || len(entries) != 1 || !entries[0].IsDir() {
		return destDir
	}
	return filepath.Join(destDir, entries[0].Name())
}

func dirHasPluginRoot(dir string) bool {
	for _, rel := range []string{NativeManifest, claudeManifest} {
		if info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel))); err == nil && !info.IsDir() {
			return true
		}
	}
	return hasPluginFiles(dir)
}

// stagedDigest computes a deterministic sha256:<hex> digest over all regular files in root
// (sorted by relative POSIX path: path\0size\0content).
func stagedDigest(root string) (string, error) {
	var rels []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("staged plugin contains symlink %q", p)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("staged plugin contains non-regular file %q", p)
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rels = append(rels, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(rels)

	h := sha256.New()
	for _, rel := range rels {
		full := filepath.Join(root, filepath.FromSlash(rel))
		info, err := os.Lstat(full)
		if err != nil {
			return "", err
		}
		h.Write([]byte(rel))
		h.Write([]byte{0})
		h.Write([]byte(strconv.FormatInt(info.Size(), 10)))
		h.Write([]byte{0})
		f, err := os.Open(full)
		if err != nil {
			return "", err
		}
		_, copyErr := io.Copy(h, f)
		closeErr := f.Close()
		if copyErr != nil {
			return "", copyErr
		}
		if closeErr != nil {
			return "", closeErr
		}
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}
