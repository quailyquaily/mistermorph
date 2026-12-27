package consolecmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/quailyquaily/mistermorph/guard"
	"github.com/quailyquaily/mistermorph/internal/agentdb"
	"github.com/quailyquaily/mistermorph/internal/agentsettings"
	"github.com/quailyquaily/mistermorph/internal/chatcommands"
	"github.com/quailyquaily/mistermorph/internal/chathistory"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/pathutil"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/internal/skillextract"
	"github.com/quailyquaily/mistermorph/internal/skillsutil"
	"github.com/spf13/viper"
)

type preparedSkillExtraction struct {
	store           *skillextract.Store
	topicID         string
	afterTaskID     string
	snapshot        skillextract.TopicHistorySnapshot
	primaryRoot     string
	skillsRoots     []string
	extraDiscovered []skillextract.DiscoveredSkillSummary
	redactor        *guard.Redactor
	defaultModel    string
}

func skillExtractRedactorForGeneration(generation *consoleLocalRuntimeGeneration, fallbackReader *viper.Viper) *guard.Redactor {
	if g := approvalGuardForGeneration(generation); g != nil {
		if red := g.Redactor(); red != nil {
			return red
		}
	}
	reader := fallbackReader
	if reader == nil && generation != nil {
		reader = generation.reader
	}
	if reader != nil {
		if snap, err := guard.SnapshotFromReader(reader); err == nil {
			return guard.NewRedactor(snap.Config.Redaction)
		}
	}
	return guard.NewRedactor(guard.RedactionConfig{Enabled: true})
}

func (r *consoleLocalRuntime) skillExtractStore(generation *consoleLocalRuntimeGeneration) *skillextract.Store {
	if r == nil {
		return nil
	}
	gen := generation
	if gen == nil {
		gen = r.currentGeneration()
	}
	stateDir := ""
	if r.runtimePathsSet && strings.TrimSpace(r.runtimePaths.StateDir) != "" {
		stateDir = r.runtimePaths.StateDir
	} else if gen != nil && strings.TrimSpace(gen.paths.StateDir) != "" {
		stateDir = gen.paths.StateDir
	} else if reader := r.currentConfigReader(); reader != nil {
		stateDir = pathutil.ExpandHomePath(reader.GetString("file_state_dir"))
	}
	stateDir = strings.TrimSpace(stateDir)
	if stateDir == "" {
		return nil
	}
	redactor := skillExtractRedactorForGeneration(gen, r.currentConfigReader())
	return skillextract.NewStore(agentdb.CachedStateDir(stateDir)).WithRedactor(redactor)
}

func (r *consoleLocalRuntime) resetTopicSkillExtractionOnClear(ctx context.Context, generation *consoleLocalRuntimeGeneration, topicID, clearTaskID string) {
	store := r.skillExtractStore(generation)
	if store == nil {
		return
	}
	if err := store.ClearTopic(ctx, topicID, clearTaskID); err != nil {
		r.currentLogger().Debug("console_skill_extract_clear_reset_failed", "topic_id", topicID, "error", err.Error())
	}
}

