package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/secref"
)

const loginTestSecret = "tok_live_9f8e7d6c5b4a"

// loginTestStateKey is a string of the sign-in's state that reads differently inside an address.
const loginTestStateKey = "sk live/2+x"

// loginTestStatePass is a string of the sign-in's state that JavaScript's encodeURIComponent, encodeURI
// and escape each write differently from Go's url.QueryEscape and url.PathEscape: they leave ! ' ( ) *
// as they are.
const loginTestStatePass = "zq!vx/7 (it's)*~"

// loginTestStatePlus is a string of the sign-in's state with spaces in it, which url.QueryEscape and a
// form write as +: a + that an address encoded again writes as %2B. loginTestPlusSecret is a secret
// of the same kind.
const (
	loginTestStatePlus  = "sk live/2 x"
	loginTestPlusSecret = "demo secret/42"
	// loginTestPlusRepro holds both, written so that reading it as an address twice gives them back.
	loginTestPlusRepro = "k%3Dsk%2Blive%252F2%252Bx%26s%3Ddemo%2Bsecret%252F42"
)

// loginTestModule is a channel whose sign-in goes wait -> scanned -> need_code -> confirmed. What
// it confirms with is chosen by the config field `confirm_with`, so a test can make it misbehave.
const loginTestModule = `
export async function run(host) {}
export async function sendText(host, req) { return {}; }

export function loginStart(host) {
  const kind = String(host.config.confirm_with || "");
  if (kind === "start_throws") throw new Error("the service is down");
  if (kind === "start_throws_token") throw new Error("the service refused the token " + host.config.bot_token);
  if (kind === "start_empty") return { state: { step: 0 } };
  if (kind === "start_bad_url") return { authUrl: "javascript:alert(1)", userCode: "AB-12" };
  if (kind === "start_says_secret") {
    const token = String(host.config.bot_token);
    return {
      state: { step: 0, ticket: "ticket-internal-1" },
      qrText: "https://login.example/qr?t=" + encodeURIComponent(token),
      authUrl: "https://login.example/device?t=" + token,
      userCode: token,
      message: "Scan to renew " + token,
    };
  }
  if (kind === "start_code") return { state: { step: 2, ticket: "ticket-internal-1" }, authUrl: "https://login.example/device", userCode: "AB-12", expiresInSec: 99999 };
  return {
    state: { step: 0, ticket: "ticket-internal-1", key: "` + loginTestStateKey + `", pass: "` + loginTestStatePass + `", plus: "` + loginTestStatePlus + `", nested: { ids: ["device-internal-9"] } },
    qrText: "https://login.example/qr/abc",
    message: "Scan with the app",
    expiresInSec: 120,
  };
}

export async function loginPoll(host, req) {
  const kind = String(host.config.confirm_with || "");
  const state = req.state || {};
  if (state.ticket !== "ticket-internal-1") throw new Error("the state was lost");
  const address = String(host.config.server_url || "") + "/poll?ticket=" + state.ticket + "&key=" + encodeURIComponent(state.key);
  if (kind === "poll_throws") {
    throw new Error("no answer from " + address + " for " + state.key + " on " + state.nested.ids[0] + " with " + host.config.bot_token);
  }
  if (kind === "poll_throws_text") throw "no answer for " + state.ticket + " with " + host.config.bot_token;
  if (kind === "poll_fetch_fails") await host.fetch(address);
  if (kind.startsWith("poll_encoded_")) {
    // An address as a module builds it, and the other forms JavaScript can put a value into.
    const once = String(host.config.server_url || "") + "/poll/" + encodeURIComponent(state.pass) + "?pass=" + encodeURIComponent(state.pass);
    const forms = [once, encodeURI(state.pass), escape(state.pass), encodeURIComponent(encodeURIComponent(state.pass)),
      encodeURIComponent(state.pass).toLowerCase(), encodeURIComponent(JSON.stringify({ pass: state.pass }))].join(" or ");
    if (kind === "poll_encoded_throws") throw new Error("no answer from " + forms);
    if (kind === "poll_encoded_fetch_fails") await host.fetch(once);
    if (kind === "poll_encoded_says") return { status: "error", message: "no answer from " + forms };
  }
  if (kind.startsWith("poll_plus_")) {
    // A value written as a form writes it (a space is a +), inside an address that was encoded again.
    const q = (v) => encodeURIComponent(v).replace(/%20/g, "+");
    const pair = "k=" + q(state.plus) + "&s=" + q(String(host.config.bot_token));
    const once = encodeURIComponent(pair);
    const forms = ["` + loginTestPlusRepro + `", once, once.replace(/%2B/g, "%2b"), encodeURIComponent(once), encodeURIComponent(encodeURIComponent(once)),
      "k%3dsk%2blive%252f2%252Bx%26s%3Ddemo%25252bsecret%2F42"];
    const plus = String(host.config.server_url || "") + "/cb?next=" + forms.join("&next=");
    if (kind === "poll_plus_throws") throw new Error("no answer from " + plus);
    if (kind === "poll_plus_fetch_fails") await host.fetch(plus);
    if (kind === "poll_plus_says") return { status: "error", message: "no answer from " + plus };
  }
  if (kind === "poll_state_as_key") return { status: "confirmed", values: { [state.ticket]: "x" }, secrets: { bot_token: "tok_new_1" } };
  if (kind === "poll_state_as_secret_key") return { status: "confirmed", secrets: { [state.key]: "x", bot_token: "tok_new_1" } };
  if (kind.startsWith("poll_says_")) {
    // What a module does with a failed call: it words the failure itself, and returns it.
    let said = "at " + address + " for " + state.key + " on " + state.nested.ids[0] + " with " + host.config.bot_token + " and " + JSON.stringify(state.key);
    if (req.verifyCode) said += " code " + req.verifyCode;
    const result = { status: kind.slice("poll_says_".length), message: said, account: "bot " + state.ticket + " " + host.config.bot_token };
    if (result.status === "confirmed") {
      result.secrets = { bot_token: "tok_new_2b" };
      result.message += " new tok_new_2b";
      result.account += " tok_new_2b";
    }
    return result;
  }
  if (kind === "poll_code_echo") throw new Error("the code " + req.verifyCode + " was refused");
  const step = Number(state.step || 0);
  if (step === 0) return { status: "wait", state: Object.assign({}, state, { step: 1 }) };
  if (step === 1) return { status: "scanned", state: Object.assign({}, state, { step: 2 }) };
  if (req.verifyCode !== "246810") return { status: "need_code", message: "Type the code from your phone" };
  const secrets = { bot_token: "` + loginTestSecret + `" };
  if (kind === "unknown_value") return { status: "confirmed", values: { nope: "x" }, secrets };
  if (kind === "unknown_secret") return { status: "confirmed", secrets: Object.assign({ other_token: "zzz" }, secrets) };
  if (kind === "secret_as_value") return { status: "confirmed", values: { bot_token: "` + loginTestSecret + `" } };
  if (kind === "value_as_secret") return { status: "confirmed", secrets: Object.assign({ server_url: "https://x.example" }, secrets) };
  if (kind === "secret_ref") return { status: "confirmed", secrets: { bot_token: "${HOME}" } };
  if (kind === "no_secret") return { status: "confirmed", account: "bot-7" };
  if (kind === "bad_value") return { status: "confirmed", values: { retries: "many" }, secrets };
  if (kind === "odd_status") return { status: "done", secrets };
  if (kind === "expired") return { status: "expired", message: "The code ran out" };
  return {
    status: "confirmed",
    account: "bot-7",
    message: "Signed in with ` + loginTestSecret + `",
    values: { server_url: "https://chat.example", retries: 3 },
    secrets,
  };
}

export async function loginLogout(host) {
  await host.storage.set("signed_out_with", String(host.config.bot_token || ""));
  if (String(host.config.confirm_with || "") === "logout_throws") throw new Error("the service refused");
  if (String(host.config.confirm_with || "") === "logout_throws_token") throw new Error("the service refused " + host.config.bot_token);
}
`

