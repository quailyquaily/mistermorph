package skillextract

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/skillinstall"
	"github.com/quailyquaily/mistermorph/skills"
)

const maxSkillMDBytes = 256 * 1024

// SkillIDPattern enforces kebab-case skill IDs with zero path traversal (length 2..63).
var SkillIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)

var topLevelYAMLKeyValRe = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_-]*):([ \t]+)(.+)$`)

// ValidatedSkill holds a sanitized SKILL.md document and its parsed metadata.
type ValidatedSkill struct {
	SkillID     string
	Name        string
	Description string
	Content     string
	Frontmatter skills.Frontmatter
	Findings    []skillinstall.Finding
}

// ValidateSkillID verifies skill_id matches ^[a-z0-9][a-z0-9-]{1,62}$ with zero path traversal.
func ValidateSkillID(skillID string) error {
	id := strings.TrimSpace(skillID)
	if id != skillID || id == "" {
		return errors.New("skill_id must not be empty or have surrounding whitespace")
	}
	if strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") || strings.ContainsRune(id, 0) {
		return fmt.Errorf("skill_id %q contains invalid path characters", skillID)
	}
	if !SkillIDPattern.MatchString(id) {
		return fmt.Errorf("skill_id %q must match ^[a-z0-9][a-z0-9-]{1,62}$", skillID)
	}
	return nil
}

// SanitizeAndValidateSkillMD unwraps outer markdown fences if present, auto-quotes top-level YAML
// frontmatter scalars containing unquoted ": ", validates frontmatter via skills.ParseFrontmatter,
// verifies skillID, and runs skillinstall's static safety audit.
func SanitizeAndValidateSkillMD(skillID, rawContent string) (ValidatedSkill, error) {
	skillID = strings.TrimSpace(skillID)
	if err := ValidateSkillID(skillID); err != nil {
		return ValidatedSkill{}, err
	}
	if !utf8.ValidString(rawContent) {
		return ValidatedSkill{}, errors.New("SKILL.md must be valid UTF-8")
	}
	if len(rawContent) > maxSkillMDBytes {
		return ValidatedSkill{}, fmt.Errorf("SKILL.md exceeds %d KB limit", maxSkillMDBytes/1024)
	}

	cleaned := unwrapOuterMarkdownFence(strings.ReplaceAll(rawContent, "\r\n", "\n"))
	cleaned = RepairFrontmatterScalars(cleaned)
	if !strings.HasSuffix(cleaned, "\n") {
		cleaned += "\n"
	}

	fm, ok := skills.ParseFrontmatter(cleaned)
	if !ok {
		return ValidatedSkill{}, errors.New("SKILL.md has missing or invalid YAML frontmatter")
	}
	if strings.TrimSpace(fm.Name) == "" {
		return ValidatedSkill{}, errors.New("SKILL.md frontmatter requires a non-empty name")
	}
	if strings.TrimSpace(fm.Description) == "" {
		return ValidatedSkill{}, errors.New("SKILL.md frontmatter requires a non-empty description")
	}
	body := stripFrontmatterBody(cleaned)
	if strings.TrimSpace(body) == "" {
		return ValidatedSkill{}, errors.New("SKILL.md body must not be empty")
	}

	findings, err := skillinstall.AuditStaticSkillMD(cleaned)
	if err != nil {
		return ValidatedSkill{}, fmt.Errorf("static safety audit failed: %w", err)
	}
	if skillinstall.HasBlockingFindings(findings) {
		return ValidatedSkill{}, fmt.Errorf("static safety audit rejected SKILL.md: %s", findings[0].Title)
	}

	return ValidatedSkill{
		SkillID:     skillID,
		Name:        strings.TrimSpace(fm.Name),
		Description: strings.TrimSpace(fm.Description),
		Content:     cleaned,
		Frontmatter: fm,
		Findings:    findings,
	}, nil
}

// SanitizeRedactAndValidateSkillMD runs SanitizeAndValidateSkillMD, applies guard + JSON sensitive
// key-value redaction (matching the post-turn generation path), and re-validates frontmatter and
// static safety so that what is written to disk, persisted in agent.db, and shown to the user is
// byte-for-byte identical and free of raw secrets.
func SanitizeRedactAndValidateSkillMD(skillID, rawContent string, redactor *guard.Redactor) (ValidatedSkill, error) {
	validated, err := SanitizeAndValidateSkillMD(skillID, rawContent)
	if err != nil {
		return ValidatedSkill{}, err
	}
	redactedContent := redactWithJSONSensitiveKV(redactor, validated.Content)
	if redactedContent != validated.Content {
		validated, err = SanitizeAndValidateSkillMD(skillID, redactedContent)
		if err != nil {
			return ValidatedSkill{}, err
		}
	}
	validated.Name = strings.TrimSpace(redactWithJSONSensitiveKV(redactor, validated.Name))
	validated.Description = strings.TrimSpace(redactWithJSONSensitiveKV(redactor, validated.Description))
	if validated.Name == "" {
		return ValidatedSkill{}, errors.New("SKILL.md frontmatter requires a non-empty name")
	}
	if validated.Description == "" {
		return ValidatedSkill{}, errors.New("SKILL.md frontmatter requires a non-empty description")
	}
	return validated, nil
}

// RepairFrontmatterScalars auto-quotes top-level YAML scalars in a markdown frontmatter block
// when their unquoted value contains ": " (or a trailing ":"), which YAML would otherwise reject
// as a nested mapping error.
func RepairFrontmatterScalars(content string) string {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	trimmedLeft := strings.TrimLeft(normalized, " \t\n")
	if !strings.HasPrefix(trimmedLeft, "---\n") {
		return normalized
	}
	lines := strings.Split(trimmedLeft, "\n")
	endIdx := -1
	for i := 1; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if t == "---" || t == "..." {
			endIdx = i
			break
		}
	}
	if endIdx <= 1 {
		return normalized
	}

	for i := 1; i < endIdx; i++ {
		line := lines[i]
		if line == "" || line[0] == ' ' || line[0] == '\t' || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		m := topLevelYAMLKeyValRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		key, sep, rawVal := m[1], m[2], strings.TrimSpace(m[3])
		if !needsYAMLScalarAutoQuote(rawVal) {
			continue
		}
		// Ensure next line is not an indented continuation/mapping block.
		if i+1 < endIdx && len(lines[i+1]) > 0 && (lines[i+1][0] == ' ' || lines[i+1][0] == '\t') {
			continue
		}
		lines[i] = key + ":" + sep + quoteYAMLDouble(rawVal)
	}
	return strings.Join(lines, "\n")
}

func needsYAMLScalarAutoQuote(val string) bool {
	if val == "" {
		return false
	}
	if strings.HasPrefix(val, "[redacted") {
		return true
	}
	switch val[0] {
	case '"', '\'', '[', '{', '|', '>':
		return false
	}
	return strings.Contains(val, ": ") || strings.HasSuffix(val, ":")
}

func quoteYAMLDouble(val string) string {
	escaped := strings.ReplaceAll(val, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `"` + escaped + `"`
}

func unwrapOuterMarkdownFence(s string) string {
	trimmed := strings.TrimSpace(s)
	if !strings.HasPrefix(trimmed, "```") {
		return s
	}
	firstNL := strings.IndexByte(trimmed, '\n')
	if firstNL < 0 {
		return s
	}
	lastFence := strings.LastIndex(trimmed, "\n```")
	if lastFence <= firstNL {
		return s
	}
	if strings.TrimSpace(trimmed[lastFence+4:]) != "" {
		return s
	}
	inner := strings.TrimSpace(trimmed[firstNL+1 : lastFence])
	if strings.HasPrefix(inner, "---\n") {
		return inner + "\n"
	}
	return s
}

