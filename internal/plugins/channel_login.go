package plugins

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/quailyquaily/mistermorph/internal/pluginjs/jsvm"
	"github.com/quailyquaily/mistermorph/internal/secref"
)

// The interactive sign-in of a channel plugin (the manifest's channel.login).
//
// The channel's module exports loginStart(host) and loginPoll(host, req), and may export
// loginLogout(host). Each call runs in a short-lived JavaScript host with the plugin's saved
// settings; nothing of the running channel is touched. What loginStart gives is shown to the
// person (a QR code, or a link and a code); loginPoll is then asked again and again until it says
// "confirmed", and the values and secrets it hands over are saved as the plugin's settings.
//
// The state a login carries between calls, and the secrets it ends with, stay on this side: the
// Console's routes (http.go) keep the state in memory and answer with what is shown only, and
// `morph plugins login` holds it in its own process.

// What a loginPoll says the sign-in is at.
const (
	LoginStatusWait      = "wait"
	LoginStatusScanned   = "scanned"
	LoginStatusNeedCode  = "need_code"
	LoginStatusConfirmed = "confirmed"
	LoginStatusExpired   = "expired"
	LoginStatusError     = "error"
)

const (
	// MaxLoginSessionTTL is the longest a started sign-in is kept, whatever loginStart asks for.
	MaxLoginSessionTTL = 10 * time.Minute
	// maxLoginSessions is how many started sign-ins the Console's routes keep at a time.
	maxLoginSessions = 64
	// channelLoginStateFile is the host.storage of the login functions: their own file, so that a
	// sign-in never writes over what the running channel keeps.
	channelLoginStateFile = "channel_login_state.json"

	maxLoginStateBytes   = 64 << 10
	maxLoginQRTextBytes  = 2048
	maxLoginURLBytes     = 2048
	maxLoginUserCodeLen  = 64
	maxLoginMessageChars = 500
	maxLoginAccountChars = 200
	maxLoginVerifyCode   = 128
)

// loginCallTimeout bounds one call of a login function; loginLogoutTimeout the sign-out one, whose
// failure is not waited on for long because the credentials are cleared either way.
var (
	loginCallTimeout   = 60 * time.Second
	loginLogoutTimeout = 20 * time.Second
)

// loginError is a refused login step, with the HTTP status it is answered with.
type loginError struct {
	status  int
	message string
	// final says the sign-in cannot go on: its session is dropped.
	final bool
}

func (e *loginError) Error() string   { return e.message }
func (e *loginError) HTTPStatus() int { return e.status }

func loginRefusal(status int, format string, args ...any) *loginError {
	return &loginError{status: status, message: fmt.Sprintf(format, args...)}
}

// LoginStart is what a started sign-in shows the person. State is what loginPoll is given back;
// it is never sent to a browser.
type LoginStart struct {
	Mode         string          `json:"mode"`
	QRText       string          `json:"qr_text,omitempty"`
	AuthURL      string          `json:"auth_url,omitempty"`
	UserCode     string          `json:"user_code,omitempty"`
	Message      string          `json:"message,omitempty"`
	ExpiresInSec int             `json:"expires_in_sec"`
	State        json.RawMessage `json:"-"`
}

// LoginPoll is where a sign-in is after one loginPoll. Done says it ended, Connected that it ended
// signed in, with the credentials saved. State, when not nil, replaces the state held so far.
type LoginPoll struct {
	Status    string          `json:"status"`
	Done      bool            `json:"done"`
	Connected bool            `json:"connected"`
	Account   string          `json:"account,omitempty"`
	Message   string          `json:"message,omitempty"`
	State     json.RawMessage `json:"-"`
}

