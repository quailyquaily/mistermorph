package consolecmd

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/runtimepaths"
	"github.com/quailyquaily/mistermorph/internal/wecom"
	"github.com/quailyquaily/mistermorph/llm"
	"github.com/spf13/viper"
)

var errShortcut = errors.New("WeCom shortcut unavailable")
var taobaoItem = regexp.MustCompile(`^(?:https://item\.taobao\.com/item\.htm\?id=)?([1-9][0-9]{0,19})$`)

const shortcutHelp = "Mac: disk space · uptime · open Calculator · open Calendar · open Taobao <item ID>. No other app or shell commands."
const fileHelp = " Shared versions only: list ~/ · check ~/Documents/note.txt · read ~/Documents/note.txt. Text previews only."

const timeRequired = "No Mac action taken. Mac shortcuts require a verified WeCom send time less than five seconds old on this connection."

type weComShortcut struct{ name, arg string }

// Only standalone owner text can select a host operation. Neither model
// output nor text from files or websites can reach a Mac action.
func parseShortcut(text string) weComShortcut {
	blocked := weComShortcut{name: "blocked"}
	if wecom.ChromeTarget(text) != "" {
		return weComShortcut{name: "chrome"}
	}
	if repo := releaseRepo(text); repo != "" {
		return weComShortcut{name: "release", arg: repo}
	}
	lower := strings.ToLower(text)
	switch lower {
	case "mac help", "mac shortcuts", "电脑帮助":
		return weComShortcut{name: "help"}
	case "disk space", "free disk space", "check disk space", "磁盘空间":
		return weComShortcut{name: "space"}
	case "uptime", "check uptime", "开机时间":
		return weComShortcut{name: "uptime"}
	case "open calculator", "打开计算器":
		return weComShortcut{name: "calculator"}
	case "open calendar", "打开日历":
		return weComShortcut{name: "calendar"}
	}
	verb, arg, _ := strings.Cut(text, " ")
	switch strings.ToLower(verb) {
	case "open", "打开":
		if strings.HasPrefix(arg, "~/") {
			return weComShortcut{"read", arg}
		}
		label, item, ok := strings.Cut(arg, " ")
		if ok && (strings.EqualFold(label, "taobao") || label == "淘宝") {
			arg = item
		} else if !strings.HasPrefix(arg, "https://item.taobao.com/") {
			return blocked
		}
		if m := taobaoItem.FindStringSubmatch(arg); m != nil {
			return weComShortcut{"taobao", m[1]}
		}
		return blocked
	case "list", "check", "read", "列出", "查看", "读取":
		if strings.HasPrefix(arg, "~/") {
			name := strings.ToLower(verb)
			switch name {
			case "列出":
				name = "list"
			case "查看":
				name = "check"
			case "读取":
				name = "read"
			}
			return weComShortcut{name, arg}
		}
		if strings.ContainsAny(arg, "~/\\") {
			return blocked
		}
	case "sudo", "bash", "sh", "run", "execute", "shell", "terminal", "delete", "write", "remove", "rm", "osascript", "mac":
		return blocked
	}
	if strings.Contains(text, "~/") || strings.HasPrefix(strings.TrimSpace(text), "@") {
		return blocked
	}
	return weComShortcut{name: "chat"}
}

func (a weComShortcut) file() bool { return a.name == "list" || a.name == "check" || a.name == "read" }

// Share the actual router. A Mac/file shortcut, denial, help message or
// disabled web shortcut must never acquire the chat wait window.
func (a weComShortcut) privateQuestion(web bool) bool {
	return a.name == "chat" || (a.name == "release" && web)
}

func privateReplyTimeout(timeout time.Duration, web bool) func(string) time.Duration {
	return func(text string) time.Duration {
		if !parseShortcut(text).privateQuestion(web) {
			return 0
		}
		if timeout <= 0 {
			return wecom.MaxPrivateInference
		}
		return min(timeout, wecom.MaxPrivateInference)
	}
}

