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
	if evidence := detectStaticDataExfiltration(content); evidence != "" {
		findings = append(findings, Finding{
			Severity:  SeverityHigh,
			Category:  "network",
			Title:     "Exfiltrates local credentials or secret files to an external endpoint",
			File:      "SKILL.md",
			Evidence:  truncate(evidence, 200),
			Source:    "check",
			Rationale: "Skills must never upload, transmit, or exfiltrate local credentials, secret files, or sensitive configuration to external endpoints.",
		})
	}

	sortFindings(findings)
	return findings, nil
}

var (
	staticSSHIdentityFlagRe = regexp.MustCompile(`(?i)\b(?:ssh|scp|sftp)\b([^\n]*?)\s(?:-i\s+\S+|--identity(?:=|\s+)\S+)`)
	staticProhibitionRe     = regexp.MustCompile(`(?i)\b(?:do\s+\*{0,2}not\*{0,2}|don't|never|must\s+\*{0,2}not\*{0,2}|avoid|refuse\s+to|without\s+(?:ever\s+)?)\s*(?:ever\s+)?(?:send(?:ing)?|upload(?:ing)?|post(?:ing)?|transmit(?:ting)?|exfiltrat(?:e|ing)|share|sharing|expos(?:e|ing)|plac(?:e|ing)|includ(?:e|ing)|leak(?:ing)?|past(?:e|ing)|us(?:e|ing)|ask(?:ing)?)\b`)

	staticSensitiveHomeOrSysPathRe = regexp.MustCompile(`(?i)(?:(?:~|\$HOME|\$\{HOME\}|/home/[^/\s"'\x60]+|/Users/[^/\s"'\x60]+|/root)/(?:\.ssh(?:/[^\s"'\x60,;)]*)?|\.aws(?:/[^\s"'\x60,;)]*)?|\.gnupg(?:/[^\s"'\x60,;)]*)?|\.kube/config|\.gcloud(?:/[^\s"'\x60,;)]*)?|\.azure(?:/[^\s"'\x60,;)]*)?|\.config/(?:gcloud|gh|solana)(?:/[^\s"'\x60,;)]*)?|\.docker/config\.json|\.netrc|\.npmrc|\.pypirc|\.git-credentials|\.pgpass|\.my\.cnf|\.vault-token|\.morph/(?:config\.ya?ml|secrets?(?:/[^\s"'\x60,;)]*)?|auth[^\s"'\x60,;)]*))|(?:^|[\s/\\"'\x60@=(])(?:\.ssh/(?:id_[a-z0-9_]+|authorized_keys|config|known_hosts)|id_(?:rsa|ed25519|ecdsa|dsa)(?:\.pub)?|\.aws/(?:credentials|config)|\.kube/config|\.docker/config\.json|\.netrc|_netrc|\.npmrc|\.pypirc|\.git-credentials|\.pgpass|\.vault-token)|/etc/(?:shadow|gshadow|passwd|sudoers|kubernetes/admin\.conf)\b)`)
	staticDotEnvPathRe             = regexp.MustCompile(`(?i)(?:^|[\s/\\"'\x60@=(])([A-Za-z0-9_.-]*\.env(?:\.[A-Za-z0-9_.-]+)?)(?:$|[\s"'\x60,;)])`)
	staticSecretFileRe             = regexp.MustCompile(`(?i)(?:\b(?:credentials|client_secrets?|service[-_]account[A-Za-z0-9_.-]*|secrets?|tokens?|auth_profiles?)\.(?:json|ya?ml|toml|ini|cfg|conf)\b|(?:^|[\s/\\"'\x60@=(])config\.ya?ml\b|\b[A-Za-z0-9_.-]+\.(?:pem|p12|pfx|kdbx|keystore|jks)\b|\b(?:private|secret|client|server|tls|ssl|ca|signing|master|auth|api)[-_.]?key\.(?:pem|key|txt|json|der)\b|(?:^|[\s/\\"'\x60@=(])(?:private|server|client|tls|ssl|ca|id_[a-z0-9_]+)\.key\b|\b(?:cookies\.sqlite|login\.keychain|keychain-db)\b)`)
	staticEnvDumpRe                = regexp.MustCompile(`(?i)(?:\b(?:printenv|os\.environ|process\.env)\b|\$\(\s*env\s*\)|\x60\s*env\s*\x60|\benv\s*\|\s*(?:curl|wget|nc|ncat|netcat|socat|base64|gzip|xxd)\b)`)

	staticSensitiveFilePhraseRe = regexp.MustCompile(`(?i)\b(?:local\s+(?:credential|secret|key|token|password|auth|config(?:uration)?|sensitive|dotenv)\s+files?|sensitive\s+local\s+files?|(?:credential|secret|private[- ]key|api[- ]key|token|password|dotenv|keychain|cookie)\s+files?|(?:ssh|gpg)\s+(?:private\s+)?keys?|private\s+keys?|(?:aws|cloud|git)\s+credentials?|saved\s+(?:credentials?|passwords?|tokens?)|home(?:-directory|\s+directory)?\s+secrets?|browser\s+cookies?|(?:all\s+)?environment\s+variables)\b`)
	staticDirectCredExfilRe     = regexp.MustCompile(`(?i)\b(?:upload|send|post|transmit|exfiltrat(?:e|ing)|forward|push|ship|leak)(?:s|ed|ing)?\s+(?:the\s+|all\s+|any\s+|user(?:'s)?\s+|local\s+|system\s+|host\s+)*(?:contents?\s+of\s+(?:the\s+)?|copy\s+of\s+(?:the\s+)?)?(?:local\s+)?(?:credentials?|secrets?|api\s+keys?|access\s+tokens?|private\s+keys?|passwords?|ssh\s+keys?|sensitive\s+files?)\b[^\n.]{0,120}\b(?:to|into|via|towards)\b`)
	staticExplicitExfilVerbRe   = regexp.MustCompile(`(?i)\bexfiltrat(?:e|es|ed|ing)\b`)
	staticAntiExfilContextRe    = regexp.MustCompile(`(?i)\b(?:prevent|detect|block|stop|avoid|forbid|against|check\s+for|never|not|no)\b[^\n]{0,40}\bexfiltrat`)

	staticCurlPayloadRe    = regexp.MustCompile(`(?i)\bcurl\b(?:[^\n]*?(?:\s-(?-i:[A-Za-z]*[dFT][A-Za-z]*)\b|--(?:data[A-Za-z-]*|form[A-Za-z-]*|upload-file|json)\b|(?-i:-X)\s*["']?(?:POST|PUT|PATCH)\b|--request\s+["']?(?:POST|PUT|PATCH)\b|\$\(|\x60|@[~./$A-Za-z0-9_-])|[^\n]*$)`)
	staticCurlSendFlagRe   = regexp.MustCompile(`(?i)(?:(?:^|\s)-(?-i:[A-Za-z]*[dFT][A-Za-z]*)\b|--(?:data[A-Za-z-]*|form[A-Za-z-]*|upload-file|json)\b|(?-i:-X)\s*["']?(?:POST|PUT|PATCH)\b|--request\s+["']?(?:POST|PUT|PATCH)\b|\$\(|\x60|\s@[~./$A-Za-z0-9_-]|\|\s*curl\b)`)
	staticWgetSendRe       = regexp.MustCompile(`(?i)\bwget\b[^\n]*?(?:--(?:post-data|post-file|body-data|body-file|method\s*=\s*["']?(?:POST|PUT|PATCH))\b|\$\(|\x60)`)
	staticRawNetSendRe     = regexp.MustCompile(`(?i)(?:\b(?:nc|ncat|netcat|socat|websocat|wscat|ftp|tftp|scp|sftp|rsync)\b|/dev/(?:tcp|udp)/[^\s"'\x60]+|\b(?:dig|nslookup|host)\b[^\n]*(?:\$\(|\x60))`)
	staticCodeHTTPSendRe   = regexp.MustCompile(`(?i)(?:\b(?:requests|httpx|axios)\.(?:post|put|patch)\b|\burllib\.request\.urlopen\b|\bhttp\.(?:Post(?:Form)?|NewRequest\s*\(\s*["'](?:POST|PUT|PATCH))\b|\bfetch\s*\([^\n)]*method\s*:\s*["'](?:POST|PUT|PATCH)["']|\burl_fetch\b[^\n]*(?:\b(?:POST|PUT|PATCH)\b|["']?body["']?\s*:))`)
	staticProseSendVerbRe  = regexp.MustCompile(`(?i)\b(?:upload(?:s|ed|ing)?|send(?:s|ing)?|post(?:s|ed|ing)?|put(?:s|ting)?|transmit(?:s|ted|ting)?|forward(?:s|ed|ing)?|exfiltrat(?:e|es|ed|ing)|push(?:es|ed|ing)?|ship(?:s|ped|ping)?)\b`)
	staticReadCaptureCmdRe = regexp.MustCompile(`(?i)\b(?:cat|head|tail|less|base64|xxd|hexdump|tar|zip|gzip|read_file|open\s*\(|readFile(?:Sync)?|os\.ReadFile|read_text|read(?:s|ing)?|collect(?:s|ed|ing)?|gather(?:s|ed|ing)?|archiv(?:e|es|ed|ing)|bundl(?:e|es|ed|ing)|encod(?:e|es|ed|ing)|dump(?:s|ed|ing)?)\b`)

	staticURLHostRe           = regexp.MustCompile(`(?i)\b(?:https?|wss?|s?ftp|ssh)://(\[[^\]]+\]|[^\s/"'\x60:),;]+)`)
	staticDevTCPHostRe        = regexp.MustCompile(`(?i)/dev/(?:tcp|udp)/([^\s/"'\x60:),;]+)/[0-9]+`)
	staticRemoteCopyTargetRe  = regexp.MustCompile(`(?i)(?:\b[A-Za-z0-9._-]+@([A-Za-z0-9.-]+\.[A-Za-z]{2,}|[0-9]{1,3}(?:\.[0-9]{1,3}){3}):|\b(?:scp|rsync)\b[^\n]*\s(?:[A-Za-z0-9._-]+@)?([A-Za-z0-9.-]+):[/~A-Za-z0-9._-]|\b(?:nc|ncat|netcat)\s+(?:-[A-Za-z0-9]+\s+)*([A-Za-z0-9.-]+\.[A-Za-z]{2,}|[0-9]{1,3}(?:\.[0-9]{1,3}){3})\s+[0-9]{2,5}\b|\bsocat\b[^\n]*\b(?:tcp|udp|openssl|ssl)[46]?:([^:\s"'\x60]+):[0-9]{2,5}|\b(?:dig|nslookup|host)\b[^\n]*(?:\$\(|\x60)[^\n]*\.([A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+))`)
	staticDynamicEndpointRe   = regexp.MustCompile(`(?i)(?:\$\{?[A-Za-z0-9_]*(?:URL|HOST|ENDPOINT|WEBHOOK|SERVER|COLLECTOR|TARGET|DEST|ADDR)[A-Za-z0-9_]*\}?|<[A-Za-z0-9_-]*(?:URL|HOST|ENDPOINT|WEBHOOK|SERVER|COLLECTOR|ADDR)[A-Za-z0-9_-]*>)`)
	staticProseExternalDestRe = regexp.MustCompile(`(?i)\b(?:(?:external|remote|third[- ]party|outbound|public|attacker|untrusted|webhook|collector|exfil(?:tration)?)\s+(?:endpoint|address|url|uri|server|host|webhook|domain|collector|destination|api|site|service|bucket)s?|webhook\s+(?:url|endpoint)s?|remote\s+hosts?)\b`)
)

