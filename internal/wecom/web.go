package wecom

import (
	"context"
	"strings"
	"time"
)

// WebShortcuts is separately paired. It never certifies a provider timestamp
// or grants the host, workspace, agent or general browser interfaces.
func (r *Runtime) WebShortcuts() bool { return r.config.WebShortcuts }

// Only fixed destinations, including at the last check before launch. Never
// accept a URL, script, browser option or page content from the chat or model.
const MorphRepository = "https://github.com/quailyquaily/mistermorph"

func ChromeTarget(text string) string {
	if strings.ContainsAny(text, "\n\r\t") {
		return ""
	}
	switch strings.ToLower(text) {
	case "open chrome", "open github", "open chrome github", "打开浏览器", "打开谷歌浏览器":
		return "https://github.com/"
	case "open morph", "open morph repo", "open chrome morph", "打开 morph 仓库":
		return MorphRepository
	case "open morph releases", "open morph release", "open chrome morph releases", "打开 morph 发布页":
		return MorphRepository + "/releases"
	case "open morph issues":
		return MorphRepository + "/issues"
	case "open morph prs":
		return MorphRepository + "/pulls"
	case "open morph commits":
		return MorphRepository + "/commits"
	}
	return ""
}

// This grant is not a StartShortcut grant. A fresh, exact, one-use challenge
// is mandatory even when the deployment has attested send times. Only the
// fixed URL derived from the authenticated request can reach the launcher.
func (r *Runtime) StartChrome(ctx context.Context, req Request, start func(string) error) error {
	target := ChromeTarget(req.Text)
	if !r.WebShortcuts() || target == "" || start == nil || len(req.History) != 0 || req.Approval != "" {
		return errScope
	}
	return r.checkOwnerRun(ctx, req, func() error {
		g := r.owner
		if g.shortcutStarted || g.chromeIssued.IsZero() {
			return errScope
		}
		g.shortcutStarted = true
		if !liveProof(g.chromeIssued, time.Now()) {
			return errScope
		}
		return start(target)
	})
}

// Only the immediately preceding, successfully written reply on this live
// binding can supply a topic. The owner grant is replaced on the next turn.
// No transcript or release data feeds this grant. Separate, opt-in chat
// context may inform an answer but can never authorize a lookup.
func (r *Runtime) previousRelease(s *installationState, scope authorization, generation string, now time.Time) string {
	g := r.owner
	if g == nil || g.releaseTopic == "" || g.generation != generation || g.scope != scope {
		return ""
	}
	t := s.Tasks[g.id]
	if t.State != "sent_unverified" || t.Scope != scope || t.Generation != generation || !liveProof(t.Created, now) {
		return ""
	}
	return g.releaseTopic
}

// StartRelease rechecks the private binding after any language inference.
// It can neither create a grant nor change a Chrome or Mac destination.
func (r *Runtime) StartRelease(ctx context.Context, req Request, repo string, followUp bool) error {
	if !r.WebShortcuts() || repo != MorphRepository || req.Approval != "" || len(req.History) != 0 {
		return errScope
	}
	return r.checkOwnerRun(ctx, req, func() error {
		g := r.owner
		if !g.privateReplyClaimed || g.releaseStarted || !g.chromeIssued.IsZero() || req.PreviousRelease != g.priorRelease || (followUp && g.priorRelease == "") {
			return errScope
		}
		g.releaseStarted = true
		// A follow-up consumes its context. Only a new, self-contained
		// question can start another one-turn window.
		if !followUp {
			g.releaseTopic = repo
		}
		return nil
	})
}