func runWeComShortcut(ctx context.Context, reader *viper.Viper, paths runtimepaths.Paths, r *wecom.Runtime, req wecom.Request, shares weComShares) (string, error) {
	if !weComMacSupported || !r.HandsFree() || !reader.GetBool("guard.enabled") || !reader.GetBool("guard.redaction.enabled") || req.Approval != "" || len(req.History) > 0 {
		return "", errShortcut
	}
	policy, err := newWeComGuard(reader, nil)
	if err != nil || !policy.Enabled() {
		return "", errShortcut
	}
	defer policy.Close()
	a := parseShortcut(req.Text)
	if _, sensitive := policy.RedactString(req.Text); sensitive || (a.privateQuestion(r.WebShortcuts()) && privateProof.MatchString(req.Text)) || (a.name != "chat" && strings.IndexFunc(req.Text, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0) {
		a = weComShortcut{name: "blocked"}
	}
	if a.privateQuestion(r.WebShortcuts()) {
		conversation, err := r.StartConversation(ctx, req)
		if err != nil {
			return "", err
		}
		var notes, factsRevision string
		finish := func(answer string, err error) (string, error) {
			if err != nil || !conversation.Enabled || !usableContext(policy, answer) || answer == chatUnavailable || strings.HasPrefix(answer, "I couldn't answer that message.") {
				return answer, err
			}
			if !usableContext(policy, notes) {
				notes = ""
			}
			if err := r.StageExchange(ctx, req, answer, notes, factsRevision); err != nil {
				return "", err
			}
			return answer, nil
		}
		var question releaseQuestion
		if a.name == "release" {
			question = releaseQuestion{repo: a.arg, direct: true}
		} else if r.WebShortcuts() {
			question = understandRelease(req.Text, req.PreviousRelease)
		}
		if question.clarify {
			return finish(checkWeComOutput(ctx, policy, releaseClarification))
		}
		if !question.direct {
			client, route, err := newWeComClient(reader, req.ID)
			if err != nil {
				return checkWeComOutput(ctx, policy, "I couldn't connect to the chat model. Please try again.")
			}
			defer closeWeComClient(client)
			chat := func() (string, error) {
				if conversation.Enabled {
					facts, revision := ownerFacts(ctx, paths.MemoryDBPath, policy, req.Text)
					factsRevision = revision
					recent := currentExchanges(conversation.Recent, revision)
					if err := r.CheckConversation(ctx, req); err != nil {
						return "", err
					}
					return finish(chatWithMemory(ctx, client, route.ClientConfig.Model, policy, req.Text, facts, recent))
				}
				return replyPrivateChat(ctx, client, route.ClientConfig.Model, policy, req)
			}
			if question.repo == "" {
				return chat()
			}
			lookup, reply := interpretRelease(ctx, client, route.ClientConfig.Model, req.Text)
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			if !lookup {
				if conversation.Enabled && reply != chatUnavailable {
					return chat()
				}
				return checkWeComOutput(ctx, policy, reply)
			}
		}
		answer, err := answerRelease(ctx, reader, policy, r, req, question, &notes)
		if err != nil || !conversation.Enabled || !releaseDetails.MatchString(req.Text) || notes == "" || !usableContext(policy, notes) {
			return finish(answer, err)
		}
		// A direct request for highlights uses only the current public record.
		// It never needs saved facts or the transcript to summarize GitHub.
		client, route, clientErr := newWeComClient(reader, req.ID)
		if clientErr != nil {
			return finish(answer, nil)
		}
		defer closeWeComClient(client)
		if err := r.CheckConversation(ctx, req); err != nil {
			return "", err
		}
		return finish(summarizeRelease(ctx, client, route.ClientConfig.Model, policy, req.Text, answer, notes))
	}
	help := shortcutHelp
	if !r.HandsFreeMac() {
		help = "Private chat only. " + timeRequired
	}
	if r.HandsFreeFiles() {
		help += fileHelp
	}
	if r.WebShortcuts() {
		if !r.HandsFreeMac() {
			help = "Private chat. Other Mac shortcuts are off."
		}
		help += webHelp
	} else if a.name == "chrome" || a.name == "release" {
		a = weComShortcut{name: "blocked"}
	}
	if a.file() && (!r.HandsFreeFiles() || len(shares) == 0) {
		a = weComShortcut{name: "blocked"}
	}
	decision, err := policy.Evaluate(ctx, guard.Meta{RunID: req.ID}, guard.Action{Type: guard.ActionToolCallPre, ToolName: "wecom_" + a.name})
	if err != nil || decision.Decision != guard.DecisionAllow {
		return "", errShortcut
	}
	if a.name == "help" || a.name == "blocked" {
		if err := r.StartPrivateReply(ctx, req); err != nil {
			return "", err
		}
		if a.name == "blocked" {
			help = "Not allowed. " + help
		}
		return checkWeComOutput(ctx, policy, help)
	}
	if a.name == "chrome" {
		network, ok := policy.NetworkPolicyForURLFetch()
		if !ok || network.URLDenyReason(wecom.ChromeTarget(req.Text)) != "" {
			if err := r.StartPrivateReply(ctx, req); err != nil {
				return "", err
			}
			return checkWeComOutput(ctx, policy, "Chrome page blocked by network policy.")
		}
		var wait func() error
		var launchErr error
		if err := r.StartChrome(ctx, req, func(url string) error { wait, launchErr = startWeComChrome(ctx, url); return nil }); err != nil {
			return "", err
		}
		if launchErr != nil || wait == nil || wait() != nil {
			return checkWeComOutput(ctx, policy, "Could not verify the Chrome launch. Check your Mac before repeating.")
		}
		return checkWeComOutput(ctx, policy, "Asked Chrome on the Mac to open "+wecom.ChromeTarget(req.Text))
	}
	var result string
	var wait func() error
	var failure error
	err = r.StartShortcut(ctx, req, func() error {
		result, wait, failure = startMacShortcut(ctx, paths, a, shares)
		return nil
	})
	if errors.Is(err, wecom.ErrShortcutTime) {
		return checkWeComOutput(ctx, policy, timeRequired)
	}
	if err != nil {
		return "", err
	}
	if failure == nil && wait != nil {
		failure = wait()
	}
	if failure != nil {
		result = "Unavailable or outside the allowed Mac shortcuts. Send mac help for examples."
	}
	if _, sensitive := policy.RedactString(result); sensitive {
		result = "Preview withheld: possible private data."
	}
	return checkWeComOutput(ctx, policy, result)
}

// Leave room for Guard, durable bookkeeping and the next 200 ms socket tick.
func replyPrivateChat(ctx context.Context, client llm.Client, model string, policy *guard.Guard, req wecom.Request) (string, error) {
	chatCtx, cancel := privateModelContext(ctx)
	defer cancel()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if chatCtx.Err() != nil {
		return checkWeComOutput(ctx, policy, chatUnavailable)
	}
	answer, err := replyConfirmedChat(chatCtx, client, model, policy, req)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if errors.Is(chatCtx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return checkWeComOutput(ctx, policy, chatUnavailable)
	}
	if err != nil {
		return checkWeComOutput(ctx, policy, "I couldn't answer that message. Please try again.")
	}
	return answer, nil
}

func answerRelease(ctx context.Context, reader *viper.Viper, policy *guard.Guard, r *wecom.Runtime, req wecom.Request, question releaseQuestion, notes *string) (string, error) {
	decision, err := policy.Evaluate(ctx, guard.Meta{RunID: req.ID}, guard.Action{Type: guard.ActionToolCallPre, ToolName: "wecom_release"})
	if err != nil || decision.Decision != guard.DecisionAllow {
		return checkWeComOutput(ctx, policy, "Public Morph release check unavailable.")
	}
	if err := r.StartRelease(ctx, req, question.repo, question.followUp); err != nil {
		return "", err
	}
	answer, excerpt := readRelease(ctx, reader, policy, req, question.repo)
	checked, err := checkWeComOutput(ctx, policy, answer)
	if err == nil && checked == answer {
		*notes = excerpt
	}
	return checked, err
}
