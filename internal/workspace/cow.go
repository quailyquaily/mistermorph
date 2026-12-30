package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/pathutil"
)

var (
	maxCopyBytes   int64 = 2 << 30
	maxCopyEntries int   = 50000
)

type includeCandidate struct {
	rel           string
	src           string
	dst           string
	info          os.FileInfo
	symlinkTarget string
}

type stagedDirMode struct {
	path string
	perm os.FileMode
}

// includeCopyBudget tracks cumulative byte and entry budgets across .worktreeinclude patterns.
// COW-cloned entries charge 0 bytes while still charging their full file/directory entry count
// against the shared maxEntries limit.
type includeCopyBudget struct {
	maxBytes    int64
	maxEntries  int
	usedBytes   int64
	usedEntries int
}

func newIncludeCopyBudget(maxBytes int64, maxEntries int) includeCopyBudget {
	if maxBytes <= 0 {
		maxBytes = maxCopyBytes
	}
	if maxEntries <= 0 {
		maxEntries = maxCopyEntries
	}
	return includeCopyBudget{
		maxBytes:   maxBytes,
		maxEntries: maxEntries,
	}
}

func (b *includeCopyBudget) candidateCost(rawBytes int64, rawEntries int, useCOW bool) (chargedBytes int64, chargedEntries int) {
	if useCOW {
		return 0, rawEntries
	}
	return rawBytes, rawEntries
}

func (b *includeCopyBudget) fits(addBytes int64, addEntries int) bool {
	return b.usedBytes+addBytes <= b.maxBytes && b.usedEntries+addEntries <= b.maxEntries
}

func (b *includeCopyBudget) charge(addBytes int64, addEntries int) {
	b.usedBytes += addBytes
	b.usedEntries += addEntries
}

func (b *includeCopyBudget) entryWalkLimit() int {
	rem := b.maxEntries - b.usedEntries
	if rem < 0 {
		return 1
	}
	return rem + 1
}

type measuredIncludeCandidate struct {
	cand       includeCandidate
	rawBytes   int64
	rawEntries int
	tryCOW     bool
}

type stagedIncludeEntry struct {
	cand           includeCandidate
	chargedBytes   int64
	chargedEntries int
	warnings       []string
	createdParents []string
	commitFn       func() error
	cleanupFn      func(aborted bool)
}

