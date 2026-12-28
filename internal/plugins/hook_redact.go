package plugins

import (
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/quailyquaily/mistermorph/guard"
	"mvdan.cc/sh/v3/syntax"
)

// Redaction of the free text a hook is handed (a TurnEnd's ask_summary and error).
//
// The text is whatever a coding CLI or a provider printed: prose, shell commands, JSON, JSON inside
// JSON strings, any of them cut short. No grammar covers it, so the guarantee does not rest on
// parsing. It rests on one lexical rule, the backstop, which runs last at every level:
//
//	once a sensitive key is followed by `=` or `:`, everything up to the end of that line is
//	replaced, unless what follows is a placeholder that provably ends there.
//
// The views that run before the backstop only make the result more exact. Each replaces a
// credential where the structure says it is, so the backstop finds a finished placeholder and keeps
// the rest of the line:
//
//   - the JSON view cuts the text at its unescaped double quotes, redacts the string after a
//     sensitive key, and decodes each piece that holds escapes to redact it one level down;
//   - the shell view parses the text as shell and redacts the value of a sensitive assignment or
//     `KEY=value` argument as one word, whatever quoting, escaping or expansion it holds, and goes
//     into each quoted string the same way.
//
// A view that reads the text wrongly, or not at all, costs detail and never a credential.

const (
	hookRedactedMark = "[redacted]"
	// hookOpenEnd follows a mark that stands for the rest of a line, while the text is worked on.
	// A level that redacts a quoted string or a JSON string reads only that string; when it had to
	// give up the rest of a line there, the level above must not take the quote that follows for the
	// end of the value. The mark is accepted with hookOpenEnd only at the end of a line, so the
	// level above gives up the rest of its own line too. It never leaves redactHookSensitiveText.
	hookOpenEnd        = "\uE000"
	maxHookRedactDepth = 6
	// maxHookRedactInput bounds the text the views work on. What a hook is handed is far shorter.
	maxHookRedactInput = 16 << 10
)

var (
	hookKeyTokenRe   = regexp.MustCompile(`^[A-Za-z0-9_.\-]+$`)
	hookJSONColonRe  = regexp.MustCompile(`^\s*:\s*$`)
	hookJSONScalarRe = regexp.MustCompile(`(?s)^(\s*:\s*)([^\s,}\]\[{]+)(.*)$`)
	hookUnitKVRe     = regexp.MustCompile(`^([A-Za-z0-9_.\-]+)(=|:[ \t]*)`)
	// hookCommandFieldRe names the JSON fields whose string is a command line, so a leading
	// assignment in it ends at the first space like any other shell word.
	hookCommandFieldRe = regexp.MustCompile(`(?i)^(command|cmd|script|command_?line|shell_?command|bash_?command)$`)
	// A shell's `-c` takes a command line too: `bash -lc "…"`, or ["bash","-lc","…"] in an argv.
	hookShellNameRe    = regexp.MustCompile(`(?:^|/)(?:ba|z|da|k|a)?sh$`)
	hookShellCFlagRe   = regexp.MustCompile(`^-[A-Za-z]*c$`)
	hookShellCPrefixRe = regexp.MustCompile(`(?:^|[\s/;&|(])(?:ba|z|da|k|a)?sh(?:[ \t]+-[A-Za-z]+)*[ \t]+-[A-Za-z]*c[ \t]+$`)
	hookJSONCommaRe    = regexp.MustCompile(`^\s*,\s*$`)
	hookQueryKVRe      = regexp.MustCompile("([?&])([A-Za-z0-9_.\\-\\[\\]%]{1,64})=([^&#\\s\"'<>\\\\`]*)")
	hookQueryParamRe   = regexp.MustCompile(`^&[A-Za-z0-9_.\-\[\]%]+=`)
	hookWordKVRe       = regexp.MustCompile(`^(["']?)(--?)?([A-Za-z0-9_.\-]+)([=:])`)
	hookSchemePrefixRe = regexp.MustCompile(`^(?i:bearer|basic|token|digest|api-?key|negotiate)[ \t]+`)
	hookKeySepRe       = regexp.MustCompile("([A-Za-z0-9_.\\-]+)[\\\\\"'`*\\])>]*([ \\t]*:[ \\t]*|=|[ \\t]+=[ \\t]*)")
	hookFlagRe         = regexp.MustCompile(`(^|[\s"'=(,\[])(--?[A-Za-z][A-Za-z0-9_.\-]*)([ \t]+)`)
	hookSchemeWordRe   = regexp.MustCompile(`(?i)\b(bearer|basic)([ \t]+)`)

	hookPlaceholderRes = []*regexp.Regexp{
		regexp.MustCompile(`^\[(?i:redacted)[A-Za-z_]*\]`),
		regexp.MustCompile(`^\$\{[A-Za-z_][A-Za-z0-9_]*\}`),
		regexp.MustCompile(`^\$[A-Za-z_][A-Za-z0-9_]*`),
		regexp.MustCompile(`^<[A-Za-z0-9_ .:\-]{1,64}>`),
		regexp.MustCompile(`^(?:YOUR|REPLACE)_[A-Z0-9_]+`),
		regexp.MustCompile(`^(?i:null|none|true|false)`),
		regexp.MustCompile(`^\.\.\.`),
	}
	hookNumberRe = regexp.MustCompile(`^\d+(?:\.\d+)?`)
)

