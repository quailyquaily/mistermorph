package wecom

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestWebNaturalChromeOnlyProposes(t *testing.T) {
	for text, cmd := range map[string]string{
		"Could you open the Morph repository in Chrome for me?": "open morph repo",
		"Please bring up my Morph fork releases in Chrome.":     "",
		"Show me the Morph pull requests":                       "open morph prs",
		"请帮我打开 Morph 发布页":                                       "open morph releases",
		"打开我的 Morph 仓库":                                         "",
		"Don't open Morph":                                      "", "How do I open Morph?": "", "open morph repo;ls": "", "open morph repo at example.org": "", "open morph fork issues": "", "open morph releases\n": "", "show me the latest Morph release": "", "open morph and run Calculator": "", "/confirm something open morph repo": "",
	} {
		if got := chromeProposal(text); got != cmd {
			t.Errorf("%q got %q, want %q", text, got, cmd)
		}
	}
	ctx := context.Background()
	r := webFixture(t)
	const question = "Could you open the Morph releases page in Chrome?"
	r.receive(ctx, "session", chatMessage(t, "natural", question))
	r.workers.Wait()
	if r.chat == nil || r.chat.notice == nil || r.quickReply != nil {
		t.Fatal("no fresh challenge")
	}
	var proof string
	r.tick(ctx, "session", func(f frame) error {
		var body struct{ Stream struct{ Content string } }
		if json.Unmarshal(f.Body, &body) != nil || !strings.Contains(body.Stream.Content, MorphRepository+"/releases") || strings.Contains(body.Stream.Content, question) {
			t.Fatal("wrong target or echoed input")
		}
		_, proof, _ = strings.Cut(body.Stream.Content, "\n")
		return nil
	})
	if !strings.HasPrefix(proof, "/confirm ") || !strings.HasSuffix(proof, " open morph releases") {
		t.Fatal("no canonical proof")
	}
	starts := 0
	r.answer = func(ctx context.Context, q Request) (string, error) {
		if q.Text != "open morph releases" {
			t.Error("non-canonical request")
		}
		return "ok", r.StartChrome(ctx, q, func(url string) error {
			if url != MorphRepository+"/releases" {
				t.Error("wrong page")
			}
			starts++
			return nil
		})
	}
	r.receive(ctx, "session", chatMessage(t, "substitution", strings.Replace(proof, "open morph releases", question, 1)))
	r.workers.Wait()
	if starts != 0 {
		t.Fatal("natural-language proof accepted")
	}
	r.receive(ctx, "session", chatMessage(t, "valid", proof))
	r.workers.Wait()
	if starts != 1 {
		t.Fatal("no launch after confirmation")
	}
}

func TestWebReleaseTopicOnlyAfterSameOwnerWireWrite(t *testing.T) {
	for _, mode := range []string{"followup", "one turn", "failed write", "expired", "clear", "reconnect", "different generation", "unrelated", "proposal"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			r := webFixture(t)
			const text = "Check Morph Repository for the latest release"
			n := 0
			r.answer = func(ctx context.Context, q Request) (string, error) {
				n++
				if len(q.History) != 0 || q.Approval != "" {
					t.Error("transcript or approval leaked")
				}
				if err := r.StartPrivateReply(ctx, q); err != nil {
					return "", err
				}
				if n == 1 {
					if q.PreviousRelease != "" || q.Text != text {
						t.Error("unexpected context")
					}
					forged := q
					forged.Text += "x"
					if r.StartRelease(ctx, forged, MorphRepository, false) == nil || r.StartRelease(ctx, q, "https://example.net", false) == nil || r.StartRelease(ctx, q, MorphRepository, false) != nil || r.StartRelease(ctx, q, MorphRepository, false) == nil {
						t.Error("invalid topic authorization")
					}
				} else {
					want := ""
					if n == 2 && (mode == "followup" || mode == "unrelated" || mode == "one turn") {
						want = MorphRepository
					}
					if mode == "one turn" {
						err := r.StartRelease(ctx, q, MorphRepository, true)
						if (n == 2) != (err == nil) || r.StartRelease(ctx, q, MorphRepository, true) == nil {
							t.Error("unexpected follow-up grant", n, err)
						}
					}
					if q.PreviousRelease != want {
						t.Errorf("got %q want %q", q.PreviousRelease, want)
					}
				}
				return "private-version-sentinel", nil
			}
			send := func(id, question string) {
				r.receive(ctx, r.generation, chatMessage(t, id, question))
				r.workers.Wait()
				r.tick(ctx, r.generation, func(frame) error {
					if id == "first" && mode == "failed write" {
						return errors.New("write failed")
					}
					return nil
				})
			}
			send("first", text)
			switch mode {
			case "expired":
				if err := r.store.update(ctx, func(s *installationState) error {
					q := s.Tasks[r.owner.id]
					q.Created = time.Now().Add(-2 * time.Minute)
					s.Tasks[q.ID] = q
					return nil
				}, nil); err != nil {
					t.Fatal(err)
				}
			case "clear":
				if err := r.Control(ctx, "clear", ""); err != nil {
					t.Fatal(err)
				}
			case "reconnect":
				r.reportConnection(reconnecting)
				r.reportConnection(connected)
				r.generation = "second-session"
			case "proposal":
				_ = chromePrompt(t, r, false)
				r.chat.issued = time.Now().Add(-2 * time.Second)
			case "different generation":
				r.generation = "next-session"
			case "unrelated":
				send("other", "Hello")
			}
			send("second", "Check it again")
			if mode == "one turn" {
				send("third", "Check it again")
			}
			wantTurns := 2
			if mode == "unrelated" || mode == "one turn" {
				wantTurns++
			}
			if n != wantTurns {
				t.Errorf("%d turns", n)
			}
			data, err := os.ReadFile(r.store.path)
			if err != nil || strings.Contains(string(data), "private-version-sentinel") || strings.Contains(string(data), text) || strings.Contains(string(data), MorphRepository) {
				t.Fatal("private data persisted")
			}
		})
	}
}