// materializeWorktreeInclude copies gitignored entries matched by <repoRoot>/.worktreeinclude into
// worktreeDir, preferring pure-Go Copy-on-Write (Clonefile/FICLONE) and falling back to a
// budget-bounded plain copy. Both COW and plain-copy entries count against the shared entry budget
// (COW charges 0 bytes). Non-fatal skips are returned as warnings.
//
// Symlinks are never followed. A matched symlink is skipped; inside a copied directory only
// relative links that stay inside that directory are recreated (see checkInternalSymlink).
func materializeWorktreeInclude(ctx context.Context, repoRoot, worktreeDir, worktreesRoot string, opts CreateWorktreeOptions) ([]string, error) {
	includePath := filepath.Join(repoRoot, ".worktreeinclude")
	info, err := os.Lstat(includePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return []string{fmt.Sprintf(".worktreeinclude: stat failed: %v", err)}, nil
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return []string{".worktreeinclude: skipped non-regular or symlinked .worktreeinclude"}, nil
	}
	raw, err := os.ReadFile(includePath)
	if err != nil {
		return []string{fmt.Sprintf(".worktreeinclude: read failed: %v", err)}, nil
	}

	patterns, warnings := parseWorktreeInclude(string(raw))
	if len(patterns) == 0 {
		return warnings, nil
	}

	budget := newIncludeCopyBudget(opts.CopyBudgetBytes, opts.CopyMaxEntries)
	cloneCOW := cloneRegularFileCOW
	if opts.cowCloneFunc != nil {
		cloneCOW = opts.cowCloneFunc
	}
	canAttemptCOW := func(src string) bool {
		if opts.disableCOW {
			return false
		}
		if opts.cowCloneFunc != nil {
			return true
		}
		return canTryCOW(worktreesRoot, src)
	}

	seenRel := map[string]bool{}

	for _, pat := range patterns {
		rels, patWarnings := expandIncludePattern(repoRoot, pat)
		warnings = append(warnings, patWarnings...)
		if len(rels) == 0 {
			continue
		}

		valid := make([]includeCandidate, 0, len(rels))
		for _, rel := range rels {
			rel = filepath.Clean(rel)
			if seenRel[rel] {
				continue
			}
			cand, warn, ok := validateIncludeCandidate(ctx, repoRoot, worktreeDir, rel)
			if warn != "" {
				warnings = append(warnings, warn)
			}
			if !ok {
				continue
			}
			seenRel[rel] = true
			valid = append(valid, cand)
		}
		if len(valid) == 0 {
			continue
		}

		var expanded []includeCandidate
		for _, cand := range valid {
			// Never overwrite an existing file, symlink, or directory; when both source and destination
			// are real directories, fill in missing descendants without clobbering existing entries.
			if dstInfo, lerr := os.Lstat(cand.dst); lerr == nil {
				if cand.info.IsDir() && dstInfo.IsDir() && dstInfo.Mode()&os.ModeSymlink == 0 {
					subCands, subWarnings := collectMissingIncludeDescendants(worktreeDir, cand)
					warnings = append(warnings, subWarnings...)
					expanded = append(expanded, subCands...)
				}
				continue
			} else if !os.IsNotExist(lerr) {
				warnings = append(warnings, fmt.Sprintf(".worktreeinclude: stat destination %s failed: %v", filepath.ToSlash(cand.rel), lerr))
				continue
			}
			expanded = append(expanded, cand)
		}
		if len(expanded) == 0 {
			continue
		}

		var (
			pending         []measuredIncludeCandidate
			patChargedBytes int64
			patEntries      int
			measureErr      error
			walkLimit       = budget.entryWalkLimit()
		)
		for _, cand := range expanded {
			if _, lerr := os.Lstat(cand.dst); lerr == nil {
				continue
			} else if !os.IsNotExist(lerr) {
				warnings = append(warnings, fmt.Sprintf(".worktreeinclude: stat destination %s failed: %v", filepath.ToSlash(cand.rel), lerr))
				continue
			}
			maxWalk := walkLimit - patEntries
			if maxWalk < 1 {
				maxWalk = 1
			}
			b, e, err := measureCopyCostBounded(cand.src, cand.info, maxWalk)
			if err != nil {
				measureErr = err
				break
			}
			tryCOW := canAttemptCOW(cand.src)
			cb, ce := budget.candidateCost(b, e, tryCOW)
			patChargedBytes += cb
			patEntries += ce
			pending = append(pending, measuredIncludeCandidate{
				cand:       cand,
				rawBytes:   b,
				rawEntries: e,
				tryCOW:     tryCOW,
			})
		}
		if measureErr != nil {
			warnings = append(warnings, fmt.Sprintf(".worktreeinclude: skipped pattern %q: %v", filepath.ToSlash(pat), measureErr))
			continue
		}
		if len(pending) == 0 {
			continue
		}

		formatBudgetSkip := func(needBytes int64, needEntries int) string {
			return fmt.Sprintf(
				".worktreeinclude: skipped pattern %q (exceeds copy budget: %d bytes, %d entries; used %d/%d bytes, %d/%d entries)",
				filepath.ToSlash(pat), needBytes, needEntries,
				budget.usedBytes, budget.maxBytes, budget.usedEntries, budget.maxEntries,
			)
		}

		if !budget.fits(patChargedBytes, patEntries) {
			warnings = append(warnings, formatBudgetSkip(patChargedBytes, patEntries))
			continue
		}

		var (
			staged      []stagedIncludeEntry
			skipPattern bool
		)
		abortStaged := func() {
			for i := len(staged) - 1; i >= 0; i-- {
				staged[i].cleanupFn(true)
			}
			staged = nil
		}

		for _, mc := range pending {
			if _, lerr := os.Lstat(mc.cand.dst); lerr == nil {
				continue
			}
			if mc.tryCOW && mc.cand.symlinkTarget == "" {
				st, cowErr := stageEntry(worktreeDir, mc.cand, true, cloneCOW)
				if cowErr == nil {
					st.chargedBytes = 0
					st.chargedEntries = mc.rawEntries
					staged = append(staged, st)
					continue
				}
				// COW failed for this candidate; re-verify byte budget with plain-copy bytes before falling back.
				patChargedBytes += mc.rawBytes
				if !budget.fits(patChargedBytes, patEntries) {
					abortStaged()
					warnings = append(warnings, formatBudgetSkip(patChargedBytes, patEntries))
					skipPattern = true
					break
				}
			}

			st, copyErr := stageEntry(worktreeDir, mc.cand, false, nil)
			if copyErr != nil {
				warnings = append(warnings, fmt.Sprintf(".worktreeinclude: failed copying %s: %v", filepath.ToSlash(mc.cand.rel), copyErr))
				continue
			}
			st.chargedBytes = mc.rawBytes
			st.chargedEntries = mc.rawEntries
			staged = append(staged, st)
		}
		if skipPattern {
			continue
		}

		for _, st := range staged {
			if err := st.commitFn(); err != nil {
				st.cleanupFn(true)
				warnings = append(warnings, fmt.Sprintf(".worktreeinclude: failed copying %s: %v", filepath.ToSlash(st.cand.rel), err))
				continue
			}
			st.cleanupFn(false)
			warnings = append(warnings, st.warnings...)
			budget.charge(st.chargedBytes, st.chargedEntries)
		}
	}

	return warnings, nil
}