const loginTestManifest = `{"name":"qr-chat","title":"QR Chat",
  "channel":{"id":"qr_chat","entry":"channel.js","login":{"mode":"qr","account_key":"account","secret_key":"bot_token","title":"Sign in to QR Chat","description":"Scan the code with the QR Chat app."}},
  "config":[
    {"key":"bot_token","type":"secret"},
    {"key":"account","type":"string"},
    {"key":"server_url","type":"string"},
    {"key":"retries","type":"number","integer":true},
    {"key":"confirm_with","type":"string"}
  ]}`

func writeLoginPlugin(t *testing.T, manifest, module string) string {
	t.Helper()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, NativeManifest), manifest)
	writeFile(t, filepath.Join(root, "channel.js"), module)
	return root
}

type loginHarness struct {
	t        *testing.T
	state    string
	store    *Store
	keyring  *memoryOSStore
	handler  *HTTPHandler
	changes  int
	lastBody string
}

func newLoginHarness(t *testing.T, manifest string) *loginHarness {
	t.Helper()
	h := &loginHarness{t: t, state: t.TempDir(), keyring: newMemoryOSStore()}
	source := secref.NewDefaultSourceWithOSStore(secref.AWSSecretsManagerConfig{}, h.keyring)
	h.handler = NewHTTPHandler(HTTPHandlerOptions{
		StateDir:     h.state,
		OSStore:      h.keyring,
		SecretSource: source,
		OnChange:     func() { h.changes++ },
	})
	h.store = h.handler.store
	if _, err := h.store.Install(context.Background(), InstallOptions{Source: writeLoginPlugin(t, manifest, loginTestModule), FromPerson: true}); err != nil {
		t.Fatal(err)
	}
	return h
}

// call posts body to one of the handler's routes and returns the status and the decoded answer.
func (h *loginHarness) call(path string, body any) (int, map[string]any) {
	h.t.Helper()
	rec := httptest.NewRecorder()
	method := http.MethodPost
	if body == nil {
		method = http.MethodGet
	}
	h.handler.Routes()[path](rec, httptest.NewRequest(method, path, strings.NewReader(mustJSON(body))))
	h.lastBody = rec.Body.String()
	if strings.Contains(h.lastBody, loginTestSecret) {
		h.t.Fatalf("%s answered with the secret: %s", path, h.lastBody)
	}
	if leak := loginLeak(h.lastBody); leak != "" {
		h.t.Fatalf("%s answered with %q of the login's state: %s", path, leak, h.lastBody)
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		h.t.Fatalf("%s: %v: %s", path, err, h.lastBody)
	}
	return rec.Code, out
}

// loginLeak is the string of the test sign-in's state that text holds, in any of the forms a failed
// call may word it in; "" when it holds none.
func loginLeak(text string) string {
	for _, part := range []string{"ticket-internal-1", "device-internal-9", loginTestStateKey, "sk%20live%2F2%2Bx", "sk+live%2F2%2Bx", "sk%20live", "2+x"} {
		if strings.Contains(text, part) {
			return part
		}
	}
	return ""
}

func (h *loginHarness) set(key, value string) {
	h.t.Helper()
	if err := h.store.SetConfig(context.Background(), "qr-chat", ConfigUpdate{Values: map[string]any{key: value}}); err != nil {
		h.t.Fatal(err)
	}
}

func (h *loginHarness) view() map[string]any {
	h.t.Helper()
	_, list := h.call("/settings/plugins", nil)
	for _, item := range list["items"].([]any) {
		if view := item.(map[string]any); view["name"] == "qr-chat" {
			return view
		}
	}
	h.t.Fatalf("qr-chat is not listed: %s", h.lastBody)
	return nil
}

func (h *loginHarness) secretConfigured() bool {
	secrets, _ := h.view()["config_secrets"].(map[string]any)
	status, _ := secrets["bot_token"].(map[string]any)
	return status["configured"] == true
}

// start begins a sign-in and returns its session.
func (h *loginHarness) start() string {
	h.t.Helper()
	code, out := h.call("/settings/plugins/login/start", map[string]any{"name": "qr-chat"})
	if code != http.StatusOK || out["ok"] != true {
		h.t.Fatalf("start = %d %v", code, out)
	}
	return out["session_id"].(string)
}

// toCode polls a started sign-in up to the point where it asks for the code.
func (h *loginHarness) toCode(session string) {
	h.t.Helper()
	for _, want := range []string{LoginStatusWait, LoginStatusScanned, LoginStatusNeedCode} {
		code, out := h.call("/settings/plugins/login/poll", map[string]any{"name": "qr-chat", "session_id": session})
		if code != http.StatusOK || out["status"] != want || out["done"] != false || out["connected"] != false {
			h.t.Fatalf("poll = %d %v, want status %s", code, out, want)
		}
	}
}

func TestManifestChannelLogin(t *testing.T) {
	load := func(t *testing.T, login string) *Plugin {
		t.Helper()
		manifest := `{"name":"qr-chat","channel":{"id":"qr_chat","entry":"channel.js"` + login + `},
  "config":[{"key":"bot_token","type":"secret"},{"key":"account","type":"string"},{"key":"retries","type":"number"}]}`
		p, err := Load(writeLoginPlugin(t, manifest, loginTestModule), LoadOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}

	t.Run("without a login the channel is as before", func(t *testing.T) {
		p := load(t, "")
		if p.ChannelProblem != "" || p.Channel == nil || p.Channel.Login != nil {
			t.Fatalf("channel = %+v, problem = %q", p.Channel, p.ChannelProblem)
		}
		if data, _ := json.Marshal(p.Channel); strings.Contains(string(data), "login") {
			t.Errorf("the channel's JSON names a login: %s", data)
		}
	})

	t.Run("a full login reads", func(t *testing.T) {
		p := load(t, `,"login":{"mode":" QR ","account_key":"account","secret_key":"bot_token","title":" Sign in ","description":"Scan it."}`)
		if p.ChannelProblem != "" || p.Channel == nil || p.Channel.Login == nil {
			t.Fatalf("channel = %+v, problem = %q", p.Channel, p.ChannelProblem)
		}
		want := ChannelLoginSpec{Mode: "qr", AccountKey: "account", SecretKey: "bot_token", Title: "Sign in", Description: "Scan it."}
		if *p.Channel.Login != want {
			t.Errorf("login = %+v, want %+v", *p.Channel.Login, want)
		}
		data, _ := json.Marshal(p.Channel)
		for _, key := range []string{`"login":{"mode":"qr"`, `"account_key":"account"`, `"secret_key":"bot_token"`} {
			if !strings.Contains(string(data), key) {
				t.Errorf("the channel's JSON lacks %s: %s", key, data)
			}
		}
	})

	t.Run("the keys are optional", func(t *testing.T) {
		p := load(t, `,"login":{"mode":"code"}`)
		if p.ChannelProblem != "" || p.Channel.Login == nil || p.Channel.Login.Mode != "code" {
			t.Fatalf("channel = %+v, problem = %q", p.Channel, p.ChannelProblem)
		}
	})

	for _, tc := range []struct{ name, login, want string }{
		{"no mode", `{}`, "channel.login.mode is required"},
		{"unknown mode", `{"mode":"password"}`, `channel.login.mode "password" must be qr or code`},
		{"not an object", `"qr"`, "channel.login must be an object"},
		{"null", `null`, "channel.login must be an object"},
		{"a list", `[{"mode":"qr"}]`, "channel.login must be an object"},
		{"unknown account key", `{"mode":"qr","account_key":"who"}`, "channel.login.account_key \"who\" is not a `string` field"},
		{"account key of another type", `{"mode":"qr","account_key":"retries"}`, "channel.login.account_key \"retries\" is not a `string` field"},
		{"secret account key", `{"mode":"qr","account_key":"bot_token"}`, "channel.login.account_key \"bot_token\" is not a `string` field"},
		{"unknown secret key", `{"mode":"qr","secret_key":"token"}`, "channel.login.secret_key \"token\" is not a `secret` field"},
		{"secret key that is no secret", `{"mode":"qr","secret_key":"account"}`, "channel.login.secret_key \"account\" is not a `secret` field"},
		{"long title", `{"mode":"qr","title":"` + strings.Repeat("t", 81) + `"}`, "channel.login.title is longer than 80 characters"},
		{"long description", `{"mode":"qr","description":"` + strings.Repeat("d", 401) + `"}`, "channel.login.description is longer than 400 characters"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := load(t, `,"login":`+tc.login)
			if p.Channel != nil || !strings.Contains(p.ChannelProblem, tc.want) {
				t.Errorf("channel = %+v, problem = %q, want %q", p.Channel, p.ChannelProblem, tc.want)
			}
		})
	}
}

