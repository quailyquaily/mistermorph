package pluginimage

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"strings"
	"sync"

	"github.com/quailyquaily/mistermorph/internal/imagemime"
	"github.com/quailyquaily/mistermorph/internal/pathroots"
	"golang.org/x/image/draw"
	"golang.org/x/image/webp"
)

const (
	maxThumbnailEdge           = 320
	fallbackThumbnailEdge      = 160
	thumbnailJPEGQuality       = 70
	fallbackThumbnailQuality   = 55
	maxSingleThumbnailRawBytes = 18 * 1024

	maxPreviewEdge           = 1024
	fallbackPreviewEdge      = 768
	previewJPEGQuality       = 80
	fallbackPreviewQuality   = 65
	maxSinglePreviewRawBytes = 180 * 1024

	// Keep total embedded data-URL bytes in state.json / history() well below MaxCanvasStateBytes (1 MB).
	maxTotalPreviewDataURLBytes = 720 * 1024
	maxPreviewSourceBytes       = maxInputBytes
	maxDecodeDimension          = 16384
	maxDecodePixels             = 64 * 1024 * 1024

	maxThumbCacheEntries = 128
)

type cachedThumb struct {
	key              string
	width            int
	height           int
	thumbnailDataURL string
}

var (
	thumbCacheMu    sync.Mutex
	thumbCache      = map[string]cachedThumb{}
	thumbCacheOrder []string
)

func getCachedThumb(realPath, key string) (cachedThumb, bool) {
	thumbCacheMu.Lock()
	defer thumbCacheMu.Unlock()
	entry, ok := thumbCache[realPath]
	if !ok || entry.key != key {
		return cachedThumb{}, false
	}
	return entry, true
}

func putCachedThumb(realPath string, entry cachedThumb) {
	thumbCacheMu.Lock()
	defer thumbCacheMu.Unlock()
	if _, exists := thumbCache[realPath]; !exists {
		if len(thumbCacheOrder) >= maxThumbCacheEntries {
			evict := thumbCacheOrder[0]
			thumbCacheOrder = thumbCacheOrder[1:]
			delete(thumbCache, evict)
		}
		thumbCacheOrder = append(thumbCacheOrder, realPath)
	}
	thumbCache[realPath] = entry
}

// cleanGalleryEntryForDisk strips transient preview projection fields before persisting gallery.json.
func cleanGalleryEntryForDisk(e GalleryEntry) GalleryEntry {
	e.Width = 0
	e.Height = 0
	e.Missing = false
	e.ThumbnailDataURL = ""
	e.PreviewDataURL = ""
	return e
}

