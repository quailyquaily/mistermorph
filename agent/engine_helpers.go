package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/quailyquaily/mistermorph/llm"
)

const (
	forceConclusionFallbackOutputTemplate = "I made it through %d steps, then got stuck while wrapping up: %s. pfft pfft pfft, pff pff pff."
	forceConclusionReasonModelCallFailed  = "the model request ffffffailed, wwwtttfffff."
	forceConclusionReasonFinalFormat      = "the final answer format was iiiinvalid. cooommonn, you can do itttt."
	forceConclusionReasonTypeTemplate     = "the model returned %q instead of a final answer, wwwtttfffff."
)

func buildForceConclusionFallbackOutput(stepCount int, reason string) string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "an unknown issue came up"
	}
	return fmt.Sprintf(forceConclusionFallbackOutputTemplate, stepCount, reason)
}

func summarizeForceConclusionModelError(err error) string {
	if err == nil {
		return forceConclusionReasonModelCallFailed
	}

	msg := strings.ToLower(strings.TrimSpace(err.Error()))
	switch {
	case strings.Contains(msg, "timeout"), strings.Contains(msg, "deadline exceeded"):
		return "the model request timed out"
	case strings.Contains(msg, "rate limit"), strings.Contains(msg, "too many requests"), strings.Contains(msg, "429"):
		return "the model request was rate-limited"
	case strings.Contains(msg, "network"), strings.Contains(msg, "connection"), strings.Contains(msg, "dial"), strings.Contains(msg, "refused"), strings.Contains(msg, "reset"):
		return "there was a network issue reaching the model"
	default:
		return forceConclusionReasonModelCallFailed
	}
}

type forceConclusionReason string

const (
	forceConclusionMaxSteps     forceConclusionReason = "max_steps"
	forceConclusionTokenBudget  forceConclusionReason = "token_budget"
	forceConclusionParseRetries forceConclusionReason = "parse_retries_exhausted"
	forceConclusionTaskDeadline forceConclusionReason = "task_deadline_exceeded"
	forceConclusionToolLoop     forceConclusionReason = "identical_tool_call_loop"
)