func stripFrontmatterBody(content string) string {
	if !strings.HasPrefix(content, "---\n") {
		return content
	}
	rest := content[4:]
	lines := strings.Split(rest, "\n")
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if t == "---" || t == "..." {
			return strings.Join(lines[i+1:], "\n")
		}
	}
	return ""
}

// IsWritableUserSkill reports whether skill is a writable user skill directly inside
// primarySkillsRoot (never a symlink, read-only file, or skill from a secondary/bundled/plugin root).
func IsWritableUserSkill(primarySkillsRoot string, skill skills.Skill) bool {
	primarySkillsRoot = strings.TrimSpace(primarySkillsRoot)
	if primarySkillsRoot == "" {
		return false
	}
	id := strings.TrimSpace(skill.ID)
	if ValidateSkillID(id) != nil {
		return false
	}
	cleanRoot := filepath.Clean(primarySkillsRoot)
	if !sameCleanPath(skill.RootDir, cleanRoot) {
		return false
	}
	expectedDir := filepath.Join(cleanRoot, id)
	if !sameCleanPath(skill.Dir, expectedDir) {
		return false
	}
	dirInfo, err := os.Lstat(expectedDir)
	if err != nil || !dirInfo.IsDir() || dirInfo.Mode()&fs.ModeSymlink != 0 {
		return false
	}
	if dirInfo.Mode().Perm()&0o200 == 0 {
		return false
	}
	mdPath := filepath.Join(expectedDir, "SKILL.md")
	mdInfo, err := os.Lstat(mdPath)
	if err != nil || !mdInfo.Mode().IsRegular() || mdInfo.Mode()&fs.ModeSymlink != 0 {
		return false
	}
	if mdInfo.Mode().Perm()&0o200 == 0 {
		return false
	}
	return true
}