func isHookSensitiveKey(key string) bool {
	if guard.IsSensitiveKey(key) {
		return true
	}
	k := strings.ToLower(strings.TrimSpace(key))
	if k == "" {
		return false
	}
	if strings.HasPrefix(k, "mister_morph_") {
		return true
	}
	n := strings.ReplaceAll(strings.ReplaceAll(k, "-", ""), "_", "")
	return strings.Contains(n, "cookie") ||
		strings.Contains(n, "passwd") ||
		strings.Contains(n, "passphrase") ||
		strings.Contains(n, "privatekey") ||
		strings.Contains(n, "accesskey") ||
		strings.Contains(n, "credential")
}

// isHookCountKey reports whether a key that reads as sensitive holds a token count, not a token.
func isHookCountKey(key string) bool {
	k := strings.ToLower(strings.Trim(key, "-"))
	n := strings.ReplaceAll(strings.ReplaceAll(k, "-", ""), "_", "")
	return strings.HasSuffix(n, "tokens") || strings.HasSuffix(n, "tokencount")
}

func isHookQuoteNoise(c byte) bool { return c == '\\' || c == '"' || c == '\'' }

func isHookBlank(c byte) bool { return c == ' ' || c == '\t' || c == '\r' }

// hookKeyPlace is what the text around a key says about where its value may end.
type hookKeyPlace struct {
	// query: the key follows `?` or `&`, a URL query parameter.
	query bool
	// jsonKey: the key is itself in double quotes, as in JSON.
	jsonKey bool
	// before is the line up to the key.
	before string
}

// insideString reports whether a double quote behind the given number of backslashes is left open
// before the key, so that the next such quote closes a string the key is in.
func (at hookKeyPlace) insideString(escapes int) bool {
	count, run := 0, 0
	for i := 0; i < len(at.before); i++ {
		switch at.before[i] {
		case '\\':
			run++
			continue
		case '"':
			if run == escapes {
				count++
			}
		}
		run = 0
	}
	return count%2 == 1
}

// hookAcceptValue reports how much of rest, the text right after a sensitive key and its
// separator, is a value with nothing to hide: a placeholder (a redaction mark, a pure variable
// reference, <NAME>, YOUR_NAME, a constant, a token count) or nothing at all, together with the
// quotes around it. It returns -1 when rest starts with anything else, or when the placeholder does
// not provably end where it seems to: `[redacted]+tail`, `${VAR}suffix`, `${VAR:-default}` and
// `"[redacted] more"` all hold more than a placeholder.
func hookAcceptValue(key, rest string, at hookKeyPlace) int {
	i := 0
	for i < len(rest) && isHookQuoteNoise(rest[i]) {
		i++
	}
	lead := rest[:i]
	p, numeric := 0, false
	for _, re := range hookPlaceholderRes {
		if n := len(re.FindString(rest[i:])); n > 0 {
			p = n
			break
		}
	}
	if p > 0 && strings.HasPrefix(rest[i+p:], hookOpenEnd) {
		if lead == "" && strings.TrimRight(rest[i+p+len(hookOpenEnd):], "\r") == "" {
			return len(rest)
		}
		return -1
	}
	if p == 0 && isHookCountKey(key) {
		if n := len(hookNumberRe.FindString(rest[i:])); n > 0 {
			p, numeric = n, true
		}
	}
	if p == 0 {
		// Nothing at all: the line ends here. A blank proves nothing, since inside a quote that
		// opened before the key it is part of the value (`'KEY= secret'`).
		if lead == "" {
			if strings.TrimRight(rest, " \t\r") == "" {
				return len(rest)
			}
			return -1
		}
		// An empty string: a quote and at once the same quote. More may be joined to it
		// (`KEY=""more`), so only a blank or the end may follow, or a JSON closer in JSON.
		if half := len(lead) / 2; len(lead)%2 == 0 && lead[:half] == lead[half:] && lead[half-1] != '\\' {
			json := at.jsonKey && lead[half-1] == '"'
			if i == len(rest) || isHookBlank(rest[i]) || (json && strings.IndexByte(",}]", rest[i]) >= 0) {
				return i
			}
		}
		return -1
	}
	j := i + p
	if !strings.HasPrefix(rest[j:], lead) {
		return -1
	}
	j += len(lead)
	trail := j
	closed := lead != ""
	for j < len(rest) && isHookQuoteNoise(rest[j]) {
		j++
		closed = true
	}
	if rest[j-1] == '\\' {
		// A backslash escapes what follows: the value goes on.
		return -1
	}
	if hookQuoteReopens(lead, rest[trail:j]) {
		return -1
	}
	if j == len(rest) || isHookBlank(rest[j]) {
		return j
	}
	c := rest[j]
	switch {
	case closed && rest[j-1] == '"' && strings.IndexByte(",}]", c) >= 0:
		// A JSON string closed, and its object or array goes on. That takes a double quote (an
		// apostrophe in prose opens what the shell view takes for a string), and a sign that the
		// text is JSON here: the key is a JSON key, or the quote closes a string that was open
		// before the key (`["env","KEY=[redacted]","x"]`).
		if lead != "" && at.jsonKey {
			return j
		}
		if escapes := strings.IndexByte(rest[trail:j], '"'); lead == "" && escapes >= 0 && at.insideString(escapes) {
			return j
		}
	case numeric && strings.IndexByte(",}]);.", c) >= 0:
		return j
	case at.query && !closed && c == '&' && hookQueryParamRe.MatchString(rest[j:]):
		// `?token=[redacted]&mode=prod`: the next parameter of the same URL query.
		return j
	case !closed && c == ';' && (j+1 == len(rest) || isHookBlank(rest[j+1])):
		// `export TOKEN=$T; run`: a command separator, with a blank after it.
		return j
	}
	return -1
}