func parseWorktreeInclude(raw string) ([]string, []string) {
	var (
		patterns []string
		warnings []string
		seen     = map[string]bool{}
	)
	for _, rawLine := range strings.Split(raw, "\n") {
		line := strings.TrimSpace(strings.TrimRight(rawLine, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "!") {
			warnings = append(warnings, fmt.Sprintf(".worktreeinclude: skipped unsupported negation pattern %q", line))
			continue
		}
		if strings.HasPrefix(line, "/") || strings.HasPrefix(line, "\\") || filepath.IsAbs(line) || filepath.VolumeName(line) != "" {
			warnings = append(warnings, fmt.Sprintf(".worktreeinclude: rejected absolute pattern %q", line))
			continue
		}
		trimmed := strings.TrimRight(line, "/\\")
		if trimmed == "" || trimmed == "." {
			warnings = append(warnings, fmt.Sprintf(".worktreeinclude: rejected root pattern %q", line))
			continue
		}
		segments := strings.FieldsFunc(trimmed, func(r rune) bool { return r == '/' || r == '\\' })
		escaped := false
		for _, seg := range segments {
			if seg == ".." {
				escaped = true
				break
			}
		}
		if escaped {
			warnings = append(warnings, fmt.Sprintf(".worktreeinclude: rejected escaping pattern %q", line))
			continue
		}
		normalized := filepath.FromSlash(strings.Join(segments, "/"))
		if !seen[normalized] {
			seen[normalized] = true
			patterns = append(patterns, normalized)
		}
	}
	sort.Strings(patterns)
	return patterns, warnings
}

func expandIncludePattern(repoRoot, pat string) ([]string, []string) {
	if !strings.ContainsAny(pat, "*?[") {
		return []string{pat}, nil
	}
	matches, err := filepath.Glob(filepath.Join(repoRoot, pat))
	if err != nil {
		return nil, []string{fmt.Sprintf(".worktreeinclude: invalid glob pattern %q: %v", filepath.ToSlash(pat), err)}
	}
	if len(matches) == 0 {
		return nil, nil
	}
	var (
		rels     []string
		warnings []string
		seen     = map[string]bool{}
	)
	for _, match := range matches {
		rel, err := filepath.Rel(repoRoot, match)
		if err != nil || rel == "" || rel == "." || relEscapesRoot(rel) {
			warnings = append(warnings, fmt.Sprintf(".worktreeinclude: rejected match outside repo for %q", filepath.ToSlash(pat)))
			continue
		}
		rel = filepath.Clean(rel)
		if !seen[rel] {
			seen[rel] = true
			rels = append(rels, rel)
		}
	}
	sort.Strings(rels)
	return rels, warnings
}

func validateIncludeCandidate(ctx context.Context, repoRoot, worktreeDir, rel string) (includeCandidate, string, bool) {
	if rel == "" || rel == "." || filepath.IsAbs(rel) || relEscapesRoot(rel) {
		return includeCandidate{}, fmt.Sprintf(".worktreeinclude: rejected escaping path %q", filepath.ToSlash(rel)), false
	}
	src := filepath.Join(repoRoot, rel)
	dst := filepath.Join(worktreeDir, rel)
	if !pathutil.IsWithinDir(repoRoot, src) || !pathutil.IsWithinDir(worktreeDir, dst) {
		return includeCandidate{}, fmt.Sprintf(".worktreeinclude: rejected path outside worktree %q", filepath.ToSlash(rel)), false
	}
	if hasSymlinkParent(repoRoot, rel) || hasSymlinkParent(worktreeDir, rel) {
		return includeCandidate{}, fmt.Sprintf(".worktreeinclude: skipped %s (symlinked parent directory)", filepath.ToSlash(rel)), false
	}
	info, err := os.Lstat(src)
	if err != nil {
		if os.IsNotExist(err) {
			return includeCandidate{}, "", false
		}
		return includeCandidate{}, fmt.Sprintf(".worktreeinclude: stat %s failed: %v", filepath.ToSlash(rel), err), false
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return includeCandidate{}, fmt.Sprintf(".worktreeinclude: skipped symlink %s", filepath.ToSlash(rel)), false
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return includeCandidate{}, fmt.Sprintf(".worktreeinclude: skipped non-regular entry %s", filepath.ToSlash(rel)), false
	}

	ignored, igErr := isGitIgnored(ctx, repoRoot, rel)
	if igErr != nil {
		return includeCandidate{}, fmt.Sprintf(".worktreeinclude: git check-ignore failed for %s: %v", filepath.ToSlash(rel), igErr), false
	}
	if !ignored {
		return includeCandidate{}, fmt.Sprintf(".worktreeinclude: skipped non-ignored path %s", filepath.ToSlash(rel)), false
	}
	return includeCandidate{rel: rel, src: src, dst: dst, info: info}, "", true
}

func isGitIgnored(ctx context.Context, repoRoot, rel string) (bool, error) {
	_, err := runGit(ctx, repoRoot, defaultGitTimeout, "check-ignore", "-q", "--", filepath.ToSlash(rel))
	if err == nil {
		return true, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return false, nil
	}
	return false, err
}

func hasSymlinkParent(root, rel string) bool {
	parts := strings.Split(filepath.Clean(rel), string(os.PathSeparator))
	if len(parts) <= 1 {
		return false
	}
	cur := root
	for _, part := range parts[:len(parts)-1] {
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil {
			return false
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

func relEscapesRoot(rel string) bool {
	rel = filepath.Clean(rel)
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return true
	}
	for _, seg := range strings.Split(rel, string(os.PathSeparator)) {
		if seg == ".." {
			return true
		}
	}
	return false
}

func measureCopyCost(src string, info os.FileInfo) (bytes int64, entries int, err error) {
	return measureCopyCostBounded(src, info, 0)
}

func measureCopyCostBounded(src string, info os.FileInfo, maxEntries int) (bytes int64, entries int, err error) {
	if info.Mode()&os.ModeSymlink != 0 {
		return 0, 1, nil
	}
	if info.Mode().IsRegular() {
		return info.Size(), 1, nil
	}
	if !info.IsDir() {
		return 0, 1, nil
	}
	entries = 1
	if maxEntries > 0 && entries >= maxEntries {
		return 0, entries, nil
	}
	dirEntries, err := os.ReadDir(src)
	if err != nil {
		return 0, 0, err
	}
	for _, de := range dirEntries {
		childPath := filepath.Join(src, de.Name())
		childInfo, err := os.Lstat(childPath)
		if err != nil {
			return 0, 0, err
		}
		childMax := 0
		if maxEntries > 0 {
			childMax = maxEntries - entries
			if childMax < 1 {
				childMax = 1
			}
		}
		b, e, err := measureCopyCostBounded(childPath, childInfo, childMax)
		if err != nil {
			return 0, 0, err
		}
		bytes += b
		entries += e
		if maxEntries > 0 && entries >= maxEntries {
			break
		}
	}
	return bytes, entries, nil
}

// stageAndCommitEntry materializes cand into a ".cow-stage-*" staging directory inside dst's
// parent, sets permissions (directories after their children), and renames atomically into place.
// When useCOW is true and any file fails COW cloning, staging is removed and an error is returned
// so the caller can fall back to budget-checked plain copy.
func stageAndCommitEntry(cand includeCandidate, useCOW bool) ([]string, error) {
	st, err := stageEntry("", cand, useCOW, cloneRegularFileCOW)
	if err != nil {
		return nil, err
	}
	if err := st.commitFn(); err != nil {
		st.cleanupFn(true)
		return nil, err
	}
	st.cleanupFn(false)
	return st.warnings, nil
}

func mkdirParentsTracked(rootDir, parentDir string) ([]string, error) {
	parentDir = filepath.Clean(parentDir)
	if rootDir == "" {
		return nil, os.MkdirAll(parentDir, 0o755)
	}
	rootClean := filepath.Clean(rootDir)
	if parentDir == rootClean {
		return nil, nil
	}
	rel, err := filepath.Rel(rootClean, parentDir)
	if err != nil || rel == "." || relEscapesRoot(rel) {
		return nil, os.MkdirAll(parentDir, 0o755)
	}
	var created []string
	cur := rootClean
	for _, seg := range strings.Split(rel, string(os.PathSeparator)) {
		if seg == "" || seg == "." {
			continue
		}
		cur = filepath.Join(cur, seg)
		if _, lerr := os.Lstat(cur); lerr == nil {
			continue
		} else if !os.IsNotExist(lerr) {
			return created, lerr
		}
		if mkErr := os.Mkdir(cur, 0o755); mkErr != nil {
			for i := len(created) - 1; i >= 0; i-- {
				_ = os.Remove(created[i])
			}
			return nil, mkErr
		}
		created = append(created, cur)
	}
	return created, nil
}

func removeCreatedParents(created []string) {
	for i := len(created) - 1; i >= 0; i-- {
		_ = os.Remove(created[i])
	}
}

func collectMissingIncludeDescendants(worktreeDir string, root includeCandidate) ([]includeCandidate, []string) {
	treeSrcRoot := filepath.Clean(root.src)
	treeSrcReal := treeSrcRoot
	if resolved, err := filepath.EvalSymlinks(treeSrcRoot); err == nil {
		treeSrcReal = filepath.Clean(resolved)
	}
	treeDstRoot := filepath.Clean(root.dst)

	var (
		out      []includeCandidate
		warnings []string
	)
	var walk func(curSrc, curDst, curRel string)
	walk = func(curSrc, curDst, curRel string) {
		entries, err := os.ReadDir(curSrc)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf(".worktreeinclude: read %s failed: %v", filepath.ToSlash(curRel), err))
			return
		}
		for _, de := range entries {
			name := de.Name()
			childSrc := filepath.Join(curSrc, name)
			childDst := filepath.Join(curDst, name)
			childRel := filepath.Join(curRel, name)
			if !pathutil.IsWithinDir(worktreeDir, childDst) {
				continue
			}
			srcInfo, err := os.Lstat(childSrc)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf(".worktreeinclude: stat %s failed: %v", filepath.ToSlash(childRel), err))
				continue
			}
			dstInfo, dstErr := os.Lstat(childDst)
			if dstErr == nil {
				if srcInfo.IsDir() && dstInfo.IsDir() && dstInfo.Mode()&os.ModeSymlink == 0 {
					walk(childSrc, childDst, childRel)
				}
				continue
			}
			if !os.IsNotExist(dstErr) {
				warnings = append(warnings, fmt.Sprintf(".worktreeinclude: stat destination %s failed: %v", filepath.ToSlash(childRel), dstErr))
				continue
			}
			mode := srcInfo.Mode()
			switch {
			case mode&os.ModeSymlink != 0:
				target, ok, warn := checkInternalSymlink(treeSrcRoot, treeSrcReal, childSrc, childRel)
				if !ok {
					if warn != "" {
						warnings = append(warnings, warn)
					}
					continue
				}
				resolvedDstLex := filepath.Clean(filepath.Join(curDst, target))
				if resolvedDstLex != treeDstRoot && !pathutil.IsWithinDir(treeDstRoot, resolvedDstLex) {
					continue
				}
				out = append(out, includeCandidate{
					rel:           childRel,
					src:           childSrc,
					dst:           childDst,
					info:          srcInfo,
					symlinkTarget: target,
				})
			case srcInfo.IsDir(), mode.IsRegular():
				out = append(out, includeCandidate{
					rel:  childRel,
					src:  childSrc,
					dst:  childDst,
					info: srcInfo,
				})
			default:
				warnings = append(warnings, fmt.Sprintf(".worktreeinclude: skipped special file %s", filepath.ToSlash(childRel)))
			}
		}
	}
	walk(root.src, root.dst, root.rel)
	return out, warnings
}

