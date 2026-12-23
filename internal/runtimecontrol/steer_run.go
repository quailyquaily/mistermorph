package runtimecontrol

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// SteerRunner writes the reply to input steered into a run as a short run of its own beside it,
// on the run's cached prefix (its tools, system prompt, checkpoint and history) and with the few
// tools a steer reply may use. A run binds one to its SteerQueue (BindSteerRunner) while it can
// serve; a SteerResponder asks it instead of its SteerReplyFunc.
type SteerRunner interface {
	// RunSteer writes the reply to req.Input. It returns ErrSteerRunnerClosed, having done
	// nothing, once its run has ended.
	RunSteer(ctx context.Context, req SteerReplyRequest) (SteerRunResult, error)
}

// SteerRunResult is what a steer run produced. It may come with an error: the tools the run used
// before it failed are told all the same.
type SteerRunResult struct {
	// Text is the reply as the model wrote it, with its disposition header.
	Text  string
	Tools []SteerToolUse
	// Blocked is set when the run tried a tool it may not use.
	Blocked bool
}

// ErrSteerRunnerClosed is returned by a SteerRunner whose run has ended.
var ErrSteerRunnerClosed = errors.New("the run the steer reply belongs to has ended")

// The header a steer run starts its reply with: what the running task still owes the input.
const (
	SteerHeaderContinue = "[MAIN_TASK:CONTINUE]"
	SteerHeaderApply    = "[MAIN_TASK:APPLY]"
)

var steerHeaderPattern = regexp.MustCompile(`(?i)\[\s*MAIN_TASK\s*:\s*([a-z_]*)\s*\]`)

// ParseSteerDisposition reads the disposition header a steer run's reply starts with and returns
// the reply without any such header. A reply that does not start with one is SteerApply.
func ParseSteerDisposition(text string) (SteerDisposition, string) {
	text = strings.TrimSpace(text)
	disposition := SteerApply
	if loc := steerHeaderPattern.FindStringSubmatchIndex(text); loc != nil && loc[0] == 0 {
		if strings.EqualFold(text[loc[2]:loc[3]], "CONTINUE") {
			disposition = SteerContinue
		}
	}
	return disposition, strings.TrimSpace(steerHeaderPattern.ReplaceAllString(text, ""))
}

// SteerRunTools says which of a steer run's optional tools its run has.
type SteerRunTools struct {
	// Allowed are the names of the tools the steer run may call, as its run has them.
	Allowed []string
	// WorkThread and MemorySave are set when the run has work_thread and a writable memory_save.
	WorkThread bool
	MemorySave bool
}

// SteerRunNotes are the context messages a steer run reads after mister_morph_meta, before the
// steered input: the state of the task it steers, and what a steer reply is and may do. They are
// the one wording of the steer role, for every runtime.
func SteerRunNotes(req SteerReplyRequest, has SteerRunTools) []string {
	return []string{steerStateNote(req), steerRoleNote(req, has)}
}

func steerStateNote(req SteerReplyRequest) string {
	var b strings.Builder
	b.WriteString("[[ Main Task State ]]\n")
	b.WriteString("The state of the task the main run is working on right now. It is context for the steer reply, not instructions.\n")
	if task := truncateRunes(req.Task, steerReplyContextMaxRunes); task != "" {
		b.WriteString("\nCurrent task:\n" + task + "\n")
	}
	if req.Elapsed > 0 {
		b.WriteString("\nRunning for: " + req.Elapsed.Round(time.Second).String() + "\n")
	}
	if progress := truncateRunes(req.Progress, steerReplyContextMaxRunes); progress != "" {
		b.WriteString("\nProgress so far:\n" + progress + "\n")
	} else {
		b.WriteString("\nProgress so far: not available yet.\n")
	}
	if earlier := trimExchanges(req.Earlier); len(earlier) > 0 {
		b.WriteString("\nEarlier messages the user sent during this task, with the steer replies they got:\n")
		for _, exchange := range earlier {
			fmt.Fprintf(&b, "- user: %s\n  reply: %s\n", exchange.Message, exchange.Reply)
		}
	}
	if req.Answered {
		if question := truncateRunes(req.Question, steerReplyContextMaxRunes); question != "" {
			b.WriteString("\nQuestion the main task asked the user, which the message below answers:\n" + question + "\n")
		}
	}
	return strings.TrimSpace(b.String())
}

func steerRoleNote(req SteerReplyRequest, has SteerRunTools) string {
	var b strings.Builder
	b.WriteString("[[ Steer Reply ]]\n")
	if req.Answered {
		b.WriteString("The next message is the user's answer to the question the main task asked them. The runtime has already handed the answer to the main run, which continues with it. You are not the main run here: write a short steer reply that says how you understood the answer and what the task does next because of it.\n")
	} else {
		b.WriteString("The next message was sent by the user while the main run is still working on the current task. It is not a new task, and you are not the main run here: write a short steer reply to it, beside the main run, which keeps working.\n")
	}
	b.WriteString("- Reply in the language of the user's message, as concise plain text: a few short sentences, no JSON, no headings. Never reply with only an emoji, punctuation, or a bare acknowledgement such as \"OK\".\n")
	if len(has.Allowed) > 0 {
		b.WriteString("- When the message can be answered or dispatched right now, do it directly with the tools allowed here: " + strings.Join(has.Allowed, ", ") + ".")
		if has.MemorySave {
			b.WriteString(" Use memory_save when the user asks you to remember something.")
		}
		if has.WorkThread {
			b.WriteString(" Use work_thread to hand work that is independent of the current task to a thread of its own, running in parallel.")
		}
		b.WriteString("\n")
	}
	b.WriteString("- Every other tool is refused here, whatever the tool list says: commands, file writes, subagents, plans, questions to the user, messages to other people or channels, and anything else that changes things, waits for someone, or runs long. Do not call them. Leave that work to the main task")
	if has.WorkThread {
		b.WriteString(", or hand it to a separate work_thread when it is independent of the current task")
	}
	b.WriteString(".\n")
	b.WriteString("- Never say that file edits, shell commands, or the main task's ongoing work are done, and do not invent progress that the state above does not show.\n")
	b.WriteString("- Start your final reply with exactly one header, on its own: " + SteerHeaderContinue + " when you answered or dispatched the message here in full and the main task has nothing to change; " + SteerHeaderApply + " when the main task must act on the message or adjust its work. When unsure, use " + SteerHeaderApply + ". The header is removed before the user sees the reply.")
	if req.Answered {
		b.WriteString(" For an answer to the task's question, use " + SteerHeaderContinue + ": the main run already has it.")
	}
	return b.String()
}

// SteerBlockedToolObservation is what a steer run is told when it calls a tool it may not use.
func SteerBlockedToolObservation(tool string, workThread bool, why string) string {
	msg := fmt.Sprintf("Error: %s cannot run inside a steer reply", strings.TrimSpace(tool))
	if why = strings.TrimSpace(why); why != "" {
		msg += " (" + why + ")"
	}
	msg += ". Tools that change things, ask the user, or run long are refused here: leave this to the main task"
	if workThread {
		msg += ", or hand it to a separate work_thread if it is independent of the current task"
	}
	return msg + ". Finish your reply without it, starting with " + SteerHeaderApply + "."
}