// projectGalleryEntries resolves confined files under roots and attaches bounded thumbnail data URLs
// (and an on-demand large preview for previewID; previewID == "first" selects items[0]).
// Missing, unreadable, oversize, or path-escaping files never fail the projection; they set Missing=true
// with empty preview fields.
func projectGalleryEntries(roots pathroots.PathRoots, items []GalleryEntry, previewID string) []GalleryEntry {
	if len(items) == 0 {
		return []GalleryEntry{}
	}
	out := make([]GalleryEntry, len(items))
	targetPreviewID := strings.TrimSpace(previewID)
	if targetPreviewID == "first" && len(items) > 0 {
		targetPreviewID = strings.TrimSpace(items[0].ID)
	}

	budgetUsed := 0
	// Reserve headroom for the selected item's on-demand large preview first when requested.
	const reservedLargePreviewBudget = 250 * 1024

	var selectedIdx = -1
	for i := range items {
		entry := cleanGalleryEntryForDisk(items[i])
		if targetPreviewID != "" && entry.ID == targetPreviewID {
			selectedIdx = i
		}
		realPath, info, ok := resolveConfinedPreviewFile(roots, entry.Path)
		if !ok {
			entry.Missing = true
			out[i] = entry
			continue
		}
		mimeType := detectSupportedPreviewMIME(realPath, entry.MIMEType)
		if mimeType == "" {
			out[i] = entry
			continue
		}
		cacheKey := previewCacheKey(info)
		if cached, hit := getCachedThumb(realPath, cacheKey); hit {
			entry.Width = cached.width
			entry.Height = cached.height
			thumbBudgetLimit := maxTotalPreviewDataURLBytes
			if targetPreviewID != "" && selectedIdx != i {
				thumbBudgetLimit -= reservedLargePreviewBudget
			}
			if cached.thumbnailDataURL != "" && budgetUsed+len(cached.thumbnailDataURL) <= thumbBudgetLimit {
				entry.ThumbnailDataURL = cached.thumbnailDataURL
				budgetUsed += len(cached.thumbnailDataURL)
			}
			out[i] = entry
			continue
		}

		srcImg, w, h, readable, decoded := decodeConfinedImage(realPath, mimeType)
		if !readable {
			entry.Missing = true
			out[i] = entry
			continue
		}
		if !decoded {
			// File exists on disk (e.g. an unsupported/extended WebP bitstream): skip thumbnail without marking missing.
			out[i] = entry
			continue
		}
		entry.Width = w
		entry.Height = h
		thumbURL := encodeScaledJPEGDataURL(
			srcImg,
			maxThumbnailEdge,
			thumbnailJPEGQuality,
			fallbackThumbnailEdge,
			fallbackThumbnailQuality,
			maxSingleThumbnailRawBytes,
		)
		putCachedThumb(realPath, cachedThumb{
			key:              cacheKey,
			width:            w,
			height:           h,
			thumbnailDataURL: thumbURL,
		})
		thumbBudgetLimit := maxTotalPreviewDataURLBytes
		if targetPreviewID != "" && selectedIdx != i {
			thumbBudgetLimit -= reservedLargePreviewBudget
		}
		if thumbURL != "" && budgetUsed+len(thumbURL) <= thumbBudgetLimit {
			entry.ThumbnailDataURL = thumbURL
			budgetUsed += len(thumbURL)
		}
		if selectedIdx == i {
			largeURL := encodeScaledJPEGDataURL(
				srcImg,
				maxPreviewEdge,
				previewJPEGQuality,
				fallbackPreviewEdge,
				fallbackPreviewQuality,
				maxSinglePreviewRawBytes,
			)
			if largeURL != "" && budgetUsed+len(largeURL) <= maxTotalPreviewDataURLBytes {
				entry.PreviewDataURL = largeURL
				budgetUsed += len(largeURL)
			}
		}
		out[i] = entry
	}

	// If the selected item had a thumbnail cache hit above, generate its on-demand large preview now.
	if selectedIdx >= 0 && !out[selectedIdx].Missing && out[selectedIdx].PreviewDataURL == "" {
		if realPath, _, ok := resolveConfinedPreviewFile(roots, out[selectedIdx].Path); ok {
			if mimeType := detectSupportedPreviewMIME(realPath, out[selectedIdx].MIMEType); mimeType != "" {
				if srcImg, w, h, readable, decoded := decodeConfinedImage(realPath, mimeType); readable && decoded {
					out[selectedIdx].Width = w
					out[selectedIdx].Height = h
					largeURL := encodeScaledJPEGDataURL(
						srcImg,
						maxPreviewEdge,
						previewJPEGQuality,
						fallbackPreviewEdge,
						fallbackPreviewQuality,
						maxSinglePreviewRawBytes,
					)
					if largeURL != "" && budgetUsed+len(largeURL) <= maxTotalPreviewDataURLBytes {
						out[selectedIdx].PreviewDataURL = largeURL
					}
				} else if !readable {
					out[selectedIdx].Missing = true
					out[selectedIdx].ThumbnailDataURL = ""
				}
			}
		}
	}

	return out
}

func resolveConfinedPreviewFile(roots pathroots.PathRoots, rawPath string) (string, os.FileInfo, bool) {
	rawPath = strings.TrimSpace(rawPath)
	if rawPath == "" {
		return "", nil, false
	}
	if strings.TrimSpace(roots.WorkspaceDir) == "" && strings.TrimSpace(roots.FileCacheDir) == "" {
		return "", nil, false
	}
	resolved, err := resolveImageInputPath(roots, rawPath)
	if err != nil {
		return "", nil, false
	}
	realPath, err := resolveImageRealPath(roots, resolved)
	if err != nil {
		return "", nil, false
	}
	info, err := os.Stat(realPath)
	if err != nil || info.IsDir() || info.Size() <= 0 || info.Size() > maxPreviewSourceBytes {
		return "", nil, false
	}
	return realPath, info, true
}

func detectSupportedPreviewMIME(realPath, recordedMIME string) string {
	if m := imagemime.Normalize(imagemime.FromPath(realPath)); imagemime.SupportedUpload(m) {
		return m
	}
	if m := imagemime.Normalize(recordedMIME); imagemime.SupportedUpload(m) {
		return m
	}
	return ""
}

