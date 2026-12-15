package memories

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"net/url"
	"path/filepath"
	"time"

	"github.com/quailyquaily/mistermorph/internal/audience"
)

// ReadOwnerContext returns only ranked matches, not the Console's additional
// feedback and recency picks. It cannot create, migrate or edit the database.
func ReadOwnerContext(ctx context.Context, path, query string) ([]Ranked, string, error) {
	name, err := filepath.Abs(path)
	if err != nil {
		return nil, "", err
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(name), RawQuery: "mode=ro&_pragma=query_only(1)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, "", err
	}
	defer db.Close()
	s := Store{db: db, now: time.Now}
	// Derive the revision and the selection from the very same SQL snapshot.
	// Hash all candidate identities and update times, not just the selected
	// results: changing the question must not invalidate conversation history.
	all, err := s.promptCandidates(ctx, audience.Owner(), nil, maxPromptCandidates)
	if err != nil {
		return nil, "", err
	}
	h := sha256.New()
	for _, m := range all {
		h.Write([]byte(m.ID + "\x00" + m.UpdatedAt + "\x00"))
	}
	return Rank(all, query, RankOptions{Now: s.now()}), hex.EncodeToString(h.Sum(nil)), nil
}
