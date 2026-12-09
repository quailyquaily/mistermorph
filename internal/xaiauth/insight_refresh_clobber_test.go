package xaiauth

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"
)

// A refresh the issuer rejects deletes the stored token only while it is still the one whose
// refresh token was sent. A sign-in stored while the refresh was on its way (here, or by another
// process on the same state folder) stays, and is what the caller gets.
func TestInsight_RefreshRejectionDeletesNewerLogin(t *testing.T) {
	now := time.Date(2026, 7, 29, 2, 45, 0, 0, time.UTC)
	stateDir := t.TempDir()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			writeTestJSON(w, validDiscovery())
		case "/oauth2/token":
			// While the refresh of refresh-old is in flight, a new sign-in is stored.
			if err := Login(stateDir, Token{AccessToken: "access-new", RefreshToken: "refresh-new", TokenType: "Bearer", ExpiresAt: now.Add(time.Hour)}); err != nil {
				t.Errorf("WriteToken(new login) error = %v", err)
			}
			w.WriteHeader(http.StatusBadRequest)
			writeTestJSON(w, map[string]any{"error": "invalid_grant"})
		default:
			http.NotFound(w, r)
		}
	})
	if err := WriteToken(stateDir, Token{AccessToken: "access-old", RefreshToken: "refresh-old", TokenType: "Bearer", ExpiresAt: now.Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}

	got, err := ResolveToken(context.Background(), stateDir, testOAuthConfig(handler, now))
	if err != nil || got.RefreshToken != "refresh-new" {
		t.Fatalf("ResolveToken() = refresh_token %q, %v; want the token stored meanwhile", got.RefreshToken, err)
	}

	token, ok, err := ReadToken(stateDir)
	if err != nil {
		t.Fatalf("ReadToken() error = %v", err)
	}
	if !ok || token.RefreshToken != "refresh-new" {
		t.Fatalf("the token stored during the refresh is gone: ok=%t refresh_token=%q, want refresh-new kept (only the rejected refresh-old may be deleted)", ok, token.RefreshToken)
	}
}

// A sign-out that lands while a refresh is on its way stands: the refreshed token is not stored.
func TestInsight_RefreshUndoesLogout(t *testing.T) {
	now := time.Date(2026, 7, 29, 2, 45, 0, 0, time.UTC)
	stateDir := t.TempDir()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			writeTestJSON(w, validDiscovery())
		case "/oauth2/token":
			// The person signs out while the refresh is in flight.
			if _, err := Logout(stateDir); err != nil {
				t.Errorf("Logout() error = %v", err)
			}
			writeTestJSON(w, map[string]any{"access_token": "access-rotated", "refresh_token": "refresh-rotated", "token_type": "Bearer", "expires_in": 3600})
		default:
			http.NotFound(w, r)
		}
	})
	if err := WriteToken(stateDir, Token{AccessToken: "access-old", RefreshToken: "refresh-old", TokenType: "Bearer", ExpiresAt: now.Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}

	if _, err := ResolveToken(context.Background(), stateDir, testOAuthConfig(handler, now)); !errors.Is(err, ErrNotLoggedIn) {
		t.Fatalf("ResolveToken() error = %v, want ErrNotLoggedIn", err)
	}
	if token, ok, err := ReadToken(stateDir); err != nil || ok {
		t.Fatalf("signed out during the refresh, but a token is stored again: ok=%t refresh_token=%q err=%v", ok, token.RefreshToken, err)
	}
}
