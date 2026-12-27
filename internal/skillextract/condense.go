package skillextract

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/chatcommands"
	"github.com/quailyquaily/mistermorph/internal/chathistory"
	"github.com/quailyquaily/mistermorph/internal/taskdomain"
)

var (
	jsonDoubleQuotedKVRe        = regexp.MustCompile(`"([A-Za-z0-9_-]{1,48})"(\s*:\s*)"([^"\r\n]{6,})"`)
	jsonSingleQuotedKVRe        = regexp.MustCompile(`'([A-Za-z0-9_-]{1,48})'(\s*:\s*)'([^'\r\n]{6,})'`)
	unquotedKeyQuotedVRe        = regexp.MustCompile(`\b([A-Za-z0-9_-]{1,48})(\s*[:=]\s*)("([^"\r\n]{6,})"|'([^'\r\n]{6,})')`)
	jsonEscapedDoubleQuotedKVRe = regexp.MustCompile(`(\\+)"([A-Za-z0-9_-]{1,48})(\\+)"((?:\s|\\[nrt])*:(?:\s|\\[nrt])*)(\\+)"([^"\\\r\n]{6,})(\\+)"`)
	jsonEscapedSingleQuotedKVRe = regexp.MustCompile(`(\\+)'([A-Za-z0-9_-]{1,48})(\\+)'((?:\s|\\[nrt])*:(?:\s|\\[nrt])*)(\\+)'([^'\\\r\n]{6,})(\\+)'`)
	unquotedKeyEscapedQuotedVRe = regexp.MustCompile(`\b([A-Za-z0-9_-]{1,48})(\s*[:=]\s*)(\\+)(["'])([^"'\\\r\n]{6,})(\\+)(["'])`)
)

const (
	MaxCondensedRunes      = 18000
	RecentDetailedItems    = 8
	EarlierMsgMaxRunes     = 300
	EarlierSectionMaxRunes = 3000
	RecentMsgMaxRunes      = 3000
	RecentToolArgsMaxRunes = 240
	RecentToolOutMaxRunes  = 300
)

// ToolCallItem summarizes one completed tool invocation in a turn.
type ToolCallItem struct {
	Name    string
	Args    string
	Outcome string
}

// ConversationItem is one logical message item (user or assistant) in chronological order.
type ConversationItem struct {
	Role      string // "user" | "assistant"
	Text      string
	ToolCalls []ToolCallItem
}

// TopicHistorySnapshot holds the active conversation since the latest /clear.
type TopicHistorySnapshot struct {
	ClearEpoch         string
	CompletedToolCalls int
	Items              []ConversationItem
}

// BuildTopicHistorySnapshot inspects tasks returned newest-first from TasksSinceClear (or raw
// newest-first topic tasks) and returns the clear epoch ID, cumulative completed tool calls across
// finished turns since that /clear, and chronological ConversationItems for condensation.
func BuildTopicHistorySnapshot(tasksNewestFirst []taskdomain.TaskInfo) TopicHistorySnapshot {
	return BuildTopicHistorySnapshotWithRedactor(tasksNewestFirst, nil)
}

// BuildTopicHistorySnapshotWithRedactor behaves like BuildTopicHistorySnapshot while applying
// redactor (including any custom configured patterns and JSON sensitive KV rules) to raw user
// prompts, assistant replies, tool arguments, and tool outputs before serialization or truncation.
func BuildTopicHistorySnapshotWithRedactor(tasksNewestFirst []taskdomain.TaskInfo, redactor *guard.Redactor) TopicHistorySnapshot {
	if redactor == nil {
		redactor = guard.NewRedactor(guard.RedactionConfig{Enabled: true})
	}
	var (
		clearEpoch string
		kept       []taskdomain.TaskInfo
	)
	for _, task := range tasksNewestFirst {
		cmd, _ := chatcommands.ParseCommand(task.Task)
		if chatcommands.IsClearCommand(cmd) && task.Status == taskdomain.TaskDone {
			clearEpoch = strings.TrimSpace(task.ID)
			break
		}
		if chatcommands.IsContextCompactCommand(task.Task) {
			continue
		}
		if task.Status != taskdomain.TaskDone {
			continue
		}
		kept = append(kept, task)
	}
	// Reverse to chronological order (oldest first).
	for l, r := 0, len(kept)-1; l < r; l, r = l+1, r-1 {
		kept[l], kept[r] = kept[r], kept[l]
	}

	var snap TopicHistorySnapshot
	snap.ClearEpoch = clearEpoch
	for _, task := range kept {
		userText := redactWithJSONSensitiveKV(redactor, strings.TrimSpace(task.Task))
		if userText != "" {
			snap.Items = append(snap.Items, ConversationItem{
				Role: "user",
				Text: userText,
			})
		}
		if strings.TrimSpace(task.SteerTargetTaskID) != "" {
			continue
		}
		calls, callCount := extractTaskToolCalls(task.Result, redactor)
		snap.CompletedToolCalls += callCount
		reply := redactWithJSONSensitiveKV(redactor, strings.TrimSpace(chathistory.TaskResultOutput(task.Result)))
		if reply != "" || len(calls) > 0 {
			snap.Items = append(snap.Items, ConversationItem{
				Role:      "assistant",
				Text:      reply,
				ToolCalls: calls,
			})
		}
	}
	return snap
}

