package configrevision

import (
	"crypto/sha256"
	"encoding/hex"
	"os"

	"github.com/quailyquaily/mistermorph/internal/configstore"
)

type Snapshot struct {
	Data     []byte
	Revision string
}

func Read(path string) (Snapshot, error) {
	data, err := configstore.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			return Snapshot{}, err
		}
		return Snapshot{Revision: Hash(nil)}, nil
	}
	return Snapshot{Data: data, Revision: Hash(data)}, nil
}

func Hash(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Saved is the revision of the config at path after written was saved there: the one the next
// Read gives. A file keeps the bytes it was given. agent.db keeps rows and renders the document
// from them, in its own order and without what it does not keep, so its revision is that of the
// document read back, not of the one written.
func Saved(path string, written []byte) string {
	if !configstore.IsDBConfigPath(path) {
		return Hash(written)
	}
	snapshot, err := Read(path)
	if err != nil {
		return Hash(written)
	}
	return snapshot.Revision
}
