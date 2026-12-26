package plugins

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"golang.org/x/image/webp"
)

const (
	// maxLogoBytes is the maximum allowed byte size for a plugin logo (2 MiB).
	maxLogoBytes = 2 << 20
	// minLogoDimension and maxLogoDimension bound the required square pixel dimensions.
	minLogoDimension = 256
	maxLogoDimension = 2048
)

var pngSignature = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

// LogoAsset holds the validated bytes and metadata of a plugin's logo.
type LogoAsset struct {
	MIME string
	Hash string
	Data []byte
}

type validatedLogo struct {
	Rel  string
	File string
	MIME string
	Hash string
	Data []byte
}

// readLogo reads and validates the optional root "logo" field of a native manifest.
// A declared-but-invalid logo sets LogoProblem and leaves Logo/LogoFile/LogoMIME/LogoHash empty
// so the rest of the plugin still loads.
func (p *Plugin) readLogo(m manifest) {
	if !m.native || m.Logo == "" {
		return
	}
	logo, err := readLogoData(p.Root, m.Logo)
	if err != nil {
		p.LogoProblem = err.Error()
		return
	}
	p.Logo = logo.Rel
	p.LogoFile = logo.File
	p.LogoMIME = logo.MIME
	p.LogoHash = logo.Hash
	p.sources = append(p.sources, p.LogoFile)
}

func readLogoData(root, rawPath string) (validatedLogo, error) {
	lowerRaw := strings.ToLower(strings.TrimSpace(rawPath))
	if strings.Contains(rawPath, "://") || strings.HasPrefix(lowerRaw, "data:") {
		return validatedLogo{}, errors.New("logo must be a relative file path inside the plugin folder, not a URL")
	}
	rel, err := validateManifestFilePath(rawPath)
	if err != nil {
		return validatedLogo{}, fmt.Errorf("logo path %q: %w", rawPath, err)
	}
	ext := strings.ToLower(path.Ext(rel))
	var expectedMIME string
	switch ext {
	case ".png":
		expectedMIME = "image/png"
	case ".webp":
		expectedMIME = "image/webp"
	case ".jpg", ".jpeg":
		expectedMIME = "image/jpeg"
	case ".svg":
		return validatedLogo{}, errors.New("SVG logos are not supported; use PNG, WebP, or JPEG")
	default:
		return validatedLogo{}, fmt.Errorf("unsupported logo format %q; use .png, .webp, .jpg, or .jpeg", ext)
	}

	full, err := confineLogoFile(root, rel)
	if err != nil {
		return validatedLogo{}, err
	}

	f, err := os.Open(full)
	if err != nil {
		return validatedLogo{}, fmt.Errorf("logo %q: %w", rel, err)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxLogoBytes+1))
	_ = f.Close()
	if err != nil {
		return validatedLogo{}, fmt.Errorf("logo %q: %w", rel, err)
	}
	if len(data) == 0 {
		return validatedLogo{}, fmt.Errorf("logo %q is empty", rel)
	}
	if len(data) > maxLogoBytes {
		return validatedLogo{}, fmt.Errorf("logo %q exceeds maximum size of %d MiB", rel, maxLogoBytes>>20)
	}

	cfg, err := decodeLogoConfig(rel, expectedMIME, data)
	if err != nil {
		return validatedLogo{}, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return validatedLogo{}, fmt.Errorf("logo %q has invalid dimensions %dx%d", rel, cfg.Width, cfg.Height)
	}
	if cfg.Width != cfg.Height {
		return validatedLogo{}, fmt.Errorf("logo %q must be square (got %dx%d)", rel, cfg.Width, cfg.Height)
	}
	if cfg.Width < minLogoDimension || cfg.Width > maxLogoDimension {
		return validatedLogo{}, fmt.Errorf("logo %q must be between %dx%d and %dx%d (got %dx%d)", rel, minLogoDimension, minLogoDimension, maxLogoDimension, maxLogoDimension, cfg.Width, cfg.Height)
	}

	sum := sha256.Sum256(data)
	return validatedLogo{
		Rel:  rel,
		File: full,
		MIME: expectedMIME,
		Hash: hex.EncodeToString(sum[:8]),
		Data: data,
	}, nil
}