// The whole sign-in over the Console's routes: started, polled to the code, confirmed with it, the
// secret saved in the keyring and never in an answer, and signed out again.
func TestChannelLoginLifecycle(t *testing.T) {
	h := newLoginHarness(t, loginTestManifest)

	login, _ := h.view()["channel"].(map[string]any)["login"].(map[string]any)
	if login["mode"] != "qr" || login["account_key"] != "account" || login["secret_key"] != "bot_token" ||
		login["title"] != "Sign in to QR Chat" || login["description"] != "Scan the code with the QR Chat app." {
		t.Fatalf("the list's login = %v", login)
	}
	if h.secretConfigured() {
		t.Fatal("signed in before the sign-in")
	}

	code, started := h.call("/settings/plugins/login/start", map[string]any{"name": "qr-chat"})
	if code != http.StatusOK {
		t.Fatalf("start = %d %v", code, started)
	}
	session, _ := started["session_id"].(string)
	if len(session) != 32 || started["mode"] != "qr" || started["qr_text"] != "https://login.example/qr/abc" ||
		started["message"] != "Scan with the app" || started["expires_in_sec"] != float64(120) {
		t.Fatalf("start = %v", started)
	}
	if _, has := started["state"]; has {
		t.Fatalf("start answered with the state: %v", started)
	}

	h.toCode(session)
	if !strings.Contains(h.lastBody, "Type the code from your phone") {
		t.Errorf("need_code came without its message: %s", h.lastBody)
	}
	// A wrong code asks again and saves nothing.
	if code, out := h.call("/settings/plugins/login/poll", map[string]any{"name": "qr-chat", "session_id": session, "verify_code": "111111"}); code != http.StatusOK || out["status"] != LoginStatusNeedCode {
		t.Fatalf("wrong code = %d %v", code, out)
	}
	if h.secretConfigured() || h.changes != 0 {
		t.Fatalf("saved before the confirmation (changes = %d)", h.changes)
	}

	code, done := h.call("/settings/plugins/login/poll", map[string]any{"name": "qr-chat", "session_id": session, "verify_code": " 246810 "})
	if code != http.StatusOK || done["status"] != LoginStatusConfirmed || done["done"] != true || done["connected"] != true || done["account"] != "bot-7" {
		t.Fatalf("confirmed = %d %v", code, done)
	}
	for _, key := range []string{"secrets", "values", "state"} {
		if _, has := done[key]; has {
			t.Errorf("the confirmation answered with %s: %v", key, done)
		}
	}
	if message, _ := done["message"].(string); !strings.HasPrefix(message, "Signed in with ") {
		t.Errorf("message = %q", message)
	}
	if h.changes != 1 {
		t.Errorf("changes after the confirmation = %d, want 1", h.changes)
	}

	// Saved: the values as settings, the secret in the keyring with a reference in the file.
	view := h.view()
	config, _ := view["config"].(map[string]any)
	if config["account"] != "bot-7" || config["server_url"] != "https://chat.example" || config["retries"] != float64(3) {
		t.Errorf("config = %v", config)
	}
	if !h.secretConfigured() {
		t.Fatal("the secret is not configured after the confirmation")
	}
	onDisk, err := os.ReadFile(h.store.ConfigPath("qr-chat"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(onDisk), loginTestSecret) || !strings.Contains(string(onDisk), "${secret:") {
		t.Errorf("the settings file = %s", onDisk)
	}
	if h.keyring.count() != 1 {
		t.Errorf("keyring entries = %d, want 1", h.keyring.count())
	}
	p, err := h.store.loginPlugin("qr-chat")
	if err != nil {
		t.Fatal(err)
	}
	values, _, _, err := h.store.ResolveRuntimeConfig(context.Background(), p)
	if err != nil || values["bot_token"] != loginTestSecret {
		t.Fatalf("the channel would run with bot_token = %v, %v", values["bot_token"], err)
	}

	// The session ended with the sign-in.
	if code, out := h.call("/settings/plugins/login/poll", map[string]any{"name": "qr-chat", "session_id": session}); code != http.StatusGone {
		t.Fatalf("poll after the end = %d %v", code, out)
	}

	// Signed out: loginLogout ran with the token, then the secret and the account were cleared.
	if code, out := h.call("/settings/plugins/login/logout", map[string]any{"name": "qr-chat"}); code != http.StatusOK || out["ok"] != true || len(out) != 1 {
		t.Fatalf("logout = %d %v", code, out)
	}
	if h.changes != 2 {
		t.Errorf("changes after the logout = %d, want 2", h.changes)
	}
	if h.secretConfigured() {
		t.Error("still signed in after the logout")
	}
	config, _ = h.view()["config"].(map[string]any)
	if _, has := config["account"]; has || config["server_url"] != "https://chat.example" {
		t.Errorf("config after the logout = %v", config)
	}
	if h.keyring.count() != 0 {
		t.Errorf("keyring entries after the logout = %d, want 0", h.keyring.count())
	}
	stored, err := os.ReadFile(filepath.Join(p.DataDir, channelLoginStateFile))
	if err != nil || !strings.Contains(string(stored), loginTestSecret) {
		t.Errorf("loginLogout did not run with the token: %s, %v", stored, err)
	}
	if _, err := os.Stat(filepath.Join(p.DataDir, "channel_state.json")); err == nil {
		t.Error("a login function wrote the running channel's storage")
	}
}

func TestChannelLoginRefusals(t *testing.T) {
	for _, tc := range []struct{ kind, want string }{
		{"unknown_value", `the value \"nope\", which is not a field`},
		{"unknown_secret", `the secret \"other_token\", which is not a field`},
		{"secret_as_value", `the secret \"bot_token\" among its values`},
		{"value_as_secret", `\"server_url\" among its secrets`},
		{"secret_ref", `a secret reference for \"bot_token\"`},
		{"no_secret", `confirmed without the secret \"bot_token\"`},
		{"bad_value", `a value for \"retries\" that must be a number`},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			h := newLoginHarness(t, loginTestManifest)
			h.set("confirm_with", tc.kind)
			session := h.start()
			h.toCode(session)
			code, out := h.call("/settings/plugins/login/poll", map[string]any{"name": "qr-chat", "session_id": session, "verify_code": "246810"})
			if code != http.StatusUnprocessableEntity || out["ok"] != false || !strings.Contains(h.lastBody, tc.want) {
				t.Fatalf("poll = %d %s, want 422 with %s", code, h.lastBody, tc.want)
			}
			// Nothing of it was saved, and the sign-in is over.
			config, _ := h.view()["config"].(map[string]any)
			if h.secretConfigured() || h.keyring.count() != 0 || h.changes != 0 || config["server_url"] != nil || config["account"] != nil {
				t.Errorf("saved after a refusal: config = %v, keyring = %d, changes = %d", config, h.keyring.count(), h.changes)
			}
			if code, _ := h.call("/settings/plugins/login/poll", map[string]any{"name": "qr-chat", "session_id": session, "verify_code": "246810"}); code != http.StatusGone {
				t.Errorf("poll after a refusal = %d, want 410", code)
			}
		})
	}

	t.Run("an unknown status ends as an error and saves nothing", func(t *testing.T) {
		h := newLoginHarness(t, loginTestManifest)
		h.set("confirm_with", "odd_status")
		session := h.start()
		h.toCode(session)
		code, out := h.call("/settings/plugins/login/poll", map[string]any{"name": "qr-chat", "session_id": session, "verify_code": "246810"})
		if code != http.StatusOK || out["status"] != LoginStatusError || out["done"] != true || out["connected"] != false {
			t.Fatalf("poll = %d %v", code, out)
		}
		if h.secretConfigured() || h.changes != 0 {
			t.Error("saved after an unknown status")
		}
	})

	t.Run("expired ends the sign-in", func(t *testing.T) {
		h := newLoginHarness(t, loginTestManifest)
		h.set("confirm_with", "expired")
		session := h.start()
		h.toCode(session)
		code, out := h.call("/settings/plugins/login/poll", map[string]any{"name": "qr-chat", "session_id": session, "verify_code": "246810"})
		if code != http.StatusOK || out["status"] != LoginStatusExpired || out["done"] != true || out["connected"] != false || out["message"] != "The code ran out" {
			t.Fatalf("poll = %d %v", code, out)
		}
		if h.handler.logins.count() != 0 {
			t.Error("the session outlived its end")
		}
	})

	t.Run("what loginStart gives is checked", func(t *testing.T) {
		h := newLoginHarness(t, loginTestManifest)
		for kind, want := range map[string]string{
			"start_throws":  "the service is down",
			"start_empty":   "neither qrText nor authUrl",
			"start_bad_url": "not an http(s) address",
		} {
			h.set("confirm_with", kind)
			code, out := h.call("/settings/plugins/login/start", map[string]any{"name": "qr-chat"})
			if code != http.StatusUnprocessableEntity || !strings.Contains(h.lastBody, want) {
				t.Errorf("%s: start = %d %v, want 422 with %q", kind, code, out, want)
			}
		}
		if h.handler.logins.count() != 0 {
			t.Error("a refused start left a session")
		}
		// A link and a code; the time asked for is cut to ten minutes.
		h.set("confirm_with", "start_code")
		code, out := h.call("/settings/plugins/login/start", map[string]any{"name": "qr-chat"})
		if code != http.StatusOK || out["auth_url"] != "https://login.example/device" || out["user_code"] != "AB-12" || out["expires_in_sec"] != float64(600) {
			t.Errorf("start = %d %v", code, out)
		}
	})

	t.Run("sessions", func(t *testing.T) {
		h := newLoginHarness(t, loginTestManifest)
		poll := func(name, session string) int {
			code, _ := h.call("/settings/plugins/login/poll", map[string]any{"name": name, "session_id": session})
			return code
		}
		if code := poll("qr-chat", "0123456789abcdef0123456789abcdef"); code != http.StatusGone {
			t.Errorf("unknown session = %d, want 410", code)
		}
		first := h.start()
		if code := poll("another", first); code != http.StatusGone {
			t.Errorf("a session asked for under another plugin = %d, want 410", code)
		}
		// A second start of the same plugin replaces the first.
		second := h.start()
		if poll("qr-chat", first) != http.StatusGone || poll("qr-chat", second) != http.StatusOK {
			t.Error("the second start did not replace the first")
		}
		// Past its time (120 seconds, as loginStart asked) it is gone.
		now := time.Now()
		h.handler.logins.now = func() time.Time { return now.Add(119 * time.Second) }
		if code := poll("qr-chat", second); code != http.StatusOK {
			t.Errorf("poll before the end of its time = %d", code)
		}
		h.handler.logins.now = func() time.Time { return now.Add(121 * time.Second) }
		if code := poll("qr-chat", second); code != http.StatusGone {
			t.Errorf("poll past its time = %d, want 410", code)
		}
		if h.handler.logins.count() != 0 {
			t.Error("an expired session was kept")
		}
	})

	t.Run("the store of sessions is capped", func(t *testing.T) {
		sessions := newLoginSessions()
		now := time.Now()
		sessions.now = func() time.Time { return now }
		var ids []string
		for i := 0; i < maxLoginSessions+3; i++ {
			now = now.Add(time.Second)
			id, err := sessions.add("plugin-"+strings.Repeat("x", i+1), nil, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, id)
		}
		if sessions.count() != maxLoginSessions {
			t.Errorf("sessions = %d, want %d", sessions.count(), maxLoginSessions)
		}
		if sessions.get(ids[0], "plugin-x") != nil || sessions.get(ids[len(ids)-1], "plugin-"+strings.Repeat("x", len(ids))) == nil {
			t.Error("the oldest session was not the one that made room")
		}
		// An hour was asked for: ten minutes is what a session gets.
		now = now.Add(MaxLoginSessionTTL)
		if sessions.count() != 0 {
			t.Errorf("sessions after ten minutes = %d", sessions.count())
		}
	})

	t.Run("plugins and methods", func(t *testing.T) {
		h := newLoginHarness(t, loginTestManifest)
		plain := `{"name":"plain-chat","channel":{"id":"plain_chat","entry":"channel.js"},"config":[{"key":"bot_token","type":"secret"}]}`
		if _, err := h.store.Install(context.Background(), InstallOptions{Source: writeLoginPlugin(t, plain, loginTestModule), FromPerson: true}); err != nil {
			t.Fatal(err)
		}
		bare := `{"name":"bare-chat","channel":{"id":"bare_chat","entry":"channel.js","login":{"mode":"code"}}}`
		if _, err := h.store.Install(context.Background(), InstallOptions{Source: writeLoginPlugin(t, bare, "export async function run(host) {}\nexport async function sendText(host, req) {}\n"), FromPerson: true}); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"/settings/plugins/login/start", "/settings/plugins/login/poll", "/settings/plugins/login/logout"} {
			rec := httptest.NewRecorder()
			h.handler.Routes()[path](rec, httptest.NewRequest(http.MethodGet, path, nil))
			if rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("GET %s = %d, want 405", path, rec.Code)
			}
		}
		for _, tc := range []struct {
			path, name string
			status     int
			want       string
		}{
			{"/settings/plugins/login/start", "missing", http.StatusNotFound, "is not installed"},
			{"/settings/plugins/login/start", "", http.StatusBadRequest, "plugin name is required"},
			{"/settings/plugins/login/start", "plain-chat", http.StatusUnprocessableEntity, "declares no channel login"},
			{"/settings/plugins/login/start", "bare-chat", http.StatusUnprocessableEntity, "channel.js must export loginStart"},
			{"/settings/plugins/login/logout", "missing", http.StatusNotFound, "is not installed"},
			{"/settings/plugins/login/logout", "plain-chat", http.StatusUnprocessableEntity, "declares no channel login"},
			// No loginLogout and no keys to clear: signed out all the same.
			{"/settings/plugins/login/logout", "bare-chat", http.StatusOK, `"ok":true`},
		} {
			code, _ := h.call(tc.path, map[string]any{"name": tc.name})
			if code != tc.status || !strings.Contains(h.lastBody, tc.want) {
				t.Errorf("%s %q = %d %s, want %d with %q", tc.path, tc.name, code, h.lastBody, tc.status, tc.want)
			}
		}
	})

	t.Run("a loginLogout that fails still signs out", func(t *testing.T) {
		h := newLoginHarness(t, loginTestManifest)
		if err := h.store.SetConfig(context.Background(), "qr-chat", ConfigUpdate{
			Values:  map[string]any{"confirm_with": "logout_throws", "account": "bot-7"},
			Secrets: map[string]string{"bot_token": loginTestSecret},
		}); err != nil {
			t.Fatal(err)
		}
		if code, out := h.call("/settings/plugins/login/logout", map[string]any{"name": "qr-chat"}); code != http.StatusOK {
			t.Fatalf("logout = %d %v", code, out)
		}
		if h.secretConfigured() || h.keyring.count() != 0 {
			t.Error("still signed in")
		}
	})

	t.Run("switched off, nothing of a plugin runs", func(t *testing.T) {
		h := newLoginHarness(t, loginTestManifest)
		h.handler.active = func() bool { return false }
		for _, path := range []string{"/settings/plugins/login/start", "/settings/plugins/login/poll"} {
			if code, _ := h.call(path, map[string]any{"name": "qr-chat", "session_id": "x"}); code != http.StatusNotFound || !strings.Contains(h.lastBody, "switched off") {
				t.Errorf("%s = %d %s", path, code, h.lastBody)
			}
		}
	})
}

