package plugins

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/url"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/guard"
)

func TestRedactHookText_ValueBoundaries(t *testing.T) {
	var r *Run
	cases := []struct {
		name  string
		input string
		gone  []string
		want  string
	}{
		// A quoted argument is one value: blanks, operators and expansions in it are part of it.
		{"operator opens a quoted argument", `export "PASSWORD=&horse+battery" FOO=bar`, []string{"horse", "battery"}, `export "PASSWORD=[redacted]" FOO=bar`},
		{"operator inside a quoted argument", `export "PASSWORD=abc&horse"`, []string{"abc", "horse"}, `export "PASSWORD=[redacted]"`},
		{"blank inside a quoted argument", `env "PASSWORD=abc horse" 'TOKEN=x y' ./deploy`, []string{"abc", "horse", "x y"}, `env "PASSWORD=[redacted]" 'TOKEN=[redacted]' ./deploy`},
		{"escaped quote in an unquoted value", `PASSWORD=abc\"horse ./deploy`, []string{"abc", "horse"}, `PASSWORD=[redacted]`},
		{"shell quotes joined into one word", `X=1 PASSWORD='it'"'"'s secret' ./deploy`, []string{"it", "secret"}, `X=1 PASSWORD='[redacted]' ./deploy`},
		{"multi-line quoted value", "PASSWORD=\"line one\nline two\" ./deploy\nnext stays", []string{"line one", "line two"}, "PASSWORD=\"[redacted]\" ./deploy\nnext stays"},
		{"multi-line quoted value in text that is not shell", "Don't: PASSWORD=\"line one\nline two\" ./deploy\nnext stays", []string{"line one", "line two"}, "Don't: PASSWORD=\"[redacted]\" ./deploy\nnext stays"},

		// Only a pure variable reference is a placeholder.
		{"reference with a suffix", `PASSWORD=${VAR}SecretSuffix ./deploy`, []string{"SecretSuffix"}, `PASSWORD=[redacted] ./deploy`},
		{"reference with a default", `PASSWORD=${VAR:-secret123} ./deploy`, []string{"secret123"}, `PASSWORD=[redacted] ./deploy`},
		{"reference with a suffix in a quoted argument", `export "PASSWORD=${VAR}Suffix99"`, []string{"Suffix99"}, `export "PASSWORD=[redacted]"`},
		{"pure references stay", `PASSWORD=${VAR} TOKEN=$T API_KEY="$K" ./deploy`, nil, `PASSWORD=${VAR} TOKEN=$T API_KEY="$K" ./deploy`},
		{"placeholder written with JSON escapes stays", `{"command":"TOKEN=\u003ctoken\u003e ./deploy"}`, nil, `{"command":"TOKEN=\u003ctoken\u003e ./deploy"}`},
		{"angle brackets around more than a name", `TOKEN=<a>secret99<b> ./deploy`, []string{"secret99"}, `TOKEN=[redacted]`},

		// A mark that someone else left in front of the rest of a credential.
		{"mark before an operator", `PASSWORD=[redacted]&horse ./deploy`, []string{"horse"}, `PASSWORD=[redacted]`},
		{"mark inside a quoted argument", `export "PASSWORD=[redacted]&horse" FOO=bar`, []string{"horse"}, `export "PASSWORD=[redacted]" FOO=bar`},
		{"mark before a closing quote and more", `PASSWORD="[redacted]"horse ./deploy`, []string{"horse"}, `PASSWORD="[redacted]" ./deploy`},

		// A string is one value unless it is known to be a command line.
		{"argv element with a blank", `{"argv":["env","PASSWORD=abc horse","./deploy"]}`, []string{"abc", "horse"}, `{"argv":["env","PASSWORD=[redacted]","./deploy"]}`},
		{"field of another name", `{"env":"PASSWORD=abc horse","safe":"keep"}`, []string{"abc", "horse"}, `{"env":"PASSWORD=[redacted]","safe":"keep"}`},
		{"command field", `{"command":"PASSWORD=abc ./deploy --force"}`, []string{"abc"}, `{"command":"PASSWORD=[redacted] ./deploy --force"}`},
		{"shell -c in a command", `bash -lc "export PASSWORD=abc; ./deploy" && echo done`, []string{"abc"}, `bash -lc "export PASSWORD=[redacted]; ./deploy" && echo done`},
		{"shell -c in an argv", `["bash","-lc","PASSWORD=abc ./deploy"]`, []string{"abc"}, `["bash","-lc","PASSWORD=[redacted] ./deploy"]`},
		{"nested quotes in shell -c", `sh -c 'TOKEN=abc123 curl -H "Authorization: Bearer zzzZZZ999888" https://x.example'`, []string{"abc123", "zzzZZZ999888"}, `sh -c 'TOKEN=[redacted] curl -H "Authorization: Bearer [redacted]" https://x.example'`},
		{"assignment written with a JSON escape", `{"a":"PASSWORD\u003dsecret99 ./x"}`, []string{"secret99"}, `{"a":"PASSWORD=[redacted]"}`},

		// JSON values.
		{"spaced JSON keeps its siblings", `{"token": "abc123", "safe": "keep", "nested": {"api_key": "k1"}}`, []string{"abc123", "k1"}, `{"token": "[redacted]", "safe": "keep", "nested": {"api_key": "[redacted]"}}`},
		{"JSON number", `{"password": 12345, "safe": "keep"}`, []string{"12345"}, `{"password": "[redacted]", "safe": "keep"}`},
		{"JSON object under a sensitive key", `{"credentials":{"user":"alice","pass":"hunter2"},"safe":"keep"}`, []string{"alice", "hunter2"}, `{"credentials":[redacted]`},
		{"JSON string with an escaped quote", `{"password":"abc\"secret_value_123","safe":"keep"}`, []string{"abc", "secret_value_123"}, `{"password":"[redacted]","safe":"keep"}`},

		// Text that is not shell falls back to the rest of the line.
		{"prose with an apostrophe", `Don't run this: PASSWORD=hunter2 ./deploy`, []string{"hunter2"}, `Don't run this: PASSWORD=[redacted]`},
		{"key in the middle of a word", `foo,PASSWORD=abc123 bar`, []string{"abc123"}, `foo,PASSWORD=[redacted]`},
		{"shell comment", `echo hi # PASSWORD=abc123 trailing`, []string{"abc123"}, `echo hi # PASSWORD=[redacted]`},
		{"prose after a colon", `password: correct horse battery staple`, []string{"correct", "horse", "staple"}, `password: [redacted]`},
		{"header without a scheme", `curl -H "X-Api-Key: abc 123" -H 'Cookie: sid=zzz' https://x`, []string{"abc 123", "zzz"}, `curl -H "X-Api-Key: [redacted]" -H 'Cookie: [redacted]' https://x`},
		{"flag and its argument", `mysql --password "hunter 2" --user root -ptoken`, []string{"hunter"}, `mysql --password "[redacted]" --user root -ptoken`},

		// Found by the fuzzer below: readings that disagree about where a value ends.
		{"mark before what only looks like a query", `PASSWORD==&abc99=&def99`, []string{"abc99", "def99"}, ""},
		{"escaped quotes and blank after a prose apostrophe", `Don't run ACCESS_TOKEN=abc99\'\ \'\(def99 ./deploy`, []string{"abc99", "def99"}, ""},
		{"value that starts with a tab in a quoted argument", "it's done) export 'PASSWORD=\tabc99||{def99' OTHER=keep", []string{"abc99", "def99"}, ""},
		{"double quotes inside a single-quoted flag argument", `(y/n)? tool --client_secret 'abc99\n" "def99' --verbose`, []string{"abc99", "def99"}, ""},
		{"empty string that starts a quoted argument", `#export 'PASSWORD="" abc99def99' OTHER=keep`, []string{"abc99"}, `#export 'PASSWORD=[redacted]' OTHER=keep`},
		{"quoted part that starts a quoted argument", `#export 'PASSWORD="abc99" '\''def99' OTHER=keep`, []string{"abc99", "def99"}, ""},
		{"backspace escape and a comment sign in a command field", `{"command":"PASSWORD='0abc99\\b\"\" #def99' ./deploy"}`, []string{"abc99", "def99"}, ""},
		{"shell escapes that are not JSON escapes", `PASSWORD=\"abc99\"\\\ def99 ./deploy`, []string{"abc99", "def99"}, `PASSWORD=[redacted] ./deploy`},
		{"placeholder-looking start of a reopened quote", `tool --password '$abc99'\'' def99' --verbose`, []string{"abc99", "def99"}, ""},
		{"shell string that is not a JSON string", `bash -lc "PASSWORD='\$abc99 '\\'' #def99' ./deploy"`, []string{"abc99", "def99"}, `bash -lc "PASSWORD='[redacted]' ./deploy"`},
		{"empty apostrophes before a comma", `password: '',abc99def99`, []string{"abc99"}, `password: [redacted]`},
		{"constant in quotes before a comma", `password: "true",abc99def99`, []string{"abc99"}, `password: [redacted]`},

		// Nothing to hide.
		{"token counts", `400 {"message":"The input (1080500 tokens) exceeds 1048570 tokens.","max_tokens":4096,"total_tokens": 99}`, nil, `400 {"message":"The input (1080500 tokens) exceeds 1048570 tokens.","max_tokens":4096,"total_tokens": 99}`},
		{"scheme names in prose", `401 Unauthorized: invalid bearer token; basic authentication failed`, nil, `401 Unauthorized: invalid bearer token; basic authentication failed`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := r.redactHookText(tc.input)
			for _, secret := range tc.gone {
				if strings.Contains(got, secret) {
					t.Fatalf("redactHookText(%q) leaked %q:\n%s", tc.input, secret, got)
				}
			}
			if tc.want != "" && got != tc.want {
				t.Fatalf("redactHookText(%q)\n got %q\nwant %q", tc.input, got, tc.want)
			}
			if again := r.redactHookText(got); again != got {
				t.Fatalf("redactHookText is not stable on its own output:\n once %q\ntwice %q", got, again)
			}
		})
	}
}