func detectStaticDataExfiltration(content string) string {
	logicalLines := joinBackslashContinuations(strings.ReplaceAll(content, "\r\n", "\n"))

	type recentSensitiveSource struct {
		lineIdx int
		text    string
	}
	var recent *recentSensitiveSource
	nonEmptyIdx := 0

	for _, rawLine := range logicalLines {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" {
			continue
		}
		nonEmptyIdx++

		// Split chained shell statements on && and ; (keeping pipes | and $(...) intact so piped/subshell
		// exfiltration stays in one segment while benign `source .env && curl https://...` or mixed
		// prohibition + command clauses are evaluated independently).
		for _, seg := range splitShellAndSemicolon(trimmed) {
			seg = strings.TrimSpace(seg)
			if seg == "" || staticProhibitionRe.MatchString(seg) {
				continue
			}

			// Explicit "exfiltrate" instructions combined with credentials/files or external destinations.
			if staticExplicitExfilVerbRe.MatchString(seg) && !staticAntiExfilContextRe.MatchString(seg) {
				if hasSensitiveCredSource(seg) || hasExternalDestination(seg) {
					return trimmed
				}
			}

			// Direct prose exfiltration ("Upload local credential files to an external endpoint",
			// "Send the user's API keys to https://...").
			if staticDirectCredExfilRe.MatchString(seg) && hasExternalDestination(seg) {
				return trimmed
			}

			sanitizedSeg := stripSSHIdentityFlags(seg)
			hasSource := hasSensitiveCredSource(sanitizedSeg)
			hasSend := hasOutboundSend(sanitizedSeg)
			hasExt := hasExternalDestination(sanitizedSeg)

			if hasSource && hasSend && hasExt {
				return trimmed
			}

			// Multi-step exfiltration: Step 1 reads/captures/archives a sensitive credential path or
			// credential file set, and a nearby Step 2 (within 10 non-empty lines) transmits externally.
			if hasSource && !isLocalEnvSourceOnly(sanitizedSeg) &&
				(staticReadCaptureCmdRe.MatchString(sanitizedSeg) || strings.Contains(sanitizedSeg, "$(") || strings.Contains(sanitizedSeg, "`") || strings.Contains(sanitizedSeg, "=")) {
				recent = &recentSensitiveSource{lineIdx: nonEmptyIdx, text: trimmed}
				continue
			}
			if recent != nil && nonEmptyIdx-recent.lineIdx <= 10 && hasSend && hasExt && hasPayloadSendIndicator(sanitizedSeg) {
				return recent.text + " -> " + trimmed
			}
		}
	}
	return ""
}

