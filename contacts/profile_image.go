package contacts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/quailyquaily/mistermorph/internal/fsstore"
)

const ContactProfileImageMaxBytes = 5 << 20

const contactProfileImagesDirName = "profile_images"

// legacyContactProfileImagesDirName is the folder earlier builds kept the profile images in. The
// first use of the folder moves what is there into contactProfileImagesDirName.
const legacyContactProfileImagesDirName = "avatars"

type ContactProfileImage struct {
	Data        []byte
	ContentType string
	ModTime     time.Time
}

func (s *DBStore) PutContactProfileImage(ctx context.Context, contactID string, raw []byte) error {
	if err := ensureNotCanceled(ctx); err != nil {
		return err
	}
	contactID = strings.TrimSpace(contactID)
	if contactID == "" {
		return fmt.Errorf("contact_id is required")
	}
	if len(raw) == 0 {
		return fmt.Errorf("contact profile image is empty")
	}
	if len(raw) > ContactProfileImageMaxBytes {
		return fmt.Errorf("contact profile image exceeds %d bytes", ContactProfileImageMaxBytes)
	}
	if _, err := contactProfileImageContentType(raw); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	return fsstore.WriteBytesAtomic(s.contactProfileImagePath(contactID), raw, fsstore.FileOptions{
		DirPerm:  0o700,
		FilePerm: 0o600,
	})
}

func (s *DBStore) ReadContactProfileImage(ctx context.Context, contactID string) (ContactProfileImage, bool, error) {
	if err := ensureNotCanceled(ctx); err != nil {
		return ContactProfileImage{}, false, err
	}
	contactID = strings.TrimSpace(contactID)
	if contactID == "" {
		return ContactProfileImage{}, false, fmt.Errorf("contact_id is required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	path := s.contactProfileImagePath(contactID)
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ContactProfileImage{}, false, nil
		}
		return ContactProfileImage{}, false, fmt.Errorf("stat contact profile image: %w", err)
	}
	if info.Size() <= 0 || info.Size() > ContactProfileImageMaxBytes {
		return ContactProfileImage{}, false, fmt.Errorf("contact profile image has invalid size %d", info.Size())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return ContactProfileImage{}, false, fmt.Errorf("read contact profile image: %w", err)
	}
	contentType, err := contactProfileImageContentType(raw)
	if err != nil {
		return ContactProfileImage{}, false, err
	}
	return ContactProfileImage{
		Data:        raw,
		ContentType: contentType,
		ModTime:     info.ModTime().UTC(),
	}, true, nil
}

func (s *DBStore) DeleteContactProfileImage(ctx context.Context, contactID string) error {
	if err := ensureNotCanceled(ctx); err != nil {
		return err
	}
	contactID = strings.TrimSpace(contactID)
	if contactID == "" {
		return fmt.Errorf("contact_id is required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.Remove(s.contactProfileImagePath(contactID)); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("delete contact profile image: %w", err)
	}
	return nil
}

func (s *DBStore) ContactProfileImageFresh(ctx context.Context, contactID string, now time.Time, ttl time.Duration) (bool, error) {
	if err := ensureNotCanceled(ctx); err != nil {
		return false, err
	}
	contactID = strings.TrimSpace(contactID)
	if contactID == "" {
		return false, fmt.Errorf("contact_id is required")
	}
	if ttl <= 0 {
		return false, fmt.Errorf("contact profile image ttl must be positive")
	}
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	info, err := os.Stat(s.contactProfileImagePath(contactID))
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("stat contact profile image: %w", err)
	}
	return !now.After(info.ModTime().UTC().Add(ttl)), nil
}

func (s *DBStore) ContactProfileImageRevisions(ctx context.Context, contactIDs []string) (map[string]time.Time, error) {
	if err := ensureNotCanceled(ctx); err != nil {
		return nil, err
	}
	out := make(map[string]time.Time)
	if len(contactIDs) == 0 {
		return out, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.contactProfileImagesPath())
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return nil, fmt.Errorf("read contact profile images: %w", err)
	}
	byName := make(map[string]time.Time, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			return nil, fmt.Errorf("stat contact profile image %s: %w", entry.Name(), infoErr)
		}
		byName[entry.Name()] = info.ModTime().UTC()
	}
	for _, rawID := range contactIDs {
		contactID := strings.TrimSpace(rawID)
		if contactID == "" {
			continue
		}
		if modTime, ok := byName[contactProfileImageFilename(contactID)]; ok {
			out[contactID] = modTime
		}
	}
	return out, nil
}

func (s *DBStore) contactProfileImagesPath() string {
	dir := filepath.Join(s.rootPath(), contactProfileImagesDirName)
	s.legacyProfileImages.Do(func() {
		// A failed move leaves the old folder for the next start; the store works on without it.
		_ = fsstore.MoveLegacyPath(filepath.Join(s.rootPath(), legacyContactProfileImagesDirName), dir)
	})
	return dir
}

func (s *DBStore) contactProfileImagePath(contactID string) string {
	return filepath.Join(s.contactProfileImagesPath(), contactProfileImageFilename(contactID))
}

func contactProfileImageFilename(contactID string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(contactID)))
	return hex.EncodeToString(sum[:]) + ".image"
}

func contactProfileImageContentType(raw []byte) (string, error) {
	contentType := strings.ToLower(strings.TrimSpace(http.DetectContentType(raw)))
	switch contentType {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
		return contentType, nil
	default:
		return "", fmt.Errorf("unsupported contact profile image content type %q", contentType)
	}
}
