package daemonruntime

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/chatcommands"
	"github.com/quailyquaily/mistermorph/internal/chattrace"
	"github.com/quailyquaily/mistermorph/internal/pagination"
	"github.com/quailyquaily/mistermorph/internal/proctrack"
	"github.com/quailyquaily/mistermorph/internal/taskdomain"
	"github.com/quailyquaily/mistermorph/internal/topicstate"
)

func (routes *routeRegistration) registerTaskRoutes() {
	mux := routes.mux
	opts := routes.options.TaskTopic
	authToken := routes.authToken
	reader := opts.TaskReader
	topicReader := opts.TopicReader
	topicDeleter := opts.TopicDeleter
	createTopic := opts.CreateTopic
	createTopicWithReq := opts.CreateTopicWithRequest
	submit := opts.Submit
	stop := opts.Stop
	replace := opts.Replace
	answerQuestion := opts.AnswerQuestion
	awaitingAnswer := opts.AwaitingAnswer
	liveResult := opts.LiveResult
	answerElevation := opts.AnswerElevation

	submitHTTP := func(w http.ResponseWriter, r *http.Request, req SubmitTaskRequest) {
		if submit == nil {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		resp, err := submit(r.Context(), req)
		if err != nil {
			var rejected *SteerRejectedError
			if errors.As(err, &rejected) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(rejected)
				return
			}
			if msg, ok := badRequestMessage(err); ok {
				http.Error(w, msg, http.StatusBadRequest)
				return
			}
			http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}
	operationHTTP := func(operation chatcommands.OperationKind) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !checkAuth(r, authToken) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			topicID := strings.TrimSpace(r.PathValue("topic_id"))
			kind := operation
			if routes.mode != "console" {
				http.NotFound(w, r)
				return
			}
			if r.Method != http.MethodPost {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			var input OperationRequest
			decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
			decoder.DisallowUnknownFields()
			err := decoder.Decode(&input)
			if (err != nil && !errors.Is(err, io.EOF)) || decoder.Decode(new(any)) != io.EOF {
				http.Error(w, "invalid operation request", http.StatusBadRequest)
				return
			}
			if kind == chatcommands.Init {
				topicID = strings.TrimSpace(input.TopicID)
				if input.Force {
					kind = chatcommands.ForceInit
				}
			} else if topicID == "" || strings.Contains(topicID, "/") || input.TopicID != "" || input.WorkspaceDir != "" || input.Force {
				http.Error(w, "use the topic ID in the path", http.StatusBadRequest)
				return
			}
			submitHTTP(w, r, SubmitTaskRequest{
				Operation:    chatcommands.TaskOperation{Kind: kind},
				TopicID:      topicID,
				WorkspaceDir: input.WorkspaceDir,
				Model:        input.Model,
				LLMProfile:   input.LLMProfile,
				Timeout:      input.Timeout,
				Trigger:      input.Trigger,
			})
		}
	}
	mux.HandleFunc("/workspace/init", operationHTTP(chatcommands.Init))
	mux.HandleFunc("/topics/{topic_id}/clear", operationHTTP(chatcommands.Clear))
	mux.HandleFunc("/topics/{topic_id}/compact", operationHTTP(chatcommands.Compact))
	mux.HandleFunc("/tasks/{task_id}/agents", routes.serveTaskAgents)
	mux.HandleFunc("/tasks/{task_id}/agents/{agent_id}", routes.serveTaskAgents)

	mux.HandleFunc("/tasks", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(r, authToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.Method {
		case http.MethodGet:
			if reader == nil {
				http.Error(w, "task reader is unavailable", http.StatusServiceUnavailable)
				return
			}
			rawStatus := strings.TrimSpace(r.URL.Query().Get("status"))
			status, ok := taskdomain.ParseTaskStatus(rawStatus)
			if !ok {
				http.Error(w, "invalid status", http.StatusBadRequest)
				return
			}
			limit := taskListDefaultLimit
			if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
				parsed, err := strconv.Atoi(rawLimit)
				if err != nil || parsed <= 0 {
					http.Error(w, "invalid limit", http.StatusBadRequest)
					return
				}
				if parsed > taskListMaxLimit {
					http.Error(w, "invalid limit", http.StatusBadRequest)
					return
				}
				limit = parsed
			}
			cursorRaw := strings.TrimSpace(r.URL.Query().Get("cursor"))
			if _, ok := pagination.ParseKeysetCursor(cursorRaw); !ok {
				http.Error(w, "invalid cursor", http.StatusBadRequest)
				return
			}
			items := reader.List(TaskListOptions{
				Status:  status,
				Limit:   limit + 1,
				TopicID: strings.TrimSpace(r.URL.Query().Get("topic_id")),
				Cursor:  cursorRaw,
			})
			markAwaitingAnswer(items, awaitingAnswer)
			page := pagination.PageFromLookahead(items, limit, func(item TaskInfo) string {
				return pagination.EncodeKeysetCursor(item.CreatedAt, item.ID)
			})
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(page)
			return

		case http.MethodPost:
			if submit == nil {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			var req SubmitTaskRequest
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			req.Task = strings.TrimSpace(req.Task)
			if req.Task == "" && len(req.FileReferences) == 0 {
				http.Error(w, "missing task", http.StatusBadRequest)
				return
			}
			if req.Think && (routes.mode != "console" || strings.TrimSpace(req.SteerTargetChildID) != "") {
				http.Error(w, "think requires a Console task without a child target", http.StatusBadRequest)
				return
			}
			submitHTTP(w, r, req)
			return

		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
	})

	mux.HandleFunc("/topics", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(r, authToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.Method {
		case http.MethodGet:
			if topicReader == nil {
				http.Error(w, "topic reader is unavailable", http.StatusServiceUnavailable)
				return
			}
			limit := topicListDefaultLimit
			if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
				parsed, err := strconv.Atoi(rawLimit)
				if err != nil || parsed <= 0 || parsed > topicListMaxLimit {
					http.Error(w, "invalid limit", http.StatusBadRequest)
					return
				}
				limit = parsed
			}
			cursorRaw := strings.TrimSpace(r.URL.Query().Get("cursor"))
			if _, ok := pagination.ParseKeysetCursor(cursorRaw); !ok {
				http.Error(w, "invalid cursor", http.StatusBadRequest)
				return
			}
			items := topicReader.ListTopicsPage(TopicListOptions{Limit: limit + 1, Cursor: cursorRaw})
			page := pagination.PageFromLookahead(items, limit, func(item TopicInfo) string {
				return pagination.EncodeKeysetCursor(item.UpdatedAt, item.ID)
			})
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(page)
			return
		case http.MethodPost:
			if createTopicWithReq == nil && createTopic == nil {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			var req CreateTopicRequest
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			req.Title = strings.TrimSpace(req.Title)
			var (
				topic TopicInfo
				err   error
			)
			if createTopicWithReq != nil {
				topic, err = createTopicWithReq(r.Context(), req)
			} else {
				topic, err = createTopic(req.Title)
			}
			if err != nil {
				if msg, ok := badRequestMessage(err); ok {
					http.Error(w, msg, http.StatusBadRequest)
					return
				}
				http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(topic)
			return
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
	})

	mux.HandleFunc("/tasks/", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(r, authToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		suffix := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/tasks/"))
		if suffix == "" {
			http.Error(w, "missing task_id", http.StatusBadRequest)
			return
		}
		if strings.HasSuffix(suffix, "/stop") {
			if r.Method != http.MethodPost {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			if stop == nil {
				http.Error(w, "stop is unavailable", http.StatusServiceUnavailable)
				return
			}
			taskID := strings.TrimSpace(strings.TrimSuffix(suffix, "/stop"))
			if taskID == "" || strings.Contains(taskID, "/") {
				http.Error(w, "missing task_id", http.StatusBadRequest)
				return
			}
			resp, err := stop(r.Context(), StopTaskRequest{
				TaskID: taskID,
				Reason: "/stop",
			})
			if err != nil {
				if msg, ok := badRequestMessage(err); ok {
					http.Error(w, msg, http.StatusBadRequest)
					return
				}
				http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(resp)
			return
		}

		if strings.HasSuffix(suffix, "/replace") {
			if replace == nil {
				http.NotFound(w, r)
				return
			}
			if r.Method != http.MethodPost {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			taskID := strings.TrimSpace(strings.TrimSuffix(suffix, "/replace"))
			if taskID == "" || strings.Contains(taskID, "/") {
				http.Error(w, "missing task_id", http.StatusBadRequest)
				return
			}
			var req ReplaceTaskRequest
			if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			req.TaskID = taskID
			req.Task = strings.TrimSpace(req.Task)
			req.TopicID = strings.TrimSpace(req.TopicID)
			if req.Task == "" {
				http.Error(w, "missing task", http.StatusBadRequest)
				return
			}
			if req.TopicID == "" {
				http.Error(w, "missing topic_id", http.StatusBadRequest)
				return
			}
			resp, err := replace(r.Context(), req)
			if err != nil {
				status := http.StatusServiceUnavailable
				switch {
				case errors.Is(err, ErrMessageNotFound), errors.Is(err, ErrTopicNotFound):
					status = http.StatusNotFound
				case errors.Is(err, ErrTopicRunning):
					status = http.StatusConflict
				default:
					if _, ok := badRequestMessage(err); ok {
						status = http.StatusBadRequest
					}
				}
				http.Error(w, strings.TrimSpace(err.Error()), status)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(resp)
			return
		}

		// A task's processes: what its commands and coders have running, and what was stopped.
		if strings.HasSuffix(suffix, "/processes") || strings.HasSuffix(suffix, "/processes/kill") {
			serveTaskProcesses(w, r, suffix)
			return
		}

		if strings.HasSuffix(suffix, "/elevation") {
			if answerElevation == nil {
				http.NotFound(w, r)
				return
			}
			if r.Method != http.MethodPost {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			taskID := strings.TrimSpace(strings.TrimSuffix(suffix, "/elevation"))
			if taskID == "" || strings.Contains(taskID, "/") {
				http.Error(w, "missing task_id", http.StatusBadRequest)
				return
			}
			// The body carries the sudo password: it is never logged.
			var req AnswerElevationRequest
			if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req); err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			req.TaskID = taskID
			req.ElevationID = strings.TrimSpace(req.ElevationID)
			if req.ElevationID == "" {
				http.Error(w, "missing elevation_id", http.StatusBadRequest)
				return
			}
			req.Remote = RequestRemote(r)
			resp, err := answerElevation(r.Context(), req)
			if err != nil {
				if msg, ok := badRequestMessage(err); ok {
					http.Error(w, msg, http.StatusBadRequest)
					return
				}
				http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(resp)
			return
		}

		if strings.HasSuffix(suffix, "/answer") {
			if answerQuestion == nil {
				http.NotFound(w, r)
				return
			}
			if r.Method != http.MethodPost {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			taskID := strings.TrimSpace(strings.TrimSuffix(suffix, "/answer"))
			if taskID == "" || strings.Contains(taskID, "/") {
				http.Error(w, "missing task_id", http.StatusBadRequest)
				return
			}
			var req AnswerQuestionRequest
			if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			req.TaskID = taskID
			req.QuestionID = strings.TrimSpace(req.QuestionID)
			if req.QuestionID == "" {
				http.Error(w, "missing question_id", http.StatusBadRequest)
				return
			}
			resp, err := answerQuestion(r.Context(), req)
			if err != nil {
				if msg, ok := badRequestMessage(err); ok {
					http.Error(w, msg, http.StatusBadRequest)
					return
				}
				http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(resp)
			return
		}

		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if reader == nil {
			http.Error(w, "task reader is unavailable", http.StatusServiceUnavailable)
			return
		}
		if strings.Contains(suffix, "/") {
			http.NotFound(w, r)
			return
		}
		info, ok := reader.Get(suffix)
		if !ok || info == nil {
			http.NotFound(w, r)
			return
		}
		// A copy: the reader may hand out its own record.
		task := []TaskInfo{*info}
		markAwaitingAnswer(task, awaitingAnswer)
		if liveResult != nil && task[0].Status == TaskRunning {
			task[0].Result = withLiveResult(task[0].Result, liveResult(task[0].ID))
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(task[0])
	})

	// The tag view's arrangement: the order of the tag groups and of the topics within them.
	// The topics with unfinished tasks, for a running (or waiting) indicator on each topic in the list.
	mux.HandleFunc("/topics/activity", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(r, authToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if reader == nil {
			http.Error(w, "task reader is unavailable", http.StatusServiceUnavailable)
			return
		}
		topics := topicActivity(reader, awaitingAnswer)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			// The clock the completion times are from: the reader's own may be behind or ahead of it.
			"now":    time.Now().UTC().Format(time.RFC3339Nano),
			"topics": topics,
		})
	})

	mux.HandleFunc("/topics/layout", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(r, authToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if opts.TopicLayout == nil || opts.SetTopicLayout == nil {
			http.NotFound(w, r)
			return
		}
		var (
			layout topicstate.Layout
			err    error
		)
		switch r.Method {
		case http.MethodGet:
			layout, err = opts.TopicLayout()
		case http.MethodPut:
			var req topicstate.Layout
			if decodeErr := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); decodeErr != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			layout, err = opts.SetTopicLayout(req)
		default:
			w.Header().Set("Allow", "GET, PUT")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if err != nil {
			http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(layout)
	})

	mux.HandleFunc("/topics/", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(r, authToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		suffix := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/topics/"))
		if suffix == "" {
			http.Error(w, "missing topic_id", http.StatusBadRequest)
			return
		}
		if strings.HasSuffix(suffix, "/regenerate-title") {
			if r.Method != http.MethodPost {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			id := strings.TrimSuffix(suffix, "/regenerate-title")
			if id == "" || strings.Contains(id, "/") || !TopicNameRegenerable(id) {
				http.Error(w, "topic cannot be renamed", http.StatusBadRequest)
				return
			}
			if opts.RegenerateTopicTitle == nil || topicReader == nil {
				http.Error(w, "topic name generation is unavailable", http.StatusServiceUnavailable)
				return
			}
			topic, ok := topicReader.GetTopic(id)
			if !ok || topic == nil || topicDeleted(*topic) {
				http.NotFound(w, r)
				return
			}
			updated, err := opts.RegenerateTopicTitle(r.Context(), id)
			if err != nil {
				status := http.StatusServiceUnavailable
				if errors.Is(err, ErrTopicTitleChanged) || errors.Is(err, ErrTopicTitleBusy) {
					status = http.StatusConflict
				} else if _, ok := badRequestMessage(err); ok {
					status = http.StatusBadRequest
				}
				http.Error(w, err.Error(), status)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(updated)
			return
		}
		if strings.HasSuffix(suffix, "/title") {
			if r.Method != http.MethodPut {
				w.Header().Set("Allow", "PUT")
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			id := strings.TrimSuffix(suffix, "/title")
			if id == "" || strings.Contains(id, "/") || !TopicRenamable(id) {
				http.Error(w, "topic cannot be renamed", http.StatusBadRequest)
				return
			}
			if opts.SetTopicTitle == nil {
				http.Error(w, "topic rename is unavailable", http.StatusServiceUnavailable)
				return
			}
			var req struct {
				Title string `json:"title"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			renamed, err := opts.SetTopicTitle(id, req.Title)
			if err != nil {
				if errors.Is(err, ErrTopicNotFound) {
					http.NotFound(w, r)
					return
				}
				if msg, ok := badRequestMessage(err); ok {
					http.Error(w, msg, http.StatusBadRequest)
					return
				}
				http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(renamed)
			return
		}
		if strings.HasSuffix(suffix, "/title-suggestion") {
			if r.Method != http.MethodPost {
				w.Header().Set("Allow", "POST")
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			id := strings.TrimSuffix(suffix, "/title-suggestion")
			if id == "" || strings.Contains(id, "/") || !TopicRenamable(id) {
				http.Error(w, "topic cannot be renamed", http.StatusBadRequest)
				return
			}
			if opts.SuggestTopicTitle == nil || topicReader == nil {
				http.Error(w, "topic name generation is unavailable", http.StatusServiceUnavailable)
				return
			}
			topic, ok := topicReader.GetTopic(id)
			if !ok || topic == nil || topicDeleted(*topic) {
				http.NotFound(w, r)
				return
			}
			suggestion, err := opts.SuggestTopicTitle(r.Context(), id)
			if err != nil {
				status := http.StatusServiceUnavailable
				if errors.Is(err, ErrTopicTitleBusy) {
					status = http.StatusConflict
				} else if _, ok := badRequestMessage(err); ok {
					status = http.StatusBadRequest
				}
				http.Error(w, err.Error(), status)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(suggestion)
			return
		}
		if strings.HasSuffix(suffix, "/recaps") {
			id := strings.TrimSuffix(suffix, "/recaps")
			if id == "" || strings.Contains(id, "/") {
				http.Error(w, "missing topic_id", http.StatusBadRequest)
				return
			}
			if opts.ServeTopicRecaps == nil {
				http.NotFound(w, r)
				return
			}
			opts.ServeTopicRecaps(w, r, id)
			return
		}
		if strings.HasSuffix(suffix, "/tags") {
			if r.Method != http.MethodPut {
				w.Header().Set("Allow", "PUT")
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			id := strings.TrimSuffix(suffix, "/tags")
			if id == "" || strings.Contains(id, "/") {
				http.Error(w, "missing topic_id", http.StatusBadRequest)
				return
			}
			if opts.SetTopicTags == nil {
				http.Error(w, "topic tags are unavailable", http.StatusServiceUnavailable)
				return
			}
			var req struct {
				Tags []string `json:"tags"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			tagged, err := opts.SetTopicTags(id, req.Tags)
			if err != nil {
				if errors.Is(err, ErrTopicNotFound) {
					http.NotFound(w, r)
					return
				}
				if msg, ok := badRequestMessage(err); ok {
					http.Error(w, msg, http.StatusBadRequest)
					return
				}
				http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(tagged)
			return
		}
		if strings.HasSuffix(suffix, "/plugins") {
			if r.Method != http.MethodPut {
				w.Header().Set("Allow", "PUT")
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			id := strings.TrimSuffix(suffix, "/plugins")
			if id == "" || strings.Contains(id, "/") {
				http.Error(w, "missing topic_id", http.StatusBadRequest)
				return
			}
			if opts.SetTopicPlugins == nil {
				http.Error(w, "topic plugins are unavailable", http.StatusServiceUnavailable)
				return
			}
			var req struct {
				Plugins []string `json:"plugins"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			loaded, err := opts.SetTopicPlugins(id, req.Plugins)
			if err != nil {
				if errors.Is(err, ErrTopicNotFound) {
					http.NotFound(w, r)
					return
				}
				if msg, ok := badRequestMessage(err); ok {
					http.Error(w, msg, http.StatusBadRequest)
					return
				}
				http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(loaded)
			return
		}
		if strings.HasSuffix(suffix, "/coder") {
			if r.Method != http.MethodPut {
				w.Header().Set("Allow", "PUT")
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			id := strings.TrimSuffix(suffix, "/coder")
			if id == "" || strings.Contains(id, "/") {
				http.Error(w, "missing topic_id", http.StatusBadRequest)
				return
			}
			if opts.UpdateTopicCoder == nil {
				http.Error(w, "topic coder settings are unavailable", http.StatusServiceUnavailable)
				return
			}
			var req UpdateTopicCoderRequest
			if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
				http.Error(w, "invalid json", http.StatusBadRequest)
				return
			}
			updated, err := opts.UpdateTopicCoder(id, req)
			if err != nil {
				if errors.Is(err, ErrTopicNotFound) {
					http.NotFound(w, r)
					return
				}
				if errors.Is(err, ErrTopicBusy) || errors.Is(err, ErrTopicRunning) {
					http.Error(w, strings.TrimSpace(err.Error()), http.StatusConflict)
					return
				}
				if msg, ok := badRequestMessage(err); ok {
					http.Error(w, msg, http.StatusBadRequest)
					return
				}
				http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(updated)
			return
		}
		if strings.HasSuffix(suffix, "/stop") {
			if r.Method != http.MethodPost {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			if stop == nil {
				http.Error(w, "stop is unavailable", http.StatusServiceUnavailable)
				return
			}
			topicID := strings.TrimSpace(strings.TrimSuffix(suffix, "/stop"))
			if topicID == "" || strings.Contains(topicID, "/") {
				http.Error(w, "missing topic_id", http.StatusBadRequest)
				return
			}
			resp, err := stop(r.Context(), StopTaskRequest{
				TopicID: topicID,
				Reason:  "/stop",
			})
			if err != nil {
				if msg, ok := badRequestMessage(err); ok {
					http.Error(w, msg, http.StatusBadRequest)
					return
				}
				http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(resp)
			return
		}
		id := suffix
		if strings.Contains(id, "/") {
			http.NotFound(w, r)
			return
		}
		switch r.Method {
		case http.MethodGet:
			if topicReader == nil {
				http.Error(w, "topic reader is unavailable", http.StatusServiceUnavailable)
				return
			}
			topic, ok := topicReader.GetTopic(id)
			if !ok || topic == nil || topicDeleted(*topic) {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(topic)
			return
		case http.MethodDelete:
			if topicDeleter == nil {
				http.Error(w, "topic delete is unavailable", http.StatusServiceUnavailable)
				return
			}
			deleted, err := topicDeleter.DeleteTopic(id)
			if err != nil {
				http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
				return
			}
			if !deleted {
				http.NotFound(w, r)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
}

// TopicActivity reports unfinished work, the latest successful completion, and the latest terminal
// task outcome ("done" or "error"). An empty status means no unfinished work; the client decides
// whether a completion has been viewed. Status is "pending" while a task waits on an approval, else
// "waiting" while a running task waits on the answer to a question it asked, else "running" while a
// task is queued or runs.
// CronRunning counts, apart from Running (which also counts queued tasks), the TODO items' runs
// running now, whether their schedule or Run now started them. Waiting counts the running tasks
// that wait on an answer; Running counts them too. Queued is how many of Running have not started
// yet, and Approvals how many of Pending carry an approval a person can decide: both are always
// sent, so a client can tell a runtime that counts none from an earlier one that does not say.
type TopicActivity struct {
	ID               string     `json:"id"`
	Status           string     `json:"status"`
	Running          int        `json:"running"`
	Queued           int        `json:"queued"`
	Pending          int        `json:"pending"`
	Approvals        int        `json:"approvals"`
	Waiting          int        `json:"waiting,omitempty"`
	CronRunning      int        `json:"cron_running,omitempty"`
	LatestDoneTaskID string     `json:"latest_done_task_id,omitempty"`
	LatestDoneAt     *time.Time `json:"latest_done_at,omitempty"`
	LatestOutcome    string     `json:"latest_outcome,omitempty"`
}

// withLiveResult adds a running task's live entries to its result, keeping any the record has. A
// result that is not an object is left as it is.
func withLiveResult(result any, live map[string]any) any {
	if len(live) == 0 {
		return result
	}
	var merged map[string]any
	switch current := result.(type) {
	case nil:
		merged = make(map[string]any, len(live))
	case map[string]any:
		merged = make(map[string]any, len(current)+len(live))
		for key, value := range current {
			merged[key] = value
		}
	default:
		return result
	}
	for key, value := range live {
		if _, ok := merged[key]; !ok {
			merged[key] = value
		}
	}
	return merged
}

// markAwaitingAnswer sets AwaitingAnswer on the running tasks of items whose run waits on an answer
// now, and clears it on the others.
func markAwaitingAnswer(items []TaskInfo, awaiting func(taskID string) bool) {
	for i := range items {
		items[i].AwaitingAnswer = awaiting != nil && items[i].Status == TaskRunning && awaiting(items[i].ID)
	}
}

func topicActivity(reader TaskReader, awaiting func(taskID string) bool) []TopicActivity {
	type latestTerminal struct {
		at      time.Time
		id      string
		outcome string
	}
	byTopic := map[string]*TopicActivity{}
	terminalByTopic := map[string]latestTerminal{}
	recordTerminal := func(topicID string, task TaskInfo, outcome string) {
		at := task.CreatedAt
		if task.FinishedAt != nil {
			at = *task.FinishedAt
		}
		prev, ok := terminalByTopic[topicID]
		if !ok || at.After(prev.at) || (at.Equal(prev.at) && task.ID > prev.id) {
			terminalByTopic[topicID] = latestTerminal{at: at, id: task.ID, outcome: outcome}
		}
	}
	triggers, _ := reader.(taskdomain.TaskTriggerReader)
	cursor := ""
	for {
		tasks := reader.List(TaskListOptions{Limit: taskListInternalMaxLimit, AllTopics: true, Cursor: cursor})
		for _, task := range tasks {
			id := strings.TrimSpace(task.TopicID)
			if id == "" {
				continue
			}
			item := byTopic[id]
			if item == nil {
				item = &TopicActivity{ID: id}
				byTopic[id] = item
			}
			switch task.Status {
			case TaskPending:
				item.Pending++
				if strings.TrimSpace(task.ApprovalRequestID) != "" {
					item.Approvals++
				}
			case TaskQueued, TaskRunning:
				item.Running++
				if task.Status == TaskQueued {
					item.Queued++
				}
				if task.Status == TaskRunning && awaiting != nil && awaiting(task.ID) {
					item.Waiting++
				}
				if task.Status == TaskRunning && triggers != nil {
					if trigger, ok := triggers.GetTrigger(task.ID); ok && IsCronRunTrigger(trigger) {
						item.CronRunning++
					}
				}
			case TaskDone:
				// A run that found nothing to do is not a completion to read: it leaves the
				// topic's latest one as it was, so the topic is not marked unread.
				if IsQuietTask(task) {
					continue
				}
				at := task.CreatedAt
				if task.FinishedAt != nil {
					at = *task.FinishedAt
				}
				if item.LatestDoneAt == nil || at.After(*item.LatestDoneAt) || (at.Equal(*item.LatestDoneAt) && task.ID > item.LatestDoneTaskID) {
					item.LatestDoneTaskID = task.ID
					item.LatestDoneAt = &at
				}
				recordTerminal(id, task, "done")
			case TaskFailed, TaskCanceled:
				recordTerminal(id, task, "error")
			}
		}
		if len(tasks) < taskListInternalMaxLimit {
			break
		}
		last := tasks[len(tasks)-1]
		next := pagination.EncodeKeysetCursor(last.CreatedAt, last.ID)
		if next == cursor {
			break
		}
		cursor = next
	}
	out := make([]TopicActivity, 0, len(byTopic))
	for _, item := range byTopic {
		if item.Pending > 0 {
			item.Status = "pending"
		} else if item.Waiting > 0 {
			item.Status = "waiting"
		} else if item.Running > 0 {
			item.Status = "running"
		}
		if term, ok := terminalByTopic[item.ID]; ok {
			item.LatestOutcome = term.outcome
		}
		out = append(out, *item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// KillProcessRequest names a process of the task to stop, with its descendants.
type KillProcessRequest struct {
	PID int `json:"pid"`
}

// serveTaskProcesses answers GET /tasks/{id}/processes (the task's process tree) and
// POST /tasks/{id}/processes/kill.
func serveTaskProcesses(w http.ResponseWriter, r *http.Request, suffix string) {
	kill := strings.HasSuffix(suffix, "/processes/kill")
	taskID := strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(suffix, "/kill"), "/processes"))
	if taskID == "" || strings.Contains(taskID, "/") {
		http.Error(w, "missing task_id", http.StatusBadRequest)
		return
	}
	if !kill {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		tree, err := proctrack.Default.Tree(taskID)
		if err != nil {
			http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(tree)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req KillProcessRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&req); err != nil || req.PID <= 0 {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	stopped, err := proctrack.Default.Kill(taskID, req.PID)
	if errors.Is(err, proctrack.ErrNotFound) {
		http.Error(w, "process not found", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, strings.TrimSpace(err.Error()), http.StatusServiceUnavailable)
		return
	}
	out := make([]proctrack.StoppedProc, 0, len(stopped))
	for _, s := range stopped {
		out = append(out, proctrack.StoppedProc{PID: s.Proc.PID, Name: s.Proc.Name, By: s.By, At: s.At, Error: s.Error})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"stopped": out})
}

func (routes *routeRegistration) serveTaskAgents(w http.ResponseWriter, r *http.Request) {
	if !checkAuth(r, routes.authToken) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	opts := routes.options.TaskTopic
	if opts.TaskReader == nil {
		http.Error(w, "task reader is unavailable", http.StatusServiceUnavailable)
		return
	}
	task, ok := opts.TaskReader.Get(r.PathValue("task_id"))
	if !ok || task == nil {
		http.NotFound(w, r)
		return
	}
	var trace *chattrace.Snapshot
	if opts.LiveTrace != nil && task.Status == TaskRunning {
		trace = opts.LiveTrace(task.ID)
	}
	if trace == nil {
		trace = &chattrace.Snapshot{}
		result, _ := task.Result.(map[string]any)
		if raw := result["trace"]; raw != nil {
			data, err := json.Marshal(raw)
			if err != nil || json.Unmarshal(data, trace) != nil {
				http.Error(w, "invalid task trace", http.StatusInternalServerError)
				return
			}
		}
	}
	id := r.PathValue("agent_id")
	rows := trace.Subagents(id)
	if id != "" && len(rows) == 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if id != "" {
		_ = json.NewEncoder(w).Encode(rows[0])
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"items": rows, "omitted": trace.Omitted})
}