// A login function that fails says why in its own words, or in those of the host call that failed
// (a fetch names the address it could not reach). Neither the state the function was given nor a
// secret is among the words that reach the browser or the command.
func TestChannelLoginErrorsHideStateAndSecrets(t *testing.T) {
	// An address nothing listens at.
	closed := httptest.NewServer(http.NotFoundHandler())
	address := closed.URL
	closed.Close()

	signedIn := func(t *testing.T, kind string) *loginHarness {
		h := newLoginHarness(t, loginTestManifest)
		if err := h.store.SetConfig(context.Background(), "qr-chat", ConfigUpdate{
			Values:  map[string]any{"server_url": address},
			Secrets: map[string]string{"bot_token": loginTestSecret},
		}); err != nil {
			t.Fatal(err)
		}
		return h
	}
	clean := func(t *testing.T, what, text string) {
		t.Helper()
		if leak := loginLeak(text); leak != "" {
			t.Errorf("%s says %q of the login's state: %s", what, leak, text)
		}
		if strings.Contains(text, loginTestSecret) {
			t.Errorf("%s says the secret: %s", what, text)
		}
	}

	for _, tc := range []struct {
		kind string
		code string
		// want is what the error still says.
		want   string
		status int
	}{
		{kind: "poll_throws", want: "no answer from " + address + "/poll?ticket=[REDACTED]&key=[REDACTED] for [REDACTED] on [REDACTED] with [REDACTED]", status: http.StatusUnprocessableEntity},
		{kind: "poll_throws_text", want: "no answer for [REDACTED] with [REDACTED]", status: http.StatusUnprocessableEntity},
		{kind: "poll_fetch_fails", want: "[REDACTED]", status: http.StatusUnprocessableEntity},
		{kind: "poll_state_as_key", want: `the value "[REDACTED]", which is not a field`, status: http.StatusUnprocessableEntity},
		{kind: "poll_state_as_secret_key", want: `the secret "[REDACTED]", which is not a field`, status: http.StatusUnprocessableEntity},
		{kind: "poll_code_echo", code: "135790", want: "the code [REDACTED] was refused", status: http.StatusUnprocessableEntity},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			h := signedIn(t, tc.kind)
			session := h.start()
			h.set("confirm_with", tc.kind)
			body := map[string]any{"name": "qr-chat", "session_id": session}
			if tc.code != "" {
				body["verify_code"] = tc.code
			}
			code, out := h.call("/settings/plugins/login/poll", body)
			said, _ := out["error"].(string)
			if code != tc.status || out["ok"] != false || !strings.Contains(said, tc.want) {
				t.Fatalf("poll = %d %s, want %d with %s", code, h.lastBody, tc.status, tc.want)
			}
			clean(t, "the answer", h.lastBody)
			if tc.code != "" && strings.Contains(h.lastBody, tc.code) {
				t.Errorf("the answer says the verification code: %s", h.lastBody)
			}

			// The same step as the command runs it, holding the state itself.
			start, err := h.store.LoginStart(context.Background(), "qr-chat")
			if err != nil {
				t.Fatal(err)
			}
			_, err = h.store.LoginPoll(context.Background(), "qr-chat", start.State, tc.code)
			if err == nil || !strings.Contains(err.Error(), "[REDACTED]") {
				t.Fatalf("LoginPoll = %v, want a refusal with what is hidden taken out", err)
			}
			clean(t, "LoginPoll's error", err.Error())
		})
	}

	t.Run("loginStart", func(t *testing.T) {
		h := signedIn(t, "start_throws_token")
		h.set("confirm_with", "start_throws_token")
		code, _ := h.call("/settings/plugins/login/start", map[string]any{"name": "qr-chat"})
		if code != http.StatusUnprocessableEntity || !strings.Contains(h.lastBody, "the service refused the token [REDACTED]") {
			t.Fatalf("start = %d %s", code, h.lastBody)
		}
		clean(t, "the answer", h.lastBody)
		if _, err := h.store.LoginStart(context.Background(), "qr-chat"); err == nil {
			t.Fatal("LoginStart did not fail")
		} else {
			clean(t, "LoginStart's error", err.Error())
		}
	})

	t.Run("loginLogout", func(t *testing.T) {
		h := signedIn(t, "logout_throws_token")
		h.set("confirm_with", "logout_throws_token")
		p, err := h.store.loginPlugin("qr-chat")
		if err != nil {
			t.Fatal(err)
		}
		// What LoginLogout logs, and would say if it ever passed it on.
		_, _, exported, err := h.store.runLoginHook(context.Background(), p, "loginLogout", nil, false, loginLogoutTimeout, nil)
		if !exported || err == nil || !strings.Contains(err.Error(), "the service refused [REDACTED]") {
			t.Fatalf("loginLogout: exported = %v, err = %v", exported, err)
		}
		clean(t, "loginLogout's error", err.Error())
		// The sign-out itself goes through all the same.
		code, _ := h.call("/settings/plugins/login/logout", map[string]any{"name": "qr-chat"})
		if code != http.StatusOK || h.secretConfigured() {
			t.Fatalf("logout = %d %s", code, h.lastBody)
		}
	})
}

