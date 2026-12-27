package agent

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"strings"
	"time"
	"unicode"
)

const (
	// maxCycleSignatures is how many distinct calls a stuck cycle may consist of and still be
	// counted. A call whose signature is new joins the table; it clears the table only when the
	// table is full. A cycle of up to three calls (A A, A B A B, A B C A B C) never brings a
	// fourth, so its counts keep growing, while work that keeps making new calls between its
	// repeated ones (edit, test, edit, test) clears the table before the repeated call's count
	// reaches a limit. A cycle of four or more distinct calls is not counted.
	maxCycleSignatures = 3
	// toolSearchRunsBeforeBlock: tool_search with the same arguments runs once; a second call
	// cannot find anything the first did not.
	toolSearchRunsBeforeBlock = 1
	// identicalOutputRunsBeforeBlock: a call may run this many times in a row with the same
	// result before the next one is blocked.
	identicalOutputRunsBeforeBlock = 4
	// sameSignatureRunsBeforeBlock: a call may run this many times, whatever it returns, before
	// the next one is blocked. It bounds calls whose result never repeats byte for byte (a time,
	// a duration, a request ID in it).
	sameSignatureRunsBeforeBlock = 19
	// blockedRepeatsBeforeForceConclusion: a call that was not run (blocked here, an unknown tool,
	// the repeat limit, a refusal by a hook or the guard) and is made again this many times in a
	// row ends the run's tool use.
	blockedRepeatsBeforeForceConclusion = 3

	toolLoopSummaryMaxRunes = 240
)

// toolLoopBlock is why a call is not run.
type toolLoopBlock int

const (
	toolLoopNotBlocked toolLoopBlock = iota
	// toolLoopSameResult: the call ran before and kept returning the same result.
	toolLoopSameResult
	// toolLoopSameArguments: the call ran many times with the same arguments.
	toolLoopSameArguments
	// toolLoopSearchRepeated: tool_search already ran with these arguments.
	toolLoopSearchRepeated
)

type toolSignatureStreak struct {
	lastObsHash uint64
	hasLastObs  bool
	// identicalOutRuns counts the runs in a row that returned the same result.
	identicalOutRuns int
	// sameSignatureRuns counts the runs, whatever they returned.
	sameSignatureRuns int
	// extraRun lets a call that is over a limit run once more: a new call ran since it was
	// blocked, so its result may have changed.
	extraRun bool
}

// toolLoopGuard finds a run that keeps making the same tool call. It is run-local state, used
// from the loop's own goroutine only.
type toolLoopGuard struct {
	streaks map[string]*toolSignatureStreak
	// blocked counts, per signature, the calls in a row that were not run.
	blocked map[string]int
}

func newToolLoopGuard() *toolLoopGuard {
	return &toolLoopGuard{streaks: map[string]*toolSignatureStreak{}, blocked: map[string]int{}}
}

// reset forgets everything: the user gave the run something new to act on.
func (g *toolLoopGuard) reset() {
	if g == nil {
		return
	}
	clear(g.streaks)
	clear(g.blocked)
}

// check reports whether the call with this signature should not be run, and the counts that
// decided it.
func (g *toolLoopGuard) check(signature string, toolNameKey string) (toolLoopBlock, int) {
	if g == nil || signature == "" {
		return toolLoopNotBlocked, 0
	}
	entry := g.streaks[signature]
	if entry == nil {
		return toolLoopNotBlocked, 0
	}
	// A search's result does not change with what else the run did, so it gets no extra run.
	if toolNameKey == toolSearchToolName && entry.sameSignatureRuns >= toolSearchRunsBeforeBlock {
		return toolLoopSearchRepeated, entry.sameSignatureRuns
	}
	if entry.extraRun {
		return toolLoopNotBlocked, 0
	}
	switch {
	case entry.identicalOutRuns >= identicalOutputRunsBeforeBlock:
		return toolLoopSameResult, entry.identicalOutRuns
	case entry.sameSignatureRuns >= sameSignatureRunsBeforeBlock:
		return toolLoopSameArguments, entry.sameSignatureRuns
	}
	return toolLoopNotBlocked, 0
}

