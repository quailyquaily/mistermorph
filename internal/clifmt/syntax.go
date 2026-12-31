package clifmt

import (
	"fmt"
	"regexp"
	"strings"
)

var codeBlockRe = regexp.MustCompile("(?s)```(\\w*)\\n(.*?)```")

// HighlightCodeBlocks finds markdown code blocks in text and applies syntax highlighting,
// borders, and line numbers. It also handles plain code (without markdown fences) by
// auto-detecting code-like content.
func HighlightCodeBlocks(text string) string {
	if !useColor() {
		return text
	}

	// First, handle explicit markdown code blocks
	hasCodeBlocks := codeBlockRe.MatchString(text)
	if hasCodeBlocks {
		return codeBlockRe.ReplaceAllStringFunc(text, func(block string) string {
			matches := codeBlockRe.FindStringSubmatch(block)
			if len(matches) != 3 {
				return block
			}
			lang := strings.TrimSpace(matches[1])
			code := matches[2]
			highlighted := highlightCode(code, lang)
			return "\n" + wrapInBox(highlighted, lang) + "\n"
		})
	}

	// No markdown code blocks found - check if the entire text looks like code
	if looksLikeCode(text) {
		highlighted := highlightCode(text, "")
		return "\n" + wrapInBox(highlighted, "") + "\n"
	}

	return text
}

// Match strings before interpreting comment markers inside them. Each pattern
// is compiled once, with the comment syntax of its language family.
const codeTokens = `"(?:\\.|[^"\\\n])*"|'(?:\\.|[^'\\\n])*'|` + "`[^`]*`" +
	`|\b(?:0[xX][\da-fA-F_]+|0[bB][01_]+|\d[\d_]*(?:\.\d+)?(?:[eE][+-]?\d+)?)\b` +
	`|[\pL_][\pL\pN_]*`

var (
	cTokens     = regexp.MustCompile(`//[^\n]*|(?s:/\*.*?(?:\*/|\z))|` + codeTokens)
	hashTokens  = regexp.MustCompile(`#[^\n]*|` + codeTokens)
	sqlTokens   = regexp.MustCompile(`--[^\n]*|(?s:/\*.*?(?:\*/|\z))|` + codeTokens)
	plainTokens = regexp.MustCompile(codeTokens)
	patchLines  = regexp.MustCompile(`(?m)^(?:[+-]|@@).*`)
)

func highlightCode(src, language string) string {
	// Keep the code aligned with the gutter, including in diff output.
	src = strings.ReplaceAll(src, "\t", "    ")
	const (
		keyword = "\x1b[38;2;249;38;114m"
		literal = "\x1b[38;2;174;129;255m"
		quoted  = "\x1b[38;2;230;219;116m"
		comment = "\x1b[38;5;245m"
		reset   = "\x1b[0m"
	)
	tokens := cTokens
	lang := strings.ToLower(strings.TrimSpace(language))
	switch lang {
	case "diff", "udiff", "patch":
		return patchLines.ReplaceAllStringFunc(src, func(line string) string {
			switch line[0] {
			case '+':
				return "\x1b[38;5;108m" + line + reset
			case '-':
				return "\x1b[38;5;174m" + line + reset
			default:
				return "\x1b[38;5;110m" + line + reset
			}
		})
	case "sh", "shell", "bash", "zsh", "python", "py", "ruby", "rb", "r", "yaml", "yml", "toml", "dockerfile", "powershell":
		tokens = hashTokens
	case "sql", "lua":
		tokens = sqlTokens
	case "json", "html", "markdown", "md":
		tokens = plainTokens
	case "text", "txt", "plaintext":
		return src
	}
	return tokens.ReplaceAllStringFunc(src, func(token string) string {
		var color string
		switch token[0] {
		case '/', '#', '-':
			color = comment
		case '"', '\'', '`':
			color = quoted
		default:
			word := token
			if lang == "sql" {
				word = strings.ToLower(word)
			}
			switch word {
			case "true", "false", "True", "False", "None", "nil", "null", "undefined":
				color = literal
			case "as", "async", "await", "break", "case", "catch", "chan", "class", "const", "continue", "def", "default",
				"defer", "do", "done", "elif", "else", "end", "enum", "except", "export", "extends", "fi", "finally",
				"fn", "for", "from", "func", "function", "go", "if", "impl", "import", "in",
				"interface", "let", "map", "match", "mod", "mut", "new", "package", "private", "pub", "public", "range",
				"return", "select", "static", "struct", "switch", "then", "throw", "try",
				"type", "use", "var", "while", "with", "yield":
				color = keyword
			case "and", "by", "create", "delete", "group", "insert", "into",
				"join", "limit", "on", "or", "order", "set", "table", "update", "values", "where":
				if lang != "sql" {
					return token
				}
				color = keyword
			default:
				if token[0] < '0' || token[0] > '9' {
					return token
				}
				color = literal
			}
		}
		// Diff lines can be folded or displayed separately.
		return color + strings.ReplaceAll(token, "\n", reset+"\n"+color) + reset
	})
}