// hookQuoteReopens reports whether the quotes after a placeholder use one kind of quote twice, the
// opening quote included. Quotes that only close are each of another kind, one per string they
// close. A repeat opens a string again, and the value goes on in it: `'$VAR'\” more'`.
func hookQuoteReopens(lead, trail string) bool {
	var seen []string
	for _, run := range []string{lead, trail} {
		start := 0
		for i := 0; i < len(run); i++ {
			if run[i] == '\\' {
				continue
			}
			kind := run[start : i+1]
			start = i + 1
			for _, s := range seen {
				if s == kind {
					return true
				}
			}
			seen = append(seen, kind)
		}
	}
	return false
}

// hookAccept is hookAcceptValue, also for a placeholder written with JSON escapes (`\u003cNAME\u003e`).
func hookAccept(key, rest string, at hookKeyPlace) int {
	n := hookAcceptValue(key, rest, at)
	if n >= 0 || !strings.Contains(rest, `\u`) {
		return n
	}
	tok := rest
	if end := strings.IndexAny(rest, " \t\r"); end >= 0 {
		tok = rest[:end]
	}
	if dec, ok := hookUnescapeJSON(tok); ok && dec != tok && hookAcceptValue(key, dec, hookKeyPlace{}) == len(dec) {
		return len(tok)
	}
	return -1
}

// hookValueWholeSafe reports whether a whole value has nothing to hide.
func hookValueWholeSafe(key, val string) bool {
	val = strings.TrimSpace(val)
	return val == "" || hookAccept(key, val, hookKeyPlace{}) == len(val)
}

// hookRedactedLike is the redaction mark in the quotes the value began with.
func hookRedactedLike(val string) string {
	if len(val) >= 2 && (val[0] == '"' || val[0] == '\'') {
		return val[:1] + hookRedactedMark + val[:1]
	}
	return hookRedactedMark
}

func clipHookRedactInput(s string) string {
	if len(s) <= maxHookRedactInput {
		return s
	}
	cut := maxHookRedactInput
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// RedactTurnText prepares an ask summary or an error for TurnEnd: the credentials it names by key
// go first, then Guard's own rules. The order matters. Guard replaces the name of a
// MISTER_MORPH_* variable and the first word of a value, quote included, and after that the text
// no longer says where the value ends (`"KEY=a b"` is left as `"[redacted_env]=[redacted] b"`).
func RedactTurnText(g *guard.Guard, s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	s = redactHookSensitiveText(s)
	if g != nil && g.Enabled() {
		s, _ = g.RedactString(s)
	}
	return s
}

// redactHookSensitiveText redacts the credentials that s names by key.
func redactHookSensitiveText(s string) string {
	s = strings.ReplaceAll(clipHookRedactInput(s), hookOpenEnd, "\uFFFD")
	for _, re := range []*regexp.Regexp{hookMarkedKeyRe, hookMarkedEnvKeyRe} {
		s = re.ReplaceAllString(s, hookMarkedKeyName+"${1}"+hookMarkedKeyEnd+"${2}")
	}
	s = strings.ReplaceAll(redactHookLevel(s, 0), hookOpenEnd, "")
	return hookMarkedKeyNameRe.ReplaceAllString(s, "[redacted${1}]")
}

// A redactor that ran before this one may have replaced a key's name and left its value, or part
// of it: Guard turns `{"MISTER_MORPH_X":"a b"}` into `{"[redacted_env]":"a b"}`. A redaction mark
// where a key stands (`[redacted_env]=`, `"[redacted]":`) is a sensitive key. For the passes it is
// written as a name they read as one, and written back after them.
const (
	hookMarkedKeyName = "MISTER_MORPH_HOOK_MARKED_KEY"
	hookMarkedKeyEnd  = "_END"
)

var (
	// `[redacted…]=` and `"[redacted…]":` for any mark; a bare `[redacted_env]:` too, since that
	// mark only ever stands for a name. A bare `[redacted]:` is prose (`Bearer [redacted]: 401`).
	hookMarkedKeyRe     = regexp.MustCompile(`\[redacted(_[a-z0-9_]{1,40})?\]((?:\\*["'])?[ \t]*=|\\*["'][ \t]*:)`)
	hookMarkedEnvKeyRe  = regexp.MustCompile(`\[redacted(_env)\]([ \t]*:)`)
	hookMarkedKeyNameRe = regexp.MustCompile(hookMarkedKeyName + `(_[a-z0-9_]{1,40})?` + hookMarkedKeyEnd)
)

func redactHookLevel(s string, depth int) string {
	if s == "" {
		return ""
	}
	if depth < maxHookRedactDepth {
		// The open ends the JSON view brings up are settled before the shell view, whose edits
		// replace whole words and would take the sign with them.
		s = extendHookOpenEnds(redactHookJSONView(s, depth))
		s = redactHookURLQueries(s)
		s = redactHookShellView(s, depth)
	}
	return redactHookBackstop(s)
}

// ---- JSON view ----

// redactHookJSONView cuts s at its unescaped double quotes. The pieces alternate between text
// inside and outside a string, though not reliably which is which in text that is not JSON, so the
// rules below ask only what a piece and its neighbours look like.
func redactHookJSONView(s string, depth int) string {
	segs := splitHookBareQuotes(s)
	changed := false
	for i, seg := range segs {
		out := seg
		if i == 0 || !hookUnitWipe(segs, i, &out) {
			out = redactHookPiece(seg, depth, i > 0)
		}
		if out != seg {
			segs[i] = out
			changed = true
		}
	}
	for i := 1; i+1 < len(segs); i++ {
		key := segs[i]
		if !hookKeyTokenRe.MatchString(key) || !isHookSensitiveKey(key) {
			continue
		}
		if hookJSONColonRe.MatchString(segs[i+1]) {
			if i+2 < len(segs) && !hookValueWholeSafe(key, segs[i+2]) {
				segs[i+2] = hookRedactedMark
				changed = true
			}
			continue
		}
		if m := hookJSONScalarRe.FindStringSubmatch(segs[i+1]); m != nil && !hookValueWholeSafe(key, m[2]) {
			segs[i+1] = m[1] + `"` + hookRedactedMark + `"` + m[3]
			changed = true
		}
	}
	if !changed {
		return s
	}
	return strings.Join(segs, `"`)
}

func splitHookBareQuotes(s string) []string {
	var segs []string
	prev, backslashes := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			backslashes++
			continue
		case '"':
			if backslashes%2 == 0 {
				segs = append(segs, s[prev:i])
				prev = i + 1
			}
		}
		backslashes = 0
	}
	return append(segs, s[prev:])
}