// A planted credential: two marker chunks around glue, written into a text the way a real one
// would be. However the glue quotes, escapes or splits it, neither chunk may come out.

const (
	hookPlantA = "q7k2m9z"
	hookPlantB = "x4w8p1j"
)

type hookPlant struct {
	name string
	// raw templates write the secret as it is, so the secret cannot hold what ends a value there.
	raw bool
	// bare templates write a double quote of the secret without escaping it.
	bare   bool
	render func(key, secret string) string
}

func hookShellEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			b.WriteByte('\\')
		}
		b.WriteByte(c)
	}
	return b.String()
}

func hookShellSingle(s string) string { return `'` + strings.ReplaceAll(s, `'`, `'\''`) + `'` }

func hookShellDouble(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`, "`", "\\`").Replace(s) + `"`
}

func hookJSON(v any) string {
	return marshalJSONStringNoHTMLValue(v)
}

func marshalJSONStringNoHTMLValue(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSuffix(b.String(), "\n")
}

var hookPlants = []hookPlant{
	{name: "unquoted", render: func(k, s string) string { return k + "=" + hookShellEscape(s) + " ./deploy" }},
	{name: "single-quoted", bare: true, render: func(k, s string) string { return k + "=" + hookShellSingle(s) + " ./deploy" }},
	{name: "double-quoted", render: func(k, s string) string { return k + "=" + hookShellDouble(s) + " ./deploy" }},
	{name: "quoted export", render: func(k, s string) string { return "export " + hookShellDouble(k+"="+s) + " OTHER=keep" }},
	{name: "single-quoted export", bare: true, render: func(k, s string) string { return "export " + hookShellSingle(k+"="+s) + " OTHER=keep" }},
	{name: "JSON field", render: func(k, s string) string { return `{"` + strings.ToLower(k) + `": ` + hookJSON(s) + `, "safe": "keep"}` }},
	{name: "compact JSON field", render: func(k, s string) string { return `{"` + strings.ToLower(k) + `":` + hookJSON(s) + `,"safe":"keep"}` }},
	{name: "argv element", render: func(k, s string) string { return `{"argv":["env",` + hookJSON(k+"="+s) + `,"./deploy"]}` }},
	{name: "command field", render: func(k, s string) string { return `{"command":` + hookJSON(k+"="+hookShellDouble(s)+" ./deploy") + `}` }},
	{name: "command field, single-quoted", render: func(k, s string) string { return `{"command":` + hookJSON(k+"="+hookShellSingle(s)+" ./deploy") + `}` }},
	{name: "JSON inside a string", render: func(k, s string) string {
		inner := hookJSON(`{"command":` + hookJSON(k+"="+hookShellDouble(s)+" ./deploy") + `,"safe":"keep"}`)
		return "tool said " + inner[1:len(inner)-1]
	}},
	{name: "JSON inside a string, twice", render: func(k, s string) string {
		inner := hookJSON(hookJSON(`{"` + strings.ToLower(k) + `":` + hookJSON(s) + `}`))
		return "tool said " + inner[1:len(inner)-1]
	}},
	{name: "shell -c", render: func(k, s string) string { return "bash -lc " + hookShellDouble(k+"="+hookShellSingle(s)+" ./deploy") }},
	{name: "shell -c in an argv", render: func(k, s string) string {
		return `["bash","-lc",` + hookJSON(k+"="+hookShellDouble(s)+" ./deploy") + `]`
	}},
	{name: "URL query", render: func(k, s string) string {
		return "https://api.example.com/v1?" + strings.ToLower(k) + "=" + url.QueryEscape(s) + "&mode=prod"
	}},
	{name: "quoted header", render: func(k, s string) string {
		return `curl -H ` + hookShellDouble("X-"+k+": "+s) + ` https://api.example.com`
	}},
	{name: "quoted flag", bare: true, render: func(k, s string) string {
		return "tool --" + strings.ToLower(k) + " " + hookShellSingle(s) + " --verbose"
	}},
	{name: "as it is", raw: true, bare: true, render: func(k, s string) string { return k + "=" + s }},
	{name: "as it is, after a colon", raw: true, bare: true, render: func(k, s string) string { return strings.ToLower(k) + ": " + s }},
}

