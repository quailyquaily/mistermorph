package llm

import (
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
)

var ErrContextLength = errors.New("llm context length exceeded")

// OpaqueContextLengthTokenThreshold is the outgoing estimated token threshold above which an
// opaque empty-body / bare HTTP 400 or 413 response is treated as a context-length failure.
// At the ~3 UTF-8/JSON bytes-per-token heuristic used by EstimateRequestTokens, 100,000 tokens
// corresponds to ~300 KiB of request payload. The check is strictly greater than 100,000 tokens.
const OpaqueContextLengthTokenThreshold = 100_000

var (
	status413Pattern             = regexp.MustCompile(`(?:\b(?:status(?:\s+code)?|http)(?:[:=]|/\d(?:\.\d)?)?\s*413\b|(?:^|:\s+)413\b)`)
	status413ReasonPhrasePattern = regexp.MustCompile(`(?i)\b413\s+(?:request\s+entity\s+too\s+large|payload\s+too\s+large|content\s+too\s+large)\b`)
	bareStatusWordPattern        = regexp.MustCompile(`(?i)\b(?:status(?:\s+code)?|http)(?:[:=]|/\d(?:\.\d)?)?\s*(400|413)\b`)
	bareStatusSDKPattern         = regexp.MustCompile(`(?:^|:\s+)(400|413)(?:\s+[A-Za-z]|$)`)
)

// HTTPErrorMeta carries structured HTTP failure metadata captured at the provider boundary before
// headers or empty-body status responses are flattened into strings.
type HTTPErrorMeta struct {
	StatusCode   int
	RetryAfter   string
	RetryAfterMS string
	BodyKnown    bool
	BodyEmpty    bool
	Body         string
}

// HTTPErrorCarrier is implemented by provider errors that attach structured HTTP response metadata.
type HTTPErrorCarrier interface {
	HTTPErrorMeta() HTTPErrorMeta
}

type httpMetaError struct {
	cause   error
	message string
	meta    HTTPErrorMeta
}

func (e *httpMetaError) Error() string {
	if e.message != "" {
		return e.message
	}
	if e.cause != nil {
		return e.cause.Error()
	}
	return ""
}

func (e *httpMetaError) Unwrap() error {
	return e.cause
}

func (e *httpMetaError) HTTPErrorMeta() HTTPErrorMeta {
	return e.meta
}

// WrapHTTPError attaches structured HTTP status, Retry-After headers, and body-emptiness metadata
// to err while preserving its error chain. If message is non-empty, it overrides err.Error().
func WrapHTTPError(err error, message string, meta HTTPErrorMeta) error {
	if err == nil {
		return nil
	}
	return &httpMetaError{
		cause:   err,
		message: message,
		meta:    meta,
	}
}

// ExtractHTTPErrorMeta returns the first non-empty HTTPErrorMeta in err's chain, if any.
func ExtractHTTPErrorMeta(err error) (HTTPErrorMeta, bool) {
	if err == nil {
		return HTTPErrorMeta{}, false
	}
	var carrier HTTPErrorCarrier
	if errors.As(err, &carrier) && carrier != nil {
		return carrier.HTTPErrorMeta(), true
	}
	return HTTPErrorMeta{}, false
}

type contextLengthError struct {
	cause error
}

func (e contextLengthError) Error() string {
	if e.cause == nil {
		return ErrContextLength.Error()
	}
	return e.cause.Error()
}

func (e contextLengthError) Unwrap() error {
	return e.cause
}

func (e contextLengthError) Is(target error) bool {
	return target == ErrContextLength
}

func MarkContextLengthError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrContextLength) {
		return err
	}
	return contextLengthError{cause: err}
}

// WrapContextLengthError marks err with ErrContextLength when err matches known context-length /
// payload-too-large signals or is an opaque empty-body HTTP 400/413 on a request exceeding
// OpaqueContextLengthTokenThreshold estimated tokens. Otherwise it returns err unchanged.
func WrapContextLengthError(err error, estimatedTokens int) error {
	if !IsContextLengthErrorForTokens(err, estimatedTokens) {
		return err
	}
	return MarkContextLengthError(err)
}

