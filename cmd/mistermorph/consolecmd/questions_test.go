package consolecmd

import (
	"context"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/channelruntime/taskruntime"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/runtimecontrol"
)

func TestConsoleAsksUser(t *testing.T) {
	tests := []struct {
		name    string
		trigger daemonruntime.TaskTrigger
		want    bool
	}{
		{"chat", daemonruntime.TaskTrigger{Source: "ui", Event: "chat_submit", Ref: consoleChatTriggerRef}, true},
		{"default ui trigger", daemonruntime.TaskTrigger{Source: "ui", Event: "chat_submit", Ref: "web/console"}, false},
		{"awareness", daemonruntime.TaskTrigger{Source: "console", Event: "awareness_heartbeat"}, false},
		{"agent link", daemonruntime.TaskTrigger{Source: "agentlink", Event: "reply", Ref: consoleChatTriggerRef}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := consoleAsksUser(tt.trigger); got != tt.want {
				t.Fatalf("consoleAsksUser() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestConsoleTaskQuestionsPublishAndSettle(t *testing.T) {
	hub := newConsoleStreamHub()
	frames, unsubscribe := hub.Subscribe("task_1")
	defer unsubscribe()
	questions := &consoleTaskQuestions{taskID: "task_1", hub: hub}
	settle, err := questions.show(context.Background(), taskruntime.UserQuestion{
		ID:      "q1",
		Text:    "Which?",
		Options: []taskruntime.UserQuestionOption{{Label: "A"}, {Label: "B"}},
	})
	if err != nil {
		t.Fatalf("show() error = %v", err)
	}
	if frame := <-frames; len(frame.Questions) != 1 || frame.Questions[0].Status != consoleQuestionOpen {
		t.Fatalf("open frame = %#v", frame.Questions)
	}
	settle(context.Background(), &runtimecontrol.Answer{Text: "B", Option: 1})
	frame := <-frames
	if len(frame.Questions) != 1 || frame.Questions[0].Status != consoleQuestionAnswered || frame.Questions[0].Answer != "B" || *frame.Questions[0].Option != 1 {
		t.Fatalf("answered frame = %#v", frame.Questions)
	}

	settleTyped, _ := questions.show(context.Background(), taskruntime.UserQuestion{ID: "q2", Text: "Why?"})
	<-frames
	settleTyped(context.Background(), &runtimecontrol.Answer{Text: "because", Option: -1})
	<-frames
	settleNone, _ := questions.show(context.Background(), taskruntime.UserQuestion{ID: "q3", Text: "Now?"})
	<-frames
	settleNone(context.Background(), nil)
	<-frames

	got := questions.snapshot()
	if len(got) != 3 || *got[1].Option != -1 || got[1].Answer != "because" || got[2].Status != consoleQuestionExpired || got[2].Option != nil {
		t.Fatalf("snapshot = %#v", got)
	}
}

func TestConsoleAnswerQuestion(t *testing.T) {
	r := &consoleLocalRuntime{consoleExecutionState: &consoleExecutionState{runControl: runtimecontrol.New()}}
	lease, err := r.runControl.StartLease(context.Background(), 0, runtimecontrol.ActiveRun{
		Runtime:         "console",
		ConversationKey: "console:topic",
		TaskID:          "task_1",
	})
	if err != nil {
		t.Fatalf("StartLease() error = %v", err)
	}
	defer lease.Finish()

	if _, err := r.answerQuestion(context.Background(), daemonruntime.AnswerQuestionRequest{TaskID: "task_1"}); err == nil {
		t.Fatal("answerQuestion() without question_id error = nil")
	}
	ask := func(options []string) <-chan runtimecontrol.Answer {
		done := make(chan runtimecontrol.Answer, 1)
		go func() {
			answer, _ := lease.AwaitAnswer(context.Background(), "q1", options)
			done <- answer
		}()
		return done
	}
	answerUntilTaken := func(req daemonruntime.AnswerQuestionRequest) daemonruntime.AnswerQuestionResponse {
		deadline := time.Now().Add(2 * time.Second)
		for {
			resp, err := r.answerQuestion(context.Background(), req)
			if err != nil {
				t.Fatalf("answerQuestion() error = %v", err)
			}
			if resp.Answered || time.Now().After(deadline) {
				return resp
			}
			time.Sleep(time.Millisecond)
		}
	}

	done := ask([]string{"A", "B"})
	if resp := answerUntilTaken(daemonruntime.AnswerQuestionRequest{TaskID: "task_1", QuestionID: "q1", Option: 1}); !resp.Answered || resp.Answer != "B" {
		t.Fatalf("choice response = %#v", resp)
	}
	if answer := <-done; answer.Text != "B" || answer.Option != 1 {
		t.Fatalf("choice answer = %#v", answer)
	}

	done = ask(nil)
	if resp := answerUntilTaken(daemonruntime.AnswerQuestionRequest{TaskID: "task_1", QuestionID: "q1", Text: " later "}); !resp.Answered || resp.Answer != "later" {
		t.Fatalf("typed response = %#v", resp)
	}
	if answer := <-done; answer.Text != "later" || !answer.Typed() {
		t.Fatalf("typed answer = %#v", answer)
	}

	if resp, _ := r.answerQuestion(context.Background(), daemonruntime.AnswerQuestionRequest{TaskID: "task_1", QuestionID: "q1", Option: 0}); resp.Answered {
		t.Fatalf("answer to a closed question = %#v", resp)
	}
}

// The task routes see a chat task's open question on the run control: waiting until it closes.
func TestConsoleRoutesAwaitingAnswerFollowsTheOpenQuestion(t *testing.T) {
	r := &consoleLocalRuntime{consoleExecutionState: &consoleExecutionState{runControl: runtimecontrol.New()}}
	awaiting := r.routesOptions("token").TaskTopic.AwaitingAnswer
	if awaiting == nil {
		t.Fatal("AwaitingAnswer = nil")
	}
	lease, err := r.runControl.StartLease(context.Background(), 0, runtimecontrol.ActiveRun{
		Runtime:         "console",
		ConversationKey: "console:topic",
		TaskID:          "task_1",
	})
	if err != nil {
		t.Fatalf("StartLease() error = %v", err)
	}
	defer lease.Finish()
	if awaiting("task_1") {
		t.Fatal("waiting before any question")
	}
	question, err := lease.OpenQuestion("q1", []string{"A", "B"}, false)
	if err != nil {
		t.Fatalf("OpenQuestion() error = %v", err)
	}
	defer question.Close()
	if !awaiting("task_1") || awaiting("task_2") {
		t.Fatal("the open question is not the task's wait")
	}
	if resp, _ := r.answerQuestion(context.Background(), daemonruntime.AnswerQuestionRequest{TaskID: "task_1", QuestionID: "q1", Option: 0}); !resp.Answered {
		t.Fatalf("answerQuestion() = %#v", resp)
	}
	if awaiting("task_1") {
		t.Fatal("still waiting after the answer")
	}
}

// A running task's open question and approval card, as its stream shows them, are its live result;
// a task with none has nothing.
func TestLiveTaskResultCarriesTheStreamsQuestionsAndElevations(t *testing.T) {
	r := &consoleLocalRuntime{streamHub: newConsoleStreamHub()}
	if live := r.liveTaskResult("t1"); len(live) != 0 {
		t.Fatalf("no stream: %+v", live)
	}
	questions := &consoleTaskQuestions{taskID: "t1", hub: r.streamHub}
	if _, err := questions.show(context.Background(), taskruntime.UserQuestion{
		ID: "q1", Text: "Trust /tmp/try-cc?", ChoicesOnly: true,
		Options: []taskruntime.UserQuestionOption{{Label: "Yes"}, {Label: "No"}},
	}); err != nil {
		t.Fatal(err)
	}
	// A later frame (the reply's progress) still carries the question.
	r.streamHub.PublishStatus("t1", "running")
	r.streamHub.PublishElevations("t1", []consoleElevation{{ID: "e1", Command: "id", Status: "open"}})
	live := r.liveTaskResult("t1")
	asked, _ := live["questions"].([]consoleQuestion)
	if len(asked) != 1 || asked[0].ID != "q1" || asked[0].Status != consoleQuestionOpen || len(asked[0].Options) != 2 {
		t.Fatalf("questions = %+v", live["questions"])
	}
	if cards, _ := live["elevations"].([]consoleElevation); len(cards) != 1 || cards[0].ID != "e1" {
		t.Fatalf("elevations = %+v", live["elevations"])
	}
	if live := r.liveTaskResult("other"); len(live) != 0 {
		t.Fatalf("other task: %+v", live)
	}
}

func TestConsoleTaskQuestionsCarryWorkerMetadataConcurrently(t *testing.T) {
	hub := newConsoleStreamHub()
	questions := &consoleTaskQuestions{taskID: "task_w", hub: hub}
	settle1, err := questions.show(context.Background(), taskruntime.UserQuestion{
		ID:          "q_w1",
		Text:        "Allow command?",
		ChoicesOnly: true,
		Worker:      &agent.WorkerMetadata{ID: "worker-1", Name: "Curie"},
		Options:     []taskruntime.UserQuestionOption{{Label: "Allow"}, {Label: "Deny"}},
	})
	if err != nil {
		t.Fatalf("show(w1) error = %v", err)
	}
	settle2, err := questions.show(context.Background(), taskruntime.UserQuestion{
		ID:      "q_w2",
		Text:    "Which branch?",
		Worker:  &agent.WorkerMetadata{ID: "worker-2", Name: "Einstein"},
		Options: []taskruntime.UserQuestionOption{{Label: "main"}, {Label: "dev"}},
	})
	if err != nil {
		t.Fatalf("show(w2) error = %v", err)
	}

	// Answering worker-1 must settle only worker-1 while worker-2 remains open.
	settle1(context.Background(), &runtimecontrol.Answer{Text: "Allow", Option: 0})
	snap := questions.snapshot()
	if len(snap) != 2 {
		t.Fatalf("snapshot len = %d, want 2", len(snap))
	}
	if snap[0].Worker == nil || snap[0].Worker.Name != "Curie" || snap[0].Status != consoleQuestionAnswered {
		t.Fatalf("q0 = %+v", snap[0])
	}
	if snap[1].Worker == nil || snap[1].Worker.Name != "Einstein" || snap[1].Status != consoleQuestionOpen {
		t.Fatalf("q1 = %+v", snap[1])
	}

	settle2(context.Background(), &runtimecontrol.Answer{Text: "dev", Option: 1})
	snap = questions.snapshot()
	if snap[1].Status != consoleQuestionAnswered || snap[1].Answer != "dev" {
		t.Fatalf("q1 after settle = %+v", snap[1])
	}
}
