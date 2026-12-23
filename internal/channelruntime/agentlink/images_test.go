package agentlink

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"

	link "github.com/quailyquaily/mistermorph/internal/agentlink"
	"github.com/quailyquaily/mistermorph/internal/chathistory"
	"github.com/quailyquaily/mistermorph/llm"
)

func savedFile(t *testing.T, name string, data []byte) link.Attachment {
	t.Helper()
	path := filepath.Join(t.TempDir(), "saved-"+name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := link.OpenAttachmentFile(path, name, -1, "")
	if err != nil {
		t.Fatal(err)
	}
	a.Source, a.Path, a.Ref = "", path, "file_cache_dir/agentlink/test/saved-"+name
	return a
}

func TestImageRouteAndFileOnlyMessage(t *testing.T) {
	files := []link.Attachment{savedFile(t, "image.png", testPNG(t))}
	inbound := inboundHistoryItem(job{Message: link.Message{Attachments: files}})
	on, off := true, false
	for _, tc := range []struct {
		model     string
		override  *bool
		wantImage bool
	}{
		{"grok-4.7", nil, true}, {"grok-4.7", &off, false},
		{"private-model", nil, false}, {"private-model", &on, true},
	} {
		msg := buildCurrentMessage(inbound, files, tc.model, tc.override)
		if msg.Role != "user" || msg.Content != chathistory.RenderCurrentMessage(inbound) || !strings.Contains(msg.Content, files[0].Ref) {
			t.Fatal("lost attachment notes on a file-only turn")
		}
		if !tc.wantImage {
			if len(msg.Parts) != 0 {
				t.Errorf("%s: text-only route got image parts", tc.model)
			}
			continue
		}
		if len(msg.Parts) != 2 || msg.Parts[0].Type != llm.PartTypeText || msg.Parts[0].Text != msg.Content || msg.Parts[1].Type != llm.PartTypeImageBase64 {
			t.Errorf("%s: want attachment notes followed by image", tc.model)
		}
	}
}

func TestImageLimitsAndOrder(t *testing.T) {
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 1, 2)), nil); err != nil {
		t.Fatal(err)
	}
	webp, err := base64.StdEncoding.DecodeString("UklGRh4AAABXRUJQVlA4TBEAAAAvC8ABAAdQlKIUuf+BiOh/AAA=")
	if err != nil {
		t.Fatal(err)
	}
	files := []link.Attachment{
		savedFile(t, "first.png", testPNG(t)), savedFile(t, "second.jpg", jpg.Bytes()),
		savedFile(t, "third.webp", webp), savedFile(t, "fourth.png", testPNG(t)),
	}
	build := func() llm.Message {
		return buildCurrentMessage(inboundHistoryItem(job{Message: link.Message{Attachments: files}}), files, "grok-4.7", nil)
	}
	msg := build()
	if len(msg.Parts) != 4 || !strings.Contains(msg.Content, "fourth.png") || !strings.Contains(msg.Content, ": 1, 2, 3") {
		t.Fatal("expected three images with all four files still listed")
	}
	for i, want := range []string{"image/png", "image/jpeg", "image/webp"} {
		if msg.Parts[i+1].MIMEType != want {
			t.Errorf("image %d: want %s", i+1, want)
		}
	}
	files[0] = savedFile(t, "large.png", append(testPNG(t), make([]byte, llmImageMaxBytes)...))
	files[1] = savedFile(t, "fake.jpg", []byte("not an image"))
	files[2] = savedFile(t, "document.txt", []byte("text"))
	msg = build()
	if len(msg.Parts) != 2 || !strings.Contains(msg.Content, "large.png") || !strings.Contains(msg.Content, "starting at 1): 4") || msg.Parts[1].MIMEType != "image/png" {
		t.Fatal("skipped files should keep their notes without blocking the following image")
	}
}

func TestReceivedImageChecksSavedBytes(t *testing.T) {
	good := savedFile(t, "photo.png", testPNG(t))
	for name, change := range map[string]func(*testing.T, *link.Attachment){
		"untrusted paths only": func(_ *testing.T, a *link.Attachment) {
			a.Filename, a.Ref, a.Source, a.Path = a.Path, a.Path, a.Path, ""
		},
		"missing":          func(_ *testing.T, a *link.Attachment) { a.Path += ".gone" },
		"digest mismatch":  func(_ *testing.T, a *link.Attachment) { a.SHA256 = strings.Repeat("0", 64) },
		"size mismatch":    func(_ *testing.T, a *link.Attachment) { a.Size++ },
		"wrong media type": func(_ *testing.T, a *link.Attachment) { a.MediaType = "image/jpeg" },
		"unsupported":      func(_ *testing.T, a *link.Attachment) { a.MediaType = "application/pdf" },
		"symlink": func(t *testing.T, a *link.Attachment) {
			path := filepath.Join(t.TempDir(), "alias.png")
			if err := os.Symlink(a.Path, path); err != nil {
				t.Skip(err)
			}
			a.Path = path
		},
	} {
		t.Run(name, func(t *testing.T) {
			a := good
			change(t, &a)
			if readReceivedImage(a) != nil {
				t.Fatal("sent unexpected bytes")
			}
		})
	}
}
