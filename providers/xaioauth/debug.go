package xaioauth

import (
	"encoding/json"
	"strings"
	"sync"

	"github.com/quailyquaily/mistermorph/internal/xaiauth"
)

// debugGate stands between the inner client and the debug callback of a request (which may write
// to the request inspector's files), so that debug output never holds what the service wrote
// about a failure.
//
// The inner client only removes the credentials themselves from debug payloads. The body of a
// 403, 404 or 429, an error event of a stream and the text of the error made from them are not
// credentials, and they arrive under the same labels as a good answer ("openai.responses.response"
// is both the response and the error), so a label does not tell them apart. The gate therefore
// goes by the outcome instead:
//
//   - a request payload ("*.request") and the steps of tool emulation ("tool_emulation.*") are
//     made from the request and from answers that succeeded; they pass at once;
//   - every other payload is held. When the call ends without an error, the payloads held since
//     the last request belong to the answer that succeeded and are passed on as they are;
//   - payloads held when another request starts (the attempt before it failed and was retried) or
//     when the call ends in an error are replaced: the label is kept, the payload becomes a
//     placeholder. It names the error of the call only through debugErrorText, which gives the
//     text of an error this package wrote (or "context canceled" / "context deadline exceeded")
//     and nothing for any other error, so the placeholder holds no text of the service even if
//     the gate were handed an error that was not sanitised.
//
// This gives up debug detail on failures (the partial text of a broken stream, the attempt
// number) and the response of all but the last request of one call. That is the price of a rule
// that does not depend on knowing every label the inner layers use.
type debugGate struct {
	next func(label, payload string)

	mu     sync.Mutex
	held   []heldDebug
	closed bool
}

type heldDebug struct {
	label, payload string
}

func newDebugGate(next func(label, payload string)) *debugGate {
	if next == nil {
		return nil
	}
	return &debugGate{next: next}
}

// debugFn is the callback to hand to the inner client; nil when nobody listens.
func (g *debugGate) debugFn() func(label, payload string) {
	if g == nil {
		return nil
	}
	return g.emit
}

func (g *debugGate) emit(label, payload string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case g.closed:
		g.next(label, withheldDebugPayload(nil))
	case strings.HasSuffix(label, ".request"):
		g.withholdLocked(nil)
		g.next(label, payload)
	case strings.HasPrefix(label, "tool_emulation."):
		g.next(label, payload)
	default:
		g.held = append(g.held, heldDebug{label: label, payload: payload})
	}
}

// finish ends the call. err is the error the call returns, already sanitised: chatWithToken calls
// sanitizeInferenceResultError first. The gate does not rely on that (see withheldDebugPayload).
func (g *debugGate) finish(err error) {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.closed = true
	if err != nil {
		g.withholdLocked(err)
		return
	}
	held := g.held
	g.held = nil
	for _, entry := range held {
		g.next(entry.label, entry.payload)
	}
}

func (g *debugGate) withholdLocked(err error) {
	held := g.held
	g.held = nil
	placeholder := withheldDebugPayload(err)
	for _, entry := range held {
		g.next(entry.label, placeholder)
	}
}

// withheldDebugPayload is what stands in for a payload that is not passed on. It never embeds
// err.Error(): only debugErrorText(err), which is empty for an error this package did not write.
func withheldDebugPayload(err error) string {
	payload := map[string]any{
		"provider": xaiauth.ProviderName,
		"withheld": "output of a request that did not succeed is not written to debug output",
	}
	if text := debugErrorText(err); text != "" {
		payload["error"] = text
	}
	data, marshalErr := json.Marshal(payload)
	if marshalErr != nil {
		return `{"withheld":true}`
	}
	return string(data)
}