func stageEntry(worktreeDir string, cand includeCandidate, useCOW bool, cloneCOW func(src, dst string, mode os.FileMode) error) (stagedIncludeEntry, error) {
	if useCOW && cloneCOW == nil {
		cloneCOW = cloneRegularFileCOW
	}
	parentDir := filepath.Dir(cand.dst)
	createdParents, err := mkdirParentsTracked(worktreeDir, parentDir)
	if err != nil {
		return stagedIncludeEntry{}, err
	}

	if cand.symlinkTarget != "" {
		stageDir, err := os.MkdirTemp(parentDir, ".cow-stage-*")
		if err != nil {
			removeCreatedParents(createdParents)
			return stagedIncludeEntry{}, err
		}
		cleanup := func(aborted bool) {
			makeTreeWritable(stageDir)
			_ = os.RemoveAll(stageDir)
			if aborted {
				removeCreatedParents(createdParents)
			}
		}
		stageLink := filepath.Join(stageDir, "link")
		if err := os.Symlink(cand.symlinkTarget, stageLink); err != nil {
			cleanup(true)
			return stagedIncludeEntry{}, err
		}
		return stagedIncludeEntry{
			cand:           cand,
			createdParents: createdParents,
			commitFn: func() error {
				if _, err := os.Lstat(cand.dst); err == nil {
					return nil
				}
				return os.Rename(stageLink, cand.dst)
			},
			cleanupFn: cleanup,
		}, nil
	}

	if cand.info.Mode().IsRegular() {
		stageDir, err := os.MkdirTemp(parentDir, ".cow-stage-*")
		if err != nil {
			removeCreatedParents(createdParents)
			return stagedIncludeEntry{}, err
		}
		cleanup := func(aborted bool) {
			makeTreeWritable(stageDir)
			_ = os.RemoveAll(stageDir)
			if aborted {
				removeCreatedParents(createdParents)
			}
		}
		stageFile := filepath.Join(stageDir, "file")
		if useCOW {
			if err := cloneCOW(cand.src, stageFile, cand.info.Mode()); err != nil {
				cleanup(true)
				return stagedIncludeEntry{}, err
			}
		} else {
			if err := copyRegularFile(cand.src, stageFile, cand.info.Mode()); err != nil {
				cleanup(true)
				return stagedIncludeEntry{}, err
			}
		}
		return stagedIncludeEntry{
			cand:           cand,
			createdParents: createdParents,
			commitFn: func() error {
				if _, err := os.Lstat(cand.dst); err == nil {
					return nil
				}
				return os.Rename(stageFile, cand.dst)
			},
			cleanupFn: cleanup,
		}, nil
	}

	if !cand.info.IsDir() {
		removeCreatedParents(createdParents)
		return stagedIncludeEntry{}, fmt.Errorf("unsupported file mode for %s", cand.rel)
	}

	stageDir, err := os.MkdirTemp(parentDir, ".cow-stage-*")
	if err != nil {
		removeCreatedParents(createdParents)
		return stagedIncludeEntry{}, err
	}
	committed := false
	cleanup := func(aborted bool) {
		if !committed {
			makeTreeWritable(stageDir)
			_ = os.RemoveAll(stageDir)
		}
		if aborted {
			removeCreatedParents(createdParents)
		}
	}
	if err := os.Chmod(stageDir, 0o700); err != nil {
		cleanup(true)
		return stagedIncludeEntry{}, err
	}

	treeSrcRoot := filepath.Clean(cand.src)
	treeSrcReal := treeSrcRoot
	if resolved, rErr := filepath.EvalSymlinks(treeSrcRoot); rErr == nil {
		treeSrcReal = filepath.Clean(resolved)
	}

	dirModes := []stagedDirMode{{path: stageDir, perm: cand.info.Mode().Perm()}}
	var warnings []string

	var walkDir func(curSrc, curDst, curRel string) error
	walkDir = func(curSrc, curDst, curRel string) error {
		entries, err := os.ReadDir(curSrc)
		if err != nil {
			return err
		}
		for _, de := range entries {
			name := de.Name()
			childSrc := filepath.Join(curSrc, name)
			childDst := filepath.Join(curDst, name)
			childRel := filepath.Join(curRel, name)

			childInfo, err := os.Lstat(childSrc)
			if err != nil {
				return err
			}
			mode := childInfo.Mode()
			switch {
			case mode&os.ModeSymlink != 0:
				target, ok, warn := checkInternalSymlink(treeSrcRoot, treeSrcReal, childSrc, childRel)
				if !ok {
					if warn != "" {
						warnings = append(warnings, warn)
					}
					continue
				}
				if err := os.Symlink(target, childDst); err != nil {
					return err
				}
			case childInfo.IsDir():
				if err := os.Mkdir(childDst, 0o700); err != nil {
					return err
				}
				dirModes = append(dirModes, stagedDirMode{path: childDst, perm: mode.Perm()})
				if err := walkDir(childSrc, childDst, childRel); err != nil {
					return err
				}
			case mode.IsRegular():
				if useCOW {
					if err := cloneCOW(childSrc, childDst, mode); err != nil {
						return err
					}
				} else {
					if err := copyRegularFile(childSrc, childDst, mode); err != nil {
						return err
					}
				}
			default:
				warnings = append(warnings, fmt.Sprintf(".worktreeinclude: skipped special file %s", filepath.ToSlash(childRel)))
			}
		}
		return nil
	}

	if err := walkDir(cand.src, stageDir, cand.rel); err != nil {
		cleanup(true)
		return stagedIncludeEntry{}, err
	}

	// Apply directory modes bottom-up (children before parents) so restrictive permissions on a
	// parent directory do not block modifying its children or renaming into place.
	for i := len(dirModes) - 1; i >= 0; i-- {
		if err := os.Chmod(dirModes[i].path, dirModes[i].perm); err != nil {
			cleanup(true)
			return stagedIncludeEntry{}, err
		}
	}
	return stagedIncludeEntry{
		cand:           cand,
		warnings:       warnings,
		createdParents: createdParents,
		commitFn: func() error {
			if _, err := os.Lstat(cand.dst); err == nil {
				return nil
			}
			if err := os.Rename(stageDir, cand.dst); err != nil {
				return err
			}
			committed = true
			return nil
		},
		cleanupFn: cleanup,
	}, nil
}