// noteSkipped records a call that was not run and returns how many times in a row that has now
// happened to its signature.
func (g *toolLoopGuard) noteSkipped(signature string) int {
	if g == nil || signature == "" {
		return 0
	}
	g.blocked[signature]++
	return g.blocked[signature]
}

// skippedCount is how many times in a row the signature's call was not run.
func (g *toolLoopGuard) skippedCount(signature string) int {
	if g == nil {
		return 0
	}
	return g.blocked[signature]
}

// noteExecuted records a call that ran and what it returned.
func (g *toolLoopGuard) noteExecuted(signature string, observation string) {
	if g == nil || signature == "" {
		return
	}
	obsHash := toolObservationHash(observation)
	if entry := g.streaks[signature]; entry != nil {
		entry.extraRun = false
		entry.sameSignatureRuns++
		if entry.hasLastObs && entry.lastObsHash == obsHash {
			entry.identicalOutRuns++
		} else {
			entry.identicalOutRuns = 1
		}
		entry.lastObsHash, entry.hasLastObs = obsHash, true
		delete(g.blocked, signature)
		return
	}
	// A call the table does not hold is progress: nothing that was refused before it counts
	// any more, and a call blocked for repeating may run once more, since its result may
	// differ now.
	clear(g.blocked)
	if len(g.streaks) >= maxCycleSignatures {
		clear(g.streaks)
	} else {
		for _, entry := range g.streaks {
			entry.extraRun = true
		}
	}
	g.streaks[signature] = &toolSignatureStreak{
		lastObsHash:       obsHash,
		hasLastObs:        true,
		identicalOutRuns:  1,
		sameSignatureRuns: 1,
	}
}

// canonicalToolCallSignature identifies a call by its tool and arguments, in a fixed length
// whatever the size of the arguments.
func canonicalToolCallSignature(name string, params map[string]any) string {
	key := normalizedToolName(name)
	if key == "" {
		return ""
	}
	b, _ := json.Marshal(params)
	sum := sha256.Sum256(b)
	return fmt.Sprintf("%s:%x", key, sum[:16])
}

func toolObservationHash(observation string) uint64 {
	normalized := normalizeObservationForLoopHash(observation)
	h := fnv.New64a()
	_, _ = h.Write([]byte(normalized))
	return h.Sum64()
}

// normalizeObservationForLoopHash strips volatile timing/timestamp fields from JSON
// observations recursively and normalizes leading standalone RFC3339/Unix-ms timestamp
// envelope lines on non-JSON outputs so polling endpoints that vary only by timestamps
// or durations still trigger identicalOutputRunsBeforeBlock, while preserving genuine
// domain values elsewhere.
func normalizeObservationForLoopHash(observation string) string {
	trimmed := strings.TrimSpace(observation)
	if len(trimmed) < 2 {
		return trimmed
	}
	if normalizedJSON, ok := normalizeJSONObservationForLoopHash(trimmed); ok {
		return normalizedJSON
	}
	rest := trimmed
	hadTimestampPrefix := false
	for {
		nl := strings.IndexByte(rest, '\n')
		if nl < 0 {
			break
		}
		firstLine := strings.TrimRight(rest[:nl], "\r")
		if !isStandaloneTimestampLine(firstLine) {
			break
		}
		after := strings.TrimLeft(rest[nl+1:], "\r\n")
		if strings.TrimSpace(after) == "" {
			break
		}
		hadTimestampPrefix = true
		rest = after
	}
	if !hadTimestampPrefix {
		return trimmed
	}
	if normalizedRest, ok := normalizeJSONObservationForLoopHash(rest); ok {
		return "<ts>\n" + normalizedRest
	}
	return "<ts>\n" + rest
}