// What a login function returns to be shown is worded by the plugin as its errors are, often out of
// a failed call: the message and the account of a loginPoll, whatever its status, and what a
// loginStart shows, say neither the state the function was given, nor the verification code, nor a
// secret, saved or just handed over.
func TestChannelLoginResultsHideStateAndSecrets(t *testing.T) {
	const address = "https://chat.example"
	const typed = "135790"
	signedIn := func(t *testing.T) *loginHarness {
		h := newLoginHarness(t, loginTestManifest)
		if err := h.store.SetConfig(context.Background(), "qr-chat", ConfigUpdate{
			Values:  map[string]any{"server_url": address},
			Secrets: map[string]string{"bot_token": loginTestSecret},
		}); err != nil {
			t.Fatal(err)
		}
		return h
	}
	clean := func(t *testing.T, what, text string) {
		t.Helper()
		if leak := loginLeak(text); leak != "" {
			t.Errorf("%s says %q of the login's state: %s", what, leak, text)
		}
		for name, part := range map[string]string{"the saved secret": loginTestSecret, "the new secret": "tok_new_2b", "the verification code": typed} {
			if strings.Contains(text, part) {
				t.Errorf("%s says %s: %s", what, name, text)
			}
		}
	}
	const wantMessage = "at " + address + "/poll?ticket=[REDACTED]&key=[REDACTED] for [REDACTED] on [REDACTED] with [REDACTED] and \"[REDACTED]\" code [REDACTED]"

	for _, status := range []string{LoginStatusWait, LoginStatusScanned, LoginStatusNeedCode, LoginStatusError, LoginStatusExpired, LoginStatusConfirmed} {
		t.Run("loginPoll "+status, func(t *testing.T) {
			h := signedIn(t)
			session := h.start()
			h.set("confirm_with", "poll_says_"+status)
			code, out := h.call("/settings/plugins/login/poll", map[string]any{"name": "qr-chat", "session_id": session, "verify_code": typed})
			said, _ := out["message"].(string)
			if code != http.StatusOK || out["status"] != status || !strings.HasPrefix(said, wantMessage) {
				t.Fatalf("poll = %d %s, want status %s with the message %s", code, h.lastBody, status, wantMessage)
			}
			clean(t, "the answer", h.lastBody)
			if status == LoginStatusConfirmed {
				if out["account"] != "bot [REDACTED] [REDACTED] [REDACTED]" || !strings.HasSuffix(said, " new [REDACTED]") {
					t.Errorf("the answer = %s", h.lastBody)
				}
				// The account is saved as it is shown.
				clean(t, "the saved settings", mustJSON(h.view()))
			} else if _, has := out["account"]; has {
				t.Errorf("an account before the sign-in was confirmed: %s", h.lastBody)
			}

			// The same step as the command runs it, holding the state itself.
			h.set("confirm_with", "")
			start, err := h.store.LoginStart(context.Background(), "qr-chat")
			if err != nil {
				t.Fatal(err)
			}
			h.set("confirm_with", "poll_says_"+status)
			result, err := h.store.LoginPoll(context.Background(), "qr-chat", start.State, typed)
			if err != nil {
				t.Fatal(err)
			}
			if result.Status != status || !strings.HasPrefix(result.Message, wantMessage) {
				t.Errorf("LoginPoll = %+v", result)
			}
			clean(t, "LoginPoll's message", result.Message)
			clean(t, "LoginPoll's account", result.Account)
		})
	}

	// loginStart is given no state. What it shows is the text of the code, the link and the code,
	// passed on as they are; a saved secret is taken out of them all the same.
	t.Run("loginStart", func(t *testing.T) {
		h := signedIn(t)
		h.set("confirm_with", "start_says_secret")
		code, out := h.call("/settings/plugins/login/start", map[string]any{"name": "qr-chat"})
		if code != http.StatusOK || out["qr_text"] != "https://login.example/qr?t=[REDACTED]" || out["auth_url"] != "https://login.example/device?t=[REDACTED]" ||
			out["user_code"] != "[REDACTED]" || out["message"] != "Scan to renew [REDACTED]" {
			t.Fatalf("start = %d %s", code, h.lastBody)
		}
		clean(t, "the answer", h.lastBody)
		start, err := h.store.LoginStart(context.Background(), "qr-chat")
		if err != nil {
			t.Fatal(err)
		}
		clean(t, "LoginStart", start.QRText+" "+start.AuthURL+" "+start.UserCode+" "+start.Message)

		// What a sign-in shows of its own is not touched.
		h.set("confirm_with", "")
		if _, out = h.call("/settings/plugins/login/start", map[string]any{"name": "qr-chat"}); out["qr_text"] != "https://login.example/qr/abc" || out["message"] != "Scan with the app" {
			t.Fatalf("start = %s", h.lastBody)
		}
	})
}

