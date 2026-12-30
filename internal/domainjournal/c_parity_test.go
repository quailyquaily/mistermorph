//go:build morph_c

package domainjournal

import (
	"bytes"
	"github.com/quailyquaily/mistermorph/c/parity"
	"strings"
	"testing"
)

func TestCParityIndex(t *testing.T) {
	events := append(searchTextEvents(), taskEvent("long", "task_upsert", "", "", map[string]any{"task": "  " + strings.Repeat("会議", 3000)}))
	for _, event := range events {
		t.Run(event.ID, func(t *testing.T) {
			got := parity.Run(t, "index", parity.JSON(t, event))
			if string(got) != searchText(event) {
				t.Fatalf("C index differs: %.100q", got)
			}
		})
	}
}
func TestCParityCompression(t *testing.T) {
	raw := compressionPayload()
	c := parity.Run(t, "deflate", raw)
	decoded, err := decompress(c)
	if err != nil || len(c) >= len(raw)/10 || !bytes.Equal(decoded, raw) {
		t.Fatalf("C to Go: %d compressed bytes, err=%v", len(c), err)
	}
	b, err := compress(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(parity.Run(t, "inflate", b), raw) {
		t.Fatal("Go to C payload differs")
	}
}

func TestCParityReplay(t *testing.T) {
	events := searchTextEvents()
	want := []map[string]string{
		{"role": "user", "text": searchText(events[0])},
		{"role": "assistant", "text": searchText(events[3])},
	}
	if got := parity.Run(t, "replay", parity.JSON(t, events)); !bytes.Equal(got, parity.JSON(t, want)) {
		t.Fatalf("replayed messages: %s", got)
	}
	replacement := Event{Domain: "task", Type: "task_replace", Payload: parity.JSON(t, map[string]any{
		"removed_task_ids": []string{"t1"}, "task": map[string]string{"id": "t2", "status": "failed"},
	})}
	if got := parity.Run(t, "replay", parity.JSON(t, append(events, replacement))); string(got) != "[]" {
		t.Fatalf("replaced task still visible: %s", got)
	}
}