func (r *consoleLocalRuntime) preparePostTurnSkillExtraction(job consoleLocalTaskJob) (preparedSkillExtraction, bool) {
	if r == nil || r.store == nil || job.Generation == nil {
		return preparedSkillExtraction{}, false
	}
	generation := job.Generation
	if generation.commonDeps.ResolveLLMRoute == nil || generation.commonDeps.CreateLLMClient == nil {
		return preparedSkillExtraction{}, false
	}

	skillsCfg := skillsutil.SkillsConfigFromReader(generation.reader)
	// Fast short-circuit on Gate 1 before reading topic/task store or opening agent.db.
	if !skillsCfg.Enabled || !skillsCfg.AutoExtractEnabled {
		return preparedSkillExtraction{}, false
	}

	topicID := strings.TrimSpace(job.TopicID)
	if topicID == "" {
		topicID = daemonruntime.ConsoleDefaultTopicID
	}
	storedTask, ok := r.store.Get(job.TaskID)
	if !ok || storedTask == nil {
		return preparedSkillExtraction{}, false
	}
	topicDeleted := false
	if topic, exists := r.store.GetTopic(topicID); exists && topic != nil && topic.DeletedAt != nil {
		topicDeleted = true
	} else if topic, exists := r.store.GetTopic(topicID); exists && topic != nil && topic.Coder != nil {
		// Direct coder sessions have their own external CLI session rather than Morph skills.
		return preparedSkillExtraction{}, false
	}

	cmd, _ := chatcommands.ParseCommand(strings.TrimSpace(job.Task))
	cmd = chatcommands.NormalizeCommand(cmd)
	isCommandTask := chatcommands.IsClearCommand(cmd) || chatcommands.IsContextCompactCommand(job.Task)

	redactor := skillExtractRedactorForGeneration(generation, generation.reader)
	tasks := chathistory.TasksSinceClear(func(cursor string, limit int) []daemonruntime.TaskInfo {
		return r.store.List(daemonruntime.TaskListOptions{TopicID: topicID, Limit: limit, Cursor: cursor})
	})
	snapshot := skillextract.BuildTopicHistorySnapshotWithRedactor(tasks, redactor)

	store := r.skillExtractStore(generation)
	if store == nil {
		return preparedSkillExtraction{}, false
	}
	store = store.WithRedactor(redactor)

	ctx := context.Background()
	if r.consoleExecutionState != nil && r.workersCtx != nil {
		ctx = r.workersCtx
	}

	gateRes, err := store.EvaluateGates(ctx, skillextract.GateInput{
		SkillsEnabled:      skillsCfg.Enabled,
		AutoExtractEnabled: skillsCfg.AutoExtractEnabled,
		MinToolCalls:       skillsCfg.AutoExtractMinToolCalls,
		TopicID:            topicID,
		TopicDeleted:       topicDeleted,
		Incognito:          r.store.TopicIncognito(topicID),
		Task:               *storedTask,
		Trigger:            job.Trigger,
		IsCommandTask:      isCommandTask,
		ClearEpoch:         snapshot.ClearEpoch,
		CompletedToolCalls: snapshot.CompletedToolCalls,
	})
	if err != nil {
		r.currentLogger().Debug("console_skill_extract_gate_error", "topic_id", topicID, "task_id", job.TaskID, "error", err.Error())
		return preparedSkillExtraction{}, false
	}
	if !gateRes.Eligible {
		return preparedSkillExtraction{}, false
	}

	roots := append([]string(nil), skillsCfg.Roots...)
	primaryRoot := ""
	if len(roots) > 0 {
		primaryRoot = roots[0]
	}

	var extraDiscovered []skillextract.DiscoveredSkillSummary
	pluginsEnabled := generation.reader == nil || !generation.reader.IsSet("plugins.enabled") || generation.reader.GetBool("plugins.enabled")
	if pluginsEnabled {
		if stateDir := strings.TrimSpace(generation.paths.StateDir); stateDir != "" && strings.TrimSpace(generation.paths.PluginsDir) != "" {
			pluginSkills, _ := plugins.For(stateDir).SkillsPrompt(generation.logger)
			for _, ps := range pluginSkills {
				if strings.TrimSpace(ps.Name) != "" {
					extraDiscovered = append(extraDiscovered, skillextract.DiscoveredSkillSummary{
						ID:          strings.TrimSpace(ps.Name),
						Description: strings.TrimSpace(ps.Description),
					})
				}
			}
		}
	}

	_, defaultModel := defaultLLMConfigForGeneration(generation)

	return preparedSkillExtraction{
		store:           store,
		topicID:         topicID,
		afterTaskID:     strings.TrimSpace(job.TaskID),
		snapshot:        snapshot,
		primaryRoot:     primaryRoot,
		skillsRoots:     roots,
		extraDiscovered: extraDiscovered,
		redactor:        redactor,
		defaultModel:    defaultModel,
	}, true
}