func extractTaskToolCalls(result any, redactor *guard.Redactor) ([]ToolCallItem, int) {
	if result == nil {
		return nil, 0
	}
	if redactor == nil {
		redactor = guard.NewRedactor(guard.RedactionConfig{Enabled: true})
	}
	data, err := json.Marshal(result)
	if err != nil {
		return nil, 0
	}
	var decoded struct {
		Metrics *struct {
			ToolCalls int `json:"tool_calls"`
		} `json:"metrics"`
		Trace *struct {
			Entries []struct {
				Event struct {
					Kind     string         `json:"kind"`
					Parent   string         `json:"parent_activity_id"`
					ToolName string         `json:"tool_name"`
					Status   string         `json:"status"`
					Text     string         `json:"text"`
					Error    string         `json:"error"`
					Args     map[string]any `json:"args"`
				} `json:"event"`
			} `json:"entries"`
		} `json:"trace"`
		Activity *struct {
			History []struct {
				Kind    string         `json:"kind"`
				Name    string         `json:"name"`
				Status  string         `json:"status"`
				Args    map[string]any `json:"args"`
				Summary string         `json:"summary"`
				Output  string         `json:"output"`
				Error   string         `json:"error"`
			} `json:"history"`
		} `json:"activity"`
	}
	if json.Unmarshal(data, &decoded) != nil {
		return nil, 0
	}

	var calls []ToolCallItem
	if decoded.Trace != nil {
		for _, entry := range decoded.Trace.Entries {
			ev := entry.Event
			if ev.Kind != "tool_done" || strings.TrimSpace(ev.ToolName) == "" {
				continue
			}
			// Top-level tool calls only (codemode nested calls belong to the codemode call).
			if strings.TrimSpace(ev.Parent) != "" {
				continue
			}
			calls = append(calls, ToolCallItem{
				Name:    redactWithJSONSensitiveKV(redactor, strings.TrimSpace(ev.ToolName)),
				Args:    briefArgsJSON(ev.Args, redactor),
				Outcome: briefOutcome(ev.Text, ev.Error, ev.Status, redactor),
			})
		}
	}
	if len(calls) == 0 && decoded.Activity != nil {
		for _, item := range decoded.Activity.History {
			name := strings.TrimSpace(item.Name)
			if name == "" || (item.Kind != "" && item.Kind != "tool") {
				continue
			}
			st := strings.ToLower(strings.TrimSpace(item.Status))
			if st == "running" || st == "pending" || st == "queued" {
				continue
			}
			outText := firstNonEmpty(item.Summary, item.Output)
			calls = append(calls, ToolCallItem{
				Name:    redactWithJSONSensitiveKV(redactor, name),
				Args:    briefArgsJSON(item.Args, redactor),
				Outcome: briefOutcome(outText, item.Error, item.Status, redactor),
			})
		}
	}

	count := len(calls)
	if decoded.Metrics != nil && decoded.Metrics.ToolCalls > count {
		count = decoded.Metrics.ToolCalls
	}
	return calls, count
}

func briefArgsJSON(args map[string]any, redactor *guard.Redactor) string {
	if len(args) == 0 {
		return ""
	}
	sanitized := redactSensitiveMapValues(args, redactor)
	raw, err := json.Marshal(sanitized)
	if err != nil {
		return ""
	}
	return redactAndTruncate(redactor, string(raw), RecentToolArgsMaxRunes)
}

