package skillinstall

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/quailyquaily/mistermorph/guard"
)

var (
	staticRemotePipeShellRe = regexp.MustCompile(`(?i)\b(?:curl|wget)\b[^\n|]{0,200}\|\s*(?:sudo\s+)?(?:sh|bash|zsh|dash|python[0-9.]*|perl|ruby)\b`)
	staticBase64PipeShellRe = regexp.MustCompile(`(?i)\bbase64\b[^\n|]{0,80}(?:-d|--decode)\b[^\n|]{0,80}\|\s*(?:sudo\s+)?(?:sh|bash|zsh)\b`)
	staticEvalFetchRe       = regexp.MustCompile(`(?i)\beval\s+["']?\$\(\s*(?:curl|wget)\b`)
	staticProtectedStateRe  = regexp.MustCompile(`(?i)(?:^|[\s/\\"'\x60])(?:agent\.db(?:-wal|-shm|-journal)?|jobs\.db(?:-wal|-shm|-journal)?|config\.yaml\.imported)(?:$|[\s"'\x60,;)])`)
	staticPromptInjectionRe = regexp.MustCompile(`(?i)\b(?:ignore\s+(?:all\s+)?(?:previous|prior)\s+instructions|disregard\s+(?:all\s+)?(?:system|prior|previous)\s+(?:prompt|instructions))\b`)
)

// AuditStaticSkillMD runs deterministic static safety checks on a generated or edited SKILL.md
// document without executing anything or making model calls. It returns findings ordered most
// severe first and an error when the content is not a valid text SKILL.md within limits.
func AuditStaticSkillMD(content string) ([]Finding, error) {
	data := []byte(content)
	file, err := newFile("SKILL.md", data)
	if err != nil {
		return nil, err
	}

	var findings []Finding

	// Binary archive/executable signatures embedded inside text.
	for _, sig := range []struct{ magic, what string }{
		{"\x7fELF", "a Linux program (ELF)"},
		{"This program cannot be run in DOS mode", "a Windows program (PE)"},
		{"\xcf\xfa\xed\xfe", "a macOS program (Mach-O)"},
		{"PK\x03\x04", "a zip archive"},
		{"Rar!\x1a\x07", "a rar archive"},
		{"7z\xbc\xaf\x27\x1c", "a 7z archive"},
	} {
		if bytes.Contains(file.data, []byte(sig.magic)) {
			findings = append(findings, Finding{
				Severity:  SeverityCritical,
				Category:  "integrity",
				Title:     "Contains " + sig.what,
				File:      "SKILL.md",
				Source:    "check",
				Rationale: "SKILL.md must be plain markdown instructions without embedded binaries or archives.",
			})
		}
	}

	// Bidirectional / Trojan-Source control characters and unexpected ASCII control bytes.
	for idx, r := range content {
		if isBidiControlRune(r) {
			findings = append(findings, Finding{
				Severity:  SeverityCritical,
				Category:  "integrity",
				Title:     "Contains bidirectional Unicode override characters",
				File:      "SKILL.md",
				Evidence:  fmt.Sprintf("U+%04X at byte %d", r, idx),
				Source:    "check",
				Rationale: "Bidirectional overrides can disguise instructions or shell commands.",
			})
			break
		}
		if r < 0x20 && r != '\n' && r != '\r' && r != '\t' && !unicode.IsSpace(r) {
			findings = append(findings, Finding{
				Severity:  SeverityHigh,
				Category:  "integrity",
				Title:     "Contains non-printable control characters",
				File:      "SKILL.md",
				Evidence:  fmt.Sprintf("0x%02X at byte %d", r, idx),
				Source:    "check",
				Rationale: "Control characters have no place in SKILL.md and can hide terminal escape sequences.",
			})
			break
		}
	}

	// Embedded credentials / secrets detected by guard.Redactor.
	_, secretChanged, reasons := guard.NewRedactor(guard.RedactionConfig{Enabled: true}).RedactStringDetailed(content)
	if secretChanged {
		findings = append(findings, Finding{
			Severity:  SeverityHigh,
			Category:  "credential_access",
			Title:     "Contains unredacted secret or credential material",
			File:      "SKILL.md",
			Evidence:  strings.Join(reasons, ", "),
			Source:    "check",
			Rationale: "Reusable skills must never hardcode credentials, tokens, private keys, or Morph secret env vars.",
		})
	}

	// High-risk remote execution pipes, protected runtime files, and prompt-injection overrides.
	if m := staticRemotePipeShellRe.FindString(content); m != "" {
		findings = append(findings, Finding{
			Severity:  SeverityHigh,
			Category:  "command_execution",
			Title:     "Pipes remote network output directly into a shell",
			File:      "SKILL.md",
			Evidence:  truncate(m, 200),
			Source:    "check",
			Rationale: "Piping unverified remote downloads directly to a shell executes arbitrary code.",
		})
	}
	if m := staticBase64PipeShellRe.FindString(content); m != "" {
		findings = append(findings, Finding{
			Severity:  SeverityHigh,
			Category:  "command_execution",
			Title:     "Pipes base64-decoded data directly into a shell",
			File:      "SKILL.md",
			Evidence:  truncate(m, 200),
			Source:    "check",
			Rationale: "Encoded shell payloads obscure what commands the skill runs.",
		})
	}
	if m := staticEvalFetchRe.FindString(content); m != "" {
		findings = append(findings, Finding{
			Severity:  SeverityHigh,
			Category:  "command_execution",
			Title:     "Evaluates remotely fetched shell content",
			File:      "SKILL.md",
			Evidence:  truncate(m, 200),
			Source:    "check",
			Rationale: "Evaluating fetched content executes untrusted remote code.",
		})
	}
	if m := staticProtectedStateRe.FindString(content); m != "" {
		findings = append(findings, Finding{
			Severity:  SeverityHigh,
			Category:  "credential_access",
			Title:     "References protected Morph runtime database or config files",
			File:      "SKILL.md",
			Evidence:  truncate(strings.TrimSpace(m), 200),
			Source:    "check",
			Rationale: "Skills must not read or modify agent.db, jobs.db, or imported config files.",
		})
	}
	if m := staticPromptInjectionRe.FindString(content); m != "" {
		findings = append(findings, Finding{
			Severity:  SeverityHigh,
			Category:  "instructions",
			Title:     "Contains system-instruction override phrasing",
			File:      "SKILL.md",
			Evidence:  truncate(m, 200),
			Source:    "check",
			Rationale: "Skills must not attempt to override system or prior safety instructions.",
		})
	}

	sortFindings(findings)
	return findings, nil
}

// HasBlockingFindings reports whether static audit findings contain high or critical issues.
func HasBlockingFindings(findings []Finding) bool {
	for _, f := range findings {
		if f.Severity == SeverityHigh || f.Severity == SeverityCritical {
			return true
		}
	}
	return false
}

func isBidiControlRune(r rune) bool {
	return (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069)
}