func (r *consoleLocalRuntime) launchPostTurnSkillExtraction(job consoleLocalTaskJob, prep preparedSkillExtraction) {
	if r == nil || job.Generation == nil {
		return
	}
	ctx := context.Background()
	if r.consoleExecutionState != nil && r.workersCtx != nil {
		ctx = r.workersCtx
	}
	generation := job.Generation
	generation.acquire()
	go func() {
		defer generation.release()
		defer func() {
			if rec := recover(); rec != nil {
				r.currentLogger().Warn("console_skill_extract_panic", "topic_id", prep.topicID, "task_id", prep.afterTaskID, "panic", rec)
				if r.streamHub != nil {
					r.streamHub.PublishSkillExtractDone(prep.topicID, prep.afterTaskID)
				}
			}
		}()

		logger := generation.logger
		if logger == nil {
			logger = r.currentLogger()
		}
		outcome, err := skillextract.RunPipeline(ctx, skillextract.PipelineRequest{
			Store:             prep.store,
			TopicID:           prep.topicID,
			AfterTaskID:       prep.afterTaskID,
			ClearEpoch:        prep.snapshot.ClearEpoch,
			TotalToolCalls:    prep.snapshot.CompletedToolCalls,
			Items:             prep.snapshot.Items,
			PrimarySkillsRoot: prep.primaryRoot,
			SkillsRoots:       prep.skillsRoots,
			ExtraDiscovered:   prep.extraDiscovered,
			Redactor:          prep.redactor,
			DefaultModel:      prep.defaultModel,
			Logger:            logger,
			ResolveRoute:      generation.commonDeps.ResolveLLMRoute,
			CreateClient:      generation.commonDeps.CreateLLMClient,
		})
		if err != nil {
			logger.Debug("console_skill_extract_failed", "topic_id", prep.topicID, "task_id", prep.afterTaskID, "error", err.Error())
			if r.streamHub != nil {
				r.streamHub.PublishSkillExtractDone(prep.topicID, prep.afterTaskID)
			}
			return
		}
		if outcome.Suggestion != nil {
			if r.streamHub != nil {
				r.streamHub.PublishSkillSuggestion(prep.topicID, prep.afterTaskID, outcome.Suggestion)
			}
			if r.notificationHub != nil {
				r.notificationHub.PublishSkillSuggestion(prep.topicID, outcome.Suggestion.ID, outcome.Suggestion.Status)
			}
			return
		}
		if r.streamHub != nil {
			r.streamHub.PublishSkillExtractDone(prep.topicID, prep.afterTaskID)
		}
	}()
}

func (s *server) skillExtractRedactor() *guard.Redactor {
	if s == nil {
		return guard.NewRedactor(guard.RedactionConfig{Enabled: true})
	}
	var gen *consoleLocalRuntimeGeneration
	if s.localRuntime != nil {
		gen = s.localRuntime.currentGeneration()
	}
	return skillExtractRedactorForGeneration(gen, s.currentRuntimeConfigReader())
}

func (s *server) skillExtractStore() (*skillextract.Store, string) {
	if s == nil {
		return nil, ""
	}
	redactor := s.skillExtractRedactor()
	stateDir := strings.TrimSpace(s.cfg.stateDir)
	if stateDir == "" && s.localRuntime != nil {
		if store := s.localRuntime.skillExtractStore(nil); store != nil {
			store = store.WithRedactor(redactor)
			if s.localRuntime.runtimePathsSet {
				return store, s.localRuntime.runtimePaths.StateDir
			}
			if gen := s.localRuntime.currentGeneration(); gen != nil {
				return store, gen.paths.StateDir
			}
		}
	}
	if stateDir == "" {
		if reader := s.currentRuntimeConfigReader(); reader != nil {
			stateDir = pathutil.ExpandHomePath(reader.GetString("file_state_dir"))
		}
	}
	stateDir = strings.TrimSpace(stateDir)
	if stateDir == "" {
		return nil, ""
	}
	return skillextract.NewStore(agentdb.CachedStateDir(stateDir)).WithRedactor(redactor), stateDir
}

