package agentlink

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"strings"

	link "github.com/quailyquaily/mistermorph/internal/agentlink"
	"github.com/quailyquaily/mistermorph/internal/chathistory"
	"github.com/quailyquaily/mistermorph/internal/imagemime"
	"github.com/quailyquaily/mistermorph/llm"
	_ "golang.org/x/image/webp"
)

// Match Console chat. Larger transfers still arrive as files.
const (
	llmMaxImages     = 3
	llmImageMaxBytes = 5 << 20
)

// Only the current turn gets image parts. The task, triggers and history keep the
// original untrusted-file notes, including for images we cannot safely include.
func buildCurrentMessage(inbound chathistory.ChatHistoryItem, files []link.Attachment, model string, supportsImageParts *bool) llm.Message {
	enabled := llm.ModelSupportsImageParts(model)
	if supportsImageParts != nil {
		enabled = *supportsImageParts
	}
	var parts []llm.Part
	var positions []string
	if enabled {
		for i, file := range files {
			raw := readReceivedImage(file)
			if raw == nil {
				continue
			}
			positions = append(positions, fmt.Sprint(i+1))
			parts = append(parts, llm.Part{
				Type: llm.PartTypeImageBase64, MIMEType: file.MediaType,
				DataBase64: base64.StdEncoding.EncodeToString(raw),
			})
			if len(parts) == llmMaxImages {
				break
			}
		}
	}
	if len(parts) > 0 && len(parts) != len(files) {
		inbound.Text += "\nImage parts in order (file numbers starting at 1): " + strings.Join(positions, ", ")
	}
	msg := llm.Message{Role: "user", Content: chathistory.RenderCurrentMessage(inbound)}
	if len(parts) > 0 {
		msg.Parts = append([]llm.Part{{Type: llm.PartTypeText, Text: msg.Content}}, parts...)
	}
	return msg
}

// Path is assigned locally by the inbox, never taken from the wire, display
// filename, Ref or message text. Recheck the exact bytes we send: a queued file
// may have changed or expired. A bad file must not abort the rest of the turn.
func readReceivedImage(a link.Attachment) []byte {
	if a.Path == "" || a.Size <= 0 || a.Size > llmImageMaxBytes || !imagemime.SupportedUpload(a.MediaType) {
		return nil
	}
	info, err := os.Lstat(a.Path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != a.Size {
		return nil
	}
	f, err := os.Open(a.Path)
	if err != nil {
		return nil
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(f, a.Size+1))
	if err != nil || int64(len(raw)) != a.Size {
		return nil
	}
	sum := sha256.Sum256(raw)
	if !strings.EqualFold(hex.EncodeToString(sum[:]), a.SHA256) {
		return nil
	}
	// Check the header without allocating an untrusted image's pixel buffer.
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || "image/"+format != a.MediaType || cfg.Width <= 0 || cfg.Height <= 0 {
		return nil
	}
	return raw
}