// loginPlugin is the installed plugin named name, when its channel declares a login.
func (s *Store) loginPlugin(name string) (*Plugin, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, loginRefusal(http.StatusBadRequest, "plugin name is required")
	}
	records, err := s.List()
	if err != nil {
		return nil, err
	}
	idx, err := find(records, name)
	if err != nil {
		return nil, loginRefusal(http.StatusNotFound, "plugin %q is not installed", name)
	}
	p, err := s.Load(records[idx])
	if err != nil {
		return nil, loginRefusal(http.StatusUnprocessableEntity, "%s", err.Error())
	}
	if p.ChannelProblem != "" {
		return nil, loginRefusal(http.StatusUnprocessableEntity, "this plugin's channel does not read: %s", p.ChannelProblem)
	}
	if p.Channel == nil || p.Channel.Login == nil {
		return nil, loginRefusal(http.StatusUnprocessableEntity, "plugin %q declares no channel login", p.Name)
	}
	return p, nil
}

// loginHidden is what a login step never says, in an error or in what its function returned to be
// shown: the configured secrets, the secrets a sign-in just handed over, and every string the login
// function was given (the sign-in's state and the verification code, which stay on this side). A
// login function's failure is worded by the plugin or by a failed host call (a fetch that names the
// address it could not reach), and what it returns is worded by the plugin (often out of such a
// failure): either may quote what the function held.
//
// Every string of a login function that leaves this file goes through shown (what it returned) or
// err (what it failed with); nothing a function worded is put into a LoginStart, a LoginPoll or an
// error any other way.
type loginHidden struct {
	forms map[string]bool
	// byFirst are the forms by their first byte, which is where a search for them starts; firsts
	// are the bytes that have any.
	byFirst [256][]string
	firsts  []byte
}

const (
	loginHiddenMark = "[REDACTED]"
	// maxLoginEncodings is how many times over an encoded hidden value is still recognised.
	maxLoginEncodings = 8
)

// hide adds values to what is hidden. A value is hidden as it is and as it reads inside a quoted
// string, and each of those in whatever way an address may write it (see loginWrittenByte), which
// is how a failed host call, or a module that built an address out of it, words it.
func (h *loginHidden) hide(values ...string) {
	if h.forms == nil {
		h.forms = map[string]bool{}
	}
	add := func(form string) {
		if strings.TrimSpace(form) != "" && !h.forms[form] {
			h.forms[form] = true
			if len(h.byFirst[form[0]]) == 0 {
				h.firsts = append(h.firsts, form[0])
			}
			h.byFirst[form[0]] = append(h.byFirst[form[0]], form)
		}
	}
	for _, value := range values {
		add(value)
		add(strings.TrimSpace(value))
		if quoted, err := json.Marshal(value); err == nil && len(quoted) >= 2 {
			add(string(quoted[1 : len(quoted)-1]))
		}
		if quoted := strconv.Quote(value); len(quoted) >= 2 {
			add(quoted[1 : len(quoted)-1])
		}
	}
}

// loginWrittenByte is where s goes on after each way it writes the byte c at i, appended to ends.
// An address writes a byte as it is or as %XX, in either case of the digits; which bytes it writes
// which way depends on what encoded it (Go's url.QueryEscape and url.PathEscape, JavaScript's
// encodeURIComponent, encodeURI and escape all differ: only the first two write ! ' ( ) * as %XX),
// so every byte is looked for both ways. A space has a second spelling, the + of url.QueryEscape
// and of a form, and that + is a byte an address writes like any other: as it is or as %2B. What
// was encoded again has its % as %25, up to maxLoginEncodings times over (a bound, so that a long
// run of %2525… costs no more to read than any other text), whichever spelling it was: a space is
// also %2B, %252B and %25252b, as it is %20, %2520 and %252520.
func loginWrittenByte(ends []int, s string, i int, c byte) []int {
	if i >= len(s) {
		return ends
	}
	if loginSpells(s[i], c) {
		ends = append(ends, i+1)
	}
	if s[i] != '%' {
		return ends
	}
	for j, times := i+1, 0; j+2 <= len(s) && times < maxLoginEncodings; j, times = j+2, times+1 {
		hi, lo := unhexDigit(s[j]), unhexDigit(s[j+1])
		if hi < 0 || lo < 0 {
			break
		}
		written := byte(hi<<4 | lo)
		if loginSpells(written, c) {
			ends = append(ends, j+2)
		}
		// %25 is a %: what follows may be the two digits it was written before.
		if written != '%' {
			break
		}
	}
	return ends
}

