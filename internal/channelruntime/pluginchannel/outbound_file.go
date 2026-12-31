package pluginchannel

import (
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/filecache"
)

// stageOutboundFile returns the path to hand a plugin's sendFile for a file the process itself
// sends (livesend.SendFile: the caller has checked that the file may be sent). The host a plugin
// runs in reads no file outside file_cache_dir, whatever path the plugin passes it; that rule
// stays. A file already under the cache is passed as it is. Any other is copied to a folder of
// its own under <cache>/<channel>/outbound, and discard removes the copy once the send is over.
func stageOutboundFile(cacheDir, channelID, filePath, filename string, maxBytes int64) (path string, discard func(), err error) {
	discard = func() {}
	cacheDir = strings.TrimSpace(cacheDir)
	filePath = strings.TrimSpace(filePath)
	if cacheDir == "" || filePath == "" {
		// The host says what is missing.
		return filePath, discard, nil
	}
	if resolved, resolveErr := filecache.ResolveFile(cacheDir, filePath, maxBytes); resolveErr == nil {
		return resolved, discard, nil
	}

	src, err := os.Open(filePath)
	if err != nil {
		return "", discard, err
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		return "", discard, err
	}
	if !info.Mode().IsRegular() {
		return "", discard, fmt.Errorf("path is not a regular file: %s", filePath)
	}
	if maxBytes > 0 && info.Size() > maxBytes {
		return "", discard, fmt.Errorf("file too large to send (>%d bytes): %s", maxBytes, filePath)
	}

	parent := filepath.Join(cacheDir, channelID, "outbound")
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return "", discard, err
	}
	dir, err := os.MkdirTemp(parent, "send-")
	if err != nil {
		return "", discard, err
	}
	discard = func() { _ = os.RemoveAll(dir) }
	name := filecache.SanitizeFilename(firstNonEmpty(filename, filepath.Base(filePath)))
	if name == "" {
		name = "attachment"
	}
	staged := filepath.Join(dir, name)
	dst, err := os.OpenFile(staged, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		discard()
		return "", func() {}, err
	}
	// Read one extra byte to detect a file that grew while it was being staged.
	n, copyErr := io.Copy(dst, io.LimitReader(src, info.Size()+1))
	if copyErr == nil && n > info.Size() {
		copyErr = fmt.Errorf("file grew while being copied: %s", filePath)
	}
	if closeErr := dst.Close(); copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		discard()
		return "", func() {}, copyErr
	}
	resolved, err := filecache.ResolveFile(cacheDir, staged, maxBytes)
	if err != nil {
		discard()
		return "", func() {}, err
	}
	return resolved, discard, nil
}

// imageSize is the size in pixels of the picture at path, read from its header, or 0, 0 when the
// file is not a PNG, JPEG or GIF. A service that lays a picture out before it has loaded (Mixin)
// asks for it with the message.
func imageSize(path string) (width, height int) {
	file, err := os.Open(path)
	if err != nil {
		return 0, 0
	}
	defer file.Close()
	config, _, err := image.DecodeConfig(file)
	if err != nil || config.Width <= 0 || config.Height <= 0 {
		return 0, 0
	}
	return config.Width, config.Height
}