var (
	hookPlantKeys     = []string{"PASSWORD", "API_KEY", "DB_PASSWORD", "CLIENT_SECRET", "ACCESS_TOKEN", "AWS_SECRET_ACCESS_KEY", "MISTER_MORPH_CONSOLE_PASSWORD", "MISTER_MORPH_LLM_API_KEY"}
	hookPlantPrefixes = []string{"", "Allow command: ", "Don't run ", `He said "wait: `, "(y/n)? ", "$ ", "item/commandExecution/requestApproval\n  ", "error: exit 1: ", "it's 100% done) "}
	hookPlantSuffixes = []string{"", "\nnext line", "\n  and 'more"}
	hookPlantGlue     = []string{
		"", "#", "$", "&", " ", "\t", ";", "; ", "|", "'", `"`, `\`, `\"`, `\\`, "+", "/", "=", "%", "(", ")", "{", "}", "<", ">",
		"!", "*", "?", ",", ":", "@", "[", "]", "`", "~", "^", "-", ".", "_", "&&", "||", "$(", "${", "${X}", "$X", `",`, `"}`, `']`,
		"' '", `" "`, "[redacted]", "é", "\u2028", `\u0022`, `\n`, "%20", "--", "=&",
	}
)

// hookPlantUsable reports whether a template can hold this secret and still mean one value: what
// redaction promises is about one value under one key, and the excluded shapes are two.
func hookPlantUsable(p hookPlant, prefix, lead, glue string) bool {
	secret := lead + hookPlantA + glue + hookPlantB
	if strings.ContainsAny(secret, "\n\r\x00") {
		return false
	}
	// A value that is all placeholder, such as `$NAME`, is not a credential and stays.
	if hookValueWholeSafe("PASSWORD", secret) {
		return false
	}
	// After a double quote left open, the next one closes a string: `"wait: KEY=abc",def` is a
	// string and then `def`, whatever was meant.
	if p.bare && strings.Contains(prefix, `"`) && strings.Contains(secret, `"`) {
		return false
	}
	if !p.raw {
		return true
	}
	// Right after `?` or `&` the key is a URL query parameter, whose value the next `&` ends.
	if strings.HasSuffix(prefix, "?") || strings.HasSuffix(prefix, "&") {
		return false
	}
	// Unquoted, a blank ends a value. So does a quoted string that closes before a blank does.
	if strings.ContainsAny(secret, " \t") {
		return false
	}
	// A reference, a placeholder or a mark in front is the value; what follows is not planted.
	return !strings.ContainsAny(lead, "$<[")
}