// loginPassLeak is what text still holds of loginTestStatePass, however it was encoded; "" when it
// holds none. No other word of these tests has "zq" or "vx" in it.
func loginPassLeak(text string) string {
	lower := strings.ToLower(text)
	for _, part := range []string{"zq", "vx", "%2f7", "/7", "it's", "it%27s", "(it", "%28it"} {
		if strings.Contains(lower, part) {
			return part
		}
	}
	return ""
}

// A module builds its addresses with encodeURIComponent, which does not write a value as Go's
// url.QueryEscape or url.PathEscape does (it leaves ! ' ( ) * as they are). A state string is taken
// out of what a login function fails with or returns in every form an address can hold it in.
func TestChannelLoginHidesJSEncodedState(t *testing.T) {
	// An address nothing listens at.
	closed := httptest.NewServer(http.NotFoundHandler())
	address := closed.URL
	closed.Close()

	for _, tc := range []struct {
		kind   string
		status int
		field  string
	}{
		{kind: "poll_encoded_throws", status: http.StatusUnprocessableEntity, field: "error"},
		{kind: "poll_encoded_fetch_fails", status: http.StatusUnprocessableEntity, field: "error"},
		{kind: "poll_encoded_says", status: http.StatusOK, field: "message"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			h := newLoginHarness(t, loginTestManifest)
			if err := h.store.SetConfig(context.Background(), "qr-chat", ConfigUpdate{
				Values:  map[string]any{"server_url": address},
				Secrets: map[string]string{"bot_token": loginTestSecret},
			}); err != nil {
				t.Fatal(err)
			}
			session := h.start()
			h.set("confirm_with", tc.kind)
			code, out := h.call("/settings/plugins/login/poll", map[string]any{"name": "qr-chat", "session_id": session})
			said, _ := out[tc.field].(string)
			if code != tc.status || !strings.Contains(said, "[REDACTED]") {
				t.Fatalf("poll = %d %s, want %d with what is hidden taken out", code, h.lastBody, tc.status)
			}
			if leak := loginPassLeak(h.lastBody); leak != "" {
				t.Errorf("the answer says %q of the login's state: %s", leak, h.lastBody)
			}

			// The same step as the command runs it, holding the state itself.
			h.set("confirm_with", "")
			start, err := h.store.LoginStart(context.Background(), "qr-chat")
			if err != nil {
				t.Fatal(err)
			}
			h.set("confirm_with", tc.kind)
			result, err := h.store.LoginPoll(context.Background(), "qr-chat", start.State, "")
			text := result.Message
			if err != nil {
				text = err.Error()
			}
			if !strings.Contains(text, "[REDACTED]") {
				t.Fatalf("LoginPoll = %+v, %v", result, err)
			}
			if leak := loginPassLeak(text); leak != "" {
				t.Errorf("LoginPoll says %q of the login's state: %s", leak, text)
			}
		})
	}
}

// loginPlusLeak is what text still holds of loginTestStatePlus or loginTestPlusSecret, however many
// times over it was written for an address; "" when it holds none. The text is read as an address
// again and again, and looked at each time as it is and with its + read as spaces.
func loginPlusLeak(text string) string {
	for round := 0; round <= 12; round++ {
		for _, read := range []string{text, strings.ReplaceAll(text, "+", " ")} {
			lower := strings.ToLower(read)
			for _, part := range []string{loginTestStatePlus, loginTestPlusSecret, "sk live", "live/2", "demo secret", "secret/42"} {
				if strings.Contains(lower, part) {
					return fmt.Sprintf("%s (read %d times over)", part, round)
				}
			}
		}
		// Every %XX that reads is read; what does not read stays.
		var b strings.Builder
		for i := 0; i < len(text); i++ {
			if text[i] == '%' && i+2 < len(text) && unhexDigit(text[i+1]) >= 0 && unhexDigit(text[i+2]) >= 0 {
				b.WriteByte(byte(unhexDigit(text[i+1])<<4 | unhexDigit(text[i+2])))
				i += 2
				continue
			}
			b.WriteByte(text[i])
		}
		if b.String() == text {
			break
		}
		text = b.String()
	}
	return ""
}