func (e *Engine) forceConclusion(ctx context.Context, st *engineLoopState, reason forceConclusionReason, log *slog.Logger) (*Final, *Context, error) {
	if st == nil || st.agentCtx == nil {
		return nil, nil, fmt.Errorf("nil engine state")
	}
	agentCtx := st.agentCtx
	deadlineReached := errors.Is(ctx.Err(), context.DeadlineExceeded)
	if ctx.Err() != nil && !deadlineReached {
		return nil, agentCtx, ctx.Err()
	}
	if deadlineReached {
		// A child must stop with its parent, not start an independent conclusion.
		if SubtaskDepthFromContext(ctx) > 0 {
			return nil, agentCtx, ctx.Err()
		}
		// The task may expire between reaching a limit and starting its summary.
		reason = forceConclusionTaskDeadline
		st.deadlineConclusion = true
		// Providers enforce the selected profile's request_timeout per attempt.
		// Detach only the execution deadline; user/session cancellation must still
		// reach the summary even after the execution context has expired.
		parent, _ := ctx.Value(taskTimeoutParentKey{}).(context.Context)
		ctx = context.WithoutCancel(ctx)
		if parent != nil {
			summaryCtx, cancel := context.WithCancelCause(ctx)
			stop := context.AfterFunc(parent, func() { cancel(context.Cause(parent)) })
			defer func() {
				stop()
				cancel(nil)
			}()
			if parent.Err() != nil {
				cancel(context.Cause(parent))
			}
			ctx = summaryCtx
			if ctx.Err() != nil {
				return nil, agentCtx, ctx.Err()
			}
		}
	}
	if log == nil {
		log = e.log.With("model", st.model)
	}
	steps := len(agentCtx.Steps)
	log.Warn("force_conclusion", "reason", reason, "steps", steps, "messages", len(st.messages))
	var prompt string
	switch reason {
	case forceConclusionMaxSteps:
		prompt = "You have reached the maximum number of steps."
	case forceConclusionTokenBudget:
		prompt = "You have exceeded the token budget."
	case forceConclusionParseRetries:
		prompt = "Your responses could not be parsed and the response-format retry limit has been exhausted."
	case forceConclusionToolLoop:
		prompt = fmt.Sprintf("You kept making the same tool call (%s) although it was no longer run, so tool use was stopped. Tell the user which call kept returning the same result or which tool or capability was unavailable, mention any background work that is still running, and summarize what has been completed so far.", st.toolLoopStop)
	case forceConclusionTaskDeadline:
		prompt = "The parent task deadline has expired. Do not run any more tools. Summarize the available results, explicitly identify unfinished or failed work, and do not claim that all work completed. Provide your partial final output NOW as a JSON final response."
	}
	if reason != forceConclusionTaskDeadline {
		prompt += " Do not run any more tools. Provide your final output NOW as a JSON final response."
	}
	if deadlineReached {
		if st.onStream != nil {
			// Reset any partial response from the expired request before summarizing.
			if err := st.onStream(llm.StreamEvent{Done: true}); err != nil {
				log.Warn("force_conclusion_stream_reset_error", "error", err.Error())
			}
		}
	}
	st.messages = append(st.messages, llm.Message{
		Role:    "user",
		Content: prompt,
	})
	st.protectLastMessage()
	finishFallback := func(reason string) (*Final, *Context, error) {
		var fallback *Final
		if deadlineReached {
			fallback = &Final{Output: deadlinePartialOutput(agentCtx), Plan: agentCtx.Plan}
		} else if e.fallbackFinal != nil {
			fallback = e.fallbackFinal()
		} else {
			fallback = &Final{Output: buildForceConclusionFallbackOutput(steps, reason), Plan: agentCtx.Plan}
		}
		fallback, err := e.finalEgress(ctx, st, agentCtx.MaxSteps, fallback, nil)
		return fallback, agentCtx, err
	}

	result, err := e.callMainWithContextCompaction(ctx, st, agentCtx.MaxSteps, nil)
	if err != nil {
		log.Error("force_conclusion_llm_error", "error", err.Error())
		if ctx.Err() != nil {
			return nil, agentCtx, ctx.Err()
		}
		return finishFallback(summarizeForceConclusionModelError(err))
	}
	if ctx.Err() != nil {
		return nil, agentCtx, ctx.Err()
	}
	agentCtx.AddUsage(result.Usage, result.Duration)

	resp, err := ParseResponse(result)
	if err != nil {
		log.Warn("force_conclusion_parse_error", "error", err.Error())
		return finishFallback(forceConclusionReasonFinalFormat)
	}
	if resp.Type != TypeFinal && resp.Type != TypeFinalAnswer {
		log.Warn("force_conclusion_invalid_type", "type", resp.Type)
		return finishFallback(fmt.Sprintf(forceConclusionReasonTypeTemplate, resp.Type))
	}
	log.Info("force_conclusion_final")
	fp := resp.FinalPayload()
	if agentCtx.Plan != nil && fp != nil && (fp.Plan == nil || deadlineReached) {
		fp.Plan = agentCtx.Plan
	}
	if deadlineReached && fp != nil && len(resp.RawFinalAnswer) > 0 {
		// Keep raw consumers consistent with the preserved partial plan, too.
		var payload map[string]any
		if err := json.Unmarshal(resp.RawFinalAnswer, &payload); err != nil {
			return finishFallback(forceConclusionReasonFinalFormat)
		}
		payload["plan"] = fp.Plan
		resp.RawFinalAnswer, err = json.Marshal(payload)
		if err != nil {
			return finishFallback(forceConclusionReasonFinalFormat)
		}
	}
	fp, err = e.finalEgress(ctx, st, agentCtx.MaxSteps, fp, resp.RawFinalAnswer)
	return fp, agentCtx, err
}

func deadlinePartialOutput(ctx *Context) string {
	var output strings.Builder
	output.WriteString("Task deadline reached. This is a partial result; unfinished work has not been confirmed as completed.")
	if len(ctx.Steps) == 0 {
		output.WriteString("\nNo tool results were recorded before the deadline.")
	}
	for _, step := range ctx.Steps {
		fmt.Fprintf(&output, "\n\n[%s] %s\n%s", toolEventStatus(step.Error), step.Action, truncateString(step.Observation, 2000))
	}
	return output.String()
}