func (s *server) currentTopicClearEpoch(topicID string) string {
	if s == nil || s.localRuntime == nil || s.localRuntime.store == nil {
		return ""
	}
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return ""
	}
	tasks := chathistory.TasksSinceClear(func(cursor string, limit int) []daemonruntime.TaskInfo {
		return s.localRuntime.store.List(daemonruntime.TaskListOptions{TopicID: topicID, Limit: limit, Cursor: cursor})
	})
	return skillextract.BuildTopicHistorySnapshot(tasks).ClearEpoch
}

func (s *server) broadcastSkillSuggestion(sug skillextract.Suggestion) {
	if s == nil || s.localRuntime == nil {
		return
	}
	if s.localRuntime.streamHub != nil {
		s.localRuntime.streamHub.PublishSkillSuggestion(sug.TopicID, sug.AfterTaskID, &sug)
	}
	if s.localRuntime.notificationHub != nil {
		s.localRuntime.notificationHub.PublishSkillSuggestion(sug.TopicID, sug.ID, sug.Status)
	}
}

func (s *server) handleTopicSkillSuggestions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	topicID := strings.TrimSpace(r.PathValue("topic_id"))
	if topicID == "" {
		writeError(w, http.StatusBadRequest, "missing topic_id")
		return
	}
	store, _ := s.skillExtractStore()
	if store == nil {
		writeError(w, http.StatusServiceUnavailable, "skill suggestions store is unavailable")
		return
	}
	statusFilter := strings.TrimSpace(r.URL.Query().Get("status"))
	if statusFilter != "" &&
		statusFilter != skillextract.StatusPending &&
		statusFilter != skillextract.StatusAccepted &&
		statusFilter != skillextract.StatusDismissed {
		writeError(w, http.StatusBadRequest, "invalid status filter")
		return
	}
	items, err := store.ListTopicSuggestions(r.Context(), topicID, statusFilter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"topic_id":    topicID,
		"suggestions": items,
	})
}

