package relaycmd

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestServeRequiresTokenAndServesHealth(t *testing.T) {
	if err := Serve(context.Background(), ServeOptions{Listen: "127.0.0.1:0", Token: ""}); err == nil {
		t.Fatal("expected Serve with empty token to fail")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	readyCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		errCh <- Serve(ctx, ServeOptions{
			Listen: "127.0.0.1:0",
			Token:  "test-relay-token",
			OnReady: func(addr string) {
				readyCh <- addr
			},
		})
	}()

	var addr string
	select {
	case addr = <-readyCh:
	case err := <-errCh:
		t.Fatalf("Serve exited early: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for relay server to listen")
	}

	resp, err := http.Get("http://" + addr + "/health")
	if err != nil {
		t.Fatalf("GET /health: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"mode":"relay"`) {
		t.Fatalf("/health = %d %s", resp.StatusCode, string(body))
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Serve shutdown error = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for Serve shutdown")
	}
}