// loginSpells says that the byte b, once every %XX around it is read, spells the byte c: it is c,
// or it is the + that stands for a space.
func loginSpells(b, c byte) bool {
	return b == c || (c == ' ' && b == '+')
}

func unhexDigit(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

// loginWrittenForm is where the longest writing of form that starts at s[i] ends; -1 when s does
// not write form there. The places s may have got to are followed together, form's byte by byte,
// since one text can be read more than one way (%2541 is %41 encoded, and A encoded twice).
func loginWrittenForm(s string, i int, form string, at, next []int) (end int, _, _ []int) {
	at = append(at[:0], i)
	for k := 0; k < len(form) && len(at) > 0; k++ {
		next = next[:0]
		for _, pos := range at {
			next = loginWrittenByte(next, s, pos, form[k])
		}
		// The ends of one byte's writings from one place rise; from several places they may repeat.
		if len(next) > 1 {
			slices.Sort(next)
			next = slices.Compact(next)
		}
		at, next = next, at
	}
	end = -1
	for _, pos := range at {
		if pos > end {
			end = pos
		}
	}
	return end, at, next
}

// loginWrittenAny is where the longest writing of any hidden form that starts at s[i] ends; -1 when
// none starts there.
func (h *loginHidden) loginWrittenAny(s string, i int, starts, at, next []int) (longest int, _, _, _ []int) {
	longest = -1
	// The forms that may start here are those whose first byte s writes here.
	for _, c := range h.firsts {
		if starts = loginWrittenByte(starts[:0], s, i, c); len(starts) == 0 {
			continue
		}
		for _, form := range h.byFirst[c] {
			var end int
			if end, at, next = loginWrittenForm(s, i, form, at, next); end > longest {
				longest = end
			}
		}
	}
	return longest, starts, at, next
}

// text is s without anything hidden: at each place the longest writing of a hidden form that starts
// there is taken out, so a value that holds another goes whole, and with it every writing of a
// hidden form that starts inside what is taken out and ends after it, so two values that overlap
// (abc and bcdef, in abcdef) go together.
func (h *loginHidden) text(s string) string {
	if h == nil || len(h.forms) == 0 || s == "" {
		return s
	}
	var (
		out      strings.Builder
		starts   []int
		at, next []int
		kept     = 0
	)
	for i := 0; i < len(s); {
		var end int
		if end, starts, at, next = h.loginWrittenAny(s, i, starts, at, next); end <= i {
			i++
			continue
		}
		for j := i + 1; j < end; j++ {
			var further int
			if further, starts, at, next = h.loginWrittenAny(s, j, starts, at, next); further > end {
				end = further
			}
		}
		out.WriteString(s[kept:i])
		out.WriteString(loginHiddenMark)
		i, kept = end, end
	}
	if kept == 0 {
		return s
	}
	out.WriteString(s[kept:])
	return out.String()
}

// shown is a string a login function returned for the person (a message, an account's name, the
// text of a QR code, a link, a code) as it leaves this side: without anything hidden, trimmed, and
// cut at max characters when max is above zero.
func (h *loginHidden) shown(s string, max int) string {
	s = strings.TrimSpace(h.text(s))
	if max > 0 {
		s = clipChars(s, max)
	}
	return s
}

// err is e with nothing hidden in its message. Every error a login step returns after its function
// ran goes through here; an error that is not a refusal (a cancelled context, a failed read of the
// store) is worded by this program and passes as it is.
func (h *loginHidden) err(e error) error {
	var refusal *loginError
	if e == nil || !errors.As(e, &refusal) {
		return e
	}
	clean := *refusal
	clean.message = clipChars(strings.TrimSpace(h.text(refusal.message)), maxLoginMessageChars)
	return &clean
}

// loginArgStrings are the strings in arg, what a login function is called with, at any depth.
func loginArgStrings(arg any) ([]string, error) {
	if arg == nil {
		return nil, nil
	}
	raw, err := json.Marshal(arg)
	if err != nil {
		return nil, err
	}
	var value any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&value); err != nil {
		return nil, err
	}
	var out []string
	var walk func(any)
	walk = func(v any) {
		switch typed := v.(type) {
		case string:
			out = append(out, typed)
		case []any:
			for _, item := range typed {
				walk(item)
			}
		case map[string]any:
			for _, item := range typed {
				walk(item)
			}
		}
	}
	walk(value)
	return out, nil
}