// hookUnitWipe handles a string that starts with a sensitive `KEY=` or `Key:`: an argv element, an
// env entry, a quoted shell argument, a header. The whole string is one value, spaces and operators
// included, so all of it goes. Only a string known to be a command line is left to be read as one.
func hookUnitWipe(segs []string, i int, out *string) bool {
	dec, encode := hookDecodeString(segs[i])
	m := hookUnitKVRe.FindStringSubmatch(dec)
	if m == nil || !isHookSensitiveKey(m[1]) {
		return false
	}
	if hookReadsAsCommand(segs, i) {
		return false
	}
	head := m[0]
	if m[2] != "=" && isHookAuthKey(m[1]) {
		head += hookSchemePrefixRe.FindString(dec[len(head):])
	}
	if !hookValueWholeSafe(m[1], dec[len(head):]) {
		*out = encode(head + hookRedactedMark)
	}
	return true
}

// hookReadsAsCommand reports whether the string at segs[i] is known to be a command line: the value
// of a field named as a command, or the argument of a shell's `-c`.
func hookReadsAsCommand(segs []string, i int) bool {
	if i >= 2 && hookJSONColonRe.MatchString(segs[i-1]) && hookCommandFieldRe.MatchString(segs[i-2]) {
		return true
	}
	if hookShellCPrefixRe.MatchString(segs[i-1]) {
		return true
	}
	return i >= 4 && hookJSONCommaRe.MatchString(segs[i-1]) && hookShellCFlagRe.MatchString(segs[i-2]) &&
		hookJSONCommaRe.MatchString(segs[i-3]) && hookShellNameRe.MatchString(segs[i-4])
}

// hookDecodeString gives the text a double-quoted string stands for, and the way to write text
// back into it. The body of a JSON string is decoded as JSON. Anything else is a shell string: an
// escape JSON does not have, such as `\$`, says so. Reading the body without decoding it is never
// right, since its backslashes are the string's own.
func hookDecodeString(body string) (string, func(string) string) {
	if dec, ok := hookUnescapeJSON(body); ok {
		return dec, hookEscapeJSON
	}
	return hookShellUnquote(body), hookShellQuote
}

// redactHookPiece redacts one piece on its own, a line at a time, one level down. A piece that may
// be a string is decoded as one (hookDecodeString), so a command in a JSON field is redacted
// exactly even when the text around it does not parse. A piece outside any quote is decoded only
// when it is the body of a JSON string: JSON that was itself printed inside a string.
//
// Reading a piece alone can only find a value shorter than it is. What is left of the value then
// stands right behind the mark, and the passes that follow on the whole text accept a mark only
// where the value provably ends.
func redactHookPiece(seg string, depth int, maybeString bool) string {
	if strings.IndexByte(seg, '\\') < 0 && !(maybeString && hookNamesSensitiveKey(seg)) {
		return seg
	}
	lines := strings.SplitAfter(seg, "\n")
	changed := false
	for i, line := range lines {
		body := strings.TrimSuffix(line, "\n")
		dec, encode := body, func(s string) string { return s }
		if maybeString {
			dec, encode = hookDecodeString(body)
		} else if json, ok := hookUnescapeJSON(body); ok {
			dec, encode = json, hookEscapeJSON
		}
		if dec == body && !(maybeString && hookNamesSensitiveKey(body)) {
			continue
		}
		if red := redactHookLevel(dec, depth+1); red != dec {
			lines[i] = encode(red) + line[len(body):]
			changed = true
		}
	}
	if !changed {
		return seg
	}
	return strings.Join(lines, "")
}

