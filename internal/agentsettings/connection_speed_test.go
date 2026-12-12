package agentsettings

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/llmbench"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
)

// The speed benchmark through a real provider client: an OpenAI-format endpoint that streams the
// reply in pieces and gives its token count in the stream's last frame.
func TestRunConnectionTestMeasuresSpeedOverAStream(t *testing.T) {
	var streamed, askedUsage bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Stream        bool `json:"stream"`
			StreamOptions struct {
				IncludeUsage bool `json:"include_usage"`
			} `json:"stream_options"`
		}
		_ = json.Unmarshal(body, &req)
		if !req.Stream {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"c","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"{\"message\":\"Hello\"}"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":3,"total_tokens":8}}`))
			return
		}
		streamed, askedUsage = true, req.StreamOptions.IncludeUsage
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		for i := 1; i <= 4; i++ {
			time.Sleep(15 * time.Millisecond)
			fmt.Fprintf(w, "data: {\"id\":\"c\",\"object\":\"chat.completion.chunk\",\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"%d\\n\"}}]}\n\n", i)
			flusher.Flush()
		}
		fmt.Fprint(w, "data: {\"id\":\"c\",\"object\":\"chat.completion.chunk\",\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
		fmt.Fprint(w, "data: {\"id\":\"c\",\"object\":\"chat.completion.chunk\",\"model\":\"m\",\"choices\":[],\"usage\":{\"prompt_tokens\":20,\"completion_tokens\":40,\"total_tokens\":60}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	result, err := RunConnectionTest(context.Background(), llmutil.RuntimeValues{
		Provider: "openai", Endpoint: server.URL + "/v1", APIKey: "test-key", Model: "m",
	}, ConnectionTestOptions{})
	if err != nil {
		t.Fatalf("RunConnectionTest() error = %v", err)
	}
	var speed llmbench.BenchmarkResult
	for _, benchmark := range result.Benchmarks {
		if benchmark.ID == llmbench.BenchmarkSpeed {
			speed = benchmark
		}
	}
	if !streamed || !askedUsage {
		t.Fatalf("streamed = %v, asked for usage = %v; want the speed request streamed with its usage", streamed, askedUsage)
	}
	if !speed.OK || speed.OutputTokens != 40 || speed.FirstTokenMS <= 0 || speed.TokensPerSecond <= 0 {
		t.Fatalf("speed = %+v, want 40 output tokens, a first-token time and a rate", speed)
	}
}

// A main loop routed to a profile does not take the test over: the model tested is the one named.
func TestRunConnectionTestIgnoresTheMainLoopRoute(t *testing.T) {
	answer := func(hits *int) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			*hits++
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"c","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"{\"message\":\"Hello\"}"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":3,"total_tokens":8}}`))
		}))
	}
	var tested, routed int
	testedServer, routedServer := answer(&tested), answer(&routed)
	defer testedServer.Close()
	defer routedServer.Close()

	values := llmutil.RuntimeValues{
		Provider: "openai", Endpoint: testedServer.URL + "/v1", APIKey: "test-key", Model: "tested-model",
		Profiles: map[string]llmutil.ProfileConfig{
			"pa": {Provider: "openai", Endpoint: routedServer.URL + "/v1", APIKey: "pa-key", Model: "pa-model"},
		},
	}
	values.Routes.MainLoop.Profile = "pa"
	result, err := RunConnectionTest(context.Background(), values, ConnectionTestOptions{})
	if err != nil {
		t.Fatalf("RunConnectionTest() error = %v", err)
	}
	if result.Model != "tested-model" || tested == 0 || routed != 0 {
		t.Fatalf("model = %q, requests to the tested model = %d, to the main loop's profile = %d; want only the tested model called", result.Model, tested, routed)
	}
}
