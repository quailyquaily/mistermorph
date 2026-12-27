package llm

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestIsContextLengthError(t *testing.T) {
	marked := MarkContextLengthError(errors.New("provider rejected request"))
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "marked", err: marked, want: true},
		{name: "wrapped marked", err: fmt.Errorf("chat failed: %w", marked), want: true},
		{name: "openai wording", err: errors.New("maximum context length exceeded"), want: true},
		{name: "generic token wording", err: errors.New("input is too long for the model context window"), want: true},
		{name: "model input wording", err: errors.New("input is too long for requested model"), want: true},
		{name: "token count wording", err: errors.New("input token count exceeds the maximum number of tokens allowed"), want: true},
		{name: "413 request_too_large", err: errors.New(`status 413: {"error":{"type":"request_too_large"}}`), want: true},
		{name: "413 content_too_large", err: errors.New(`status 400: {"error":{"code":"content_too_large"}}`), want: true},
		{name: "413 json payload too large message", err: errors.New(`POST "https://api.example.com/v1/chat/completions": 413 Request Entity Too Large {"error":{"message":"Request payload too large"}}`), want: true},
		{name: "status 413 with generic too large", err: errors.New("gateway failed with status code 413: body is too large"), want: true},
		{name: "bare 413 request entity too large reason phrase", err: errors.New("HTTP 413 Request Entity Too Large"), want: false},
		{name: "bare 413 openai sdk empty-body format", err: errors.New(`POST "https://api.openai.com/v1/chat/completions": 413 Request Entity Too Large`), want: false},
		{name: "bare 413 openai responses sdk empty-body format", err: errors.New(`POST "https://api.openai.com/v1/responses": 413 Request Entity Too Large`), want: false},
		{name: "bare 413 payload too large reason phrase", err: errors.New("status 413: payload too large"), want: false},
		{name: "bare 413 content too large reason phrase", err: errors.New(`POST "https://api.example.com/v1/chat/completions": 413 Content Too Large`), want: false},
		{name: "openai 413 non-context json body does not match status reason phrase", err: errors.New(`POST "https://api.openai.com/v1/chat/completions": 413 Request Entity Too Large {"error":{"message":"attachment count limit exceeded"}}`), want: false},
		{name: "small bare 400 without context signals", err: errors.New("400 Bad Request"), want: false},
		{name: "small bare 413 without context signals", err: errors.New("HTTP 413"), want: false},
		{name: "too large without 413 or phrase", err: errors.New("status 400: image dimensions are too large"), want: false},
		{name: "bare 413 number in text", err: errors.New("processed 413 items before disconnect"), want: false},
		{name: "unrelated", err: errors.New("rate limit exceeded"), want: false},
		{name: "nil", err: nil, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsContextLengthError(tt.err); got != tt.want {
				t.Fatalf("IsContextLengthError(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

func TestIsContextLengthErrorForTokensAndWrapper(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		tokens int
		want   bool
	}{
		{
			name:   "exact 100k threshold is not exceeded",
			err:    errors.New(`POST "https://api.example.com/v1/chat/completions": 400 Bad Request`),
			tokens: OpaqueContextLengthTokenThreshold,
			want:   false,
		},
		{
			name:   "100001 tokens bare 400 Bad Request",
			err:    errors.New(`POST "https://api.example.com/v1/chat/completions": 400 Bad Request`),
			tokens: OpaqueContextLengthTokenThreshold + 1,
			want:   true,
		},
		{
			name:   "100001 tokens standalone 400 Bad Request",
			err:    errors.New("400 Bad Request"),
			tokens: OpaqueContextLengthTokenThreshold + 1,
			want:   true,
		},
		{
			name:   "100001 tokens bare 413 without text",
			err:    errors.New("HTTP 413"),
			tokens: OpaqueContextLengthTokenThreshold + 1,
			want:   true,
		},
		{
			name:   "small payload bare 413 without text",
			err:    errors.New("HTTP 413"),
			tokens: 5_000,
			want:   false,
		},
		{
			name:   "4-char prompt openai sdk bare 413 Request Entity Too Large does not match",
			err:    errors.New(`POST "https://api.openai.com/v1/chat/completions": 413 Request Entity Too Large`),
			tokens: 2,
			want:   false,
		},
		{
			name:   "exact 100k threshold openai sdk bare 413 Request Entity Too Large does not match",
			err:    errors.New(`POST "https://api.openai.com/v1/responses": 413 Request Entity Too Large`),
			tokens: OpaqueContextLengthTokenThreshold,
			want:   false,
		},
		{
			name:   "100001 tokens openai sdk bare 413 Request Entity Too Large matches",
			err:    errors.New(`POST "https://api.openai.com/v1/responses": 413 Request Entity Too Large`),
			tokens: OpaqueContextLengthTokenThreshold + 1,
			want:   true,
		},
		{
			name: "4-char prompt structured empty-body 413 does not match",
			err: WrapHTTPError(
				errors.New(`POST "https://api.openai.com/v1/chat/completions": 413 Request Entity Too Large`),
				"",
				HTTPErrorMeta{StatusCode: 413, BodyKnown: true, BodyEmpty: true, Body: ""},
			),
			tokens: 2,
			want:   false,
		},
		{
			name: "100001 tokens structured empty-body 413 matches",
			err: WrapHTTPError(
				errors.New(`POST "https://api.openai.com/v1/chat/completions": 413 Request Entity Too Large`),
				"",
				HTTPErrorMeta{StatusCode: 413, BodyKnown: true, BodyEmpty: true, Body: ""},
			),
			tokens: OpaqueContextLengthTokenThreshold + 1,
			want:   true,
		},
		{
			name:   "large payload 400 with non-empty diagnostic body",
			err:    errors.New(`POST "https://api.example.com/v1/chat/completions": 400 Bad Request {"detail":"invalid tool schema"}`),
			tokens: OpaqueContextLengthTokenThreshold + 50_000,
			want:   false,
		},
		{
			name: "large payload structured metadata non-empty body blocks bare 400 match",
			err: WrapHTTPError(
				errors.New(`POST "https://api.example.com/v1/chat/completions": 400 Bad Request`),
				"",
				HTTPErrorMeta{StatusCode: 400, BodyKnown: true, BodyEmpty: false},
			),
			tokens: OpaqueContextLengthTokenThreshold + 50_000,
			want:   false,
		},
		{
			name: "large payload structured metadata empty body 400 matches",
			err: WrapHTTPError(
				errors.New(`POST "https://api.example.com/v1/chat/completions": 400 Bad Request`),
				"",
				HTTPErrorMeta{StatusCode: 400, BodyKnown: true, BodyEmpty: true},
			),
			tokens: OpaqueContextLengthTokenThreshold + 1,
			want:   true,
		},
		{
			name: "large payload plain-text 400 Bad Request body matches",
			err: WrapHTTPError(
				errors.New(`POST "https://api.example.com/v1/chat/completions": 400 Bad Request`),
				"",
				HTTPErrorMeta{StatusCode: 400, BodyKnown: true, BodyEmpty: false, Body: "400 Bad Request\n"},
			),
			tokens: OpaqueContextLengthTokenThreshold + 1,
			want:   true,
		},
		{
			name: "small payload plain-text 400 Bad Request body does not match",
			err: WrapHTTPError(
				errors.New(`POST "https://api.example.com/v1/chat/completions": 400 Bad Request`),
				"",
				HTTPErrorMeta{StatusCode: 400, BodyKnown: true, BodyEmpty: true, Body: "400 Bad Request"},
			),
			tokens: OpaqueContextLengthTokenThreshold,
			want:   false,
		},
		{
			name: "large payload plain-text Bad Request reason phrase matches",
			err: WrapHTTPError(
				errors.New(`anthropic api error: status 400: 400 Bad Request`),
				"",
				HTTPErrorMeta{StatusCode: 400, BodyKnown: true, BodyEmpty: false, Body: "Bad Request"},
			),
			tokens: OpaqueContextLengthTokenThreshold + 1,
			want:   true,
		},
		{
			name:   "large payload anthropic repeated 400 Bad Request string fallback matches",
			err:    errors.New(`anthropic api error: status 400: 400 Bad Request`),
			tokens: OpaqueContextLengthTokenThreshold + 1,
			want:   true,
		},
		{
			name: "large payload plain-text diagnostic body after 400 Bad Request does not match",
			err: WrapHTTPError(
				errors.New(`POST "https://api.example.com/v1/chat/completions": 400 Bad Request`),
				"",
				HTTPErrorMeta{StatusCode: 400, BodyKnown: true, BodyEmpty: false, Body: "400 Bad Request: invalid tool schema"},
			),
			tokens: OpaqueContextLengthTokenThreshold + 50_000,
			want:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsContextLengthErrorForTokens(tt.err, tt.tokens); got != tt.want {
				t.Fatalf("IsContextLengthErrorForTokens() = %v, want %v", got, tt.want)
			}
			wrapped := WrapContextLengthError(tt.err, tt.tokens)
			if got := IsContextLengthError(wrapped); got != tt.want {
				t.Fatalf("IsContextLengthError(WrapContextLengthError()) = %v, want %v", got, tt.want)
			}
		})
	}

	reqAtThreshold := Request{
		Messages: []Message{{Role: "user", Content: strings.Repeat("a", 300_000-4)}},
	}
	if got := EstimateRequestTokens(reqAtThreshold); got != OpaqueContextLengthTokenThreshold {
		t.Fatalf("EstimateRequestTokens(300,000 bytes) = %d, want %d", got, OpaqueContextLengthTokenThreshold)
	}
	reqAboveThreshold := Request{
		Messages: []Message{{Role: "user", Content: strings.Repeat("a", 300_001-4)}},
	}
	if got := EstimateRequestTokens(reqAboveThreshold); got != OpaqueContextLengthTokenThreshold+1 {
		t.Fatalf("EstimateRequestTokens(300,001 bytes) = %d, want %d", got, OpaqueContextLengthTokenThreshold+1)
	}
}