// hookNamesSensitiveKey reports whether s holds a sensitive key followed by `=` or `:`.
func hookNamesSensitiveKey(s string) bool {
	for _, loc := range hookKeySepRe.FindAllStringSubmatchIndex(s, -1) {
		if isHookSensitiveKey(s[loc[2]:loc[3]]) {
			return true
		}
	}
	return false
}

// hookUnescapeJSON undoes one level of JSON string escaping. It reports false for text that is not
// the body of a JSON string: an escape JSON does not have, such as the shell's `\ `, says the
// backslashes mean something else there, and decoding around it would join them wrongly.
func hookUnescapeJSON(s string) (string, bool) {
	if strings.IndexByte(s, '\\') < 0 {
		return s, true
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' {
			b.WriteByte(c)
			continue
		}
		if i++; i >= len(s) {
			return s, false
		}
		switch s[i] {
		case '"', '\\', '/':
			b.WriteByte(s[i])
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'u':
			r, ok := hookHex4(s[i+1:])
			if !ok {
				return s, false
			}
			b.WriteRune(r)
			i += 4
		default:
			return s, false
		}
	}
	return b.String(), true
}

func hookHex4(s string) (rune, bool) {
	if len(s) < 4 {
		return 0, false
	}
	var r rune
	for i := 0; i < 4; i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			r = r<<4 | rune(c-'0')
		case c >= 'a' && c <= 'f':
			r = r<<4 | rune(c-'a'+10)
		case c >= 'A' && c <= 'F':
			r = r<<4 | rune(c-'A'+10)
		default:
			return 0, false
		}
	}
	return r, true
}

func hookEscapeJSON(s string) string {
	quoted := marshalJSONStringNoHTML(s)
	return quoted[1 : len(quoted)-1]
}

// ---- URL queries ----

func redactHookURLQueries(s string) string {
	if !strings.ContainsAny(s, "?&") {
		return s
	}
	return hookQueryKVRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := hookQueryKVRe.FindStringSubmatch(m)
		if !isHookSensitiveKey(sub[2]) || hookValueWholeSafe(sub[2], sub[3]) {
			return m
		}
		return sub[1] + sub[2] + "=" + hookRedactedMark
	})
}

// ---- Shell view ----

type hookEdit struct {
	start, end int
	text       string
}

// redactHookShellView reads s as shell: all of it when it parses, else each line that does.
func redactHookShellView(s string, depth int) string {
	if out, ok := redactHookShellParsed(s, depth); ok {
		return out
	}
	if !strings.Contains(s, "\n") {
		return s
	}
	lines := strings.SplitAfter(s, "\n")
	for i, line := range lines {
		if out, ok := redactHookShellParsed(line, depth); ok {
			lines[i] = out
		}
	}
	return strings.Join(lines, "")
}

func redactHookShellParsed(src string, depth int) (out string, ok bool) {
	defer func() {
		if recover() != nil {
			out, ok = "", false
		}
	}()
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(src), "")
	if err != nil {
		return "", false
	}
	var edits []hookEdit
	add := func(start, end int, text string) {
		if start >= 0 && start < end && end <= len(src) {
			edits = append(edits, hookEdit{start, end, text})
		}
	}
	off := func(p syntax.Pos) int { return int(p.Offset()) }
	text := func(n syntax.Node) string {
		start, end := off(n.Pos()), off(n.End())
		if start < 0 || start > end || end > len(src) {
			return ""
		}
		return src[start:end]
	}
	// scripts are the words a shell's `-c` takes: command lines, not single values.
	scripts := map[*syntax.Word]bool{}
	syntax.Walk(file, func(n syntax.Node) bool {
		switch x := n.(type) {
		case *syntax.CallExpr:
			if len(x.Args) >= 3 && hookShellNameRe.MatchString(text(x.Args[0])) {
				for i := 1; i+1 < len(x.Args); i++ {
					if hookShellCFlagRe.MatchString(text(x.Args[i])) {
						scripts[x.Args[i+1]] = true
						break
					}
				}
			}
		case *syntax.Assign:
			// NAME=value, as a command's prefix or a declaration: the value is one word.
			if x.Name == nil || !isHookSensitiveKey(x.Name.Value) {
				break
			}
			start, end := 0, 0
			switch {
			case x.Value != nil:
				start, end = off(x.Value.Pos()), off(x.Value.End())
			case x.Array != nil:
				start, end = off(x.Array.Pos()), off(x.Array.End())
			}
			if start < end && end <= len(src) && !hookValueWholeSafe(x.Name.Value, src[start:end]) {
				add(start, end, hookRedactedLike(src[start:end]))
			}
		case *syntax.Word:
			// An argument that is KEY=value, --key=value or key:value, quoted or not.
			start, end := off(x.Pos()), off(x.End())
			if start < end && end <= len(src) && !scripts[x] {
				if red, hit := redactHookShellWord(src[start:end]); hit {
					add(start, end, red)
				}
			}
		case *syntax.DblQuoted:
			if x.Dollar {
				break
			}
			start, end := off(x.Left)+1, off(x.Right)
			if start < end && end <= len(src) {
				plain := hookShellUnquote(src[start:end])
				if red := redactHookLevel(plain, depth+1); red != plain {
					add(start, end, hookShellQuote(red))
				}
			}
		case *syntax.SglQuoted:
			if x.Dollar {
				break
			}
			start, end := off(x.Left)+1, off(x.Right)
			if start < end && end <= len(src) {
				plain := src[start:end]
				if red := redactHookLevel(plain, depth+1); red != plain {
					add(start, end, strings.ReplaceAll(red, `'`, `"`))
				}
			}
		}
		return true
	})
	if len(edits) == 0 {
		return src, true
	}
	// The widest edit wins where two overlap: a word is replaced whole, not its parts.
	sort.SliceStable(edits, func(i, j int) bool {
		if edits[i].start != edits[j].start {
			return edits[i].start < edits[j].start
		}
		return edits[i].end > edits[j].end
	})
	var b strings.Builder
	pos := 0
	for _, e := range edits {
		if e.start < pos {
			continue
		}
		b.WriteString(src[pos:e.start])
		b.WriteString(e.text)
		pos = e.end
	}
	b.WriteString(src[pos:])
	return b.String(), true
}