// checkInternalSymlink decides what happens to a symlink found inside a directory that
// .worktreeinclude copies. The contract for symlinks is:
//
//   - A symlink that is itself a .worktreeinclude match, or a parent of one, is never materialised
//     (see resolveIncludeCandidate): nothing is read through a link.
//   - Inside a copied directory a symlink is never followed either. It is recreated as a link, with
//     its target text unchanged, only when it is relative and provably stays inside the copied
//     directory: both as written and after resolving every link on the way in the source. The copy
//     then points at the copy's own files, as in node_modules/.bin.
//   - Every other link is left out with a warning: absolute targets, targets that leave the copied
//     directory, and targets that cannot be resolved (dangling, looping, unreadable), since those
//     cannot be shown to stay inside.
//
// It returns the target to recreate, or ok=false with the warning.
func checkInternalSymlink(treeRoot, treeReal, linkSrc, linkRel string) (string, bool, string) {
	target, err := os.Readlink(linkSrc)
	if err != nil {
		return "", false, fmt.Sprintf(".worktreeinclude: skipped unreadable symlink %s: %v", filepath.ToSlash(linkRel), err)
	}
	if filepath.IsAbs(target) || filepath.VolumeName(target) != "" {
		return "", false, fmt.Sprintf(".worktreeinclude: skipped symlink %s pointing outside copied tree (%s)", filepath.ToSlash(linkRel), target)
	}
	resolvedLex := filepath.Clean(filepath.Join(filepath.Dir(linkSrc), target))
	if resolvedLex != treeRoot && !pathutil.IsWithinDir(treeRoot, resolvedLex) {
		return "", false, fmt.Sprintf(".worktreeinclude: skipped symlink %s escaping copied tree (%s)", filepath.ToSlash(linkRel), target)
	}
	evalTarget, evalErr := filepath.EvalSymlinks(linkSrc)
	if evalErr != nil {
		return "", false, fmt.Sprintf(".worktreeinclude: skipped symlink %s that does not resolve (%s)", filepath.ToSlash(linkRel), target)
	}
	evalClean := filepath.Clean(evalTarget)
	if evalClean != treeReal && !pathutil.IsWithinDir(treeReal, evalClean) {
		return "", false, fmt.Sprintf(".worktreeinclude: skipped symlink %s resolving outside copied tree (%s)", filepath.ToSlash(linkRel), target)
	}
	return target, true, ""
}

func copyRegularFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	info, err := in.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("source is not a regular file: %s", src)
	}

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode.Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Chmod(mode.Perm()); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dst)
		return err
	}
	return nil
}

func makeTreeWritable(root string) {
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && d != nil && d.IsDir() {
			_ = os.Chmod(p, 0o700)
		}
		return nil
	})
}
