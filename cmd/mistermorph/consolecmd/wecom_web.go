package consolecmd

import (
	"context"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/wecom"
	"github.com/quailyquaily/mistermorph/tools/builtin"
	"github.com/spf13/viper"
)

const webHelp = " Ask about the latest public Morph release in your own words. To see a page, ask me to open the Morph repository, releases or pull requests in Chrome. Confirm only a page you requested."

// Shortcuts remain an optional fast path. Natural questions use the same
// fixed public destinations and the same Guard checks.
func releaseRepo(text string) string {
	switch strings.ToLower(strings.TrimSuffix(strings.TrimSpace(text), "?")) {
	case "morph release", "check morph release":
		return wecom.MorphRepository
	}
	if q := understandRelease(text, ""); q.direct {
		return q.repo
	}
	return ""
}

// Read only the first release header on the public listing, not user-written
// notes, arbitrary tags or links. A changed layout or prerelease at the top
// yields a link, not a guess. The result is built from fixed text and digits.
var latestMorphVersion = regexp.MustCompile(`^(v[0-9]{1,6}\.[0-9]{1,6}\.[0-9]{1,8}) (v[0-9]{1,6}\.[0-9]{1,6}\.[0-9]{1,8}) Latest Latest Compare `)

func releaseHeader(repo, page string) string {
	name := strings.TrimPrefix(repo, "https://github.com/")
	prefix := "Releases · " + name
	_, body, ok := strings.Cut(page, "\nextracted: true\ntitle: "+prefix+" · GitHub\nbody_text:\n")
	if !ok {
		return ""
	}
	_, header, ok := strings.Cut(body, "Collapse sidebar Releases "+prefix+" ")
	if !ok {
		return ""
	}
	return header
}

func releaseSummary(repo, page string) string {
	if repo != wecom.MorphRepository {
		return ""
	}
	name := strings.TrimPrefix(repo, "https://github.com/")
	header := releaseHeader(repo, page)
	if strings.HasPrefix(header, "There aren’t any releases here ") || strings.HasPrefix(header, "There aren't any releases here ") {
		return name + " has no published releases.\n" + repo + "/releases"
	}
	m := latestMorphVersion.FindStringSubmatch(header)
	if m == nil || m[1] != m[2] {
		return ""
	}
	return name + " · Latest release: " + m[1] + "\n" + repo + "/releases/tag/" + m[1]
}

func publicRelease(ctx context.Context, reader *viper.Viper, policy *guard.Guard, req wecom.Request, repo string) string {
	answer, _ := readRelease(ctx, reader, policy, req, repo)
	return answer
}

// Reuse the existing guarded listing GET: never construct a URL from chat,
// model output, or HTML. Match the same tag, first commit and end of notes.
// GitHub may insert several loading/error notices before the repeated tag.
// Bound the search in bytes, not a wildcard spanning arbitrary release text.
const releaseLeadLimit = 4096

var changelogStart = regexp.MustCompile(`(?:^| )(v[0-9.]+) ([0-9a-f]{7,40}) Changelog ([0-9a-f]{7,40}) `)

// A missing Assets delimiter must never splice a second release into this
// one, including prereleases and build metadata. Fail closed on ambiguity.
const releaseTagPattern = `v?[0-9]+\.[0-9]+\.[0-9]+(?:[-+][A-Za-z0-9.+-]+)?`

var nextReleaseHeader = regexp.MustCompile(`(?i)(?:^| )` + releaseTagPattern + ` (?:` + releaseTagPattern + ` |[a-f0-9]{7,40} Changelog |Compare |Latest |Pre-release )`)
var changelogEnd = regexp.MustCompile(` Assets [0-9]{1,4}(?: |$)`)

