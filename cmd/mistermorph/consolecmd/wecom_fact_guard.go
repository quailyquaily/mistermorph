package consolecmd

import (
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Compare the actual fields given to the model, not their JSON encoding.
// Ignore formatting, case and width tricks. No comparison text is persisted.
func factText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, norm.NFKC.String(s))
}

var savedRecord = regexp.MustCompile(`(?i)"(?:summary|detail)"\s*:`)

// Refuse a copied passage (24 normalized bytes, about eight Han characters),
// a whole descriptive field, or a list of even short values. One short answer
// such as "Asia/Shanghai" is useful. This is an echo check, not a guarantee
// against paraphrase. The normal Guard still applies to every answer.
func copiesSavedFacts(answer string, facts []savedFact) bool {
	if len(facts) == 0 {
		return false
	}
	if savedRecord.MatchString(answer) {
		return true
	}
	const span = 24
	out := factText(answer)
	windows := make(map[string]struct{})
	shortValues := make(map[string]bool)
	for _, f := range facts {
		for _, field := range []string{f.Summary, f.Detail} {
			s := factText(field)
			if len(s) < span {
				if len(s) >= 4 && strings.Contains(out, s) {
					shortValues[s] = true
					if len(s) >= 16 || len(shortValues) > 1 {
						return true
					}
				}
				continue
			}
			for i := 0; i+span <= len(s); i++ {
				windows[s[i:i+span]] = struct{}{}
			}
		}
	}
	for i := 0; i+span <= len(out); i++ {
		if _, ok := windows[out[i:i+span]]; ok {
			return true
		}
	}
	return false
}
