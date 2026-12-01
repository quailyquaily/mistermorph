package fsstore

import (
	"errors"
	"os"
	"path/filepath"
)

// MoveLegacyPath moves a file or folder an earlier build kept at oldPath to newPath, where this
// build keeps it. Nothing at oldPath: nothing to do. Nothing at newPath: oldPath is renamed. Both
// folders: what is in the old one and not in the new one moves over, and the old one goes once it
// is empty. Both files: the new one is kept and the old one left as it is.
func MoveLegacyPath(oldPath, newPath string) error {
	oldInfo, err := os.Stat(oldPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	newInfo, err := os.Stat(newPath)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(newPath), 0o700); err != nil {
			return err
		}
		return os.Rename(oldPath, newPath)
	}
	if err != nil {
		return err
	}
	if !oldInfo.IsDir() || !newInfo.IsDir() {
		return nil
	}
	entries, err := os.ReadDir(oldPath)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		target := filepath.Join(newPath, entry.Name())
		if _, err := os.Lstat(target); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := os.Rename(filepath.Join(oldPath, entry.Name()), target); err != nil {
			return err
		}
	}
	// Left in place when something in it was already in the new folder.
	_ = os.Remove(oldPath)
	return nil
}
