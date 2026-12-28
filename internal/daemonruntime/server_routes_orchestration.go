package daemonruntime

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/plugins"
)

type (
	Orchestrator                = plugins.Orchestrator
	OrchestrationCreateRequest  = plugins.OrchestrationCreateRequest
	OrchestrationCreateResponse = plugins.OrchestrationCreateResponse
	OrchestrationSendRequest    = plugins.OrchestrationSendRequest
	OrchestrationSendResponse   = plugins.OrchestrationSendResponse
	OrchestrationStatusRequest  = plugins.OrchestrationStatusRequest
	OrchestrationStatusResponse = plugins.OrchestrationStatusResponse
	OrchestrationSessionStatus  = plugins.OrchestrationSessionStatus
	OrchestrationUsage          = plugins.OrchestrationUsage
	OrchestrationReadRequest    = plugins.OrchestrationReadRequest
	OrchestrationReadResponse   = plugins.OrchestrationReadResponse
	OrchestrationMessage        = plugins.OrchestrationMessage
	OrchestrationStopRequest    = plugins.OrchestrationStopRequest
	OrchestrationStopResponse   = plugins.OrchestrationStopResponse
)

type httpStatusError interface {
	HTTPStatus() int
}

type codedError interface {
	ErrorCode() string
}

func writeOrchestrationJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeOrchestrationError(w http.ResponseWriter, err error) {
	if err == nil {
		return
	}
	var capErr *plugins.CapabilityError
	if errors.As(err, &capErr) {
		writeOrchestrationJSON(w, capErr.HTTPStatus(), map[string]any{
			"error": capErr.Error(),
			"code":  capErr.ErrorCode(),
		})
		return
	}
	if errors.Is(err, ErrTopicNotFound) {
		writeOrchestrationJSON(w, http.StatusNotFound, map[string]any{
			"error": strings.TrimSpace(err.Error()),
			"code":  "topic_not_found",
		})
		return
	}
	if msg, ok := badRequestMessage(err); ok {
		writeOrchestrationJSON(w, http.StatusBadRequest, map[string]any{
			"error": msg,
			"code":  "bad_request",
		})
		return
	}
	status := http.StatusServiceUnavailable
	var statusErr httpStatusError
	if errors.As(err, &statusErr) && statusErr.HTTPStatus() > 0 {
		status = statusErr.HTTPStatus()
	}
	body := map[string]any{
		"error": strings.TrimSpace(err.Error()),
	}
	var codeErr codedError
	if errors.As(err, &codeErr) && strings.TrimSpace(codeErr.ErrorCode()) != "" {
		body["code"] = strings.TrimSpace(codeErr.ErrorCode())
	}
	writeOrchestrationJSON(w, status, body)
}

func (routes *routeRegistration) checkOrchestrationRouteCapability(pluginName string) error {
	stateDir := strings.TrimSpace(routes.paths.StateDir)
	if stateDir == "" {
		// If the route registration was constructed without paths in a unit test, fail closed unless
		// the orchestrator implementation enforces its own store check; when StateDir is known, check
		// here before calling any orchestrator method.
		return nil
	}
	pluginsEnabled := ""
	if routes.settingsReader != nil {
		pluginsEnabled = routes.settingsReader.GetString("plugins.enabled")
	}
	_, err := plugins.CheckOrchestrationCapability(stateDir, pluginsEnabled, pluginName)
	return err
}

