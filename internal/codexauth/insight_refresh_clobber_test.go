package codexauth

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/testhttp"
)

// A refresh the issuer rejects deletes the stored token only while it is still the one whose
// refresh token was sent. A sign-in stored while the refresh was on its way (here, or by another
// process on the same state folder) stays, and is what the caller gets.
func TestInsight_RefreshRejectionDeletesNewerLogin(t *testing.T) {
	now := time.Date(2026, 8, 5, 2, 0, 0, 0, time.UTC)
	stateDir := t.TempDir()
	newAccess := testJWT(t, map[string]any{"exp": now.Add(time.Hour).Unix()})

	mux := http.NewServeMux()
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, _ *http.Request) {
		// While the refresh of refresh_old is in flight, a new sign-in is stored.
		if err := Login(stateDir, Token{AccessToken: newAccess, RefreshToken: "refresh_new"}); err != nil {
			t.Errorf("WriteToken(new login) error = %v", err)
		}
		w.WriteHeader(http.StatusBadRequest)
		writeTestJSON(w, map[string]any{
			"message": "Your refresh token has already been used to generate a new access token. Please try signing in again.",
		})
	})
	server := testhttp.NewServer(mux)

	if err := WriteToken(stateDir, Token{
		AccessToken:  testJWT(t, map[string]any{"exp": now.Add(-time.Hour).Unix()}),
		RefreshToken: "refresh_old",
	}); err != nil {
		t.Fatalf("WriteToken() error = %v", err)
	}

	cfg := OAuthConfig{Issuer: server.URL, HTTPClient: server.Client, Now: func() time.Time { return now }}
	got, err := ResolveToken(context.Background(), stateDir, cfg)
	if err != nil || got.RefreshToken != "refresh_new" {
		t.Fatalf("ResolveToken() = refresh_token %q, %v; want the token stored meanwhile", got.RefreshToken, err)
	}

	token, ok, err := ReadToken(stateDir)
	if err != nil {
		t.Fatalf("ReadToken() error = %v", err)
	}
	if !ok || token.RefreshToken != "refresh_new" {
		t.Fatalf("the token stored during the refresh is gone: ok=%t refresh_token=%q, want refresh_new kept (only the rejected refresh_old may be deleted)", ok, token.RefreshToken)
	}
}

// A sign-out that lands while a refresh is on its way stands: the refreshed token is not stored.
func TestInsight_RefreshUndoesLogout(t *testing.T) {
	now := time.Date(2026, 8, 5, 2, 0, 0, 0, time.UTC)
	stateDir := t.TempDir()

	mux := http.NewServeMux()
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, _ *http.Request) {
		// The person signs out while the refresh is in flight.
		if _, err := Logout(stateDir); err != nil {
			t.Errorf("Logout() error = %v", err)
		}
		writeTestJSON(w, map[string]any{
			"access_token":  testJWT(t, map[string]any{"exp": now.Add(time.Hour).Unix()}),
			"refresh_token": "refresh_rotated",
		})
	})
	server := testhttp.NewServer(mux)

	if err := WriteToken(stateDir, Token{
		AccessToken:  testJWT(t, map[string]any{"exp": now.Add(-time.Hour).Unix()}),
		RefreshToken: "refresh_old",
	}); err != nil {
		t.Fatalf("WriteToken() error = %v", err)
	}

	cfg := OAuthConfig{Issuer: server.URL, HTTPClient: server.Client, Now: func() time.Time { return now }}
	if _, err := ResolveToken(context.Background(), stateDir, cfg); !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("ResolveToken() error = %v, want ErrNotLoggedIn", err)
	}
	if token, ok, err := ReadToken(stateDir); err != nil || ok {
		t.Fatalf("signed out during the refresh, but a token is stored again: ok=%t refresh_token=%q err=%v", ok, token.RefreshToken, err)
	}
	if status := ReadStatus(stateDir, now); status.LoggedIn {
		t.Fatalf("status.LoggedIn = true after sign-out")
	}
}
