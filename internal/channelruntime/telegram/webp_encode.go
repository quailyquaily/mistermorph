package telegram

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nickalie/go-webpbin"
)

const localCwebpTimeout = 30 * time.Second

// localCwebpDirs are the usual install locations of cwebp. They are checked
// after PATH, because a service often starts with a PATH that leaves them out.
var localCwebpDirs = []string{
	"/opt/homebrew/bin",
	"/usr/local/bin",
	"/opt/local/bin",
	"/usr/bin",
}

var (
	encodeWebPWithWebpbin = defaultEncodeWebPWithWebpbin
	findLocalCwebp        = defaultFindLocalCwebp

	// webpbinFailed is set once go-webpbin's own binary has failed, so later
	// images go straight to the local cwebp.
	webpbinFailed atomic.Bool
)

// defaultEncodeImageToWebP encodes with go-webpbin and, when that fails, with a
// cwebp installed on the machine. The binary go-webpbin downloads does not run
// everywhere: its only macOS build is for Intel.
func defaultEncodeImageToWebP(raw []byte) ([]byte, error) {
	var webpbinErr error
	if !webpbinFailed.Load() {
		out, err := encodeWebPWithWebpbin(raw)
		if err == nil {
			return out, nil
		}
		var decodeErr *webpDecodeError
		if errors.As(err, &decodeErr) {
			return nil, err
		}
		webpbinFailed.Store(true)
		webpbinErr = err
	}

	path := findLocalCwebp()
	if path == "" {
		if webpbinErr != nil {
			return nil, fmt.Errorf("go-webpbin: %w; no local cwebp found", webpbinErr)
		}
		return nil, errors.New("go-webpbin failed earlier; no local cwebp found")
	}
	out, err := encodeWebPWithLocalCwebp(path, raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return out, nil
}

// webpDecodeError marks an image that could not be read, which says nothing
// about whether the encoder works.
type webpDecodeError struct{ err error }

func (e *webpDecodeError) Error() string { return e.err.Error() }
func (e *webpDecodeError) Unwrap() error { return e.err }

func defaultEncodeWebPWithWebpbin(raw []byte) ([]byte, error) {
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, &webpDecodeError{err: err}
	}
	var buf bytes.Buffer
	if err := webpbin.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func defaultFindLocalCwebp() string {
	if path, err := exec.LookPath("cwebp"); err == nil {
		return path
	}
	for _, dir := range localCwebpDirs {
		path := filepath.Join(dir, "cwebp")
		info, err := os.Stat(path)
		if err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return path
		}
	}
	return ""
}

// encodeWebPWithLocalCwebp passes the JPEG or PNG bytes to cwebp on stdin and
// reads the WebP from stdout.
func encodeWebPWithLocalCwebp(path string, raw []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), localCwebpTimeout)
	defer cancel()

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, path, "-quiet", "-o", "-", "--", "-")
	cmd.Stdin = bytes.NewReader(raw)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("%w: %s", err, msg)
		}
		return nil, err
	}
	if stdout.Len() == 0 {
		return nil, errors.New("cwebp wrote no output")
	}
	return stdout.Bytes(), nil
}