func releaseChangelog(repo, page string) string {
	if repo != wecom.MorphRepository {
		return ""
	}
	header := releaseHeader(repo, page)
	latest := latestMorphVersion.FindStringSubmatch(header)
	if latest == nil || latest[1] != latest[2] {
		return ""
	}
	rest, _, _ := strings.Cut(header[len(latest[0]):], "\n")
	lead := rest[:min(len(rest), releaseLeadLimit)]
	m := changelogStart.FindStringSubmatch(lead)
	if m == nil || m[1] != latest[1] || m[2] != m[3] {
		return ""
	}
	before, body, _ := strings.Cut(rest, m[0])
	before += " "
	if strings.Contains(before, "Assets ") || strings.Contains(before, "Changelog ") || nextReleaseHeader.MatchString(before) {
		return ""
	}
	end := changelogEnd.FindStringIndex(body)
	if end == nil || end[0] == 0 || end[0] > 8000 || nextReleaseHeader.MatchString(body[:end[0]]) {
		return ""
	}
	return strings.TrimPrefix(repo, "https://github.com/") + " " + m[1] + ": " + m[3] + " " + body[:end[0]]
}

func readRelease(ctx context.Context, reader *viper.Viper, policy *guard.Guard, req wecom.Request, repo string) (string, string) {
	if repo != wecom.MorphRepository {
		return "Public Morph release check unavailable.", ""
	}
	netPolicy, ok := policy.NetworkPolicyForURLFetch()
	addr := repo + "/releases"
	limit := min(reader.GetInt64("tools.url_fetch.max_bytes"), int64(512<<10))
	budget := reader.GetDuration("tools.url_fetch.timeout")
	if !ok || !reader.GetBool("tools.url_fetch.enabled") || limit <= 0 || budget <= 0 || netPolicy.URLDenyReason(addr) != "" {
		return "Public Morph release check unavailable.", ""
	}
	if deadline, ok := ctx.Deadline(); ok {
		budget = min(budget, time.Until(deadline)-800*time.Millisecond)
		if budget <= 0 {
			return "I couldn't verify the latest release in time. Check GitHub:\n" + addr, ""
		}
	}
	fetchCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	args := map[string]any{"url": addr, "method": "GET", "headers": map[string]any{"Accept": "text/html"}}
	decision, err := policy.Evaluate(fetchCtx, guard.Meta{RunID: req.ID}, guard.Action{Type: guard.ActionToolCallPre, ToolName: "url_fetch", ToolParams: args})
	if err != nil || decision.Decision != guard.DecisionAllow {
		return "Public Morph release check unavailable.", ""
	}
	// Do not turn an allowed proxy into a direct connection. url_fetch's
	// private-IP dialer intentionally disables optional proxies, and its
	// mandatory desktop route refuses proxy-resolved names under that rule.
	netPolicy.FollowRedirects = false
	fetch := builtin.NewURLFetchTool(true, budget, limit, "", "")
	if !routeRelease(fetchCtx, addr, fetch, &netPolicy) {
		return "Public release check blocked by network policy. Check GitHub:\n" + addr, ""
	}
	page, err := fetch.Execute(guard.WithNetworkPolicy(fetchCtx, netPolicy), args)
	if err == nil {
		if result := releaseSummary(repo, page); result != "" {
			return result, releaseChangelog(repo, page)
		}
	}
	return "Could not verify the latest release. Check GitHub:\n" + addr, ""
}

// Preserve Guard's restrictions on every route. Pin an optional system proxy
// for this GET only; let url_fetch enforce the mandatory desktop route itself.
// With no proxy, keep the extra private-address check even on lenient profiles.
func routeRelease(ctx context.Context, addr string, fetch *builtin.URLFetchTool, policy *guard.NetworkPolicy) bool {
	if strings.TrimSpace(os.Getenv(builtin.DesktopProxyRequiredEnv)) == "1" {
		return policy.AllowProxy && !policy.DenyPrivateIPs
	}
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok || base == nil {
		return false
	}
	transport := base.Clone()
	if transport.Proxy != nil {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
		if err != nil {
			return false
		}
		proxy, err := transport.Proxy(req)
		if err != nil {
			return false
		}
		if proxy != nil {
			if !policy.AllowProxy || policy.DenyPrivateIPs {
				return false
			}
			transport.Proxy = http.ProxyURL(proxy)
			transport.DisableKeepAlives = true
			fetch.HTTPClient.Transport = transport
			return true
		}
	}
	policy.DenyPrivateIPs = true
	return true
}