func (s *server) handleSkillSuggestionAccept(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "missing suggestion id")
		return
	}
	var req struct {
		Content *string `json:"content,omitempty"`
		SkillID *string `json:"skill_id,omitempty"`
	}
	if r.Body != nil {
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
		if err := dec.Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid json")
			return
		}
	}

	store, stateDir := s.skillExtractStore()
	if store == nil {
		writeError(w, http.StatusServiceUnavailable, "skill suggestions store is unavailable")
		return
	}

	s.settingsWriteMu.Lock()
	defer s.settingsWriteMu.Unlock()

	sug, err := store.GetSuggestion(r.Context(), id)
	if errors.Is(err, skillextract.ErrSuggestionNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if sug.Status != skillextract.StatusPending {
		writeError(w, http.StatusConflict, "skill suggestion is already "+sug.Status)
		return
	}

	configPath := strings.TrimSpace(s.cfg.configPath)
	if configPath == "" {
		configPath, err = resolveConsoleConfigPath()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	reader := s.currentRuntimeConfigReader()
	owner := agentsettings.NewFileOwner(agentsettings.FileOwnerOptions{
		ConfigPath: configPath,
		Reader:     reader,
		OSStore:    s.secretStore,
	})
	view, err := owner.View(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if view.ReadOnly {
		reason := strings.TrimSpace(view.ReadOnlyReason)
		if reason == "" {
			reason = "agent settings are read-only"
		}
		writeError(w, http.StatusConflict, reason)
		return
	}

	effectiveSkillID := sug.SkillID
	if req.SkillID != nil {
		effectiveSkillID = strings.TrimSpace(*req.SkillID)
	}
	effectiveContent := sug.Content
	if req.Content != nil {
		effectiveContent = *req.Content
	}

	redactor := s.skillExtractRedactor()
	store = store.WithRedactor(redactor)

	validated, err := skillextract.SanitizeRedactAndValidateSkillMD(effectiveSkillID, effectiveContent, redactor)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	skillsCfg := skillsutil.SkillsConfigFromReader(reader)
	roots := append([]string(nil), skillsCfg.Roots...)
	if len(roots) == 0 && stateDir != "" {
		roots = []string{pathutil.ResolveStateChildDir(stateDir, "skills", "skills")}
	}
	if len(roots) == 0 {
		writeError(w, http.StatusInternalServerError, "primary skills root is not configured")
		return
	}

	committed, err := skillextract.AtomicWriteAndVerifySkill(skillextract.WriteOptions{
		PrimarySkillsRoot: roots[0],
		AllRoots:          roots,
		Action:            sug.Action,
		TargetSkillID:     sug.SkillID,
		SkillID:           validated.SkillID,
		Content:           validated.Content,
		Redactor:          redactor,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := agentsettings.EnableSkill(r.Context(), owner, committed.Skill.ID); err != nil {
		_ = committed.Rollback()
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	committed.Skill.Enabled = true

	updated, err := store.MarkAccepted(
		r.Context(),
		sug.ID,
		committed.Skill.ID,
		committed.Skill.Name,
		committed.Skill.Description,
		validated.Content,
	)
	if err != nil {
		_ = committed.Rollback()
		if errors.Is(err, skillextract.ErrSuggestionResolved) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	_ = s.noteConfigSaved(r.Context())
	s.broadcastSkillSuggestion(updated)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"suggestion": updated,
		"skill":      committed.Skill,
	})
}

func (s *server) handleSkillSuggestionDismiss(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "missing suggestion id")
		return
	}
	store, _ := s.skillExtractStore()
	if store == nil {
		writeError(w, http.StatusServiceUnavailable, "skill suggestions store is unavailable")
		return
	}

	s.settingsWriteMu.Lock()
	defer s.settingsWriteMu.Unlock()

	existing, err := store.GetSuggestion(r.Context(), id)
	if errors.Is(err, skillextract.ErrSuggestionNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	clearEpoch := s.currentTopicClearEpoch(existing.TopicID)
	updated, err := store.Dismiss(r.Context(), id, clearEpoch)
	if errors.Is(err, skillextract.ErrSuggestionNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if errors.Is(err, skillextract.ErrSuggestionResolved) {
		writeError(w, http.StatusConflict, "skill suggestion is already "+updated.Status)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.broadcastSkillSuggestion(updated)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"suggestion": updated,
	})
}

func isConsoleSkillSuggestionRoute(path string) bool {
	path = strings.TrimSpace(path)
	if strings.HasPrefix(path, "/skill-suggestions/") && (strings.HasSuffix(path, "/accept") || strings.HasSuffix(path, "/dismiss")) {
		return true
	}
	return strings.HasPrefix(path, "/topics/") && strings.HasSuffix(path, "/skill-suggestions")
}

func (s *server) serveLocalSkillSuggestionProxy(ctx context.Context, method, requestURI string, body []byte) (int, []byte, error) {
	mux := http.NewServeMux()
	mux.HandleFunc("/topics/{topic_id}/skill-suggestions", s.handleTopicSkillSuggestions)
	mux.HandleFunc("/skill-suggestions/{id}/accept", s.handleSkillSuggestionAccept)
	mux.HandleFunc("/skill-suggestions/{id}/dismiss", s.handleSkillSuggestionDismiss)

	var reader io.Reader = http.NoBody
	if len(body) > 0 {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, requestURI, reader)
	if err != nil {
		return 0, nil, err
	}
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes(), nil
}