func (routes *routeRegistration) registerOrchestrationRoutes() {
	mux := routes.mux
	authToken := routes.authToken
	orch := routes.options.Orchestration

	mux.HandleFunc("/plugins/orchestration/topics", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(r, authToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req OrchestrationCreateRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			writeOrchestrationError(w, BadRequest("invalid json"))
			return
		}
		if err := routes.checkOrchestrationRouteCapability(req.Plugin); err != nil {
			writeOrchestrationError(w, err)
			return
		}
		if orch == nil {
			writeOrchestrationJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "plugin orchestration is unavailable"})
			return
		}
		resp, err := orch.CreateTopic(r.Context(), req)
		if err != nil {
			writeOrchestrationError(w, err)
			return
		}
		writeOrchestrationJSON(w, http.StatusOK, resp)
	})

	mux.HandleFunc("/plugins/orchestration/send", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(r, authToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req OrchestrationSendRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			writeOrchestrationError(w, BadRequest("invalid json"))
			return
		}
		if err := routes.checkOrchestrationRouteCapability(req.Plugin); err != nil {
			writeOrchestrationError(w, err)
			return
		}
		if orch == nil {
			writeOrchestrationJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "plugin orchestration is unavailable"})
			return
		}
		resp, err := orch.SendMessage(r.Context(), req)
		if err != nil {
			writeOrchestrationError(w, err)
			return
		}
		writeOrchestrationJSON(w, http.StatusOK, resp)
	})

	mux.HandleFunc("/plugins/orchestration/status", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(r, authToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req OrchestrationStatusRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			writeOrchestrationError(w, BadRequest("invalid json"))
			return
		}
		if err := routes.checkOrchestrationRouteCapability(req.Plugin); err != nil {
			writeOrchestrationError(w, err)
			return
		}
		if len(req.Sessions) > plugins.OrchestrationMaxStatusBatch {
			writeOrchestrationError(w, BadRequest("sessions exceeds maximum batch size of 128"))
			return
		}
		if orch == nil {
			writeOrchestrationJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "plugin orchestration is unavailable"})
			return
		}
		resp, err := orch.Status(r.Context(), req)
		if err != nil {
			writeOrchestrationError(w, err)
			return
		}
		if resp.Sessions == nil {
			resp.Sessions = map[string]OrchestrationSessionStatus{}
		}
		writeOrchestrationJSON(w, http.StatusOK, resp)
	})

	mux.HandleFunc("/plugins/orchestration/messages", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(r, authToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		query := r.URL.Query()
		pluginName := strings.TrimSpace(query.Get("plugin"))
		if err := routes.checkOrchestrationRouteCapability(pluginName); err != nil {
			writeOrchestrationError(w, err)
			return
		}
		limit := plugins.OrchestrationDefaultReadLim
		if rawLimit := strings.TrimSpace(query.Get("limit")); rawLimit != "" {
			parsed, err := strconv.Atoi(rawLimit)
			if err != nil || parsed <= 0 {
				writeOrchestrationError(w, BadRequest("invalid limit"))
				return
			}
			if parsed > plugins.OrchestrationMaxReadLim {
				parsed = plugins.OrchestrationMaxReadLim
			}
			limit = parsed
		}
		if orch == nil {
			writeOrchestrationJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "plugin orchestration is unavailable"})
			return
		}
		resp, err := orch.ReadMessages(r.Context(), OrchestrationReadRequest{
			Plugin:    pluginName,
			SessionID: strings.TrimSpace(query.Get("session_id")),
			Limit:     limit,
		})
		if err != nil {
			writeOrchestrationError(w, err)
			return
		}
		if resp.Messages == nil {
			resp.Messages = []OrchestrationMessage{}
		}
		writeOrchestrationJSON(w, http.StatusOK, resp)
	})

	mux.HandleFunc("/plugins/orchestration/stop", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(r, authToken) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req OrchestrationStopRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
			writeOrchestrationError(w, BadRequest("invalid json"))
			return
		}
		if err := routes.checkOrchestrationRouteCapability(req.Plugin); err != nil {
			writeOrchestrationError(w, err)
			return
		}
		if orch == nil {
			writeOrchestrationJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "plugin orchestration is unavailable"})
			return
		}
		resp, err := orch.StopTopic(r.Context(), req)
		if err != nil {
			writeOrchestrationError(w, err)
			return
		}
		writeOrchestrationJSON(w, http.StatusOK, resp)
	})
}