func sameCleanPath(a, b string) bool {
	ca, cb := filepath.Clean(strings.TrimSpace(a)), filepath.Clean(strings.TrimSpace(b))
	if ca == cb {
		return true
	}
	ra, errA := filepath.EvalSymlinks(ca)
	rb, errB := filepath.EvalSymlinks(cb)
	return errA == nil && errB == nil && filepath.Clean(ra) == filepath.Clean(rb)
}

// SavedSkillMetadata describes a SKILL.md written and verified by AtomicWriteAndVerifySkill.
type SavedSkillMetadata struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Dir         string `json:"dir"`
	SkillMD     string `json:"skill_md"`
	Updated     bool   `json:"updated"`
	Enabled     bool   `json:"enabled"`
}

// WriteOptions configures AtomicWriteAndVerifySkill.
type WriteOptions struct {
	PrimarySkillsRoot string
	AllRoots          []string
	// Action is the suggestion's confirmed action ("create" or "update").
	Action string
	// TargetSkillID is the suggestion's confirmed target skill_id (required when Action == ActionUpdate).
	TargetSkillID string
	SkillID       string
	Content       string
	// Redactor applies guard + JSON sensitive KV redaction prior to writing SKILL.md (defaults to
	// enabled guard.Redactor when nil).
	Redactor *guard.Redactor
	// VerifyHook is an optional post-write check (used by tests to verify rollback on load failure).
	VerifyHook func(loaded skills.Skill) error
}

// CommittedWrite holds a written and discovery-verified SKILL.md along with a Rollback closure so
// the caller can roll back the filesystem mutation if a subsequent step (enabling or DB commit) fails.
type CommittedWrite struct {
	Skill    SavedSkillMetadata
	Rollback func() error
}

