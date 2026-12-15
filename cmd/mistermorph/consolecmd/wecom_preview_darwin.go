package consolecmd

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"golang.org/x/sys/unix"
	"golang.org/x/text/unicode/norm"
)

const previewBytes = 8192

// Protect against case folding and normalization on APFS. Dotfiles, bundles,
// private application data, known credential/configuration names and hidden
// entries are never part of the personal-file view. This is not a classifier
// for private content: even ordinary text documents can be sensitive.
func previewName(name string) bool {
	if name == "" || strings.TrimSpace(name) != name || !utf8.ValidString(name) || strings.IndexFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return false
	}
	n := strings.ToLower(norm.NFKC.String(name))
	if strings.HasPrefix(n, ".") || strings.ContainsAny(n, "/\\:`<>|[]!") {
		return false
	}
	switch n {
	case "library", "applications", "system", "private", "keychains", "cookies", "login data", "local state", "wallet", "ssh", "auth", "security", "morph", "mistermorph", "config", "credentials", "secrets":
		return false
	}
	for _, part := range []string{"password", "passwd", "credential", "secret", "token", "apikey", "api_key", "api-key", "keychain", "id_rsa", "id_ed25519", "private_key", "recovery", "mnemonic", ".env", ".pem", ".p12", ".pfx", ".key", ".kdbx", ".mobileprovision", ".app", ".bundle", ".framework", ".photoslibrary", ".morph"} {
		if strings.Contains(n, part) {
			return false
		}
	}
	return true
}

func previewText(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".txt", ".md", ".markdown", ".csv", ".tsv", ".rst", ".srt", ".text":
		return true
	}
	return false
}

type previewFence struct {
	private [2]unix.Stat_t
	device  int32
}

func (p previewFence) allowedStat(st unix.Stat_t) bool {
	if st.Dev != p.device || st.Uid != uint32(os.Geteuid()) || st.Flags&(unix.UF_HIDDEN|unix.SF_DATALESS|unix.SF_RESTRICTED) != 0 {
		return false
	}
	if st.Mode&unix.S_IFMT != unix.S_IFDIR && (st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Mode&0111 != 0) {
		return false
	}
	for _, deny := range p.private {
		if deny.Dev == st.Dev && deny.Ino == st.Ino {
			return false
		}
	}
	return true
}

func (p previewFence) permitted(f *os.File) bool {
	var st unix.Stat_t
	return unix.Fstat(int(f.Fd()), &st) == nil && p.allowedStat(st)
}