func checkHookPlant(t *testing.T, p hookPlant, key, prefix, suffix, lead, glue string) {
	t.Helper()
	var r *Run
	secret := lead + hookPlantA + glue + hookPlantB
	input := prefix + p.render(key, secret) + suffix
	got := r.redactHookText(input)
	for _, chunk := range []string{hookPlantA, hookPlantB} {
		if strings.Contains(got, chunk) {
			t.Fatalf("%s: leaked %q\nsecret %q\n input %q\noutput %q", p.name, chunk, secret, input, got)
		}
	}
	if again := r.redactHookText(got); again != got {
		t.Fatalf("%s: not stable on its own output\n input %q\n once %q\ntwice %q", p.name, input, got, again)
	}
	// The way a caller sends it: RedactTurnText with Guard on, then the hook's own redaction.
	turn := RedactTurnText(hookTestGuard, input)
	got = r.redactHookText(turn)
	for _, chunk := range []string{hookPlantA, hookPlantB} {
		if strings.Contains(turn, chunk) || strings.Contains(got, chunk) {
			t.Fatalf("%s: leaked %q with Guard on\nsecret %q\n input %q\n turn %q\noutput %q", p.name, chunk, secret, input, turn, got)
		}
	}
}

var hookTestGuard = guard.New(guard.Config{Enabled: true}, nil, nil)