func redactSensitiveMapValues(v any, redactor *guard.Redactor) any {
	switch val := v.(type) {
	case string:
		return redactWithJSONSensitiveKV(redactor, val)
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, item := range val {
			rk := redactWithJSONSensitiveKV(redactor, k)
			if guard.IsSensitiveKey(k) || guard.IsSensitiveKey(rk) {
				out[rk] = "[redacted]"
				continue
			}
			out[rk] = redactSensitiveMapValues(item, redactor)
		}
		return out
	case map[string]string:
		out := make(map[string]string, len(val))
		for k, item := range val {
			rk := redactWithJSONSensitiveKV(redactor, k)
			if guard.IsSensitiveKey(k) || guard.IsSensitiveKey(rk) {
				out[rk] = "[redacted]"
				continue
			}
			out[rk] = redactWithJSONSensitiveKV(redactor, item)
		}
		return out
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = redactSensitiveMapValues(item, redactor)
		}
		return out
	case []string:
		out := make([]string, len(val))
		for i, item := range val {
			out[i] = redactWithJSONSensitiveKV(redactor, item)
		}
		return out
	default:
		return v
	}
}

// RedactText applies guard.Redactor (built-in and custom patterns) together with JSON/YAML/shell
// sensitive key-value redaction while preserving documentation placeholders such as <YOUR_TOKEN>.
func RedactText(redactor *guard.Redactor, s string) string {
	return redactWithJSONSensitiveKV(redactor, s)
}

func redactWithJSONSensitiveKV(redactor *guard.Redactor, s string) string {
	if s == "" {
		return ""
	}
	if redactor == nil {
		redactor = guard.NewRedactor(guard.RedactionConfig{Enabled: true})
	}
	s, _ = redactor.RedactString(s)
	s = jsonDoubleQuotedKVRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := jsonDoubleQuotedKVRe.FindStringSubmatch(m)
		if len(sub) != 4 || !guard.IsSensitiveKey(sub[1]) || isPlaceholderSecretValue(sub[3]) {
			return m
		}
		return `"` + sub[1] + `"` + sub[2] + `"[redacted]"`
	})
	s = jsonSingleQuotedKVRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := jsonSingleQuotedKVRe.FindStringSubmatch(m)
		if len(sub) != 4 || !guard.IsSensitiveKey(sub[1]) || isPlaceholderSecretValue(sub[3]) {
			return m
		}
		return `'` + sub[1] + `'` + sub[2] + `'[redacted]'`
	})
	s = unquotedKeyQuotedVRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := unquotedKeyQuotedVRe.FindStringSubmatch(m)
		if len(sub) != 6 || !guard.IsSensitiveKey(sub[1]) {
			return m
		}
		val := sub[4]
		quote := `"`
		if sub[5] != "" {
			val = sub[5]
			quote = `'`
		}
		if isPlaceholderSecretValue(val) {
			return m
		}
		return sub[1] + sub[2] + quote + "[redacted]" + quote
	})
	s = jsonEscapedDoubleQuotedKVRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := jsonEscapedDoubleQuotedKVRe.FindStringSubmatch(m)
		if len(sub) != 8 || sub[1] != sub[3] || sub[1] != sub[5] || sub[1] != sub[7] {
			return m
		}
		if !guard.IsSensitiveKey(sub[2]) || isPlaceholderSecretValue(sub[6]) {
			return m
		}
		return sub[1] + `"` + sub[2] + sub[3] + `"` + sub[4] + sub[5] + `"[redacted]` + sub[7] + `"`
	})
	s = jsonEscapedSingleQuotedKVRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := jsonEscapedSingleQuotedKVRe.FindStringSubmatch(m)
		if len(sub) != 8 || sub[1] != sub[3] || sub[1] != sub[5] || sub[1] != sub[7] {
			return m
		}
		if !guard.IsSensitiveKey(sub[2]) || isPlaceholderSecretValue(sub[6]) {
			return m
		}
		return sub[1] + `'` + sub[2] + sub[3] + `'` + sub[4] + sub[5] + `'[redacted]` + sub[7] + `'`
	})
	s = unquotedKeyEscapedQuotedVRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := unquotedKeyEscapedQuotedVRe.FindStringSubmatch(m)
		if len(sub) != 8 || sub[3] != sub[6] || sub[4] != sub[7] {
			return m
		}
		if !guard.IsSensitiveKey(sub[1]) || isPlaceholderSecretValue(sub[5]) {
			return m
		}
		return sub[1] + sub[2] + sub[3] + sub[4] + "[redacted]" + sub[6] + sub[7]
	})
	return s
}

func redactAndTruncate(redactor *guard.Redactor, s string, maxRunes int) string {
	if s == "" || maxRunes <= 0 {
		return ""
	}
	redacted := redactWithJSONSensitiveKV(redactor, s)
	truncated := truncateRunes(redacted, maxRunes)
	return truncateRunes(redactWithJSONSensitiveKV(redactor, truncated), maxRunes)
}