func IsContextLengthError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrContextLength) {
		return true
	}
	// Bare HTTP 400 and 413 responses (including SDK errors that embed standard status phrases
	// such as "413 Request Entity Too Large" with an empty or bare status body) are strictly
	// gated by request token size via IsContextLengthErrorForTokens.
	if IsOpaqueBareContextStatusError(err) {
		return false
	}
	message := status413ReasonPhrasePattern.ReplaceAllString(
		strings.ToLower(strings.TrimSpace(err.Error())),
		"413",
	)
	if matchesExplicitContextLengthText(message, false) {
		return true
	}
	if meta, ok := ExtractHTTPErrorMeta(err); ok && !meta.BodyEmpty && strings.TrimSpace(meta.Body) != "" {
		if !IsBareStatusBody(meta.StatusCode, meta.Body) {
			bodyText := status413ReasonPhrasePattern.ReplaceAllString(
				strings.ToLower(strings.TrimSpace(meta.Body)),
				"413",
			)
			if matchesExplicitContextLengthText(bodyText, meta.StatusCode == 413) {
				return true
			}
		}
	}
	return false
}

func matchesExplicitContextLengthText(message string, isStatus413 bool) bool {
	if message == "" {
		return false
	}
	for _, phrase := range []string{
		"maximum context length",
		"context length exceeded",
		"context_length_exceeded",
		"context window exceeded",
		"prompt is too long",
		"request entity too large",
		"payload too large",
		"request_too_large",
		"content_too_large",
	} {
		if strings.Contains(message, phrase) {
			return true
		}
	}
	if strings.Contains(message, "too large") && (isStatus413 || status413Pattern.MatchString(message)) {
		return true
	}
	if strings.Contains(message, "too long") &&
		(strings.Contains(message, "context window") || strings.Contains(message, "requested model")) {
		return true
	}
	return strings.Contains(message, "input token count") &&
		strings.Contains(message, "exceed") &&
		strings.Contains(message, "maximum")
}

// IsContextLengthErrorForTokens extends IsContextLengthError to recognize opaque empty-body / bare
// HTTP 400 and 413 responses only when estimatedTokens strictly exceeds
// OpaqueContextLengthTokenThreshold (>100,000 tokens, ~300 KiB).
func IsContextLengthErrorForTokens(err error, estimatedTokens int) bool {
	if err == nil {
		return false
	}
	if IsContextLengthError(err) {
		return true
	}
	if estimatedTokens <= OpaqueContextLengthTokenThreshold {
		return false
	}
	return IsOpaqueBareContextStatusError(err)
}

// IsBareStatusBody reports whether an HTTP 400 or 413 response body carries no diagnostic
// detail beyond an empty object or the bare HTTP status code and/or standard reason phrase
// (for example "", "{}", "400", "Bad Request", or "400 Bad Request").
func IsBareStatusBody(statusCode int, body string) bool {
	if statusCode != 0 && statusCode != 400 && statusCode != 413 {
		return false
	}
	trimmed := strings.TrimSpace(body)
	if trimmed == "" || trimmed == "{}" {
		return true
	}
	if strings.ContainsAny(trimmed, "{[<>") {
		return false
	}
	s := strings.ToLower(trimmed)
	s = strings.Trim(s, " \t\r\n:;-.,)")
	for _, prefix := range []string{"http/1.1", "http/1.0", "http/2.0", "http/2", "http/3", "http", "status code", "status"} {
		if after, ok := cutBareStatusToken(s, prefix); ok {
			s = strings.Trim(after, " \t\r\n:;-.,=)")
			break
		}
	}
	code := statusCode
	if after, ok := cutBareStatusToken(s, "400"); ok && (code == 0 || code == 400) {
		code = 400
		s = strings.Trim(after, " \t\r\n:;-.,)")
	} else if after, ok := cutBareStatusToken(s, "413"); ok && (code == 0 || code == 413) {
		code = 413
		s = strings.Trim(after, " \t\r\n:;-.,)")
	}
	if code != 400 && code != 413 {
		return false
	}
	if s == "" || s == "{}" {
		return true
	}
	var phrases []string
	switch code {
	case 400:
		phrases = []string{"bad request"}
	case 413:
		phrases = []string{"request entity too large", "payload too large", "content too large"}
	}
	for _, phrase := range phrases {
		if after, ok := cutBareStatusToken(s, phrase); ok {
			rest := strings.Trim(after, " \t\r\n:;-.,)")
			return rest == "" || rest == "{}"
		}
	}
	return false
}