// loginHTTPClient is what a login function's host.fetch sends with; nil is the host's own client.
// A test puts its own in (LoginHTTPClientForTest).
var loginHTTPClient *http.Client

// LoginHTTPClientForTest makes the login functions of every plugin send their requests with client
// for the rest of a test: a sign-in that starts at a service's fixed address is answered by the
// test's stand-in then.
func LoginHTTPClientForTest(t testing.TB, client *http.Client) {
	t.Helper()
	prev := loginHTTPClient
	loginHTTPClient = client
	t.Cleanup(func() { loginHTTPClient = prev })
}

// runLoginHook calls one login function of p's channel module in a host of its own. exported is
// false, with no error, when required is false and the module does not export the function.
//
// hidden is what no error of this step may say; it comes back holding the configured secrets and
// the strings of arg as well, and the error returned here has been through it already.
func (s *Store) runLoginHook(ctx context.Context, p *Plugin, hook string, arg any, required bool, timeout time.Duration, hidden *loginHidden) (raw []byte, secrets []string, exported bool, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if hidden == nil {
		hidden = &loginHidden{}
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	given, argErr := loginArgStrings(arg)
	if argErr != nil {
		// The reason is not passed on: it may quote the state.
		return nil, nil, false, loginRefusal(http.StatusBadRequest, "%s was given a state that does not read", hook)
	}
	hidden.hide(given...)
	values, secrets, _, cfgErr := s.ResolveRuntimeConfig(runCtx, p)
	if cfgErr != nil {
		return nil, nil, false, hidden.err(loginRefusal(http.StatusUnprocessableEntity, "%s", cfgErr.Error()))
	}
	hidden.hide(secrets...)
	refuse := func(err error) error {
		if errors.Is(err, context.DeadlineExceeded) {
			return loginRefusal(http.StatusGatewayTimeout, "%s took more than %s", hook, timeout)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		reason := strings.TrimSpace(err.Error())
		var jsThrow *jsvm.JSThrowError
		if errors.As(err, &jsThrow) && strings.TrimSpace(jsThrow.Message) != "" {
			reason = strings.TrimSpace(jsThrow.Message)
		}
		if reason = strings.TrimSpace(hidden.text(reason)); reason == "" {
			reason = hook + " failed"
		}
		return hidden.err(loginRefusal(http.StatusUnprocessableEntity, "%s", reason))
	}

	host, err := jsvm.Start(runCtx, jsvm.Options{
		PluginName: p.Name,
		PluginRoot: p.Root,
		DataDir:    p.DataDir,
		Channel: &jsvm.ChannelMeta{
			ID:            p.Channel.ID,
			Title:         p.Channel.Title,
			MaxTextLength: p.Channel.MaxTextLength,
			MaxFileBytes:  p.Channel.MaxFileBytes,
			Capabilities:  p.Channel.Capabilities,
		},
		Entry:         p.Channel.Entry,
		StateFile:     channelLoginStateFile,
		Config:        values,
		RedactSecrets: secrets,
		HTTPClient:    loginHTTPClient,
	})
	if err != nil {
		return nil, secrets, false, refuse(err)
	}
	defer host.Close()

	if !host.HasHook(runCtx, hook) {
		// HasHook answers false for a context that ended, too.
		if runErr := runCtx.Err(); runErr != nil {
			return nil, secrets, false, refuse(runErr)
		}
		if !required {
			return nil, secrets, false, nil
		}
		return nil, secrets, false, loginRefusal(http.StatusUnprocessableEntity, "%s must export %s", p.Channel.Entry, hook)
	}
	raw, err = host.CallHookRaw(runCtx, hook, arg)
	if err != nil {
		return nil, secrets, true, refuse(err)
	}
	return raw, secrets, true, nil
}

// LoginStart runs loginStart of the installed plugin name and checks what it gives.
func (s *Store) LoginStart(ctx context.Context, name string) (LoginStart, error) {
	p, err := s.loginPlugin(name)
	if err != nil {
		return LoginStart{}, err
	}
	hidden := &loginHidden{}
	raw, _, _, err := s.runLoginHook(ctx, p, "loginStart", nil, true, loginCallTimeout, hidden)
	if err != nil {
		return LoginStart{}, err
	}
	start, err := parseLoginStart(p.Channel.Login.Mode, raw, hidden)
	return start, hidden.err(err)
}

// parseLoginStart checks what loginStart returned. What is shown of it goes through hidden: the
// text of the QR code, the link and the code are what the function means the person to see, and
// are passed on as they are unless they hold something hidden (a saved secret), which is taken out.
func parseLoginStart(mode string, raw []byte, hidden *loginHidden) (LoginStart, error) {
	if isJSONNothing(raw) {
		return LoginStart{}, loginRefusal(http.StatusUnprocessableEntity, "loginStart returned nothing")
	}
	var out struct {
		State        json.RawMessage `json:"state"`
		QRText       string          `json:"qrText"`
		AuthURL      string          `json:"authUrl"`
		UserCode     string          `json:"userCode"`
		Message      string          `json:"message"`
		ExpiresInSec float64         `json:"expiresInSec"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return LoginStart{}, loginRefusal(http.StatusUnprocessableEntity, "loginStart returned a value that is not a LoginStartResult")
	}
	state, err := loginState("loginStart", out.State)
	if err != nil {
		return LoginStart{}, err
	}
	start := LoginStart{
		Mode:     mode,
		QRText:   hidden.shown(out.QRText, 0),
		AuthURL:  hidden.shown(out.AuthURL, 0),
		UserCode: hidden.shown(out.UserCode, 0),
		Message:  hidden.shown(out.Message, maxLoginMessageChars),
		State:    state,
	}
	switch {
	case len(start.QRText) > maxLoginQRTextBytes:
		return LoginStart{}, loginRefusal(http.StatusUnprocessableEntity, "loginStart returned a qrText longer than %d bytes", maxLoginQRTextBytes)
	case len(start.AuthURL) > maxLoginURLBytes:
		return LoginStart{}, loginRefusal(http.StatusUnprocessableEntity, "loginStart returned an authUrl longer than %d bytes", maxLoginURLBytes)
	case utf8.RuneCountInString(start.UserCode) > maxLoginUserCodeLen:
		return LoginStart{}, loginRefusal(http.StatusUnprocessableEntity, "loginStart returned a userCode longer than %d characters", maxLoginUserCodeLen)
	}
	if start.AuthURL != "" {
		// The link is opened in the person's browser: a web address and nothing else.
		u, err := url.Parse(start.AuthURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return LoginStart{}, loginRefusal(http.StatusUnprocessableEntity, "loginStart returned an authUrl that is not an http(s) address")
		}
	}
	switch mode {
	case ChannelLoginModeQR:
		if start.QRText == "" && start.AuthURL == "" {
			return LoginStart{}, loginRefusal(http.StatusUnprocessableEntity, "loginStart returned neither qrText nor authUrl")
		}
	default:
		if start.AuthURL == "" && start.UserCode == "" {
			return LoginStart{}, loginRefusal(http.StatusUnprocessableEntity, "loginStart returned neither authUrl nor userCode")
		}
	}
	ttl := int(MaxLoginSessionTTL / time.Second)
	if out.ExpiresInSec > 0 && !math.IsNaN(out.ExpiresInSec) && out.ExpiresInSec < float64(ttl) {
		ttl = int(out.ExpiresInSec)
		if ttl < 1 {
			ttl = 1
		}
	}
	start.ExpiresInSec = ttl
	return start, nil
}

// loginState is the state a login function returned: a JSON object, or nil when it gave none.
func loginState(hook string, raw json.RawMessage) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if isJSONNothing(trimmed) {
		return nil, nil
	}
	if trimmed[0] != '{' {
		return nil, loginRefusal(http.StatusUnprocessableEntity, "%s returned a state that is not an object", hook)
	}
	if len(trimmed) > maxLoginStateBytes {
		return nil, loginRefusal(http.StatusUnprocessableEntity, "%s returned a state larger than %d bytes", hook, maxLoginStateBytes)
	}
	return append(json.RawMessage(nil), trimmed...), nil
}

func isJSONNothing(raw []byte) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || bytes.Equal(trimmed, []byte("undefined"))
}

func clipChars(text string, max int) string {
	if utf8.RuneCountInString(text) <= max {
		return text
	}
	return string([]rune(text)[:max])
}

// LoginPoll runs loginPoll of the installed plugin name with the state the sign-in holds and, when
// the person typed one, the verification code. When the function says "confirmed", the values and
// secrets it gives are checked against the plugin's declared settings and saved in one change; a
// sign-in that gives anything else is refused whole and nothing is saved.
func (s *Store) LoginPoll(ctx context.Context, name string, state json.RawMessage, verifyCode string) (LoginPoll, error) {
	return s.loginPoll(ctx, name, state, verifyCode, nil)
}

// loginPoll is LoginPoll; save, when given, runs the change of the settings (the Console's routes
// hold their own lock around it).
func (s *Store) loginPoll(ctx context.Context, name string, state json.RawMessage, verifyCode string, save func(func() error) error) (LoginPoll, error) {
	// Whatever this step is refused with, its words go through hidden: the state it was given and
	// the secrets, saved or just handed over, are not among them.
	hidden := &loginHidden{}
	result, err := s.loginPollStep(ctx, name, state, verifyCode, save, hidden)
	return result, hidden.err(err)
}

func (s *Store) loginPollStep(ctx context.Context, name string, state json.RawMessage, verifyCode string, save func(func() error) error, hidden *loginHidden) (LoginPoll, error) {
	p, err := s.loginPlugin(name)
	if err != nil {
		return LoginPoll{}, err
	}
	verifyCode = strings.TrimSpace(verifyCode)
	if len(verifyCode) > maxLoginVerifyCode {
		return LoginPoll{}, loginRefusal(http.StatusBadRequest, "the verification code is too long")
	}
	if isJSONNothing(state) {
		state = json.RawMessage(`{}`)
	}
	req := map[string]any{"state": state}
	if verifyCode != "" {
		req["verifyCode"] = verifyCode
	}
	raw, _, _, err := s.runLoginHook(ctx, p, "loginPoll", req, true, loginCallTimeout, hidden)
	if err != nil {
		return LoginPoll{}, err
	}
	if isJSONNothing(raw) {
		return LoginPoll{}, loginRefusal(http.StatusUnprocessableEntity, "loginPoll returned nothing")
	}
	var out struct {
		Status  string            `json:"status"`
		State   json.RawMessage   `json:"state"`
		Message string            `json:"message"`
		Account string            `json:"account"`
		Values  map[string]any    `json:"values"`
		Secrets map[string]string `json:"secrets"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&out); err != nil {
		// The error of the decoder is not passed on: it may quote what was returned.
		return LoginPoll{}, &loginError{status: http.StatusUnprocessableEntity, message: "loginPoll returned a value that is not a LoginPollResult", final: true}
	}
	// What the function says is shown to the person, whatever the status: the secrets it just gave
	// are taken out of it, with the saved ones, the state it was given and the verification code.
	for _, secret := range out.Secrets {
		hidden.hide(secret)
	}
	result := LoginPoll{
		Status:  strings.ToLower(strings.TrimSpace(out.Status)),
		Message: hidden.shown(out.Message, maxLoginMessageChars),
	}
	switch result.Status {
	case LoginStatusWait, LoginStatusScanned, LoginStatusNeedCode:
		if result.State, err = loginState("loginPoll", out.State); err != nil {
			return LoginPoll{}, err
		}
		return result, nil
	case LoginStatusExpired, LoginStatusError:
		result.Done = true
		return result, nil
	case LoginStatusConfirmed:
	default:
		return LoginPoll{Status: LoginStatusError, Done: true, Message: "loginPoll returned an unknown status"}, nil
	}

	account := hidden.shown(out.Account, maxLoginAccountChars)
	update, err := loginConfirmUpdate(p, account, out.Values, out.Secrets)
	if err != nil {
		return LoginPoll{}, err
	}
	if len(update.Values) > 0 || len(update.Secrets) > 0 {
		change := func() error { return s.SetConfig(ctx, p.Name, update) }
		if save != nil {
			err = save(change)
		} else {
			err = change()
		}
		if err != nil {
			return LoginPoll{}, &loginError{status: http.StatusUnprocessableEntity, message: "the sign-in was confirmed but its credentials were not saved: " + hidden.text(err.Error()), final: true}
		}
	}
	result.Done, result.Connected, result.Account = true, true, account
	return result, nil
}

// loginConfirmUpdate is the change of settings a confirmed sign-in makes, or the reason it is
// refused: every value names a declared setting that is not a secret, every secret a declared
// secret, and the login's own secret is among them.
func loginConfirmUpdate(p *Plugin, account string, values map[string]any, secrets map[string]string) (ConfigUpdate, error) {
	refuse := func(format string, args ...any) (ConfigUpdate, error) {
		return ConfigUpdate{}, &loginError{status: http.StatusUnprocessableEntity, message: "the sign-in was refused: " + fmt.Sprintf(format, args...), final: true}
	}
	fields := make(map[string]ConfigField, len(p.Config))
	for _, field := range p.Config {
		fields[field.Key] = field
	}
	update := ConfigUpdate{Values: map[string]any{}, Secrets: map[string]string{}}
	valueKeys := make([]string, 0, len(values))
	for key := range values {
		valueKeys = append(valueKeys, key)
	}
	sort.Strings(valueKeys)
	for _, key := range valueKeys {
		field, ok := fields[key]
		switch {
		case !ok:
			return refuse("loginPoll returned the value %q, which is not a field of this plugin's config", key)
		case field.Type == ConfigTypeSecret:
			return refuse("loginPoll returned the secret %q among its values", key)
		}
		if _, _, err := coerceNonSecretValue(field, values[key]); err != nil {
			return refuse("loginPoll returned a value for %q that %s", key, err.Error())
		}
		update.Values[key] = values[key]
	}
	secretKeys := make([]string, 0, len(secrets))
	for key := range secrets {
		secretKeys = append(secretKeys, key)
	}
	sort.Strings(secretKeys)
	for _, key := range secretKeys {
		field, ok := fields[key]
		switch {
		case !ok:
			return refuse("loginPoll returned the secret %q, which is not a field of this plugin's config", key)
		case field.Type != ConfigTypeSecret:
			return refuse("loginPoll returned %q among its secrets, which is not a secret field", key)
		}
		value := strings.TrimSpace(secrets[key])
		// A sign-in gives the secret itself: a reference (${NAME}, ${secret:...}) would have this
		// program read a secret of the plugin's choosing when the channel starts.
		if _, isRef := secref.ParseSingleRef(value); isRef || strings.Contains(value, "${") {
			return refuse("loginPoll returned a secret reference for %q", key)
		}
		update.Secrets[key] = value
	}
	login := p.Channel.Login
	if login.SecretKey != "" && update.Secrets[login.SecretKey] == "" {
		return refuse("loginPoll confirmed without the secret %q", login.SecretKey)
	}
	if login.AccountKey != "" && account != "" {
		if _, given := update.Values[login.AccountKey]; !given {
			update.Values[login.AccountKey] = account
		}
	}
	return update, nil
}

// LoginLogout signs the channel of the installed plugin name out: loginLogout runs when the module
// exports it (its failure is logged and nothing more), and the login's secret and account settings
// are cleared in one change.
func (s *Store) LoginLogout(ctx context.Context, name string) error {
	return s.loginLogout(ctx, name, nil)
}

func (s *Store) loginLogout(ctx context.Context, name string, save func(func() error) error) error {
	p, err := s.loginPlugin(name)
	if err != nil {
		return err
	}
	if _, _, _, hookErr := s.runLoginHook(ctx, p, "loginLogout", nil, false, loginLogoutTimeout, nil); hookErr != nil {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		slog.Default().Warn("plugin_login_logout_hook_failed", "plugin", p.Name, "error", hookErr.Error())
	}
	login := p.Channel.Login
	update := ConfigUpdate{}
	if login.SecretKey != "" {
		update.Secrets = map[string]string{login.SecretKey: ""}
	}
	if login.AccountKey != "" {
		update.Unset = []string{login.AccountKey}
	}
	if len(update.Secrets) == 0 && len(update.Unset) == 0 {
		return nil
	}
	change := func() error { return s.SetConfig(ctx, p.Name, update) }
	if save != nil {
		return save(change)
	}
	return change()
}

// loginSession is one started sign-in the Console's routes hold.
type loginSession struct {
	id      string
	plugin  string
	created time.Time
	expires time.Time
	// run is held for a poll: the state is read, loginPoll runs, and the state it gives is kept.
	run   sync.Mutex
	state json.RawMessage
}

// loginSessions are the started sign-ins of one handler, in memory: a restart ends them.
type loginSessions struct {
	mu    sync.Mutex
	items map[string]*loginSession
	now   func() time.Time
}

func newLoginSessions() *loginSessions {
	return &loginSessions{items: map[string]*loginSession{}, now: time.Now}
}

// pruneLocked drops the sessions past their time.
func (l *loginSessions) pruneLocked() {
	now := l.now()
	for id, session := range l.items {
		if !now.Before(session.expires) {
			delete(l.items, id)
		}
	}
}

// add keeps a started sign-in and returns its id. A plugin has one sign-in at a time: an older one
// of the same plugin is dropped. Past the cap, the oldest session makes room.
func (l *loginSessions) add(plugin string, state json.RawMessage, ttl time.Duration) (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	id := hex.EncodeToString(buf)
	if ttl <= 0 || ttl > MaxLoginSessionTTL {
		ttl = MaxLoginSessionTTL
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pruneLocked()
	for key, session := range l.items {
		if strings.EqualFold(session.plugin, plugin) {
			delete(l.items, key)
		}
	}
	for len(l.items) >= maxLoginSessions {
		oldest := ""
		for key, session := range l.items {
			if oldest == "" || session.created.Before(l.items[oldest].created) {
				oldest = key
			}
		}
		delete(l.items, oldest)
	}
	now := l.now()
	l.items[id] = &loginSession{id: id, plugin: plugin, created: now, expires: now.Add(ttl), state: state}
	return id, nil
}

// get is the live session id of plugin, or nil.
func (l *loginSessions) get(id, plugin string) *loginSession {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pruneLocked()
	session := l.items[strings.TrimSpace(id)]
	if session == nil || !strings.EqualFold(session.plugin, strings.TrimSpace(plugin)) {
		return nil
	}
	return session
}

func (l *loginSessions) drop(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.items, id)
}

func (l *loginSessions) dropPlugin(plugin string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for key, session := range l.items {
		if strings.EqualFold(session.plugin, strings.TrimSpace(plugin)) {
			delete(l.items, key)
		}
	}
}

func (l *loginSessions) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pruneLocked()
	return len(l.items)
}