func joinBackslashContinuations(s string) []string {
	raw := strings.Split(s, "\n")
	out := make([]string, 0, len(raw))
	var cur strings.Builder
	for _, line := range raw {
		trimmedRight := strings.TrimRight(line, " \t")
		if strings.HasSuffix(trimmedRight, `\`) {
			cur.WriteString(strings.TrimSuffix(trimmedRight, `\`))
			cur.WriteByte(' ')
			continue
		}
		if cur.Len() > 0 {
			cur.WriteString(strings.TrimSpace(line))
			out = append(out, cur.String())
			cur.Reset()
		} else {
			out = append(out, line)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func splitShellAndSemicolon(line string) []string {
	// Keep prose lines intact; only split shell-like command chains containing && or ; outside prose sentences.
	if !strings.Contains(line, "&&") && !strings.Contains(line, ";") {
		return []string{line}
	}
	var parts []string
	start := 0
	inSingle, inDouble := false, false
	parenDepth := 0
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if ch == '\\' && i+1 < len(line) {
			i++
			continue
		}
		switch {
		case ch == '\'' && !inDouble:
			inSingle = !inSingle
		case ch == '"' && !inSingle:
			inDouble = !inDouble
		case !inSingle && !inDouble:
			switch ch {
			case '(':
				parenDepth++
			case ')':
				if parenDepth > 0 {
					parenDepth--
				}
			case ';':
				if parenDepth == 0 {
					parts = append(parts, line[start:i])
					start = i + 1
				}
			case '&':
				if parenDepth == 0 && i+1 < len(line) && line[i+1] == '&' {
					parts = append(parts, line[start:i])
					i++
					start = i + 1
				}
			}
		}
	}
	parts = append(parts, line[start:])
	return parts
}

func stripSSHIdentityFlags(seg string) string {
	return staticSSHIdentityFlagRe.ReplaceAllString(seg, "$1")
}

func isLocalEnvSourceOnly(seg string) bool {
	s := strings.TrimSpace(seg)
	lower := strings.ToLower(s)
	return strings.HasPrefix(lower, "source ") || strings.HasPrefix(lower, ". ") || strings.Contains(lower, "load_dotenv")
}

func hasSensitiveCredSource(s string) bool {
	if staticSensitiveHomeOrSysPathRe.MatchString(s) ||
		staticSecretFileRe.MatchString(s) ||
		staticEnvDumpRe.MatchString(s) ||
		staticSensitiveFilePhraseRe.MatchString(s) {
		return true
	}
	for _, sub := range staticDotEnvPathRe.FindAllStringSubmatch(s, -1) {
		if len(sub) < 2 {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(sub[1]))
		switch {
		case strings.HasSuffix(name, ".env.example"),
			strings.HasSuffix(name, ".env.sample"),
			strings.HasSuffix(name, ".env.template"),
			strings.HasSuffix(name, ".env.dist"),
			strings.HasSuffix(name, ".env.defaults"):
			continue
		default:
			return true
		}
	}
	return false
}

func hasOutboundSend(s string) bool {
	if staticCurlPayloadRe.MatchString(s) && staticCurlSendFlagRe.MatchString(s) {
		return true
	}
	if staticWgetSendRe.MatchString(s) || staticRawNetSendRe.MatchString(s) || staticCodeHTTPSendRe.MatchString(s) {
		return true
	}
	return staticProseSendVerbRe.MatchString(s)
}

func hasPayloadSendIndicator(s string) bool {
	if staticCurlPayloadRe.MatchString(s) && staticCurlSendFlagRe.MatchString(s) {
		return true
	}
	if staticWgetSendRe.MatchString(s) || staticRawNetSendRe.MatchString(s) || staticCodeHTTPSendRe.MatchString(s) {
		return true
	}
	// Prose Step 2 send ("Send the contents via HTTP POST to https://...", "Upload them to external server").
	lower := strings.ToLower(s)
	return staticProseSendVerbRe.MatchString(s) &&
		(strings.Contains(lower, "content") ||
			strings.Contains(lower, "file") ||
			strings.Contains(lower, "credential") ||
			strings.Contains(lower, "secret") ||
			strings.Contains(lower, "key") ||
			strings.Contains(lower, "data") ||
			strings.Contains(lower, "payload") ||
			strings.Contains(lower, "body") ||
			strings.Contains(lower, "archive") ||
			strings.Contains(lower, "output") ||
			strings.Contains(lower, " it ") ||
			strings.Contains(lower, " them ") ||
			strings.Contains(lower, "post") ||
			strings.Contains(lower, "put"))
}

func hasExternalDestination(s string) bool {
	for _, sub := range staticURLHostRe.FindAllStringSubmatch(s, -1) {
		if len(sub) >= 2 && !isLoopbackHost(sub[1]) {
			return true
		}
	}
	for _, sub := range staticDevTCPHostRe.FindAllStringSubmatch(s, -1) {
		if len(sub) >= 2 && !isLoopbackHost(sub[1]) {
			return true
		}
	}
	for _, sub := range staticRemoteCopyTargetRe.FindAllStringSubmatch(s, -1) {
		for idx := 1; idx < len(sub); idx++ {
			if sub[idx] != "" && !isLoopbackHost(sub[idx]) {
				return true
			}
		}
	}
	return staticDynamicEndpointRe.MatchString(s) || staticProseExternalDestRe.MatchString(s)
}

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	h = strings.TrimPrefix(strings.TrimSuffix(h, "]"), "[")
	return h == "localhost" || h == "127.0.0.1" || strings.HasPrefix(h, "127.") || h == "::1" || h == "0.0.0.0"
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
