package wechatcmd

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/wechatlogin"
)

// The login loop is: poll -> (need_verifycode: read a line, poll with it) -> ... -> done. When
// the login needs a verification code and standard input has ended (morph wechat login </dev/null,
// a service, a pipe that closed), no code will come: the login stops with an error at the first
// code it cannot read, and does not ask again.
func TestInsight_WeChatLoginStopsWhenTheCodeCannotBeRead(t *testing.T) {
	var polls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "get_bot_qrcode") {
			_, _ = io.WriteString(w, `{"qrcode":"Q","qrcode_img_content":"https://qr.example.test/Q"}`)
			return
		}
		polls.Add(1)
		_, _ = io.WriteString(w, `{"status":"need_verifycode"}`)
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var out bytes.Buffer
	store := &memoryStore{secrets: map[string][]byte{}}
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	// Standard input at EOF: no code will ever come.
	err := login(ctx, &out, bufio.NewReader(strings.NewReader("")), configPath, store,
		wechatlogin.Options{BaseURL: server.URL, HTTPClient: server.Client()})

	if err == nil {
		t.Fatalf("login() = nil with no verification code to read; output: %s", out.String())
	}
	if errors.Is(err, context.DeadlineExceeded) || polls.Load() > 3 {
		t.Fatalf("login() with standard input at EOF kept polling until the test's deadline: %d status polls, %d prompts, err = %v; want it to stop at the first unreadable code",
			polls.Load(), strings.Count(out.String(), "Verification code:"), err)
	}
}

// A code that ends the input without a newline (printf 246810 | morph wechat login) is still the
// code.
func TestLoginTakesACodeThatEndsTheInput(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "get_bot_qrcode"):
			_, _ = io.WriteString(w, `{"qrcode":"Q","qrcode_img_content":"https://qr.example.test/Q"}`)
		case r.URL.Query().Get("verify_code") == "246810":
			_, _ = io.WriteString(w, `{"status":"confirmed","bot_token":"T","ilink_bot_id":"bot@im.bot","baseurl":"https://api.example.test"}`)
		default:
			_, _ = io.WriteString(w, `{"status":"need_verifycode"}`)
		}
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var out bytes.Buffer
	store := &memoryStore{secrets: map[string][]byte{}}
	err := login(ctx, &out, bufio.NewReader(strings.NewReader("246810")), filepath.Join(t.TempDir(), "config.yaml"), store,
		wechatlogin.Options{BaseURL: server.URL, HTTPClient: server.Client()})
	if err != nil || !strings.Contains(out.String(), "Connected bot bot@im.bot") {
		t.Fatalf("login() = %v; output: %s", err, out.String())
	}
}
