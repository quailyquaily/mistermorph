package wecom

import (
	"regexp"
	"strings"
)

// This grammar only proposes a destination. The proof is always bound to a
// canonical command, never to user prose or to anything from a model.
var openPage = regexp.MustCompile(`^(?:(?:hey |hi )?morph,? )?(?:(?:could|would|can|will) you )?(?:please )?(?:open|show me|bring up|pull up|take me to) (?:up )?(?:the )?((?:upstream )?(?:morph|mistermorph)(?: (?:repo|repository))?(?: (?:github )?(?:releases?|issues|prs|pull requests|commits))?(?: page)?|github)(?: (?:in|on|with|using) (?:google )?chrome)?(?:,? (?:please|for me))?[.?!]?$`)
var openPageZH = regexp.MustCompile(`^(?:请|麻烦)?(?:你)?(?:帮我|给我)?(?:用(?:谷歌浏览器|chrome))?(?:打开|调出)(?:一下)?(?:上游的?|官方的?)?(?:morph|mistermorph)(?:的)?(仓库|发布页|版本页面|问题列表|拉取请求|提交记录)?[。！吧吗？]?$`)

func chromeProposal(text string) string {
	if len(text) > 256 || strings.ContainsAny(text, "\t\r\n") {
		return ""
	}
	s := strings.ToLower(strings.Trim(text, " "))
	var target string
	if m := openPage.FindStringSubmatch(s); m != nil {
		target = m[1]
		if target == "github" {
			return "open github"
		}
	} else if m := openPageZH.FindStringSubmatch(strings.ReplaceAll(s, " ", "")); m != nil {
		target = map[string]string{"发布页": "releases", "版本页面": "releases", "问题列表": "issues", "拉取请求": "prs", "提交记录": "commits"}[m[1]]
	} else {
		return ""
	}
	cmd := "open morph"
	switch {
	case strings.Contains(target, "release"):
		cmd += " releases"
	case strings.Contains(target, "issues"):
		cmd += " issues"
	case strings.Contains(target, "prs"), strings.Contains(target, "pull requests"):
		cmd += " prs"
	case strings.Contains(target, "commits"):
		cmd += " commits"
	default:
		cmd += " repo"
	}
	if ChromeTarget(cmd) == "" {
		return ""
	}
	return cmd
}