// Descend one directory descriptor at a time; no path is re-opened by name
// after validation. Never follow a link or read a device, socket or FIFO.
func (p previewFence) child(parent *os.File, name string, dir bool) (*os.File, error) {
	if !previewName(name) {
		return nil, errShortcut
	}
	flags := unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NONBLOCK | unix.O_NOCTTY
	if dir {
		flags |= unix.O_DIRECTORY
	}
	var st unix.Stat_t
	if unix.Fstatat(int(parent.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || (st.Mode&unix.S_IFMT != unix.S_IFDIR && st.Mode&unix.S_IFMT != unix.S_IFREG) || !p.allowedStat(st) {
		return nil, errShortcut
	}
	fd, err := unix.Openat(int(parent.Fd()), name, flags, 0)
	if err != nil {
		return nil, errShortcut
	}
	f := os.NewFile(uintptr(fd), name)
	var opened unix.Stat_t
	if unix.Fstat(fd, &opened) != nil || opened.Dev != st.Dev || opened.Ino != st.Ino || !p.allowedStat(opened) {
		f.Close()
		return nil, errShortcut
	}
	return f, nil
}

func validSharePath(path string) bool {
	rel, ok := strings.CutPrefix(path, "~/")
	if !ok || len(rel) > 1024 || strings.Count(rel, "/") > 24 || !previewText(rel) || strings.ContainsAny(rel, "*?{}") {
		return false
	}
	for _, name := range strings.Split(rel, "/") {
		if !previewName(name) {
			return false
		}
	}
	return true
}

// A list describes only the names explicitly published in the manifest.
// Never enumerate, stat or report the existence of unshared siblings.
func (shares weComShares) listing(dir string) (string, error) {
	if dir != "~/" && (!strings.HasPrefix(dir, "~/") || strings.HasSuffix(dir, "/")) {
		return "", errShortcut
	}
	prefix := strings.TrimSuffix(dir, "/") + "/"
	entries := map[string]bool{}
	for path := range shares {
		rest, ok := strings.CutPrefix(path, prefix)
		if !ok || !validSharePath(path) {
			continue
		}
		name, _, folder := strings.Cut(rest, "/")
		if folder {
			name += "/"
		}
		entries[name] = true
	}
	if len(entries) == 0 {
		return "", errShortcut
	}
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("Shared names (not a live folder):")
	for _, name := range names {
		if b.Len()+len(name)+5 > previewBytes {
			b.WriteString("\n…")
			break
		}
		b.WriteString("\n" + name)
	}
	return b.String(), nil
}

func weComPreview(ctx context.Context, home string, paths runtimepaths.Paths, a weComShortcut, shares weComShares) (string, error) {
	if ctx.Err() != nil || len(shares) == 0 || !a.file() || !filepath.IsAbs(home) || filepath.Clean(home) == "/" {
		return "", errShortcut
	}
	if a.name == "list" {
		return shares.listing(a.arg)
	}
	want, ok := shares[a.arg]
	if !ok || !validSharePath(a.arg) {
		return "", errShortcut
	}
	parts := strings.Split(strings.TrimPrefix(a.arg, "~/"), "/")
	root, err := filepath.EvalSymlinks(home)
	if err != nil || root == "/" {
		return "", errShortcut
	}
	var fence previewFence
	for i, dir := range []string{paths.StateDir, paths.CacheDir} {
		real, err := filepath.EvalSymlinks(dir)
		if err != nil || !filepath.IsAbs(real) || real == root || strings.HasPrefix(root, real+"/") || real == "/" {
			return "", errShortcut
		}
		if unix.Stat(real, &fence.private[i]) != nil || fence.private[i].Mode&unix.S_IFMT != unix.S_IFDIR {
			return "", errShortcut
		}
	}
	fd, err := unix.Open(root, unix.O_RDONLY|unix.O_NOFOLLOW_ANY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", errShortcut
	}
	f := os.NewFile(uintptr(fd), root)
	defer func() { f.Close() }()
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil {
		return "", errShortcut
	}
	fence.device = stat.Dev
	if !fence.permitted(f) {
		return "", errShortcut
	}
	for i, name := range parts {
		if ctx.Err() != nil {
			return "", errShortcut
		}
		child, err := fence.child(f, name, i < len(parts)-1)
		if err != nil {
			return "", errShortcut
		}
		f.Close()
		f = child
	}
	info, err := f.Stat()
	if err != nil || !fence.permitted(f) {
		return "", errShortcut
	}
	if !info.Mode().IsRegular() || !previewText(info.Name()) || info.Size() > previewBytes {
		return "", errShortcut
	}
	data, err := io.ReadAll(io.LimitReader(f, previewBytes+1))
	if err != nil || len(data) > previewBytes || !utf8.Valid(data) || ctx.Err() != nil || !fence.permitted(f) || sha256.Sum256(data) != want {
		return "", errShortcut
	}
	s := string(data)
	if strings.Contains(s, "```") || strings.Contains(s, "](") || strings.Contains(strings.ToLower(s), "<img") || strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) && r != '\r' && r != '\n' && r != '\t' }) >= 0 {
		return "", errShortcut
	}
	// Reply only from the very bytes checked above, never re-open by path.
	if a.name == "check" {
		return fmt.Sprintf("Shared text · %d bytes", len(data)), nil
	}
	return "Text preview (untrusted):\n```\n" + s + "\n```", nil
}