// confineLogoFile enforces strict path confinement inside root: no symlinked directories or files,
// resolved path strictly inside the resolved plugin root, regular file within maxLogoBytes.
func confineLogoFile(root, rel string) (string, error) {
	cleanRoot := filepath.Clean(root)
	realRoot, err := filepath.EvalSymlinks(cleanRoot)
	if err != nil {
		return "", fmt.Errorf("resolve plugin root: %w", err)
	}
	realRoot = filepath.Clean(realRoot)
	realPrefix := realRoot
	if !strings.HasSuffix(realPrefix, string(filepath.Separator)) {
		realPrefix += string(filepath.Separator)
	}

	full, ok := insideRootExact(cleanRoot, rel)
	if !ok {
		return "", fmt.Errorf("logo %q escapes plugin root", rel)
	}
	parts := strings.Split(rel, "/")
	cur := cleanRoot
	for i := 0; i < len(parts)-1; i++ {
		cur = filepath.Join(cur, parts[i])
		pinfo, err := os.Lstat(cur)
		if err != nil {
			if os.IsNotExist(err) {
				return "", fmt.Errorf("logo %q does not exist", rel)
			}
			return "", fmt.Errorf("logo %q: %w", rel, err)
		}
		if pinfo.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("logo %q traverses symlink %q", rel, strings.Join(parts[:i+1], "/"))
		}
		if !pinfo.IsDir() {
			return "", fmt.Errorf("logo %q is not a regular file", rel)
		}
	}
	realDir, err := filepath.EvalSymlinks(filepath.Dir(full))
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("logo %q does not exist", rel)
		}
		return "", fmt.Errorf("logo %q: %w", rel, err)
	}
	realDir = filepath.Clean(realDir)
	if realDir != realRoot && !strings.HasPrefix(realDir, realPrefix) {
		return "", fmt.Errorf("logo %q resolves outside plugin root", rel)
	}

	info, err := os.Lstat(full)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("logo %q does not exist", rel)
		}
		return "", fmt.Errorf("logo %q: %w", rel, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("logo %q cannot be a symlink", rel)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("logo %q is not a regular file", rel)
	}
	realFile, err := filepath.EvalSymlinks(full)
	if err != nil {
		return "", fmt.Errorf("logo %q: %w", rel, err)
	}
	realFile = filepath.Clean(realFile)
	if !strings.HasPrefix(realFile, realPrefix) {
		return "", fmt.Errorf("logo %q resolves outside plugin root", rel)
	}
	if info.Size() == 0 {
		return "", fmt.Errorf("logo %q is empty", rel)
	}
	if info.Size() > maxLogoBytes {
		return "", fmt.Errorf("logo %q exceeds maximum size of %d MiB", rel, maxLogoBytes>>20)
	}
	return full, nil
}

func decodeLogoConfig(rel, expectedMIME string, data []byte) (image.Config, error) {
	switch expectedMIME {
	case "image/png":
		if len(data) < len(pngSignature) || !bytes.Equal(data[:len(pngSignature)], pngSignature) {
			return image.Config{}, fmt.Errorf("logo %q is not a valid PNG image", rel)
		}
		if isAnimatedPNG(data) {
			return image.Config{}, fmt.Errorf("logo %q is an animated PNG (APNG is not supported)", rel)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return image.Config{}, fmt.Errorf("logo %q: invalid PNG header: %w", rel, err)
		}
		return cfg, nil
	case "image/webp":
		if len(data) < 12 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
			return image.Config{}, fmt.Errorf("logo %q is not a valid WebP image", rel)
		}
		if isAnimatedWebP(data) {
			return image.Config{}, fmt.Errorf("logo %q is an animated WebP (animated logos are not supported)", rel)
		}
		cfg, err := webp.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return image.Config{}, fmt.Errorf("logo %q: invalid WebP header: %w", rel, err)
		}
		return cfg, nil
	case "image/jpeg":
		if len(data) < 3 || data[0] != 0xFF || data[1] != 0xD8 || data[2] != 0xFF {
			return image.Config{}, fmt.Errorf("logo %q is not a valid JPEG image", rel)
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return image.Config{}, fmt.Errorf("logo %q: invalid JPEG header: %w", rel, err)
		}
		return cfg, nil
	default:
		return image.Config{}, fmt.Errorf("unsupported logo MIME %q", expectedMIME)
	}
}

// isAnimatedPNG reports whether PNG bytes contain an acTL chunk before the first IDAT chunk.
func isAnimatedPNG(data []byte) bool {
	offset := len(pngSignature)
	for offset+12 <= len(data) {
		chunkLen := binary.BigEndian.Uint32(data[offset : offset+4])
		chunkType := string(data[offset+4 : offset+8])
		if chunkType == "acTL" {
			return true
		}
		if chunkType == "IDAT" {
			return false
		}
		next := uint64(offset) + 12 + uint64(chunkLen)
		if next > uint64(len(data)) {
			return false
		}
		offset = int(next)
	}
	return false
}

// isAnimatedWebP reports whether WebP RIFF bytes declare animation via a VP8X animation flag (0x02)
// or an ANIM chunk.
func isAnimatedWebP(data []byte) bool {
	offset := 12
	for offset+8 <= len(data) {
		chunkID := string(data[offset : offset+4])
		chunkSize := binary.LittleEndian.Uint32(data[offset+4 : offset+8])
		dataStart := offset + 8
		if chunkID == "VP8X" {
			if dataStart < len(data) && data[dataStart]&0x02 != 0 {
				return true
			}
		}
		if chunkID == "ANIM" {
			return true
		}
		padded := uint64(chunkSize) + (uint64(chunkSize) & 1)
		next := uint64(dataStart) + padded
		if next > uint64(len(data)) {
			return false
		}
		offset = int(next)
	}
	return false
}