// AtomicWriteAndVerifySkill revalidates (SkillID, Content), enforces Action ("create" refuses any
// pre-existing skill_id; "update" writes only the confirmed TargetSkillID), ensures the target is
// strictly inside PrimarySkillsRoot and never overwrites a symlink or read-only/bundled/plugin skill,
// atomically writes <PrimarySkillsRoot>/<SkillID>/SKILL.md via temp+rename (keeping backup bytes on
// update), and refreshes discovery via skills.Discover + skills.LoadFrontmatter. On discovery/load
// failure it rolls back automatically before returning an error.
func AtomicWriteAndVerifySkill(opts WriteOptions) (CommittedWrite, error) {
	primaryRoot := strings.TrimSpace(opts.PrimarySkillsRoot)
	if primaryRoot == "" {
		return CommittedWrite{}, errors.New("primary skills root is not configured")
	}
	primaryRoot = filepath.Clean(primaryRoot)

	action := strings.TrimSpace(opts.Action)
	if action != ActionCreate && action != ActionUpdate {
		return CommittedWrite{}, fmt.Errorf("invalid skill write action %q", opts.Action)
	}

	validated, err := SanitizeRedactAndValidateSkillMD(opts.SkillID, opts.Content, opts.Redactor)
	if err != nil {
		return CommittedWrite{}, err
	}

	if action == ActionUpdate {
		targetID := strings.TrimSpace(opts.TargetSkillID)
		if err := ValidateSkillID(targetID); err != nil {
			return CommittedWrite{}, fmt.Errorf("invalid confirmed target skill_id %q: %w", opts.TargetSkillID, err)
		}
		if validated.SkillID != targetID {
			return CommittedWrite{}, fmt.Errorf("cannot retarget update suggestion from %q to %q", targetID, validated.SkillID)
		}
	}

	roots := append([]string(nil), opts.AllRoots...)
	if len(roots) == 0 {
		roots = []string{primaryRoot}
	}

	// Refuse colliding with a non-writable skill in secondary/bundled/plugin roots, and for create
	// also refuse colliding with any already-discovered skill under primaryRoot.
	discoveredBefore, _ := skills.Discover(skills.DiscoverOptions{Roots: roots})
	for _, existing := range discoveredBefore {
		if strings.EqualFold(strings.TrimSpace(existing.ID), validated.SkillID) {
			if !IsWritableUserSkill(primaryRoot, existing) {
				return CommittedWrite{}, fmt.Errorf("skill %q is read-only or managed outside the primary user skills directory", validated.SkillID)
			}
			if action == ActionCreate {
				return CommittedWrite{}, fmt.Errorf("cannot create skill %q: skill already exists under primary skills root", validated.SkillID)
			}
		}
	}

	if rootInfo, err := os.Lstat(primaryRoot); err == nil {
		if rootInfo.Mode()&fs.ModeSymlink != 0 {
			// Primary root itself may be inside a symlinked temp dir on macOS (/var -> /private/var),
			// which is fine; ensure it resolves to a directory.
			if statInfo, statErr := os.Stat(primaryRoot); statErr != nil || !statInfo.IsDir() {
				return CommittedWrite{}, errors.New("primary skills root is not a directory")
			}
		} else if !rootInfo.IsDir() {
			return CommittedWrite{}, errors.New("primary skills root is not a directory")
		}
	}
	if err := os.MkdirAll(primaryRoot, 0o755); err != nil {
		return CommittedWrite{}, err
	}

	skillDir := filepath.Join(primaryRoot, validated.SkillID)
	rel, err := filepath.Rel(primaryRoot, skillDir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || strings.ContainsRune(rel, filepath.Separator) {
		return CommittedWrite{}, fmt.Errorf("unsafe skill path for %q", validated.SkillID)
	}

	dirExisted := false
	if dirInfo, err := os.Lstat(skillDir); err == nil {
		if action == ActionCreate {
			return CommittedWrite{}, fmt.Errorf("cannot create skill %q: skill already exists under primary skills root", validated.SkillID)
		}
		if dirInfo.Mode()&fs.ModeSymlink != 0 || !dirInfo.IsDir() {
			return CommittedWrite{}, fmt.Errorf("skill path %q cannot be a symlink or file", validated.SkillID)
		}
		if dirInfo.Mode().Perm()&0o200 == 0 {
			return CommittedWrite{}, fmt.Errorf("skill directory %q is read-only", validated.SkillID)
		}
		dirExisted = true
	} else if !errors.Is(err, fs.ErrNotExist) {
		return CommittedWrite{}, err
	} else if action == ActionUpdate {
		return CommittedWrite{}, fmt.Errorf("cannot update skill %q: skill does not exist under primary skills root", validated.SkillID)
	}

	skillMDPath := filepath.Join(skillDir, "SKILL.md")
	fileExisted := false
	var (
		backupBytes []byte
		filePerm    fs.FileMode = 0o644
	)
	if dirExisted {
		if mdInfo, err := os.Lstat(skillMDPath); err == nil {
			if mdInfo.Mode()&fs.ModeSymlink != 0 || !mdInfo.Mode().IsRegular() {
				return CommittedWrite{}, fmt.Errorf("existing SKILL.md for %q is not a regular file", validated.SkillID)
			}
			if mdInfo.Mode().Perm()&0o200 == 0 {
				return CommittedWrite{}, fmt.Errorf("existing SKILL.md for %q is read-only", validated.SkillID)
			}
			backupBytes, err = os.ReadFile(skillMDPath)
			if err != nil {
				return CommittedWrite{}, err
			}
			filePerm = mdInfo.Mode().Perm()
			fileExisted = true
		} else if errors.Is(err, fs.ErrNotExist) {
			return CommittedWrite{}, fmt.Errorf("cannot update skill %q: existing SKILL.md does not exist", validated.SkillID)
		} else {
			return CommittedWrite{}, err
		}
	} else {
		if err := os.Mkdir(skillDir, 0o755); err != nil {
			if errors.Is(err, fs.ErrExist) {
				return CommittedWrite{}, fmt.Errorf("cannot create skill %q: skill already exists under primary skills root", validated.SkillID)
			}
			return CommittedWrite{}, err
		}
	}

	rollback := func() error {
		if fileExisted {
			return atomicWriteFile(skillDir, skillMDPath, backupBytes, filePerm)
		}
		removeErr := os.Remove(skillMDPath)
		if errors.Is(removeErr, fs.ErrNotExist) {
			removeErr = nil
		}
		if !dirExisted {
			_ = os.Remove(skillDir)
		}
		return removeErr
	}

	if err := atomicWriteFile(skillDir, skillMDPath, []byte(validated.Content), filePerm); err != nil {
		_ = rollback()
		return CommittedWrite{}, err
	}

	// Refresh discovery and verify SKILL.md loads cleanly.
	discoveredAfter, err := skills.Discover(skills.DiscoverOptions{Roots: roots})
	if err != nil {
		_ = rollback()
		return CommittedWrite{}, fmt.Errorf("refresh skill discovery: %w", err)
	}
	var matched *skills.Skill
	for i := range discoveredAfter {
		if strings.EqualFold(strings.TrimSpace(discoveredAfter[i].ID), validated.SkillID) {
			matched = &discoveredAfter[i]
			break
		}
	}
	if matched == nil || !sameCleanPath(matched.Dir, skillDir) {
		_ = rollback()
		return CommittedWrite{}, fmt.Errorf("written skill %q was not discovered under primary skills root", validated.SkillID)
	}
	loaded, err := skills.LoadFrontmatter(*matched, maxSkillMDBytes)
	if err != nil {
		_ = rollback()
		return CommittedWrite{}, fmt.Errorf("load written SKILL.md frontmatter: %w", err)
	}
	if strings.TrimSpace(loaded.Name) == "" || strings.TrimSpace(loaded.Description) == "" {
		_ = rollback()
		return CommittedWrite{}, errors.New("loaded SKILL.md is missing name or description")
	}
	if opts.VerifyHook != nil {
		if err := opts.VerifyHook(loaded); err != nil {
			_ = rollback()
			return CommittedWrite{}, err
		}
	}

	return CommittedWrite{
		Skill: SavedSkillMetadata{
			ID:          validated.SkillID,
			Name:        strings.TrimSpace(loaded.Name),
			Description: strings.TrimSpace(loaded.Description),
			Dir:         skillDir,
			SkillMD:     skillMDPath,
			Updated:     fileExisted,
		},
		Rollback: rollback,
	}, nil
}

func atomicWriteFile(dir, targetPath string, data []byte, perm fs.FileMode) error {
	tmp, err := os.CreateTemp(dir, ".SKILL.md.*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, targetPath)
}