func redactCollapseAndTruncate(redactor *guard.Redactor, s string, maxRunes int) string {
	if s == "" || maxRunes <= 0 {
		return ""
	}
	redactedRaw := redactWithJSONSensitiveKV(redactor, s)
	collapsed := collapseLines(redactedRaw)
	redactedCollapsed := redactWithJSONSensitiveKV(redactor, collapsed)
	truncated := truncateRunes(redactedCollapsed, maxRunes)
	return truncateRunes(redactWithJSONSensitiveKV(redactor, truncated), maxRunes)
}

func isPlaceholderSecretValue(val string) bool {
	v := strings.TrimSpace(val)
	if v == "" || v == "[redacted]" || v == "..." || strings.HasPrefix(v, "${") {
		return true
	}
	if strings.HasPrefix(v, "<") && strings.HasSuffix(v, ">") {
		return true
	}
	upper := strings.ToUpper(v)
	switch upper {
	case "REDACTED", "NULL", "NONE", "TRUE", "FALSE", "CHANGEME":
		return true
	}
	return strings.HasPrefix(upper, "YOUR_") || strings.HasPrefix(upper, "REPLACE_")
}

func briefOutcome(output, errText, status string, redactor *guard.Redactor) string {
	if e := strings.TrimSpace(errText); e != "" {
		return "error: " + redactCollapseAndTruncate(redactor, e, RecentToolOutMaxRunes)
	}
	if o := strings.TrimSpace(output); o != "" {
		return "ok: " + redactCollapseAndTruncate(redactor, o, RecentToolOutMaxRunes)
	}
	if s := strings.TrimSpace(status); s != "" {
		return redactCollapseAndTruncate(redactor, s, RecentToolOutMaxRunes)
	}
	return "ok"
}

// CondenseConversation formats items with recency weighting, redacts all content through
// guard.Redactor, and enforces:
//   - earlier items (before the latest 8): <= 300 runes/msg + [Tool: name], section cap <= 3,000 runes
//   - latest 8 items: <= 3,000 runes/msg + tool names, brief args, and outcomes
//   - overall output <= 18,000 runes
func CondenseConversation(items []ConversationItem, redactor *guard.Redactor) string {
	if len(items) == 0 {
		return ""
	}
	if redactor == nil {
		redactor = guard.NewRedactor(guard.RedactionConfig{Enabled: true})
	}

	split := 0
	if len(items) > RecentDetailedItems {
		split = len(items) - RecentDetailedItems
	}
	earlier := items[:split]
	recent := items[split:]

	var earlierSection string
	if len(earlier) > 0 {
		formatted := make([]string, 0, len(earlier))
		for _, item := range earlier {
			formatted = append(formatted, formatEarlierItem(item, redactor))
		}
		// Keep the most recent earlier items that fit within EarlierSectionMaxRunes.
		header := "## Earlier Turns\n"
		budget := EarlierSectionMaxRunes - utf8.RuneCountInString(header)
		var keptRev []string
		used := 0
		for i := len(formatted) - 1; i >= 0; i-- {
			entry := formatted[i]
			if entry == "" {
				continue
			}
			sep := 0
			if len(keptRev) > 0 {
				sep = 1
			}
			entryRunes := utf8.RuneCountInString(entry)
			if used+sep+entryRunes > budget {
				if len(keptRev) == 0 && budget > 0 {
					keptRev = append(keptRev, redactAndTruncate(redactor, entry, budget))
				}
				break
			}
			keptRev = append(keptRev, entry)
			used += sep + entryRunes
		}
		if len(keptRev) > 0 {
			for l, r := 0, len(keptRev)-1; l < r; l, r = l+1, r-1 {
				keptRev[l], keptRev[r] = keptRev[r], keptRev[l]
			}
			earlierSection = redactAndTruncate(redactor, header+strings.Join(keptRev, "\n"), EarlierSectionMaxRunes)
		}
	}

	recentEntries := make([]string, 0, len(recent))
	for _, item := range recent {
		if entry := formatRecentItem(item, redactor); entry != "" {
			recentEntries = append(recentEntries, entry)
		}
	}

	var b strings.Builder
	if earlierSection != "" {
		b.WriteString(earlierSection)
		if len(recentEntries) > 0 {
			b.WriteString("\n\n")
		}
	}
	if len(recentEntries) > 0 {
		b.WriteString("## Recent Turns\n")
		b.WriteString(strings.Join(recentEntries, "\n\n"))
	}

	condensed := redactWithJSONSensitiveKV(redactor, b.String())
	if utf8.RuneCountInString(condensed) > MaxCondensedRunes {
		// Trim from the front or back cleanly while keeping the most recent turns visible when possible.
		condensed = trimCondensedToCap(earlierSection, recentEntries, redactor, MaxCondensedRunes)
	}
	return condensed
}