func previewCacheKey(info os.FileInfo) string {
	var b strings.Builder
	b.Grow(48)
	b.WriteString(itoa64(info.Size()))
	b.WriteByte(':')
	b.WriteString(itoa64(info.ModTime().UnixNano()))
	return b.String()
}

func itoa64(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	var u uint64
	if neg {
		u = uint64(-(v + 1)) + 1
	} else {
		u = uint64(v)
	}
	var buf [24]byte
	i := len(buf)
	for u > 0 {
		i--
		buf[i] = byte('0' + u%10)
		u /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// decodeConfinedImage reads realPath and decodes PNG, JPEG, or WebP within dimension bounds.
// readable=false indicates an I/O failure (treated as missing); decoded=false indicates an unsupported
// or undecodable image bitstream where the file itself still exists on disk.
func decodeConfinedImage(realPath, mimeType string) (img image.Image, width, height int, readable, decoded bool) {
	data, err := os.ReadFile(realPath)
	if err != nil || len(data) == 0 || int64(len(data)) > maxPreviewSourceBytes {
		return nil, 0, 0, false, false
	}
	actualMIME := sniffSupportedMIME(data, mimeType)
	cfg, err := decodeImageConfig(data, actualMIME)
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxDecodeDimension || cfg.Height > maxDecodeDimension {
		return nil, 0, 0, true, false
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxDecodePixels {
		return nil, 0, 0, true, false
	}
	decodedImg, err := decodeImagePixels(data, actualMIME)
	if err != nil || decodedImg == nil {
		return nil, 0, 0, true, false
	}
	b := decodedImg.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return nil, 0, 0, true, false
	}
	return decodedImg, b.Dx(), b.Dy(), true, true
}

func sniffSupportedMIME(data []byte, fallback string) string {
	if len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return "image/png"
	}
	if len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff {
		return "image/jpeg"
	}
	if len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")) {
		return "image/webp"
	}
	return fallback
}

func decodeImageConfig(data []byte, mimeType string) (image.Config, error) {
	r := bytes.NewReader(data)
	switch mimeType {
	case "image/png":
		return png.DecodeConfig(r)
	case "image/jpeg":
		return jpeg.DecodeConfig(r)
	case "image/webp":
		return webp.DecodeConfig(r)
	default:
		cfg, _, err := image.DecodeConfig(r)
		return cfg, err
	}
}

func decodeImagePixels(data []byte, mimeType string) (image.Image, error) {
	r := bytes.NewReader(data)
	switch mimeType {
	case "image/png":
		return png.Decode(r)
	case "image/jpeg":
		return jpeg.Decode(r)
	case "image/webp":
		return webp.Decode(r)
	default:
		img, _, err := image.Decode(r)
		return img, err
	}
}

func encodeScaledJPEGDataURL(
	src image.Image,
	maxEdge int,
	quality int,
	fallbackEdge int,
	fallbackQuality int,
	maxRawBytes int,
) string {
	raw := scaleAndEncodeJPEG(src, maxEdge, quality)
	if len(raw) == 0 {
		return ""
	}
	if maxRawBytes > 0 && len(raw) > maxRawBytes && fallbackEdge > 0 {
		if smaller := scaleAndEncodeJPEG(src, fallbackEdge, fallbackQuality); len(smaller) > 0 && len(smaller) < len(raw) {
			raw = smaller
		}
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(raw)
}

func scaleAndEncodeJPEG(src image.Image, maxEdge int, quality int) []byte {
	b := src.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	if srcW <= 0 || srcH <= 0 || maxEdge <= 0 {
		return nil
	}
	dstW, dstH := fitWithinMaxEdge(srcW, srcH, maxEdge)
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	// Composite onto a neutral light matte so transparent PNG/WebP inputs never turn black in JPEG.
	matte := image.NewUniform(color.RGBA{R: 244, G: 244, B: 245, A: 255})
	draw.Draw(dst, dst.Bounds(), matte, image.Point{}, draw.Src)
	if dstW == srcW && dstH == srcH {
		draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Over)
	} else {
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: quality}); err != nil {
		return nil
	}
	return buf.Bytes()
}

func fitWithinMaxEdge(w, h, maxEdge int) (int, int) {
	if w <= maxEdge && h <= maxEdge {
		return w, h
	}
	if w >= h {
		dstH := (h*maxEdge + w/2) / w
		if dstH < 1 {
			dstH = 1
		}
		return maxEdge, dstH
	}
	dstW := (w*maxEdge + h/2) / h
	if dstW < 1 {
		dstW = 1
	}
	return dstW, maxEdge
}
