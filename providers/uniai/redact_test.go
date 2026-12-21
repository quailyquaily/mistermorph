package uniai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/llm"
	uniaiapi "github.com/quailyquaily/uniai"
	"github.com/quailyquaily/uniai/evaluate"
)

type rawDiagnosticError struct {
	msg        string
	rawPayload string
	cause      error
}

func (e *rawDiagnosticError) Error() string { return e.msg }
func (e *rawDiagnosticError) Unwrap() error { return e.cause }

func TestRedactErrorDropsRawChainAndPreservesSentinels(t *testing.T) {
	const secret = "AIzaSyTestSecretKey_123456"
	client, err := New(Config{
		Provider: "openai",
		APIKey:   " " + secret + " ",
		Debug:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if uniaiRawDebugEnabled(true, client.credentials) {
		t.Fatal("expected uniai stdout Debug to be disabled when credentials are present")
	}

	keylessClient, err := New(Config{
		Provider: "openai",
		Debug:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !uniaiRawDebugEnabled(true, keylessClient.credentials) {
		t.Fatal("expected uniai stdout Debug to stay enabled when no credentials are configured")
	}

	t.Run("error containing secret breaks struct retention and keeps sentinels", func(t *testing.T) {
		orig := &rawDiagnosticError{
			msg:        fmt.Sprintf("API key not valid (%s): %v", secret, context.DeadlineExceeded),
			rawPayload: secret,
			cause:      fmt.Errorf("%w: %w", context.DeadlineExceeded, evaluate.ErrInvalidResponse),
		}
		got := client.redactError(orig)
		if got == nil {
			t.Fatal("expected non-nil error")
		}
		if strings.Contains(got.Error(), secret) {
			t.Fatalf("secret leaked in redacted error: %q", got.Error())
		}
		if !strings.Contains(got.Error(), "[redacted]") {
			t.Fatalf("expected [redacted] marker in %q", got.Error())
		}
		var diag *rawDiagnosticError
		if errors.As(got, &diag) {
			t.Fatalf("expected raw upstream struct to be dropped from error chain, got %+v", diag)
		}
		if !errors.Is(got, context.DeadlineExceeded) {
			t.Fatal("expected context.DeadlineExceeded sentinel to be preserved")
		}
		if !errors.Is(got, evaluate.ErrInvalidResponse) {
			t.Fatal("expected evaluate.ErrInvalidResponse sentinel to be preserved")
		}
		if errors.Is(got, context.Canceled) {
			t.Fatal("unexpected context.Canceled match")
		}
	})

	t.Run("error without secret stays untouched", func(t *testing.T) {
		orig := &rawDiagnosticError{
			msg:        "rate limit exceeded",
			rawPayload: "safe",
		}
		got := client.redactError(orig)
		if got != orig {
			t.Fatalf("expected error without secret to be returned unchanged")
		}
	})

	t.Run("overlapping secrets replace longest first", func(t *testing.T) {
		multiClient, err := New(Config{
			Provider:           "azure",
			APIKey:             "tok_short",
			AzureAPIKey:        "tok_short_extended_secret",
			CloudflareAPIToken: "cf_secret_999",
		})
		if err != nil {
			t.Fatal(err)
		}
		got := multiClient.redactError(errors.New("auth failed: tok_short_extended_secret and cf_secret_999"))
		if got.Error() != "auth failed: [redacted] and [redacted]" {
			t.Fatalf("got %q, want %q", got.Error(), "auth failed: [redacted] and [redacted]")
		}
	})
}

func TestGeminiOpenAICompatibilityPathAndCredentialRedaction(t *testing.T) {
	const secret = "AIzaSyGeminiCompatSecret_98765"
	var requestedPaths []string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestedPaths = append(requestedPaths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprintf(w, `{"error":{"code":401,"message":"API key not valid: %s. Please pass a valid API key."}}`, secret)
	}))
	defer server.Close()

	client, err := New(Config{
		Provider: "openai",
		Endpoint: server.URL + "/v1beta/openai/",
		APIKey:   secret,
		Model:    "gemini-2.5-flash",
		Debug:    true,
	})
	if err != nil {
		t.Fatal(err)
	}

	var debugPayloads []string
	debugFn := func(label, payload string) {
		debugPayloads = append(debugPayloads, label+":"+payload)
	}

	t.Run("Chat preserves /v1beta/openai and redacts echoed key from error and debug", func(t *testing.T) {
		_, chatErr := client.Chat(context.Background(), llm.Request{
			Messages: []llm.Message{{Role: "user", Content: "ping " + secret}},
			DebugFn:  debugFn,
			OnStream: func(llm.StreamEvent) error { return nil },
		})
		if chatErr == nil {
			t.Fatal("expected 401 error from test server")
		}
		if len(requestedPaths) != 1 || requestedPaths[0] != "/v1beta/openai/chat/completions" {
			t.Fatalf("requested paths = %v, want [/v1beta/openai/chat/completions]", requestedPaths)
		}
		if strings.Contains(chatErr.Error(), secret) {
			t.Fatalf("Chat error leaked API key: %q", chatErr.Error())
		}
		if !strings.Contains(chatErr.Error(), "[redacted]") {
			t.Fatalf("Chat error missing [redacted]: %q", chatErr.Error())
		}
		if len(debugPayloads) == 0 {
			t.Fatal("expected DebugFn payloads to be recorded")
		}
		for _, entry := range debugPayloads {
			if strings.Contains(entry, secret) {
				t.Fatalf("DebugFn payload leaked API key: %q", entry)
			}
		}
	})

	t.Run("Evaluate redacts echoed key from error and debug", func(t *testing.T) {
		debugPayloads = nil
		_, evalErr := client.Evaluate(context.Background(), llm.EvaluateRequest{
			State:     map[string]any{"echo": secret},
			Questions: map[string]llm.Question{"ok": {Kind: llm.Boolean, Instructions: "ok?"}},
			DebugFn:   debugFn,
		})
		if evalErr == nil {
			t.Fatal("expected 401 error from Evaluate")
		}
		if strings.Contains(evalErr.Error(), secret) || !strings.Contains(evalErr.Error(), "[redacted]") {
			t.Fatalf("Evaluate error not properly redacted: %q", evalErr.Error())
		}
		for _, entry := range debugPayloads {
			if strings.Contains(entry, secret) {
				t.Fatalf("Evaluate DebugFn payload leaked API key: %q", entry)
			}
		}
	})

	t.Run("CountTokens redacts echoed key and preserves unsupported sentinel", func(t *testing.T) {
		countClient, err := New(Config{
			Provider: "anthropic",
			Endpoint: server.URL,
			APIKey:   secret,
			Model:    "claude-sonnet-4-5",
		})
		if err != nil {
			t.Fatal(err)
		}
		debugPayloads = nil
		_, countErr := countClient.CountTokens(context.Background(), llm.Request{
			Messages: []llm.Message{{Role: "user", Content: "count " + secret}},
			DebugFn:  debugFn,
		})
		if countErr == nil {
			t.Fatal("expected error from CountTokens")
		}
		if strings.Contains(countErr.Error(), secret) || !strings.Contains(countErr.Error(), "[redacted]") {
			t.Fatalf("CountTokens error not properly redacted: %q", countErr.Error())
		}
		for _, entry := range debugPayloads {
			if strings.Contains(entry, secret) {
				t.Fatalf("CountTokens DebugFn payload leaked API key: %q", entry)
			}
		}

		wrappedUnsupported := countClient.redactError(fmt.Errorf("%w: key=%s", uniaiapi.ErrTokenCountUnsupported, secret))
		if !errors.Is(wrappedUnsupported, uniaiapi.ErrTokenCountUnsupported) {
			t.Fatalf("expected uniaiapi.ErrTokenCountUnsupported to be preserved, got %v", wrappedUnsupported)
		}
		if strings.Contains(wrappedUnsupported.Error(), secret) {
			t.Fatalf("secret leaked in wrapped unsupported error: %q", wrappedUnsupported.Error())
		}
	})

	t.Run("Image Speech and Transcribe redact echoed key from upstream errors", func(t *testing.T) {
		if _, imgErr := client.GenerateImage(context.Background(), llm.ImageRequest{Prompt: "a cat"}); imgErr == nil || strings.Contains(imgErr.Error(), secret) {
			t.Fatalf("GenerateImage error = %v", imgErr)
		}
		if _, editErr := client.EditImage(context.Background(), llm.ImageEditRequest{
			Prompt: "edit",
			Image:  llm.ImageInput{Filename: "in.png", MIMEType: "image/png", Data: []byte("png")},
		}); editErr == nil || strings.Contains(editErr.Error(), secret) {
			t.Fatalf("EditImage error = %v", editErr)
		}
		if _, speakErr := client.Speak(context.Background(), llm.SpeechRequest{Input: "hello"}); speakErr == nil || strings.Contains(speakErr.Error(), secret) {
			t.Fatalf("Speak error = %v", speakErr)
		}
		if _, sttErr := client.Transcribe(context.Background(), llm.TranscriptionRequest{
			Audio: llm.AudioInput{Filename: "in.wav", MIMEType: "audio/wav", Data: []byte("RIFF")},
		}); sttErr == nil || strings.Contains(sttErr.Error(), secret) {
			t.Fatalf("Transcribe error = %v", sttErr)
		}
	})
}

func TestChatForceJSONRetryRedactsBothAttempts(t *testing.T) {
	const secret = "sk-retry-secret-value-42"
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]any{
				"message": fmt.Sprintf("response_format json_object rejected for key %s on attempt %d", secret, attempts),
			},
		})
	}))
	defer server.Close()

	client, err := New(Config{
		Provider: "openai",
		Endpoint: server.URL,
		APIKey:   secret,
		Model:    "gpt-5.2",
	})
	if err != nil {
		t.Fatal(err)
	}

	var debugEvents []string
	_, chatErr := client.Chat(context.Background(), llm.Request{
		Messages:  []llm.Message{{Role: "user", Content: "hi"}},
		ForceJSON: true,
		DebugFn: func(label, payload string) {
			debugEvents = append(debugEvents, label+":"+payload)
		},
	})
	if chatErr == nil {
		t.Fatal("expected error")
	}
	if attempts != 2 {
		t.Fatalf("attempts = %d, want 2 (ForceJSON retry should still trigger after redaction)", attempts)
	}
	if strings.Contains(chatErr.Error(), secret) {
		t.Fatalf("retry error leaked secret: %q", chatErr.Error())
	}
	for _, ev := range debugEvents {
		if strings.Contains(ev, secret) {
			t.Fatalf("debug event leaked secret: %q", ev)
		}
	}
}