func trimCondensedToCap(earlierSection string, recentEntries []string, redactor *guard.Redactor, capRunes int) string {
	// Keep newest recent entries first, then include earlierSection if room remains.
	recentHeader := "## Recent Turns\n"
	var keptRecentRev []string
	used := utf8.RuneCountInString(recentHeader)
	for i := len(recentEntries) - 1; i >= 0; i-- {
		entry := recentEntries[i]
		sep := 0
		if len(keptRecentRev) > 0 {
			sep = 2
		}
		n := utf8.RuneCountInString(entry)
		if used+sep+n > capRunes {
			if len(keptRecentRev) == 0 && capRunes > used {
				keptRecentRev = append(keptRecentRev, truncateRunes(entry, capRunes-used))
			}
			break
		}
		keptRecentRev = append(keptRecentRev, entry)
		used += sep + n
	}
	for l, r := 0, len(keptRecentRev)-1; l < r; l, r = l+1, r-1 {
		keptRecentRev[l], keptRecentRev[r] = keptRecentRev[r], keptRecentRev[l]
	}
	recentBlock := ""
	if len(keptRecentRev) > 0 {
		recentBlock = recentHeader + strings.Join(keptRecentRev, "\n\n")
	}
	var out string
	if earlierSection != "" && recentBlock != "" {
		rem := capRunes - utf8.RuneCountInString(recentBlock) - 2
		if rem > 40 {
			out = truncateRunes(earlierSection, rem) + "\n\n" + recentBlock
		} else {
			out = recentBlock
		}
	} else if recentBlock != "" {
		out = recentBlock
	} else {
		out = earlierSection
	}
	redacted := redactWithJSONSensitiveKV(redactor, out)
	return truncateRunes(redacted, capRunes)
}

func formatEarlierItem(item ConversationItem, redactor *guard.Redactor) string {
	role := roleLabel(item.Role)
	msg := redactCollapseAndTruncate(redactor, strings.TrimSpace(item.Text), EarlierMsgMaxRunes)
	var toolTags []string
	for _, tc := range item.ToolCalls {
		name := strings.TrimSpace(tc.Name)
		if name != "" {
			toolTags = append(toolTags, fmt.Sprintf("[Tool: %s]", redactCollapseAndTruncate(redactor, name, 80)))
		}
	}
	var parts []string
	if msg != "" {
		parts = append(parts, msg)
	}
	if len(toolTags) > 0 {
		parts = append(parts, strings.Join(toolTags, " "))
	}
	if len(parts) == 0 {
		return ""
	}
	return fmt.Sprintf("[%s] %s", role, strings.Join(parts, " "))
}

func formatRecentItem(item ConversationItem, redactor *guard.Redactor) string {
	role := roleLabel(item.Role)
	msg := redactAndTruncate(redactor, strings.TrimSpace(item.Text), RecentMsgMaxRunes)
	var b strings.Builder
	b.WriteString("[" + role + "]")
	if msg != "" {
		b.WriteString(" ")
		b.WriteString(msg)
	}
	for _, tc := range item.ToolCalls {
		name := redactCollapseAndTruncate(redactor, strings.TrimSpace(tc.Name), 80)
		if name == "" {
			continue
		}
		b.WriteString("\n  - Tool: ")
		b.WriteString(name)
		if args := strings.TrimSpace(tc.Args); args != "" {
			b.WriteString(" | args: ")
			b.WriteString(redactAndTruncate(redactor, args, RecentToolArgsMaxRunes))
		}
		if out := strings.TrimSpace(tc.Outcome); out != "" {
			b.WriteString(" | ")
			b.WriteString(redactCollapseAndTruncate(redactor, out, RecentToolOutMaxRunes))
		}
	}
	if msg == "" && len(item.ToolCalls) == 0 {
		return ""
	}
	return b.String()
}

func roleLabel(role string) string {
	if strings.EqualFold(strings.TrimSpace(role), "user") {
		return "User"
	}
	return "Assistant"
}

func collapseLines(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	if maxRunes == 1 {
		return "…"
	}
	return string(r[:maxRunes-1]) + "…"
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