func toolArgsSummary(toolName string, params map[string]any, opts LogOptions, debugMode bool) map[string]any {
	if len(params) == 0 {
		return nil
	}

	out := make(map[string]any)
	switch toolName {
	case "url_fetch":
		if v, ok := params["url"].(string); ok && strings.TrimSpace(v) != "" {
			out["url"] = sanitizeURLForLog(v, opts)
		}
		if debugMode {
			method := "GET"
			if v, ok := params["method"].(string); ok && strings.TrimSpace(v) != "" {
				method = strings.ToUpper(strings.TrimSpace(v))
			}
			out["method"] = method

			if headers, ok := params["headers"]; ok && headers != nil {
				if mapped, ok := headers.(map[string]string); ok {
					converted := make(map[string]any, len(mapped))
					for k, v := range mapped {
						converted[k] = v
					}
					headers = converted
				}
				out["headers"] = sanitizeValue(headers, opts.MaxStringValueChars, opts.RedactKeys, "")
			}

			if body, ok := params["body"]; ok {
				out["body"] = sanitizeValue(body, opts.MaxStringValueChars, opts.RedactKeys, "")
			}
		}
	case "web_search":
		if v, ok := params["query"].(string); ok && strings.TrimSpace(v) != "" {
			out["query"] = truncateString(strings.TrimSpace(v), opts.MaxStringValueChars)
		}
	case "read_file":
		if v, ok := params["file_path"].(string); ok && strings.TrimSpace(v) != "" {
			out["file_path"] = truncateString(strings.TrimSpace(v), opts.MaxStringValueChars)
		}
	case "contacts_send", "agent_send":
		if v, ok := params["contact_id"].(string); ok && strings.TrimSpace(v) != "" {
			out["contact_id"] = truncateString(strings.TrimSpace(v), opts.MaxStringValueChars)
		}
		if v, ok := params["content_type"].(string); ok && strings.TrimSpace(v) != "" {
			out["content_type"] = truncateString(strings.TrimSpace(v), 80)
		}
		v, ok := params["text"].(string)
		if !ok {
			v, ok = params["message_text"].(string)
		}
		if ok {
			out["has_message_text"] = strings.TrimSpace(v) != ""
		}
		if v, ok := params["message_base64"].(string); ok {
			out["has_message_base64"] = strings.TrimSpace(v) != ""
		}
	case "bash", "powershell":
		if opts.IncludeToolParams {
			for _, key := range []string{"command", "cmd"} {
				if v, ok := params[key].(string); ok && strings.TrimSpace(v) != "" {
					out[key] = truncateString(strings.TrimSpace(v), 500)
					break
				}
			}
		}
	}

	if len(out) == 0 {
		return nil
	}
	return out
}

// toolDisplayCommandMaxChars bounds a bash or powershell command in tool events (what the Console's
// progress shows): any command a person would read whole, a long heredoc cut with a label.
const toolDisplayCommandMaxChars = 6000

// truncateDisplayRunes keeps the first max characters of s, and says how many more there were.
func truncateDisplayRunes(s string, max int) string {
	runes := []rune(s)
	if max <= 0 || len(runes) <= max {
		return s
	}
	return string(runes[:max]) + fmt.Sprintf("\n…(%d more characters not shown)", len(runes)-max)
}

func toolDisplayArgsSummary(toolName string, params map[string]any, opts LogOptions) map[string]any {
	if len(params) == 0 {
		return nil
	}

	opts = normalizeLogOptions(opts)
	opts.IncludeToolParams = true
	if out := toolArgsSummary(toolName, params, opts, false); len(out) > 0 {
		if toolName == "bash" || toolName == "powershell" {
			// Logs keep a command's start; what a UI shows is the command a person reads to see
			// why it failed, so it is whole up to toolDisplayCommandMaxChars, line breaks kept.
			for _, key := range []string{"command", "cmd"} {
				if cmd, ok := params[key].(string); ok {
					out[key] = truncateDisplayRunes(strings.TrimSpace(cmd), toolDisplayCommandMaxChars)
					break
				}
			}
		}
		return out
	}

	maxStr := opts.MaxStringValueChars
	if maxStr <= 0 || maxStr > 240 {
		maxStr = 240
	}
	sanitized, _ := sanitizeValue(redactToolParamValues(toolName, params), maxStr, opts.RedactKeys, "").(map[string]any)
	if len(sanitized) == 0 {
		return nil
	}
	// What the agent asks a subagent or a coder is shown exactly as sent, whole and untrimmed: the
	// Console shows it as the start of that worker's conversation. The tool itself still runs with
	// its own reading of the task (trimmed); only this display copy keeps every character.
	if toolName == spawnToolName || toolName == coderToolName {
		if task, ok := params["task"].(string); ok {
			sanitized["task"] = sanitizeValue(task, 0, opts.RedactKeys, "task")
		}
	}
	return sanitized
}