// Guard replaces the name of a MISTER_MORPH_* variable. Where it ran first, the mark it left in
// the key's place still names a credential.
func TestRedactHookText_KeyNameAlreadyRedacted(t *testing.T) {
	var r *Run
	cases := []struct {
		name  string
		input string
		gone  []string
		want  string
	}{
		{"JSON key", `{"MISTER_MORPH_CONSOLE_PASSWORD":"horse+battery"}`, []string{"horse", "battery"}, `{"[redacted_env]":"[redacted]"}`},
		{"nested JSON key with a blank in the value", `{"env":{"MISTER_MORPH_LLM_API_KEY":"sk-abc def"}}`, []string{"sk-abc", "def"}, `{"env":{"[redacted_env]":"[redacted]"}}`},
		{"JSON inside a string", `said {\"MISTER_MORPH_CONSOLE_PASSWORD\":\"horse battery\"}`, []string{"horse", "battery"}, ""},
		{"quoted assignment with a blank", `export "MISTER_MORPH_CONSOLE_PASSWORD=correct horse+battery" FOO=bar`, []string{"correct", "horse", "battery"}, ""},
		{"colon form", `MISTER_MORPH_CONSOLE_PASSWORD: "correct horse"`, []string{"correct", "horse"}, ""},
		{"a mark that is not a key stays", `upstream said [redacted]: 401 for [redacted_jwt]: retry later`, nil, `upstream said [redacted]: 401 for [redacted_jwt]: retry later`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// As callers send it, and with Guard having run first on its own.
			guarded, _ := hookTestGuard.RedactString(tc.input)
			for how, got := range map[string]string{
				"turn text":   r.redactHookText(RedactTurnText(hookTestGuard, tc.input)),
				"guard first": r.redactHookText(guarded),
			} {
				for _, gone := range tc.gone {
					if strings.Contains(got, gone) {
						t.Errorf("%s: %q survived in %q", how, gone, got)
					}
				}
				if tc.want != "" && got != tc.want {
					t.Errorf("%s: got %q, want %q", how, got, tc.want)
				}
				if strings.Contains(got, hookMarkedKeyName) {
					t.Errorf("%s: the stand-in key name came out: %q", how, got)
				}
			}
		})
	}
}

