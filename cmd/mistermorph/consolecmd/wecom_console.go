package consolecmd

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/guard"
	runtimecore "github.com/quailyquaily/mistermorph/internal/channelruntime/core"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/wecom"
	"github.com/spf13/viper"
)

// Only an in-process job carries this capability. No task trigger, text,
// reconstructed queue entry or chat history can become a WeCom grant.
type weComOrigin struct {
	ctx     context.Context
	channel *wecom.Runtime
	request wecom.Request
}

const weComTaskSource = "wecom_private_console"
const consoleOnlyReply = "Please open the WeCom conversation in Morph to see my reply."

var errWeComSession = errors.New("private Console session unavailable")

var (
	privateProof = regexp.MustCompile(`(?i)/(?:confirm|pair|approve)(?:\s|$)|(?:^|\s)[a-zA-Z0-9_-]{21}[AQgw](?:$|\s)`)
	savedRecord  = regexp.MustCompile(`(?i)"(?:summary|detail)"\s*:`)
)

func usableContext(g *guard.Guard, text string) bool {
	if g == nil || !g.Enabled() || privateProof.MatchString(text) {
		return false
	}
	_, sensitive := g.RedactString(text)
	return !sensitive
}

func consoleBridgeAllowed(v *viper.Viper) bool {
	return v != nil && v.GetBool("guard.enabled") && v.GetBool("guard.redaction.enabled") && consolePasswordConfigured(v.GetString("console.password"), v.GetString("console.password_hash"))
}

func (r *consoleLocalRuntime) weComBridge(reader *viper.Viper) *wecom.ConsoleBridge {
	if r == nil || !r.wecomAuthActive || !consoleBridgeAllowed(reader) || r.store == nil || r.consoleExecutionState == nil || r.runner == nil {
		return nil
	}
	// No raw input logging or provider call during local admission.
	return &wecom.ConsoleBridge{Valid: func(s string) bool {
		g, err := r.captureGeneration()
		if err != nil {
			return false
		}
		defer g.release()
		return consoleBridgeAllowed(g.reader) && usableContext(approvalGuardForGeneration(g), s)
	}, Run: r.runWeComConsole}
}

func (r *consoleLocalRuntime) runWeComConsole(ctx context.Context, ch *wecom.Runtime, q wecom.Request) (string, error) {
	gen, err := r.captureGeneration()
	if err != nil {
		return "", err
	}
	defer gen.release()
	policy := approvalGuardForGeneration(gen)
	if ch == nil || ch != r.wecomRuntime.Load() || ch.OwnerSuspended() || !consoleBridgeAllowed(gen.reader) || !usableContext(policy, q.Text) {
		return "", errWeComSession
	}
	var job consoleLocalTaskJob
	err = ch.StartConsole(ctx, q, func(topic string) error {
		if r.currentGeneration() != gen || r.wecomRuntime.Load() != ch {
			return errWeComSession
		}
		// Never dispatch commands or steer another running topic. A session has
		// one private, randomly scoped topic. Only Console assigns its workspace.
		var err error
		job, err = r.enqueueWeComOwner(&weComOrigin{ctx, ch, q}, gen, topic)
		return err
	})
	if err != nil {
		return "", err
	}
	r.currentLogger().Info("wecom_direct_task", "request", q.ID, "task_id", job.TaskID)
	answer, err := r.awaitWeComFinal(ctx, job, policy)
	r.currentLogger().Info("wecom_direct_final", "task_id", job.TaskID, "reply_ready", err == nil)
	return answer, err
}