// RedactToolParamsForDisplay returns a tool call's parameters as a UI may show them: with the
// values the tool keeps secret replaced, the same way tool events and logs show them. The call's
// own parameters are never changed; the result is params itself when nothing is secret, or a
// shallow copy. It is idempotent, so parameters already redacted (such as a tool event's Args)
// can be passed again. Callers must keep executing with the original parameters.
func RedactToolParamsForDisplay(toolName string, params map[string]any) map[string]any {
	if len(params) == 0 {
		return params
	}
	return redactToolParamValues(toolName, params)
}

// redactToolParamValues returns params with the values a tool keeps secret replaced, for logs
// and tool events: job_manage's bash_env values (todo_update was its earlier name), which may be credentials (the names stay),
// a codemode script's source, which may hold the values the script passes to such a tool, and
// config_set's value, which may be a key (its approval and result show it masked where it is one).
func redactToolParamValues(toolName string, params map[string]any) map[string]any {
	switch strings.TrimSpace(toolName) {
	case codeModeToolName:
		return withheldCodeModeParams(params)
	case configSetToolName:
		return withheldConfigSetParams(params)
	case "job_manage", "todo_update":
	default:
		return params
	}
	raw, ok := params["bash_env"]
	if !ok || raw == nil {
		return params
	}
	var entries []any
	switch v := raw.(type) {
	case []any:
		entries = v
	case []map[string]any:
		for _, entry := range v {
			entries = append(entries, entry)
		}
	default:
		// Not the documented shape; nothing in it is shown.
		out := make(map[string]any, len(params))
		for k, v := range params {
			out[k] = v
		}
		out["bash_env"] = "[redacted]"
		return out
	}
	redacted := make([]any, 0, len(entries))
	for _, entry := range entries {
		item, ok := entry.(map[string]any)
		if !ok {
			redacted = append(redacted, "[redacted]")
			continue
		}
		copied := make(map[string]any, len(item))
		for k, v := range item {
			if k == "name" {
				copied[k] = v
			} else {
				copied[k] = "[redacted]"
			}
		}
		redacted = append(redacted, copied)
	}
	out := make(map[string]any, len(params))
	for k, v := range params {
		out[k] = v
	}
	out["bash_env"] = redacted
	return out
}

const codeModeWithheld = "[withheld]"

// withheldCodeModeParams replaces a codemode call's parameters with the size of its script. Which
// values a script passes to its calls is only known once it runs, and it may build them in any
// expression, so no part of the source is shown; each call the script makes is shown on its own,
// with its own redaction. Parameters codemode does not take are left out as well.
// configSetToolName is the agent's config writer (internal/configtools). Its value is withheld from
// logs and events whatever the path: only the tool knows which paths are secret.
const configSetToolName = "config_set"

// configSetValueWithheld stands in for config_set's value in logs and tool events.
const configSetValueWithheld = "[withheld]"

func withheldConfigSetParams(params map[string]any) map[string]any {
	if _, ok := params["value"]; !ok {
		return params
	}
	out := make(map[string]any, len(params))
	for key, value := range params {
		out[key] = value
	}
	out["value"] = configSetValueWithheld
	return out
}

func withheldCodeModeParams(params map[string]any) map[string]any {
	raw, ok := params["code"]
	if !ok {
		return map[string]any{}
	}
	code, isString := raw.(string)
	if !isString {
		return map[string]any{"code": codeModeWithheld}
	}
	if code == codeModeWithheld {
		// Already withheld (a tool event's Args shown again): keep the recorded size, and only
		// as plain numbers.
		out := map[string]any{"code": codeModeWithheld}
		for _, key := range []string{"code_chars", "code_lines"} {
			if isPlainNumber(params[key]) {
				out[key] = params[key]
			}
		}
		return out
	}
	return map[string]any{
		"code":       codeModeWithheld,
		"code_chars": utf8.RuneCountInString(code),
		"code_lines": strings.Count(strings.TrimRight(code, "\n"), "\n") + 1,
	}
}

func isPlainNumber(value any) bool {
	switch v := value.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return true
	case json.Number:
		_, err := v.Float64()
		return err == nil
	default:
		return false
	}
}
