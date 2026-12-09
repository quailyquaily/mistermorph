package consolecmd

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/agentsettings"
	"github.com/quailyquaily/mistermorph/internal/configutil"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/spf13/viper"
)

type llmSettingsPayload = agentsettings.LLMSettingsPayload
type agentSettingsTestResult = agentsettings.ConnectionTestResult

type agentSettingsConnectionTestOptions struct {
	InspectPrompt     bool
	InspectRequest    bool
	RequestTimeoutRaw string
	Reader            agentsettings.Reader
}

func (s *server) handleAgentSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPut {
		s.settingsWriteMu.Lock()
		defer s.settingsWriteMu.Unlock()
	}
	configPath, err := resolveConsoleConfigPath()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	owner := agentsettings.NewFileOwner(agentsettings.FileOwnerOptions{
		ConfigPath: configPath,
		Reader:     s.currentRuntimeConfigReader(),
		OSStore:    s.secretStore,
	})
	agentsettings.NewHandler(agentsettings.HandlerOptions{Owner: owner}).Settings(w, r)
}

// The Skills page reads the console agent's skills through the same file owner as its settings.
func (s *server) agentSkillsHandler() (*agentsettings.Handler, error) {
	configPath, err := resolveConsoleConfigPath()
	if err != nil {
		return nil, err
	}
	owner := agentsettings.NewFileOwner(agentsettings.FileOwnerOptions{
		ConfigPath: configPath,
		Reader:     s.currentRuntimeConfigReader(),
		OSStore:    s.secretStore,
	})
	return agentsettings.NewHandler(agentsettings.HandlerOptions{Owner: owner, SkillCanvasRun: s.startSkillCanvasTask}), nil
}

// canvasSubmit submits a canvas action's task to the Console's own agent; nil when it runs none.
func (s *server) canvasSubmit() daemonruntime.SubmitFunc {
	if s != nil && s.localRuntime != nil {
		if generation := s.localRuntime.currentGeneration(); generation != nil {
			return func(ctx context.Context, req daemonruntime.SubmitTaskRequest) (daemonruntime.SubmitTaskResponse, error) {
				generation.acquire()
				return s.localRuntime.submitTaskWithGeneration(ctx, generation, req)
			}
		}
	}
	return nil
}

// startSkillCanvasTask starts the task of a checked canvas action on the Console's own agent.
func (s *server) startSkillCanvasTask(ctx context.Context, run agentsettings.SkillCanvasRun) (agentsettings.SkillCanvasRunResult, error) {
	return daemonruntime.StartSkillCanvasTask(ctx, s.canvasSubmit(), run)
}

// startPluginCanvasTask does the same for an action of a plugin's page.
func (s *server) startPluginCanvasTask(ctx context.Context, task plugins.CanvasTask) (plugins.CanvasTaskResult, error) {
	return daemonruntime.StartPluginCanvasTask(ctx, s.canvasSubmit(), task)
}

// A skill's canvas: its page and state are read, and its one writing route starts a task.
func (s *server) handleAgentSkillCanvas(w http.ResponseWriter, r *http.Request) {
	handler, err := s.agentSkillsHandler()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handler.SkillCanvas(w, r)
}

func (s *server) handleAgentSkillCanvasState(w http.ResponseWriter, r *http.Request) {
	handler, err := s.agentSkillsHandler()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handler.SkillCanvasState(w, r)
}

func (s *server) handleAgentSkillCanvasAction(w http.ResponseWriter, r *http.Request) {
	handler, err := s.agentSkillsHandler()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handler.SkillCanvasAction(w, r)
}

func (s *server) handleAgentSkills(w http.ResponseWriter, r *http.Request) {
	handler, err := s.agentSkillsHandler()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handler.Skills(w, r)
}

func (s *server) handleAgentSkillDetail(w http.ResponseWriter, r *http.Request) {
	handler, err := s.agentSkillsHandler()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handler.SkillDetail(w, r)
}

// The file browser reads one folder or one file of a skill; neither route writes anything.
func (s *server) handleAgentSkillDir(w http.ResponseWriter, r *http.Request) {
	handler, err := s.agentSkillsHandler()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handler.SkillDir(w, r)
}

func (s *server) handleAgentSkillFile(w http.ResponseWriter, r *http.Request) {
	handler, err := s.agentSkillsHandler()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	handler.SkillFile(w, r)
}

func (s *server) handleAgentSettingsModels(w http.ResponseWriter, r *http.Request) {
	owner := agentsettings.NewFileOwner(agentsettings.FileOwnerOptions{Reader: s.currentRuntimeConfigReader()})
	agentsettings.NewHandler(agentsettings.HandlerOptions{Owner: owner}).Models(w, r)
}

func (s *server) handleAgentSettingsTest(w http.ResponseWriter, r *http.Request) {
	reader := s.currentRuntimeConfigReader()
	connectionTest := defaultAgentSettingsConnectionTest
	if s != nil && s.agentSettingsConnectionTest != nil {
		connectionTest = s.agentSettingsConnectionTest
	}
	owner := agentsettings.NewFileOwner(agentsettings.FileOwnerOptions{Reader: reader})
	handler := agentsettings.NewHandler(agentsettings.HandlerOptions{
		Owner: owner,
		ConnectionTest: func(ctx context.Context, settings agentsettings.LLMSettingsPayload, current agentsettings.Reader, _ agentsettings.ConnectionTestOptions) (agentsettings.ConnectionTestResult, error) {
			return connectionTest(ctx, settings, agentSettingsConnectionTestOptions{
				InspectPrompt:     s != nil && s.cfg.inspectPrompt,
				InspectRequest:    s != nil && s.cfg.inspectRequest,
				RequestTimeoutRaw: strings.TrimSpace(current.GetString("llm.request_timeout")),
				Reader:            current,
			})
		},
	})
	handler.Test(w, r)
}

func resolveConsoleConfigPath() (string, error) {
	explicit := strings.TrimSpace(viper.GetString("config"))
	if explicit != "" {
		return pathutil.ExpandHomePath(explicit), nil
	}
	return pathutil.DefaultConfigPath(), nil
}

func defaultAgentSettingsConnectionTest(ctx context.Context, settings llmSettingsPayload, opts agentSettingsConnectionTestOptions) (agentSettingsTestResult, error) {
	if opts.Reader == nil {
		return agentSettingsTestResult{}, fmt.Errorf("config reader is nil")
	}
	values, err := agentsettings.ResolveConnectionTestValues(
		opts.Reader,
		settings,
		llmutil.RouteProfileDefault,
		configutil.SecretRefSourceFromReader(opts.Reader),
	)
	if err != nil {
		return agentSettingsTestResult{}, err
	}
	return agentsettings.RunConnectionTest(ctx, values, agentsettings.ConnectionTestOptions{
		InspectPrompt:  opts.InspectPrompt,
		InspectRequest: opts.InspectRequest,
	})
}
