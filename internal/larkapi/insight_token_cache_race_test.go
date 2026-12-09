package larkapi

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/quailyquaily/mistermorph/internal/testhttp"
)

// TestInsight_TenantTokenCacheRace guards the rule that the cached token and its expiry are read
// and written only under the client's mutex. Several goroutines (the runtime's sends, the image
// downloads, the profile refresher, chatinfo) ask for a token while one of them refreshes it; run
// with -race, the detector must stay quiet.
func TestInsight_TenantTokenCacheRace(t *testing.T) {
	server := testhttp.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(tenantAccessTokenResponse{
			Code: 0, Msg: "ok", TenantAccessToken: "t-one",
			// Inside the 30 minute refresh window, so every Token() call refreshes and writes
			// the cache while the others read it.
			Expire: 60,
		})
	}))
	client := NewTenantTokenClient(server.Client, server.URL, "cli_test", "secret_test")
	now := time.Date(2026, 3, 6, 10, 0, 0, 0, time.UTC)
	client.now = func() time.Time { return now }

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				if _, err := client.Token(context.Background()); err != nil {
					t.Errorf("Token() error = %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()
}