func cutBareStatusToken(s, prefix string) (string, bool) {
	after, ok := strings.CutPrefix(s, prefix)
	if !ok {
		return "", false
	}
	if after == "" {
		return "", true
	}
	first := after[0]
	if (first >= 'a' && first <= 'z') || (first >= '0' && first <= '9') || first == '_' || first == '/' {
		return "", false
	}
	return after, true
}

// IsOpaqueBareContextStatusError reports whether err is an HTTP 400 or 413 response with no
// diagnostic body beyond the bare status code / reason phrase (or an empty "{}" body).
func IsOpaqueBareContextStatusError(err error) bool {
	if err == nil {
		return false
	}
	if meta, ok := ExtractHTTPErrorMeta(err); ok {
		if meta.StatusCode != 0 && meta.StatusCode != 400 && meta.StatusCode != 413 {
			return false
		}
		if meta.BodyKnown {
			isBare := meta.BodyEmpty || (meta.Body != "" && IsBareStatusBody(meta.StatusCode, meta.Body))
			if !isBare {
				return false
			}
			if meta.StatusCode == 400 || meta.StatusCode == 413 {
				return true
			}
		}
	}

	raw := strings.TrimSpace(err.Error())
	if raw == "" {
		return false
	}
	lower := strings.ToLower(raw)
	var codeStr string
	var tail string
	if loc := bareStatusWordPattern.FindStringSubmatchIndex(lower); len(loc) == 4 {
		codeStr = lower[loc[2]:loc[3]]
		tail = raw[loc[1]:]
	} else if loc := bareStatusSDKPattern.FindStringSubmatchIndex(raw); len(loc) == 4 {
		codeStr = raw[loc[2]:loc[3]]
		tail = raw[loc[3]:]
	} else {
		return false
	}
	code, parseErr := strconv.Atoi(codeStr)
	if parseErr != nil || (code != 400 && code != 413) {
		return false
	}
	return IsBareStatusBody(code, tail)
}

// EstimateRequestTokens estimates the outgoing request token size using the same ~3 bytes-per-token
// heuristic ((bytes + 2) / 3) as engine context compaction, without marshaling the full request.
func EstimateRequestTokens(req Request) int {
	totalBytes := 0
	for _, msg := range req.Messages {
		totalBytes += len(msg.Role) + len(msg.Content) + len(msg.ReasoningContent) + len(msg.ToolCallID)
		for _, part := range msg.Parts {
			totalBytes += len(part.Type) + len(part.Text) + len(part.URL) + len(part.DataBase64) + len(part.MIMEType)
		}
		for _, call := range msg.ToolCalls {
			totalBytes += len(call.ID) + len(call.Name) + len(call.RawArguments) + len(call.ThoughtSignature)
			if call.RawArguments == "" && len(call.Arguments) > 0 {
				if raw, err := json.Marshal(call.Arguments); err == nil {
					totalBytes += len(raw)
				}
			}
		}
	}
	for _, tool := range req.Tools {
		totalBytes += len(tool.Name) + len(tool.Description) + len(tool.ParametersJSON)
	}
	if len(req.Parameters) > 0 {
		if raw, err := json.Marshal(req.Parameters); err == nil {
			totalBytes += len(raw)
		}
	}
	if totalBytes <= 0 {
		return 0
	}
	return (totalBytes + 2) / 3
}