// redactHookShellWord redacts the value of one shell word that names a sensitive key. A word is one
// argument, so its value runs to the end of the word.
func redactHookShellWord(word string) (string, bool) {
	m := hookWordKVRe.FindStringSubmatch(word)
	if m == nil || !isHookSensitiveKey(m[3]) {
		return "", false
	}
	lead, key := m[1], m[3]
	val := word[len(m[0]):]
	if lead != "" {
		val = strings.TrimSuffix(val, lead)
	}
	keep := ""
	if m[4] == ":" {
		// `Authorization: Bearer …` in one quoted word keeps its scheme. A header name alone, or
		// with only a scheme, has its value in the next words: the backstop takes those.
		trimmed := strings.TrimLeft(val, " \t")
		keep = val[:len(val)-len(trimmed)]
		if isHookAuthKey(key) {
			keep += hookSchemePrefixRe.FindString(trimmed)
		}
		val = val[len(keep):]
	}
	if hookValueWholeSafe(key, val) {
		return "", false
	}
	if lead != "" {
		return m[0] + keep + hookRedactedMark + lead, true
	}
	return m[0] + keep + hookRedactedLike(val), true
}

func isHookAuthKey(key string) bool {
	return strings.Contains(strings.ToLower(key), "authorization")
}

// hookShellUnquote gives the text a double-quoted shell string stands for.
func hookShellUnquote(s string) string {
	if strings.IndexByte(s, '\\') < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			switch s[i+1] {
			case '"', '\\', '$', '`':
				i++
				b.WriteByte(s[i])
				continue
			case '\n':
				i++
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// hookShellQuote writes text back as the body of a double-quoted shell string.
func hookShellQuote(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 8)
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			if i+1 >= len(s) || strings.IndexByte("\"\\$`\n", s[i+1]) >= 0 {
				b.WriteString(`\\`)
			} else {
				b.WriteByte(c)
			}
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// ---- Backstop ----

// redactHookBackstop is the rule the guarantee rests on. It reads no structure.
func redactHookBackstop(s string) string {
	s = extendHookOpenEnds(s)
	s = redactHookBackstopKV(s)
	s = redactHookBackstopFlags(s)
	return redactHookBackstopSchemes(s)
}

// extendHookOpenEnds drops what follows a hookOpenEnd on its line. A level below gave up the rest
// of a line inside a string; what this level added after that string is the rest of the same value
// for all it can tell.
func extendHookOpenEnds(s string) string {
	if !strings.Contains(s, hookOpenEnd) {
		return s
	}
	lines := strings.SplitAfter(s, "\n")
	for i, line := range lines {
		if at := strings.Index(line, hookOpenEnd); at >= 0 {
			end := ""
			if strings.HasSuffix(line, "\n") {
				end = "\n"
			}
			lines[i] = line[:at+len(hookOpenEnd)] + end
		}
	}
	return strings.Join(lines, "")
}

func hookLineStart(s string, at int) int {
	return strings.LastIndexByte(s[:at], '\n') + 1
}

func hookLineEnd(s string, from int) int {
	if n := strings.IndexByte(s[from:], '\n'); n >= 0 {
		return from + n
	}
	return len(s)
}

// redactHookBackstopKV replaces what follows a sensitive key and `=` or `:` up to the end of the
// line, unless hookAcceptValue finds nothing to hide there.
func redactHookBackstopKV(s string) string {
	var b strings.Builder
	pos := 0
	for pos < len(s) {
		loc := hookKeySepRe.FindStringSubmatchIndex(s[pos:])
		if loc == nil {
			break
		}
		keyStart, keyEnd, valStart := pos+loc[2], pos+loc[3], pos+loc[1]
		key := s[keyStart:keyEnd]
		if !isHookSensitiveKey(key) {
			b.WriteString(s[pos:keyEnd])
			pos = keyEnd
			continue
		}
		lineEnd := hookLineEnd(s, valStart)
		if isHookAuthKey(key) {
			valStart += len(hookSchemePrefixRe.FindString(s[valStart:lineEnd]))
		}
		if loc[3] == loc[4] {
			next, ok, open := writeHookQuotedUnit(&b, s, pos, keyStart, valStart, key)
			if ok {
				pos = next
				continue
			}
			if open {
				// The key starts a string whose end cannot be told: no part of the line is safe.
				b.WriteString(s[pos:valStart])
				b.WriteString(hookRedactedMark)
				b.WriteString(hookOpenEnd)
				pos = hookWipeEnd(s, valStart, lineEnd)
				continue
			}
		}
		at := hookKeyPlace{
			query:   keyStart > 0 && (s[keyStart-1] == '?' || s[keyStart-1] == '&'),
			jsonKey: strings.IndexByte(s[keyEnd:pos+loc[4]], '"') >= 0,
			before:  s[hookLineStart(s, keyStart):keyStart],
		}
		if n := hookAccept(key, s[valStart:lineEnd], at); n >= 0 {
			b.WriteString(s[pos : valStart+n])
			pos = valStart + n
			continue
		}
		b.WriteString(s[pos:valStart])
		pos = writeHookWipe(&b, s, valStart, lineEnd)
	}
	if pos == 0 {
		return s
	}
	b.WriteString(s[pos:])
	return b.String()
}

// writeHookWipe writes the redaction of the value at valStart and returns where the text goes on.
// A value that is one quoted string, closed and followed by nothing of its own, is replaced inside
// its quotes. Any other value takes the rest of its line (hookWipeEnd).
func writeHookWipe(b *strings.Builder, s string, valStart, lineEnd int) int {
	if open, end, ok := hookQuotedValue(s, valStart); ok {
		b.WriteString(open)
		b.WriteString(hookRedactedMark)
		b.WriteString(open)
		return end
	}
	b.WriteString(hookRedactedMark)
	b.WriteString(hookOpenEnd)
	return hookWipeEnd(s, valStart, lineEnd)
}

// writeHookQuotedUnit handles a key that an apostrophe opens: `'KEY=value'`, `'Key: value'`. The
// value is the rest of that string, blanks, double quotes and operators included, whether or not
// anything else on the line reads as shell. (The JSON view does the same for a double quote.) It
// reports ok when it wrote the value, and open when the key starts a string that does not close in
// a way that can be told. Neither holds when no apostrophe opens the key, or the string is a
// shell's `-c` script: the caller then goes on as for any key.
func writeHookQuotedUnit(b *strings.Builder, s string, pos, keyStart, valStart int, key string) (next int, ok, open bool) {
	if keyStart == 0 || s[keyStart-1] != '\'' {
		return 0, false, false
	}
	quote, escapes := s[keyStart-1], 0
	for i := keyStart - 2; i >= 0 && s[i] == '\\'; i-- {
		escapes++
	}
	if hookShellCPrefixRe.MatchString(s[hookLineStart(s, keyStart) : keyStart-1-escapes]) {
		return 0, false, false
	}
	closeAt, found := hookFindClose(s, valStart, quote, escapes)
	if found && closeAt-escapes <= valStart {
		// `'KEY='`: empty, unless the apostrophe before the key closed something and this one
		// opens the value. The caller reads it that way, which costs nothing when it is wrong.
		return 0, false, false
	}
	if !found || !hookEndsValue(s, closeAt+1, quote) {
		return 0, false, true
	}
	valEnd := closeAt - escapes
	b.WriteString(s[pos:valStart])
	if hookValueWholeSafe(key, s[valStart:valEnd]) {
		b.WriteString(s[valStart:valEnd])
	} else {
		b.WriteString(hookRedactedMark)
	}
	b.WriteString(s[valEnd : closeAt+1])
	return closeAt + 1, true, false
}

// hookEndsValue reports whether the text at i, right after a closing quote, shows that the value
// ended with it: a blank or the end of the line, or after a double quote a JSON closer.
func hookEndsValue(s string, i int, quote byte) bool {
	if i >= len(s) || isHookBlank(s[i]) || s[i] == '\n' {
		return true
	}
	return quote == '"' && strings.IndexByte(",}]", s[i]) >= 0
}

// hookFindClose finds the first quote from i on that closes a string a quote behind open
// backslashes began. It reports false when there is none, or when a quote before it cannot be told
// to close the string or not: looking past that one could take the opening of a second string for
// the end.
func hookFindClose(s string, i int, quote byte, open int) (int, bool) {
	run := 0
	for ; i < len(s); i++ {
		switch s[i] {
		case '\\':
			run++
			continue
		case quote:
			switch hookQuoteCloses(quote, open, run) {
			case hookCloses:
				return i, true
			case hookUnclear:
				return 0, false
			}
		}
		run = 0
	}
	return 0, false
}

// hookQuotedValue finds a value that is exactly one quoted string: an opening quote, the quote
// that closes it, and then a blank or the end. `'a'#b`, `"a""b"` and `"a",b` are more than one
// string and do not qualify.
func hookQuotedValue(s string, valStart int) (open string, end int, ok bool) {
	i := valStart
	for i < len(s) && s[i] == '\\' {
		i++
	}
	if i >= len(s) || (s[i] != '"' && s[i] != '\'') {
		return "", 0, false
	}
	closeAt, ok := hookFindClose(s, i+1, s[i], i-valStart)
	if !ok || !hookEndsValue(s, closeAt+1, '\'') {
		return "", 0, false
	}
	return s[valStart : i+1], closeAt + 1, true
}

const (
	hookInside = iota
	hookCloses
	hookUnclear
)

// hookQuoteCloses says what a quote behind run backslashes is to a string that a quote behind
// open backslashes began. Plain text follows the shell: any apostrophe closes an apostrophe, and a
// double quote closes a double quote unless a backslash escapes it. Text that is JSON inside a
// string closes with the escaping it opened with; behind more backslashes the quote may be one
// level further in, or the end after an escaped backslash, and that cannot be told.
func hookQuoteCloses(quote byte, open, run int) int {
	switch {
	case open == 0 && quote == '\'':
		return hookCloses
	case open == 0 && run%2 == 0:
		return hookCloses
	case open == 0:
		return hookInside
	case run == open:
		return hookCloses
	}
	return hookUnclear
}

// hookWipeEnd is where a wiped value ends: the end of its line, or further when the value opens a
// quote that closes on a later line or the line ends in a continuation.
func hookWipeEnd(s string, valStart, lineEnd int) int {
	end := lineEnd
	i, backslashes := valStart, 0
	for i < lineEnd && isHookQuoteNoise(s[i]) {
		if s[i] != '\\' {
			break
		}
		backslashes++
		i++
	}
	if i < lineEnd && (s[i] == '"' || s[i] == '\'') {
		quote := s[i]
		if !hookHasQuote(s[i+1:lineEnd], quote, backslashes) {
			end = len(s)
			for from := lineEnd; from < len(s); {
				next := hookLineEnd(s, from+1)
				if hookHasQuote(s[from:next], quote, backslashes) {
					end = next
					break
				}
				from = next
			}
		}
	}
	for end < len(s) && end > 0 && s[end-1] == '\\' {
		end = hookLineEnd(s, end+1)
	}
	return end
}

// hookHasQuote reports whether s holds a quote that closes, or may close, the string that a quote
// behind the given number of backslashes began.
func hookHasQuote(s string, quote byte, backslashes int) bool {
	run := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			run++
			continue
		case quote:
			if hookQuoteCloses(quote, backslashes, run) != hookInside {
				return true
			}
		}
		run = 0
	}
	return false
}