func wrapInBox(highlighted string, lang string) string {
	lines := strings.Split(strings.TrimRight(highlighted, "\n"), "\n")
	if len(lines) == 0 {
		return ""
	}

	header := lang
	if header == "" {
		header = "code"
	}
	showLineNumbers := true
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "diff", "udiff", "patch":
		showLineNumbers = false
	}

	gutterWidth := 0
	if showLineNumbers {
		gutterWidth = len(fmt.Sprintf("%d", len(lines)))
		if gutterWidth < 3 {
			gutterWidth = 3
		}
	}

	gray := "\x1b[38;5;245m"

	var b strings.Builder
	// Header line
	b.WriteString(gray)
	b.WriteString(header)
	b.WriteString("\x1b[0m")
	b.WriteByte('\n')

	for i, line := range lines {
		if showLineNumbers {
			b.WriteString(fmt.Sprintf("%s%*d\x1b[0m  ", gray, gutterWidth, i+1))
		}
		safe := ansiBgRe.ReplaceAllString(line, "")
		b.WriteString(safe)
		b.WriteString("\x1b[0m")
		b.WriteByte('\n')
	}

	return b.String()
}

func isMarkdownHeader(line string) bool {
	if !strings.HasPrefix(line, "#") {
		return false
	}
	// Must be "# " or "## " etc. up to 6 levels
	for i := 1; i <= 6; i++ {
		prefix := strings.Repeat("#", i) + " "
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return false
}

// looksLikeCode heuristically detects if plain text is source code.
func looksLikeCode(text string) bool {
	lines := strings.Split(text, "\n")
	if len(lines) < 2 {
		return false
	}

	codeIndicators := 0
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}

		// Skip markdown headers (e.g., # Title, ## Subtitle)
		if isMarkdownHeader(trimmed) {
			continue
		}

		// Skip Chinese-only sentences (plain text explanation)
		if isChineseSentence(trimmed) {
			continue
		}

		// High-confidence code signatures only.
		if strings.HasPrefix(trimmed, "def ") ||
			strings.HasPrefix(trimmed, "class ") ||
			strings.HasPrefix(trimmed, "import ") ||
			strings.HasPrefix(trimmed, "from ") ||
			strings.HasPrefix(trimmed, "function ") ||
			strings.HasPrefix(trimmed, "const ") ||
			strings.HasPrefix(trimmed, "let ") ||
			strings.HasPrefix(trimmed, "var ") ||
			strings.HasPrefix(trimmed, "package ") ||
			strings.HasPrefix(trimmed, "func ") ||
			strings.HasPrefix(trimmed, "struct ") ||
			strings.HasPrefix(trimmed, "type ") ||
			strings.HasPrefix(trimmed, "if ") ||
			strings.HasPrefix(trimmed, "for ") ||
			strings.HasPrefix(trimmed, "while ") ||
			strings.HasPrefix(trimmed, "return ") ||
			strings.HasPrefix(trimmed, "public ") ||
			strings.HasPrefix(trimmed, "private ") ||
			strings.HasPrefix(trimmed, "async ") ||
			strings.HasPrefix(trimmed, "await ") ||
			strings.HasPrefix(trimmed, "try ") ||
			strings.HasPrefix(trimmed, "catch ") ||
			strings.HasPrefix(trimmed, "throw ") ||
			strings.HasPrefix(trimmed, "new ") ||
			strings.HasPrefix(trimmed, "else ") ||
			strings.HasPrefix(trimmed, "elif ") ||
			strings.HasPrefix(trimmed, "print ") ||
			strings.HasPrefix(trimmed, "fmt.") ||
			strings.HasPrefix(trimmed, "#") ||
			strings.HasPrefix(trimmed, "//") ||
			strings.HasPrefix(trimmed, "/*") ||
			strings.HasSuffix(trimmed, ";") ||
			strings.HasSuffix(trimmed, "{") ||
			strings.HasSuffix(trimmed, "}") {
			codeIndicators++
		}
	}

	nonEmpty := 0
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			nonEmpty++
		}
	}
	return nonEmpty > 0 && float64(codeIndicators)/float64(nonEmpty) > 0.3
}

// isChineseSentence checks if a line is a Chinese sentence (plain text, not code).
func isChineseSentence(line string) bool {
	// Count Chinese characters and ASCII code symbols
	chineseCount := 0
	codeSymbolCount := 0
	for _, r := range line {
		if r >= 0x4e00 && r <= 0x9fff {
			chineseCount++
		}
		if strings.ContainsRune("(){}[];:=+-*/%<>!&|", r) {
			codeSymbolCount++
		}
	}
	// If mostly Chinese characters and few code symbols, it's a sentence
	if chineseCount >= 3 && codeSymbolCount == 0 {
		return true
	}
	return false
}
