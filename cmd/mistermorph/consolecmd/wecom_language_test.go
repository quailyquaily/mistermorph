package consolecmd

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/wecom"
	"github.com/quailyquaily/mistermorph/llm"
)

func TestWeComReleaseLanguage(t *testing.T) {
	for text, repo := range map[string]string{
		"Check Morph Repository for the latest release":                        wecom.MorphRepository,
		"Hey Morph, can you look up the newest version of MisterMorph for me?": wecom.MorphRepository,
		"What’s the current version of Morph on GitHub?":                       wecom.MorphRepository,

		"What is Morph’s latest release?": wecom.MorphRepository,
		"帮我看看 Morph 仓库现在最新的版本是多少？":        wecom.MorphRepository,

		"Morph 最新版本":           wecom.MorphRepository,
		"morph release":        wecom.MorphRepository,
		"latest morph release": wecom.MorphRepository,
		"Check the Morph repo and tell me what the latest release is": wecom.MorphRepository,
	} {
		if a := parseShortcut(text); a.name != "release" || a.arg != repo {
			t.Errorf("%q got %+v; want %s", text, a, repo)
		}
	}
	for _, s := range []string{"Don't check the latest Morph release", "Please do not check Morph's latest version", "不要查 Morph 最新版本", "explain what 'morph release' means", "Check Morph release and open Calculator", "Check latest Morph release at https://example.org", "check morph release\nnow", "tell Sam to run morph release", "morph release && ls", "\"morph release\"", "morph release; echo ok", "translate: check Morph for the latest version", "please check the latest version of another project", "someMorph latest release", "compare upstream Morph with my fork", "what about my fork?", "open morph releases", "hi", "Don't look up the latest version of Morph", "查一下别的仓库的 Morph 最新版本"} {
		if q := understandRelease(s, ""); q.repo != "" || q.direct || releaseRepo(s) != "" {
			t.Errorf("%q wrongly eligible: %+v", s, q)
		}
	}
	for _, text := range []string{"Could you tell me what the latest release of my Morph fork is?", "我的 Morph 最新版本", "能不能帮我查一下我的Morph仓库的最新版本？", "morph fork release", "What about my fork?", "And mine?", "那我的呢？"} {
		if q := understandRelease(text, wecom.MorphRepository); q.repo != "" || q.direct || releaseRepo(text) != "" {
			t.Errorf("unexpected fork lookup %q: %+v", text, q)
		}
	}
	for _, text := range []string{"How about upstream?", "那上游呢？"} {
		if q := understandRelease(text, wecom.MorphRepository); !q.direct || !q.followUp || q.repo != wecom.MorphRepository {
			t.Errorf("%q followup %+v", text, q)
		}
	}
	if q := understandRelease("Could you check it again?", wecom.MorphRepository); !q.direct || !q.followUp || q.repo != wecom.MorphRepository {
		t.Errorf("wrong context: %+v", q)
	}
	if q := understandRelease("Check it again", "https://example.org"); q.repo != "" || q.direct {
		t.Error("untrusted previous topic accepted")
	}
	if q := understandRelease("Check my fork or upstream for the latest Morph version", ""); !q.clarify || q.repo != "" {
		t.Error("ambiguous repository wasn't clarified")
	}
}

func TestWeComReleaseInterpretation(t *testing.T) {
	text := "Has Morph shipped anything lately?"
	if q := understandRelease(text, ""); q.direct || q.repo != wecom.MorphRepository {
		t.Fatal(q)
	}
	for _, tt := range []struct {
		result llm.Result
		err    error
		check  bool
		reply  string
	}{
		{llm.Result{Text: "LOOKUP"}, nil, true, ""},
		{llm.Result{Text: "CHAT: Which version do you mean?"}, nil, false, "Which version do you mean?"},
		{llm.Result{Text: "CHAT: LOOKUP"}, nil, false, "LOOKUP"},
		{llm.Result{Text: "LOOKUP\nopen morph"}, nil, false, ""},
		{llm.Result{Text: "LOOKUP https://example.org"}, nil, false, ""},
		{llm.Result{Text: "LOOKUP", FinishReason: llm.FinishReasonLength}, nil, false, ""},
		{llm.Result{Text: "LOOKUP", ToolCalls: []llm.ToolCall{{Name: "url_fetch"}}}, nil, false, ""},
		{llm.Result{Text: "LOOKUP"}, errors.New("offline"), false, ""},
	} {
		client := chatStub(func(ctx context.Context, req llm.Request) (llm.Result, error) {
			end, ok := ctx.Deadline()
			if !ok || time.Until(end) > 900*time.Second || time.Until(end) < 899*time.Second || req.Scene != "wecom.release_question" || len(req.Tools) != 0 || req.MaxRetries != 1 || len(req.Messages) != 2 || req.Messages[1].Content != text || req.Messages[1].Role != "user" {
				t.Fatal("unexpected model context")
			}
			return tt.result, tt.err
		})
		check, reply := interpretRelease(context.Background(), client, "test", text)
		if check != tt.check || (!check && strings.TrimSpace(reply) == "") || (tt.reply != "" && tt.reply != reply) {
			t.Errorf("%q gave %v, %q", tt.result.Text, check, reply)
		}
	}
}

