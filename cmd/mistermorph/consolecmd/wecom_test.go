package consolecmd

import (
	"encoding/json"

	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/configsettings"
)

func TestWeComConsoleRegistrationAndWriteOnlySecret(t *testing.T) {
	got, err := normalizeManagedRuntimeKinds([]string{"wecom", "wechat", "WECOM"})
	if err != nil || !slices.Equal(got, []string{"wecom", "wechat"}) {
		t.Fatalf("managed channels = %v, %v", got, err)
	}
	view, err := configsettings.View([]byte("wecom:\n  bot_id: fixture\n  bot_secret: placeholder-sensitive-value\n"), configsettings.ConsoleFields())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(view)
	if err != nil || strings.Contains(string(raw), "placeholder-sensitive-value") {
		t.Fatal("Console config view disclosed the Bot Secret")
	}
	if revealableSecretPath("wecom.bot_secret") {
		t.Fatal("Bot Secret can be revealed")
	}
}

func TestWeComConsoleRequiresOwnerAuthentication(t *testing.T) {
	s := &server{}
	w := httptest.NewRecorder()
	s.handleWeCom(w, httptest.NewRequest(http.MethodGet, "/settings/wecom", nil))
	if w.Code != http.StatusForbidden {
		t.Fatalf("unauthenticated owner status code = %d", w.Code)
	}
}
