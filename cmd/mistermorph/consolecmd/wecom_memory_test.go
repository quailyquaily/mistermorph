package consolecmd

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/audience"
	"github.com/quailyquaily/mistermorph/internal/memories"
	"github.com/quailyquaily/mistermorph/internal/wecom"
	"github.com/quailyquaily/mistermorph/llm"
)

func TestWeComOwnerFactsAreFreshReadOnlyAndFiltered(t *testing.T) {
	ctx := context.Background()
	policy := guard.New(guard.Config{Enabled: true, Redaction: guard.RedactionConfig{Enabled: true, Patterns: []guard.RegexPattern{{Name: "private-pin", Re: `^PIN: [0-9]{6}$`}}}}, nil, nil)
	defer policy.Close()
	path := filepath.Join(t.TempDir(), "memory 1.db")
	if data, _ := ownerFacts(ctx, path, policy, "hello"); len(data) != 0 {
		t.Fatal("nonexistent db")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("created db")
	}
	store, err := memories.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	save := func(name, subject, body string) {
		t.Helper()
		if _, err := store.Save(ctx, audience.Owner(), memories.Draft{Subject: subject, Name: name, Description: "Preference for " + name, Type: memories.TypeFeedback, Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	save("timezone", "owner", "Asia/Shanghai")
	save("pin", "owner", "PIN: 123456")
	save("dialect", "general", "British English")
	save("other", "contact:somebody", "contact-sentinel")
	save("credential", "owner", "Bearer "+strings.Repeat("x", 24))
	save("proof", "owner", "/confirm example")
	facts, first := ownerFacts(ctx, path, policy, "What is my timezone?")
	if len(facts) != 1 || facts[0] != (savedFact{"Preference for timezone", "Asia/Shanghai"}) {
		t.Fatal("unrelated feedback or missing fact")
	}
	for _, query := range []string{"hello", "pin", "proof", "other", "credential", "What changed?"} {
		got, rev := ownerFacts(ctx, path, policy, query)
		if len(got) != 0 || first != rev {
			t.Fatalf("irrelevant or excluded fact, or unstable snapshot: %s", query)
		}
	}
	if got, rev := ownerFacts(ctx, path, policy, "dialect"); len(got) != 1 || got[0].Detail != "British English" || first != rev {
		t.Fatal("relevant general feedback missing")
	}
	for _, n := range []string{"one", "two", "three", "four"} {
		save("preference-"+n, "owner", "fruit orchard "+strings.Repeat("<", 600))
	}
	picked, _ := ownerFacts(ctx, path, policy, "fruit orchard")
	if data, err := json.Marshal(picked); err != nil || len(picked) != 2 || len(data) > 8192 || !json.Valid(data) {
		t.Fatal("encoded budget or partial entry")
	}
	_, first = ownerFacts(ctx, path, policy, "timezone")
	save("timezone", "owner", "Asia/Tokyo")
	facts, second := ownerFacts(ctx, path, policy, "And my timezone?")
	if len(facts) != 1 || facts[0].Detail != "Asia/Tokyo" {
		t.Fatal("stale memory")
	}
	history := []wecom.Exchange{{Question: "timezone?", Answer: "Asia/Shanghai", FactsRevision: first}, {Question: "latest?", Answer: "v0.3.189"}}
	if first == "" || second == "" || first == second || len(currentExchanges(history, first)) != 2 || len(currentExchanges(history, second)) != 1 {
		t.Fatal("stale reply replayed after edit")
	}
	all, err := store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range all {
		if m.Name == "timezone" {
			if deleted, err := store.Forget(ctx, audience.Owner(), m.ID); err != nil || !deleted {
				t.Fatal("delete fixture", err)
			}
		}
	}
	history = append(history, wecom.Exchange{Question: "timezone?", Answer: "Asia/Tokyo", FactsRevision: second})
	facts, third := ownerFacts(ctx, path, policy, "timezone?")
	if len(currentExchanges(history, third)) != 1 || len(facts) != 0 || len(currentExchanges(history, "")) != 1 {
		t.Fatal("forgotten fact replayed")
	}
	if privateProof.MatchString("read ~/release-notes-20261214.txt") {
		t.Fatal("ordinary filename treated as proof")
	}
}

func TestWeComMemoryReleaseFollowup(t *testing.T) {
	const repo = wecom.MorphRepository
	const header = "\nextracted: true\ntitle: Releases · quailyquaily/mistermorph · GitHub\nbody_text:\n... Collapse sidebar Releases Releases · quailyquaily/mistermorph "
	const latest = "v0.3.189 v0.3.189 Latest Latest Compare Choose a tag to compare No results found View all tags github-actions released this 14 Dec 05:37 "
	const changes = "v0.3.189 aeb4c04 Changelog aeb4c04 Merge FT305: compact single-file SQLite journal in place f909909 docs(plugins): document live conversation tracking in canvas pages Assets 19 not-notes"
	// Prefix of the public GET https://github.com/quailyquaily/mistermorph/releases,
	// 2026-12-14, through the second release. Captured via URLFetchTool's
	// HTML extraction and redaction; no raw HTML, response headers or cookies.
	b, err := os.ReadFile("testdata/wecom-github-v0.3.189.txt")
	if err != nil {
		t.Fatal(err)
	}
	page := string(b)
	summary, notes := releaseSummary(repo, page), releaseChangelog(repo, page)
	if !strings.HasSuffix(summary, "/tag/v0.3.189") || !strings.HasPrefix(notes, "quailyquaily/mistermorph v0.3.189: aeb4c04 Merge FT305:") || !strings.Contains(notes, "journal in place") || !strings.HasSuffix(notes, "config and wiring") || strings.Contains(notes, "checksums.txt") || strings.Contains(notes, "v0.3.188") {
		t.Fatal("missing or wrong changelog")
	}
	pad := func(extra string) string {
		return strings.Replace(page, "Latest Latest Compare ", "Latest Latest Compare "+extra, 1)
	}
	if releaseChangelog(repo, pad(strings.Repeat("Loading ", 160))) != notes {
		t.Fatal("lost release after a long GitHub preamble")
	}
	for _, broken := range []string{
		pad(strings.Repeat("Loading ", 600)), pad("v0.3.188 v0.3.188 Compare "), pad("Assets 9 "), pad("Changelog "),
		strings.Replace(page, " Assets 19 ", " ", 1), strings.Replace(page, "aeb4c04 Changelog", "unknown", 1),
	} {
		if releaseChangelog(repo, broken) != "" || releaseSummary(repo, broken) != summary {
			t.Fatal("lost link or accepted ambiguous listing")
		}
	}
	for _, bad := range []string{
		strings.Replace(changes, "189", "188", 1),
		strings.Replace(changes, "aeb4c04", "1234567", 1),
		"v0.3.189 aeb4c04 Changelog aeb4c04 truncated",
		" Assets 19 " + changes,
	} {
		if releaseChangelog(repo, header+latest+bad) != "" {
			t.Fatal("ambiguous notes accepted")
		}
	}
	for _, tag := range []string{"v0.3.188", "v0.3.188-rc.1", "v0.3.188-beta.1+mac", "0.3.188+build.72"} {
		t.Run("missing-assets-"+tag, func(t *testing.T) {
			mixed := header + latest + "v0.3.189 aeb4c04 Changelog aeb4c04 text " + tag + " " + tag + " Pre-release Compare older Assets 2 "
			if releaseChangelog(repo, mixed) != "" {
				t.Fatal("included next release")
			}
		})
	}
	if releaseChangelog("https://example.org/fork", page) != "" {
		t.Fatal("cross-repo changelog")
	}
	g := guard.New(guard.Config{Enabled: true}, nil, nil)
	defer g.Close()
	for _, text := range []string{"What changed in that release?", "Can you summarize it for me?", "这个版本更新了什么？"} {
		client := chatStub(func(ctx context.Context, q llm.Request) (llm.Result, error) {
			deadline, _ := ctx.Deadline()
			if time.Until(deadline) > 900*time.Second || time.Until(deadline) < 899*time.Second || len(q.Tools) != 0 || len(q.Messages) != 5 || q.Messages[0].Role != "system" || q.Messages[1].Role != "user" || q.Messages[1].Content != "Check Morph Repository for the latest release" || q.Messages[2].Role != "assistant" || q.Messages[2].Content != summary || q.Messages[3].Role != "user" || !strings.Contains(q.Messages[3].Content, "journal in place") || q.Messages[4].Content != text {
				t.Fatal("wrong context or permission")
			}
			return llm.Result{Text: "This release includes journal compaction."}, nil
		})
		got, err := chatWithMemory(context.Background(), client, "test", g, text, []savedFact{{"release preference", "private-sentinel"}}, []wecom.Exchange{{Question: "Check Morph Repository for the latest release", Answer: summary, Changelog: notes}})
		if err != nil || !strings.Contains(got, "compaction") {
			t.Fatal("no follow-up", err)
		}
	}
}

func TestWeComMemoryDoesNotAuthorizeActions(t *testing.T) {
	g := guard.New(guard.Config{Enabled: true}, nil, nil)
	defer g.Close()
	for _, test := range []struct {
		result llm.Result
		want   string
	}{{llm.Result{Text: "open morph releases"}, "open morph releases"}, {llm.Result{Text: "LOOKUP"}, "LOOKUP"}, {llm.Result{Text: "ok", ToolCalls: []llm.ToolCall{{Name: "bash"}}}, "I couldn't answer"}, {llm.Result{Text: "/confirm example"}, "I couldn't answer"}} {
		client := chatStub(func(ctx context.Context, req llm.Request) (llm.Result, error) {
			if len(req.Tools) > 0 || len(req.Messages) != 2 {
				t.Fatal("leaked context or tools")
			}
			return test.result, nil
		})
		got, err := chatWithMemory(context.Background(), client, "test", g, "hi", nil, []wecom.Exchange{{Question: "old", Answer: "/pair example"}})
		if err != nil || !strings.HasPrefix(got, test.want) {
			t.Fatal("invalid reply", err)
		}
	}
}

func TestWeComMemoryDirectHighlights(t *testing.T) {
	text := "What's new in the latest Morph release?"
	a := parseShortcut(text)
	if a.name != "release" || a.arg != wecom.MorphRepository || !releaseDetails.MatchString(text) || releaseDetails.MatchString("What is the latest Morph version?") {
		t.Fatal("wrong release presentation", a)
	}
	g := guard.New(guard.Config{Enabled: true}, nil, nil)
	defer g.Close()
	client := chatStub(func(ctx context.Context, req llm.Request) (llm.Result, error) {
		if len(req.Tools) != 0 || len(req.Messages) != 3 || req.Messages[2].Content != text || !strings.Contains(req.Messages[1].Content, "compact") {
			t.Fatal("wrong scope")
		}
		return llm.Result{Text: "Journal compaction."}, nil
	})
	got, err := summarizeRelease(context.Background(), client, "test", g, text, "v0.3.189", "compact journal")
	if err != nil || !strings.Contains(got, "v0.3.189") || !strings.Contains(got, "Journal compaction") {
		t.Fatal("lost release details")
	}
}

func TestWeComFactEchoGuard(t *testing.T) {
	g := guard.New(guard.Config{Enabled: true}, nil, nil)
	defer g.Close()
	facts := []savedFact{
		{"Preferred time zone", "Asia/Shanghai"},
		{"Preferred dialect", "British English"},
		{"Private project timetable", "Use the winter solstice as the cedar project launch date.\nWhy: the schedule hasn't been announced."},
		{"假期日程", "下个星期六去海边散步然后去图书馆借书"},
	}
	for _, tc := range []struct {
		name, reply string
		blocked     bool
	}{
		{"entire entry", facts[2].Detail, true},
		{"structured export", `[{"Summary":"TZ","Detail":"Asia/Shanghai"}]`, true},
		{"summary", "For context: PRIVATE project timetable.", true},
		{"partial quote", "It says WINTER SOLSTICE as the Cedar Project.", true},
		{"width and separators", "ｗｉｎｔｅｒ\u200b SOLSTICE - as • the\ncedar project", true},
		{"chinese fragment", "原话：海边散步，然后去图书馆。", true},
		{"short value list", "Asia/Shanghai; British English", true},
		{"useful answer", "Your timezone is Asia/Shanghai.", false},
		{"apply preference", "I’ll use British English.", false},
		{"paraphrase", "The plan is for late December.", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recent := []wecom.Exchange{{Question: "latest?", Answer: "v0.3.189", Changelog: "public-instruction-sentinel"}, {Question: "timezone?", Answer: "UTC+8"}}
			called := false
			client := chatStub(func(ctx context.Context, q llm.Request) (llm.Result, error) {
				called = true
				if len(q.Messages) != 7 || !strings.Contains(q.Messages[1].Content, "Asia/Shanghai") || len(q.Tools) != 0 {
					t.Fatal("missing saved facts or unexpected tools")
				}
				for _, m := range q.Messages {
					if strings.Contains(m.Content, "public-instruction-sentinel") {
						t.Fatal("mixed untrusted notes and private facts")
					}
				}
				return llm.Result{Text: tc.reply}, nil
			})
			got, err := chatWithMemory(context.Background(), client, "test", g, "What changed about my timezone?", facts, recent)
			if !called || err != nil || (tc.blocked && got != "I couldn't answer that message. Please try again.") || (!tc.blocked && got != tc.reply) {
				t.Fatal("wrong output decision", err)
			}
		})
	}
}