// redactHookBackstopFlags redacts the argument of a flag named for a credential: `--password x`.
func redactHookBackstopFlags(s string) string {
	return redactHookNextToken(s, hookFlagRe, 2, func(key, tok string) bool {
		return isHookSensitiveKey(key) && !strings.HasPrefix(tok, "-")
	})
}

// redactHookBackstopSchemes redacts the credential after a bare `Bearer` or `Basic`. A short or
// all-lowercase word after one is prose ("basic authentication failed"), not a credential.
func redactHookBackstopSchemes(s string) string {
	return redactHookNextToken(s, hookSchemeWordRe, 1, func(_, tok string) bool {
		if strings.Contains(strings.ToLower(tok), "[redacted") {
			return true
		}
		if len(tok) < 8 {
			return false
		}
		for i := 0; i < len(tok); i++ {
			if tok[i] < 'a' || tok[i] > 'z' {
				return true
			}
		}
		return false
	})
}

// redactHookNextToken replaces the token after each match of re, when want says it is a
// credential. A token that opens a quote takes the rest of its line with it.
func redactHookNextToken(s string, re *regexp.Regexp, keyGroup int, want func(key, tok string) bool) string {
	var b strings.Builder
	pos := 0
	for pos < len(s) {
		loc := re.FindStringSubmatchIndex(s[pos:])
		if loc == nil {
			break
		}
		key := s[pos+loc[2*keyGroup] : pos+loc[2*keyGroup+1]]
		valStart := pos + loc[1]
		lineEnd := hookLineEnd(s, valStart)
		rest := s[valStart:lineEnd]
		tokEnd := strings.IndexAny(rest, " \t\r")
		if tokEnd < 0 {
			tokEnd = len(rest)
		}
		tok := rest[:tokEnd]
		if hookAccept(key, rest, hookKeyPlace{}) >= 0 || tok == "" || !want(key, tok) {
			b.WriteString(s[pos:valStart])
			pos = valStart
			continue
		}
		b.WriteString(s[pos:valStart])
		if strings.ContainsAny(tok[:1], `"'\`) {
			pos = writeHookWipe(&b, s, valStart, lineEnd)
			continue
		}
		b.WriteString(hookRedactedMark)
		// Closing punctuation after the credential is not part of it.
		core := strings.TrimRight(tok, `"'\,;)}]`)
		pos = valStart + len(core)
	}
	if pos == 0 {
		return s
	}
	b.WriteString(s[pos:])
	return b.String()
}