// A space that url.QueryEscape or a form wrote as + is %2B once the address is encoded again, and
// %252B after that: reading such a text twice gives the value back. A state string and a secret are
// taken out of it in what a login function throws, in what a failed fetch says and in what the
// function returns, on the routes and for the command.
func TestChannelLoginHidesPlusEncodedAgain(t *testing.T) {
	// An address nothing listens at.
	closed := httptest.NewServer(http.NotFoundHandler())
	address := closed.URL
	closed.Close()

	// The test's own check reads what it is given: it finds both values in the text as it was.
	for _, text := range []string{"?next=" + loginTestPlusRepro, "sk%25252Blive", "demo%2bsecret", "secret%25252f42"} {
		if loginPlusLeak(text) == "" {
			t.Fatalf("loginPlusLeak finds nothing in %s", text)
		}
	}

	for _, tc := range []struct {
		kind   string
		status int
		field  string
	}{
		{kind: "poll_plus_throws", status: http.StatusUnprocessableEntity, field: "error"},
		{kind: "poll_plus_fetch_fails", status: http.StatusUnprocessableEntity, field: "error"},
		{kind: "poll_plus_says", status: http.StatusOK, field: "message"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			h := newLoginHarness(t, loginTestManifest)
			if err := h.store.SetConfig(context.Background(), "qr-chat", ConfigUpdate{
				Values:  map[string]any{"server_url": address},
				Secrets: map[string]string{"bot_token": loginTestPlusSecret},
			}); err != nil {
				t.Fatal(err)
			}
			const first = "/cb?next=k%3D[REDACTED]%26s%3D[REDACTED]&next=k%3D[REDACTED]%26s%3D[REDACTED]&next="
			session := h.start()
			h.set("confirm_with", tc.kind)
			code, out := h.call("/settings/plugins/login/poll", map[string]any{"name": "qr-chat", "session_id": session})
			said, _ := out[tc.field].(string)
			if code != tc.status || !strings.Contains(said, address+first) {
				t.Errorf("poll = %d %s, want %d with %s", code, h.lastBody, tc.status, first)
			}
			if tc.field == "message" && out["status"] != LoginStatusError {
				t.Errorf("poll = %s, want the status error", h.lastBody)
			}
			for what, text := range map[string]string{"the answer": h.lastBody, "the answer's " + tc.field: said} {
				if leak := loginPlusLeak(text); leak != "" {
					t.Errorf("%s says %q: %s", what, leak, text)
				}
			}

			// The same step as the command runs it, holding the state itself.
			h.set("confirm_with", "")
			start, err := h.store.LoginStart(context.Background(), "qr-chat")
			if err != nil {
				t.Fatal(err)
			}
			h.set("confirm_with", tc.kind)
			result, err := h.store.LoginPoll(context.Background(), "qr-chat", start.State, "")
			text := result.Message
			if tc.field == "error" {
				if err == nil {
					t.Fatalf("LoginPoll = %+v, want a refusal", result)
				}
				text = err.Error()
			} else if err != nil || result.Status != LoginStatusError {
				t.Fatalf("LoginPoll = %+v, %v", result, err)
			}
			if !strings.Contains(text, address+first) {
				t.Errorf("LoginPoll says %s, want %s in it", text, first)
			}
			if leak := loginPlusLeak(text + " " + result.Account); leak != "" {
				t.Errorf("LoginPoll says %q: %s", leak, text)
			}
		})
	}
}

// The + that stands for a space is taken out however the address it is in was encoded again, and
// values that overlap are taken out together.
func TestLoginHiddenPlusAndOverlaps(t *testing.T) {
	hidden := &loginHidden{}
	hidden.hide(loginTestStatePlus, loginTestPlusSecret)
	for in, want := range map[string]string{
		"?next=" + loginTestPlusRepro: "?next=k%3D[REDACTED]%26s%3D[REDACTED]",
		// The + written once, in either case of the digits.
		`sk%2Blive/2%2bx and sk%2blive%2f2%2Bx`: `[REDACTED] and [REDACTED]`,
		// Twice, three times and more, and each space its own way.
		`sk%252Blive%252F2%252Bx`:                                        `[REDACTED]`,
		`sk%25252Blive/2%2525252bx`:                                      `[REDACTED]`,
		`sk+live/2%20x sk%2520live/2%252bx`:                              `[REDACTED] [REDACTED]`,
		`demo%2Bsecret/42 demo%2520secret%2F42`:                          `[REDACTED] [REDACTED]`,
		`s=demo%25252bsecret%2F42&n=1`:                                   `s=[REDACTED]&n=1`,
		`sk%` + strings.Repeat("25", maxLoginEncodings-1) + `2Blive/2 x`: `[REDACTED]`,
		// What only looks alike stays.
		`sk%2Clive/2 x sk%2Glive/2 x sk%2`: `sk%2Clive/2 x sk%2Glive/2 x sk%2`,
		`demo-secret/42 demo%2B%2Bsecret`:  `demo-secret/42 demo%2B%2Bsecret`,
	} {
		if got := hidden.text(in); got != want {
			t.Errorf("text(%q) = %q, want %q", in, got, want)
		}
		if leak := loginPlusLeak(hidden.text(in)); leak != "" && want != in {
			t.Errorf("text(%q) still says %q", in, leak)
		}
	}

	// A hidden + is not a space: a value with a + in it is found by its +, written either way.
	hidden = &loginHidden{}
	hidden.hide("a+b")
	for in, want := range map[string]string{
		`a+b a%2Bb a%252bb`: `[REDACTED] [REDACTED] [REDACTED]`,
		`a b a%20b`:         `a b a%20b`,
	} {
		if got := hidden.text(in); got != want {
			t.Errorf("text(%q) = %q, want %q", in, got, want)
		}
	}

	hidden = &loginHidden{}
	hidden.hide("abc", "bcdef", "fgh", "x y", "y z")
	for in, want := range map[string]string{
		`abcdef`:              `[REDACTED]`,
		`<abcdef>`:            `<[REDACTED]>`,
		`<abcdefgh>`:          `<[REDACTED]>`,
		`<ab%63d%2565fgh>`:    `<[REDACTED]>`,
		`<x%2By+z>`:           `<[REDACTED]>`,
		`<abc bcdef>`:         `<[REDACTED] [REDACTED]>`,
		`<abcabc> <abcfgh>`:   `<[REDACTED][REDACTED]> <[REDACTED][REDACTED]>`,
		`<abcde> <bcde> <fg>`: `<[REDACTED]de> <bcde> <fg>`,
	} {
		if got := hidden.text(in); got != want {
			t.Errorf("text(%q) = %q, want %q", in, got, want)
		}
	}
}

