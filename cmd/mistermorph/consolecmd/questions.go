package consolecmd

import (
	"context"
	"strings"
	"sync"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/taskruntime"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/runtimecontrol"
)

// consoleChatTriggerRef marks a task sent from the Console chat, and consoleCLIChatTriggerRef one
// sent from chat attached to this runtime (--runtime-url): the places where a person watches the
// task and can answer its questions and approval cards.
const (
	consoleChatTriggerRef                  = "web/console/chat"
	consoleCLIChatTriggerRef               = "cli/chat"
	consolePluginOrchestrationTriggerEvent = "plugin_orchestration"
)

const (
	consoleQuestionOpen     = "open"
	consoleQuestionAnswered = "answered"
	consoleQuestionExpired  = "expired"
)

// consoleQuestion is a question a task asked (ask_user or a coder worker), as the chat shows it.
type consoleQuestion struct {
	ChoicesOnly bool                             `json:"choices_only,omitempty"`
	ID          string                           `json:"id"`
	Text        string                           `json:"text"`
	Worker      *agent.WorkerMetadata            `json:"worker,omitempty"`
	Options     []taskruntime.UserQuestionOption `json:"options,omitempty"`
	Status      string                           `json:"status"`
	Answer      string                           `json:"answer,omitempty"`
	// Option is the index of the chosen option, or -1 for a typed answer; set when answered.
	Option *int `json:"option,omitempty"`
}

func cloneConsoleQuestions(in []consoleQuestion) []consoleQuestion {
	if len(in) == 0 {
		return nil
	}
	out := make([]consoleQuestion, len(in))
	for i, q := range in {
		out[i] = q
		out[i].Worker = mergeConsoleWorker(nil, q.Worker)
		out[i].Options = append([]taskruntime.UserQuestionOption(nil), q.Options...)
		if q.Option != nil {
			option := *q.Option
			out[i].Option = &option
		}
	}
	return out
}

// consoleAsksUser reports whether a task may ask its person: questions (ask_user) and approval
// cards for elevated commands. That is one sent from the Console chat, from chat, or from a
// capability-authorized orchestration plugin driving a Console topic.
func consoleAsksUser(trigger daemonruntime.TaskTrigger) bool {
	source := strings.TrimSpace(trigger.Source)
	if source == "plugin" && strings.TrimSpace(trigger.Event) == consolePluginOrchestrationTriggerEvent {
		return true
	}
	if source != "ui" {
		return false
	}
	switch strings.TrimSpace(trigger.Ref) {
	case consoleChatTriggerRef, consoleCLIChatTriggerRef:
		return true
	}
	return false
}

// consoleTaskQuestions keeps a task's questions and publishes each change to the chat.
type consoleTaskQuestions struct {
	mu        sync.Mutex
	taskID    string
	hub       *consoleStreamHub
	questions []consoleQuestion
}

func (q *consoleTaskQuestions) snapshot() []consoleQuestion {
	q.mu.Lock()
	defer q.mu.Unlock()
	return cloneConsoleQuestions(q.questions)
}

func (q *consoleTaskQuestions) publish() {
	if q.hub != nil {
		q.hub.PublishQuestions(q.taskID, q.snapshot())
	}
}

// show is the task's taskruntime.ShowUserQuestionFunc: the chat shows the question as a card, and
// settling it records the answer on the card.
func (q *consoleTaskQuestions) show(_ context.Context, question taskruntime.UserQuestion) (func(context.Context, *runtimecontrol.Answer), error) {
	q.mu.Lock()
	index := len(q.questions)
	q.questions = append(q.questions, consoleQuestion{
		ChoicesOnly: question.ChoicesOnly,
		ID:          question.ID,
		Text:        question.Text,
		Worker:      mergeConsoleWorker(nil, question.Worker),
		Options:     append([]taskruntime.UserQuestionOption(nil), question.Options...),
		Status:      consoleQuestionOpen,
	})
	q.mu.Unlock()
	q.publish()
	return func(_ context.Context, answer *runtimecontrol.Answer) {
		q.mu.Lock()
		settled := &q.questions[index]
		if answer == nil {
			settled.Status = consoleQuestionExpired
		} else {
			option := answer.Option
			if answer.Typed() {
				option = -1
			}
			settled.Status = consoleQuestionAnswered
			settled.Answer = answer.Text
			settled.Option = &option
		}
		q.mu.Unlock()
		q.publish()
	}, nil
}

// answerQuestion answers the open question of a running Console task, with typed text or one of
// its choices.
func (r *consoleLocalRuntime) answerQuestion(_ context.Context, req daemonruntime.AnswerQuestionRequest) (daemonruntime.AnswerQuestionResponse, error) {
	if strings.TrimSpace(req.TaskID) == "" || strings.TrimSpace(req.QuestionID) == "" {
		return daemonruntime.AnswerQuestionResponse{}, daemonruntime.BadRequest("task_id and question_id are required")
	}
	if r == nil || r.runControl == nil {
		return daemonruntime.AnswerQuestionResponse{}, nil
	}
	if text := strings.TrimSpace(req.Text); text != "" {
		ok := r.runControl.AnswerText("console", req.QuestionID, text)
		return daemonruntime.AnswerQuestionResponse{Answered: ok, Answer: text}, nil
	}
	label, ok := r.runControl.Choose("console", req.QuestionID, req.Option)
	return daemonruntime.AnswerQuestionResponse{Answered: ok, Answer: label}, nil
}

// liveTaskResult is what a running task's stream shows that its record holds only once the task
// ends: its questions and approval cards. GET /tasks/{id} adds them to the task, so a Console
// without the stream (it dropped, or never opened) still shows the question the run waits on.
func (r *consoleLocalRuntime) liveTaskResult(taskID string) map[string]any {
	if r == nil || r.streamHub == nil {
		return nil
	}
	frame, ok := r.streamHub.Latest(taskID)
	if !ok {
		return nil
	}
	live := map[string]any{}
	if len(frame.Questions) > 0 {
		live["questions"] = cloneConsoleQuestions(frame.Questions)
	}
	if len(frame.Elevations) > 0 {
		live["elevations"] = cloneConsoleElevations(frame.Elevations)
	}
	return live
}