func normalizeJSONObservationForLoopHash(trimmed string) (string, bool) {
	if len(trimmed) < 2 {
		return "", false
	}
	first, last := trimmed[0], trimmed[len(trimmed)-1]
	if !((first == '{' && last == '}') || (first == '[' && last == ']')) {
		return "", false
	}
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.UseNumber()
	var parsed any
	if err := dec.Decode(&parsed); err != nil {
		return "", false
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return "", false
	}
	cleaned := stripVolatileObservationValue(parsed)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(cleaned); err != nil {
		return "", false
	}
	return strings.TrimSpace(buf.String()), true
}

func isStandaloneTimestampLine(line string) bool {
	s := strings.TrimSpace(line)
	if s == "" {
		return false
	}
	if len(s) >= 2 && s[0] == '[' && s[len(s)-1] == ']' {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	if isUnixMillisLiteral(s) {
		return true
	}
	if strings.ContainsAny(s, "Tt") {
		if _, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return true
		}
	}
	return false
}

func isUnixMillisLiteral(s string) bool {
	if len(s) != 13 || s[0] == '0' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func stripVolatileObservationValue(v any) any {
	switch typed := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for k, val := range typed {
			if isVolatileObservationKey(k) {
				continue
			}
			out[k] = stripVolatileObservationValue(val)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, elem := range typed {
			out[i] = stripVolatileObservationValue(elem)
		}
		return out
	default:
		return v
	}
}

func isVolatileObservationKey(key string) bool {
	if key == "" {
		return false
	}
	lower := strings.ToLower(key)
	switch lower {
	case "timestamp", "duration", "elapsed":
		return true
	}
	if len(lower) > 3 && (strings.HasSuffix(lower, "_ms") || strings.HasSuffix(lower, "_at")) {
		return true
	}
	// CamelCase *Ms / *At (and *MS when prefixed by a camelCase stem), keeping words like
	// "items", "params", "format", and "chat" intact.
	if len(key) > 2 && (strings.HasSuffix(key, "Ms") || strings.HasSuffix(key, "At")) {
		return true
	}
	if len(key) > 2 && strings.HasSuffix(key, "MS") && containsLowerRune(key[:len(key)-2]) {
		return true
	}
	return false
}

func containsLowerRune(s string) bool {
	for _, r := range s {
		if unicode.IsLower(r) {
			return true
		}
	}
	return false
}

// toolLoopObservation is what the model is given in place of the result of a blocked call.
func toolLoopObservation(toolName string, block toolLoopBlock, runs int, blockedRepeats int) string {
	payload := map[string]any{
		"error_code":      "ERR_IDENTICAL_TOOL_CALL_LOOP",
		"tool":            strings.TrimSpace(toolName),
		"blocked_repeats": blockedRepeats,
	}
	const wayOut = " Do not repeat this exact call: try different arguments or another tool, wait longer between checks if you are polling background work, or reply to the user explaining what is still running or missing."
	switch block {
	case toolLoopSearchRepeated:
		payload["message"] = "This tool_search call already ran in this run with the same arguments, and its result cannot change. Not run again. A tool it did not find is not available here: use the tools you have, or tell the user what is missing."
	case toolLoopSameArguments:
		payload["message"] = fmt.Sprintf("This call already ran %d times with the same arguments. Not run again.", runs) + wayOut
		payload["same_argument_runs"] = runs
	default:
		payload["message"] = fmt.Sprintf("This call returned the same result %d times in a row. Not run again.", runs) + wayOut
		payload["identical_runs"] = runs
	}
	b, _ := json.Marshal(payload)
	return string(b)
}

// toolLoopCallSummary names a call for the user: the tool and its arguments as a UI shows them
// (redacted and shortened by the log options), cut to a line.
func toolLoopCallSummary(toolName string, params map[string]any, opts LogOptions) string {
	name := strings.TrimSpace(toolName)
	args := toolDisplayArgsSummary(name, params, opts)
	if len(args) == 0 {
		return name
	}
	b, err := json.Marshal(args)
	if err != nil {
		return name
	}
	return name + " " + truncateDisplayRunes(string(b), toolLoopSummaryMaxRunes)
}