// A hidden value is taken out in every form an address can hold it in: any of its bytes may be
// written %XX, in either case of the digits, a space may be a +, and the whole may be encoded again.
func TestLoginHiddenURLEncodings(t *testing.T) {
	hidden := &loginHidden{}
	hidden.hide("abc!def/123", "it's (a) *star* ~ 100%", "naïve/雪")
	for in, want := range map[string]string{
		// encodeURIComponent, encodeURI, escape: ! ' ( ) * are left as they are.
		`Get "https://x.example/poll?ticket=abc!def%2F123": refused`: `Get "https://x.example/poll?ticket=[REDACTED]": refused`,
		`t=it's%20(a)%20*star*%20~%20100%25&n=1`:                     `t=[REDACTED]&n=1`,
		`t=it's%20(a)%20*star*%20~%20100%25 end`:                     `t=[REDACTED] end`,
		`t=it%27s%20%28a%29%20*star*%20%7E%20100%25 end`:             `t=[REDACTED] end`,
		// url.QueryEscape and url.PathEscape.
		`t=abc%21def%2F123&u=it%27s+%28a%29+%2Astar%2A+~+100%25 end`: `t=[REDACTED]&u=[REDACTED] end`,
		`/p/abc%21def%2F123/q`: `/p/[REDACTED]/q`,
		// Lower-case digits, a mix of written and plain bytes, and every byte written.
		`abc%21def%2f123 abc!def/123 %61%62%63%21%64%65%66%2F%31%32%33`: `[REDACTED] [REDACTED] [REDACTED]`,
		// Encoded twice, and three times.
		`abc!def%252F123 abc%2521def%25252f123`:          `[REDACTED] [REDACTED]`,
		`it's%2520(a)%2520*star*%2520~%2520100%2525 end`: `[REDACTED] end`,
		// Not ASCII.
		`na%C3%AFve%2F%E9%9B%AA and naïve/%e9%9b%aa`: `[REDACTED] and [REDACTED]`,
		// What only looks alike stays.
		`abc!def%2G123 abc!def%2`: `abc!def%2G123 abc!def%2`,
		`100%25 of abc def 123`:   `100%25 of abc def 123`,
	} {
		if got := hidden.text(in); got != want {
			t.Errorf("text(%q) = %q, want %q", in, got, want)
		}
	}

	// A long run of %25 is read in no more time than any other text.
	long := strings.Repeat("%25", 200_000) + "2F"
	began := time.Now()
	if got := hidden.text(long); got != long {
		t.Errorf("a run of %%25 was changed (%d bytes left)", len(got))
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("a run of %%25 took %s", took)
	}

	// A value that is itself written for an address is found as it is and encoded again.
	hidden = &loginHidden{}
	hidden.hide("a%2Fb%zz", "%")
	for in, want := range map[string]string{
		`x a%2Fb%zz y a%252Fb%25zz y a%25252Fb%2525zz`: `x [REDACTED] y [REDACTED] y [REDACTED]`,
		`50%25`: `50[REDACTED]`,
	} {
		if got := hidden.text(in); got != want {
			t.Errorf("text(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLoginHidden(t *testing.T) {
	hidden := &loginHidden{}
	if got := hidden.text("nothing is hidden yet"); got != "nothing is hidden yet" {
		t.Fatalf("text = %q", got)
	}
	given, err := loginArgStrings(map[string]any{
		"state":      json.RawMessage(`{"ticket":"abc def","n":12,"deep":[{"id":"x\"y"},"abc"],"blank":" ","none":null}`),
		"verifyCode": "4321",
	})
	if err != nil {
		t.Fatal(err)
	}
	hidden.hide(given...)
	hidden.hide("tok-1")
	for in, want := range map[string]string{
		`Get "https://x.example/p?t=abc+def": refused`:  `Get "https://x.example/p?t=[REDACTED]": refused`,
		`https://x.example/p/abc%20def`:                 `https://x.example/p/[REDACTED]`,
		`ticket abc def, then abc, then 4321 and tok-1`: `ticket [REDACTED], then [REDACTED], then [REDACTED] and [REDACTED]`,
		`quoted "x\"y" and plain x"y`:                   `quoted "[REDACTED]" and plain [REDACTED]`,
		`a b c 12`:                                      `a b c 12`,
	} {
		if got := hidden.text(in); got != want {
			t.Errorf("text(%q) = %q, want %q", in, got, want)
		}
	}
	if got := hidden.shown("  kept abc def\n", 0); got != "kept [REDACTED]" {
		t.Errorf("shown = %q", got)
	}
	if got := hidden.shown("ab tok-1 cd", 6); got != "ab [RE" {
		t.Errorf("shown, cut = %q", got)
	}
	if got := (*loginHidden)(nil).shown(" as it is ", 0); got != "as it is" {
		t.Errorf("shown with nothing hidden = %q", got)
	}
	refusal := &loginError{status: http.StatusTeapot, message: "lost abc def", final: true}
	var cleaned *loginError
	if err := hidden.err(refusal); !errors.As(err, &cleaned) || cleaned.message != "lost [REDACTED]" || cleaned.status != http.StatusTeapot || !cleaned.final {
		t.Errorf("err = %#v", err)
	}
	if refusal.message != "lost abc def" {
		t.Error("the error given was changed")
	}
	if err := hidden.err(context.Canceled); err != context.Canceled {
		t.Errorf("err = %v", err)
	}
	if _, err := loginArgStrings(map[string]any{"state": json.RawMessage(`{"a":`)}); err == nil {
		t.Error("a state that does not read was taken")
	}
}

// The same sign-in without the routes, as `morph plugins login` runs it: the caller holds the state.
func TestChannelLoginDirect(t *testing.T) {
	h := newLoginHarness(t, loginTestManifest)
	ctx := context.Background()
	start, err := h.store.LoginStart(ctx, "qr-chat")
	if err != nil {
		t.Fatal(err)
	}
	if start.Mode != "qr" || start.QRText == "" || start.ExpiresInSec != 120 || !strings.Contains(string(start.State), "ticket-internal-1") {
		t.Fatalf("start = %+v", start)
	}
	state := start.State
	var last LoginPoll
	for _, code := range []string{"", "", "", "246810"} {
		if last, err = h.store.LoginPoll(ctx, "qr-chat", state, code); err != nil {
			t.Fatal(err)
		}
		if last.State != nil {
			state = last.State
		}
	}
	if !last.Done || !last.Connected || last.Account != "bot-7" || strings.Contains(last.Message, loginTestSecret) {
		t.Fatalf("last poll = %+v", last)
	}
	if !h.secretConfigured() {
		t.Fatal("not signed in")
	}
	if err := h.store.LoginLogout(ctx, "qr-chat"); err != nil {
		t.Fatal(err)
	}
	if h.secretConfigured() {
		t.Fatal("still signed in")
	}
}

// AfterLogout runs once the sign-out has cleared the plugin's settings, with the plugin, before
// OnChange. Its error fails the request, but the change is still announced: the settings are gone.
func TestLoginLogoutRunsAfterLogout(t *testing.T) {
	h := newLoginHarness(t, loginTestManifest)
	var calls []string
	var fail error
	h.handler.afterLogout = func(_ context.Context, p *Plugin) error {
		calls = append(calls, fmt.Sprintf("%s changes=%d", p.Name, h.changes))
		return fail
	}
	if code, out := h.call("/settings/plugins/login/logout", map[string]any{"name": "qr-chat"}); code != http.StatusOK || out["ok"] != true {
		t.Fatalf("logout = %d %v", code, out)
	}
	if len(calls) != 1 || calls[0] != "qr-chat changes=0" || h.changes != 1 {
		t.Fatalf("AfterLogout calls = %v, changes = %d", calls, h.changes)
	}
	fail = errors.New("the config file could not be written")
	code, _ := h.call("/settings/plugins/login/logout", map[string]any{"name": "qr-chat"})
	if code != http.StatusInternalServerError || !strings.Contains(h.lastBody, "could not be written") || h.changes != 2 {
		t.Fatalf("logout with a failing AfterLogout = %d %s (changes = %d)", code, h.lastBody, h.changes)
	}
	// A plugin that is not installed never reaches it.
	if code, _ := h.call("/settings/plugins/login/logout", map[string]any{"name": "missing"}); code != http.StatusNotFound || len(calls) != 2 {
		t.Fatalf("logout of a missing plugin = %d, calls = %v", code, calls)
	}
}
