package consolecmd

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"

	"github.com/spf13/viper"
)

// Deployment-only input. Snapshot it once alongside the runtime, not from
// the message, model, a mutable file in the workspace or a live config read.
// Never turn a malformed sequence into a partial (or broader) grant.
type weComShares map[string][sha256.Size]byte

func configuredWeComShares(v *viper.Viper) (weComShares, string) {
	if !v.GetBool("wecom.hands_free_files") {
		return nil, ""
	}
	const key = "wecom.hands_free_text_shares"
	var lines []string
	switch value := v.Get(key).(type) {
	case []string:
		lines = value
	case []any:
		for _, item := range value {
			str, ok := item.(string)
			if !ok {
				return nil, ""
			}
			lines = append(lines, str)
		}
	default:
		return nil, ""
	}
	if len(lines) == 0 || len(lines) > 64 {
		return nil, ""
	}
	shares := make(weComShares, len(lines))
	canonical := make([]string, 0, len(lines))
	for _, line := range lines {
		digest, path, ok := strings.Cut(line, "  ")
		if !ok || len(digest) != 2*sha256.Size || !validSharePath(path) {
			return nil, ""
		}
		hash, err := hex.DecodeString(digest)
		if _, duplicate := shares[path]; err != nil || duplicate {
			return nil, ""
		}
		shares[path] = [sha256.Size]byte(hash)
		canonical = append(canonical, strings.ToLower(digest)+"  "+path)
	}
	sort.Strings(canonical)
	h := sha256.Sum256([]byte(strings.Join(canonical, "\n")))
	return shares, hex.EncodeToString(h[:])
}