func (r *consoleLocalRuntime) enqueueWeComOwner(origin *weComOrigin, gen *consoleLocalRuntimeGeneration, topic string) (consoleLocalTaskJob, error) {
	var zero consoleLocalTaskJob
	// StartConsole holds the channel locks. Suspension is published before
	// waiting for them, so this check is safe even inside Console persistence.
	check := func() error {
		if origin.channel == nil || origin.channel != r.wecomRuntime.Load() || origin.channel.OwnerSuspended() || origin.ctx.Err() != nil {
			return errWeComSession
		}
		return nil
	}
	text := origin.request.Text
	if topic == "" || strings.TrimSpace(text) == "" || strings.HasPrefix(strings.TrimSpace(text), "/") || check() != nil {
		return zero, errWeComSession
	}
	id := uuid.NewSHA1(uuid.NameSpaceOID, []byte("wecom-private:"+topic)).String()
	title := "WeCom · Private chat"
	if t, ok := r.store.GetTopic(id); ok {
		if t == nil || t.DeletedAt != nil || t.Incognito || t.JobID != "" || t.StartedFrom != "" {
			return zero, errWeComSession
		}
		title = ""
	}
	trigger := daemonruntime.TaskTrigger{Source: weComTaskSource, Event: "direct_owner_message", Ref: "wecom/private"}
	timeout := min(time.Hour, consoleDefaultTimeoutFromReader(gen.reader))
	job, _, _, err := r.acceptTaskWithOptions(gen, text, "", "", timeout, id, title, "", nil, trigger, consoleAdmissionOptions{beforeCommit: check})
	if err != nil {
		return zero, err
	}
	job.weCom = origin
	gen.acquire()
	// A pause during the journal append cannot undo that event. Retire the
	// task without handing it to the runner. Already handed-off jobs must
	// still pass CheckConsole at worker start and on every approval resume.
	if err := check(); err != nil {
		gen.release()
		_ = runtimecore.MarkTaskFailed(r.store, job.TaskID, "WeCom session expired", true)
		return zero, err
	}
	// Direct admission to the very same per-topic runner, without a persistent
	// bus replay path. It owns this reference once enqueued.
	err = r.runner.TryEnqueue(job.ConversationKey, func(version uint64) consoleLocalTaskJob { job.Version = version; return job })
	if err != nil {
		gen.release()
		_ = runtimecore.MarkTaskFailed(r.store, job.TaskID, "Private task queue unavailable", false)
		return zero, err
	}
	return job, nil
}

func (r *consoleLocalRuntime) weComWorkerContext(parent context.Context, job consoleLocalTaskJob) (context.Context, func(), error) {
	o := job.weCom
	if o == nil || o.channel == nil || r.wecomRuntime.Load() != o.channel || o.ctx.Err() != nil || parent.Err() != nil || job.Generation != r.currentGeneration() || job.Trigger.Source != weComTaskSource || !consoleBridgeAllowed(job.Generation.reader) || job.Task != strings.TrimSpace(o.request.Text) {
		return nil, nil, errWeComSession
	}
	if err := o.channel.CheckConsole(o.ctx, o.request, job.ResumeApprovalID != ""); err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(o.ctx, cancel)
	if o.ctx.Err() != nil {
		stop()
		cancel()
		return nil, nil, errWeComSession
	}
	return ctx, func() { stop(); cancel() }, nil
}

// Only terminal text of this exact task crosses back. Never forward a
// trace, approval, tool output, reasoning field, attachment or raw error.
func (r *consoleLocalRuntime) awaitWeComFinal(ctx context.Context, job consoleLocalTaskJob, g *guard.Guard) (string, error) {
	tick := time.NewTicker(350 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-tick.C:
			t, ok := r.store.Get(job.TaskID)
			if !ok || t == nil || t.ID != job.TaskID || t.TopicID != job.TopicID || t.Task != job.Task {
				return "", errWeComSession
			}
			switch t.Status {
			case daemonruntime.TaskDone:
				return weComConsoleOutput(ctx, g, t.Result)
			case daemonruntime.TaskFailed, daemonruntime.TaskCanceled:
				return checkWeComOutput(ctx, g, "I couldn’t finish that task. Check the WeCom conversation in Morph before trying again.")
			case daemonruntime.TaskQueued, daemonruntime.TaskRunning, daemonruntime.TaskPending: // Guard decisions stay on the signed-in Console.
			default:
				return "", errWeComSession
			}
		}
	}
}

func weComConsoleOutput(ctx context.Context, g *guard.Guard, result any) (string, error) {
	if ctx.Err() != nil || !g.Enabled() {
		return "", errWeComSession
	}
	fields, _ := result.(map[string]any)
	var output any
	switch f := fields["final"].(type) {
	case *agent.Final:
		if f != nil {
			output = f.Output
		}
	case map[string]any:
		output = f["output"]
	}
	s, _ := output.(string)
	// A board skill can append a Console-only control. Preserve the answer,
	// never forward a canvas command or an artifact path to the external chat.
	s = strings.TrimSpace(s)
	for _, block := range []string{"```canvas", "```artifact"} {
		if i := strings.Index(s, block); i >= 0 {
			s = strings.TrimSpace(s[:i])
		}
	}
	if s == "" || len(s) > 20480 || !usableContext(g, s) || savedRecord.MatchString(s) {
		s = consoleOnlyReply
	}
	return checkWeComOutput(ctx, g, s)
}