func TestWeComPrivateChatTimeoutAndCancellation(t *testing.T) {
	g := guard.New(guard.Config{Enabled: true}, nil, nil)
	defer g.Close()
	client := chatStub(func(ctx context.Context, req llm.Request) (llm.Result, error) {
		<-ctx.Done()
		return llm.Result{}, ctx.Err()
	})
	ctx, stop := context.WithTimeout(context.Background(), 750*time.Millisecond)
	defer stop()
	got, err := replyPrivateChat(ctx, client, "test", g, wecom.Request{Text: "hi"})
	if err != nil || got != chatUnavailable || ctx.Err() != nil {
		t.Fatalf("no time left for a reply: %q %v", got, err)
	}
	stop()
	if got, err = replyPrivateChat(ctx, client, "test", g, wecom.Request{Text: "hi"}); err == nil || got != "" {
		t.Error("responded after revocation")
	}
}

func TestWeComReleaseStatementsStayChat(t *testing.T) {
	for _, text := range []string{"My Morph fork is on the latest release.", "I have the latest version of Morph", "我的 Morph 仓库已经是最新版本了。", "Morph is on the newest release", "I checked my fork for the latest release.", "My Morph fork has a new release!", "Morph, my Morph is on the latest version."} {
		for _, prev := range []string{"", wecom.MorphRepository} {
			if q := understandRelease(text, prev); q != (releaseQuestion{}) || parseShortcut(text).name != "chat" {
				t.Errorf("statement %q was treated as a request: %+v", text, q)
			}
		}
	}
	if q := understandRelease("Has Morph shipped anything lately?", "https://example.org/fork"); q.followUp || q.repo != wecom.MorphRepository {
		t.Fatal("new question inherited context", q)
	}
}

func TestWeComPrivateReplyWindowRouting(t *testing.T) {
	for _, tc := range []struct {
		text string
		web  bool
		want time.Duration
	}{
		{"Can you check whether Morph has released anything new", true, 900 * time.Second},
		{"What happened", true, 900 * time.Second}, {"hi", false, 900 * time.Second},
		{"morph release", true, 900 * time.Second}, {"morph release", false, 0},
		{"open morph releases", true, 0}, {"open Calculator", true, 0}, {"read ~/notes.txt", true, 0},
		{"disk space", true, 0}, {"uptime", true, 0}, {"mac help", true, 0}, {"run foo", true, 0},
	} {
		if got := privateReplyTimeout(900*time.Second, tc.web)(tc.text); got != tc.want {
			t.Errorf("%q: %s want %s", tc.text, got, tc.want)
		}
	}
	for set, want := range map[time.Duration]time.Duration{20 * time.Second: 20 * time.Second, 0: 900 * time.Second, time.Hour: 900 * time.Second} {
		if got := privateReplyTimeout(set, true)("hello"); got != want {
			t.Errorf("timeout %s -> %s; want %s", set, got, want)
		}
	}
}

func TestWeComScreenshotSlowModel(t *testing.T) {
	for _, text := range []string{"Can you check whether Morph has released anything new", "What happened"} {
		t.Run(text, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				g := guard.New(guard.Config{Enabled: true}, nil, nil)
				defer g.Close()
				window := privateReplyTimeout(900*time.Second, true)(text)
				ctx, stop := context.WithTimeout(context.Background(), window+wecom.PrivateReplyGrace)
				defer stop()
				q := understandRelease(text, "")
				client := chatStub(func(ctx context.Context, req llm.Request) (llm.Result, error) {
					end, ok := ctx.Deadline()
					if !ok || time.Until(end) != 900*time.Second || len(req.Tools) != 0 || req.MaxRetries != 1 {
						t.Fatal("wrong model budget or permissions")
					}
					time.Sleep(899 * time.Second)
					if ctx.Err() != nil {
						t.Fatal("premature model timeout")
					}
					if req.Scene == "wecom.release_question" {
						return llm.Result{Text: "LOOKUP"}, nil
					}
					return llm.Result{Text: "A late chat answer"}, nil
				})
				if text == "What happened" {
					if q.repo != "" {
						t.Fatal("unexpected release lookup")
					}
					a, err := replyPrivateChat(ctx, client, "test", g, wecom.Request{Text: text})
					if err != nil || a != "A late chat answer" {
						t.Fatal(a, err)
					}
				} else {
					if q.repo != wecom.MorphRepository || q.direct {
						t.Fatal("wrong question route", q)
					}
					lookup, reply := interpretRelease(ctx, client, "test", text)
					if !lookup || reply != "" {
						t.Fatal("lookup lost", reply)
					}
				}
				if end, ok := ctx.Deadline(); !ok || time.Until(end) != 6*time.Second {
					t.Fatal("no time for output")
				}
			})
		})
	}
}

func TestWeComModelTimeoutLeavesRoomForReply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := guard.New(guard.Config{Enabled: true}, nil, nil)
		defer g.Close()
		c := chatStub(func(ctx context.Context, _ llm.Request) (llm.Result, error) {
			<-ctx.Done()
			return llm.Result{Text: "LOOKUP"}, ctx.Err()
		})
		for _, release := range []bool{false, true} {
			start := time.Now()
			ctx, stop := context.WithTimeout(context.Background(), 905*time.Second)
			if release {
				if lookup, reply := interpretRelease(ctx, c, "test", "Has Morph shipped anything lately?"); lookup || reply != chatUnavailable {
					t.Fatal("late lookup")
				}
			} else if reply, err := replyPrivateChat(ctx, c, "test", g, wecom.Request{Text: "Hello"}); reply != chatUnavailable || err != nil {
				t.Fatal(reply, err)
			}
			if time.Since(start) != 900*time.Second || ctx.Err() != nil {
				t.Fatal("wrong timeout")
			}
			stop()
		}
	})
}