func TestRedactHookText_PlantedSecretNeverSurvives(t *testing.T) {
	rng := rand.New(rand.NewPCG(373, 4))
	pick := func(list []string) string { return list[rng.IntN(len(list))] }
	// Every glue in every template once, then random combinations of two.
	for _, p := range hookPlants {
		for _, glue := range hookPlantGlue {
			for _, lead := range []string{"", glue} {
				if hookPlantUsable(p, "", lead, glue) {
					checkHookPlant(t, p, "PASSWORD", "", "", lead, glue)
				}
			}
		}
	}
	for range 20000 {
		p := hookPlants[rng.IntN(len(hookPlants))]
		lead, glue := "", pick(hookPlantGlue)+pick(hookPlantGlue)
		if rng.IntN(3) == 0 {
			lead = pick(hookPlantGlue)
		}
		prefix := pick(hookPlantPrefixes)
		if !hookPlantUsable(p, prefix, lead, glue) {
			continue
		}
		checkHookPlant(t, p, pick(hookPlantKeys), prefix, pick(hookPlantSuffixes), lead, glue)
	}
}

func FuzzRedactHookTextPlantedSecret(f *testing.F) {
	for i := range hookPlants {
		f.Add(uint8(i), "", "&horse+", "Don't run ")
		f.Add(uint8(i), `"`, `\" '`, "")
		f.Add(uint8(i+6*len(hookPlants)), "", " horse+", "")
	}
	f.Fuzz(func(t *testing.T, tmpl uint8, lead, glue, prefix string) {
		p := hookPlants[int(tmpl)%len(hookPlants)]
		if strings.Contains(lead+glue+prefix, hookPlantA) || strings.Contains(lead+glue+prefix, hookPlantB) {
			t.Skip()
		}
		// A quote the prefix leaves open changes which quote of the template closes what, and then
		// the text no longer says what was planted. The seeded test above has the prose kind.
		if len(lead)+len(glue)+len(prefix) > 200 || !hookPlantUsable(p, prefix, lead, glue) || strings.ContainsAny(prefix, "\x00'\"\\") {
			t.Skip()
		}
		checkHookPlant(t, p, hookPlantKeys[int(tmpl)/len(hookPlants)%len(hookPlantKeys)], prefix, "", lead, glue)
	})
}

func FuzzRedactHookTextAnyInput(f *testing.F) {
	f.Add(`{"command":"PASSWORD=\"correct'horse+battery\" ./deploy"}`)
	f.Add("Don't: PASSWORD=\"a\nb\" $(x) `y` <<EOF")
	f.Fuzz(func(t *testing.T, input string) {
		var r *Run
		got := r.redactHookText(input)
		if again := r.redactHookText(got); again != got {
			t.Fatalf("not stable on its own output\n input %q\n once %q\ntwice %q", input, got, again)
		}
	})
}

func BenchmarkRedactHookText(b *testing.B) {
	var r *Run
	line := `item/commandExecution/requestApproval {"command":"bash -lc \"PASSWORD=\\\"correct'horse+battery\\\" ./deploy --token=abc\"","cwd":"/work"} `
	for _, n := range []int{1, 50} {
		input := strings.Repeat(line, n)
		b.Run(fmt.Sprintf("%dB", len(input)), func(b *testing.B) {
			for b.Loop() {
				r.redactHookText(input)
			}
		})
	}
}
