package chathistory

import (
	"reflect"
	"strconv"
	"testing"
	"time"
)

func storedTestItem(index int) ChatHistoryItem {
	return ChatHistoryItem{
		Channel:   ChannelTelegram,
		Kind:      KindInboundUser,
		ChatID:    "1",
		MessageID: strconv.Itoa(index),
		SentAt:    time.Unix(int64(index), 0).UTC(),
		Text:      "message " + strconv.Itoa(index),
	}
}

func storedTestItems(from, to int) []ChatHistoryItem {
	items := make([]ChatHistoryItem, 0, to-from)
	for index := from; index < to; index++ {
		items = append(items, storedTestItem(index))
	}
	return items
}

func TestAppendStoredKeepsFront(t *testing.T) {
	var stored []ChatHistoryItem
	for index := 0; index < StoredHistoryMaxItems; index++ {
		stored = AppendStored(stored, storedTestItem(index))
		if len(stored) != index+1 {
			t.Fatalf("after %d appends len = %d, want %d", index+1, len(stored), index+1)
		}
		if stored[0].MessageID != "0" {
			t.Fatalf("after %d appends first item = %q, want 0", index+1, stored[0].MessageID)
		}
	}
	if !reflect.DeepEqual(stored, storedTestItems(0, StoredHistoryMaxItems)) {
		t.Fatal("stored history is not the appended items in order")
	}
}

func TestAppendStoredDropsInChunksPastCeiling(t *testing.T) {
	stored := storedTestItems(0, StoredHistoryMaxItems)

	// The item past the ceiling takes a whole stride off the front.
	stored = AppendStored(stored, storedTestItem(StoredHistoryMaxItems))
	wantLen := StoredHistoryMaxItems + 1 - StoredHistoryDropStride
	wantFirst := strconv.Itoa(StoredHistoryDropStride)
	if len(stored) != wantLen || stored[0].MessageID != wantFirst {
		t.Fatalf("past the ceiling: len = %d first = %q, want %d and %q", len(stored), stored[0].MessageID, wantLen, wantFirst)
	}

	// The next stride-1 appends fill the history back up without moving the front.
	next := StoredHistoryMaxItems + 1
	for count := 1; count < StoredHistoryDropStride; count++ {
		stored = AppendStored(stored, storedTestItem(next))
		next++
		if stored[0].MessageID != wantFirst {
			t.Fatalf("append %d after the drop moved the front to %q", count, stored[0].MessageID)
		}
		if len(stored) != wantLen+count {
			t.Fatalf("append %d after the drop: len = %d, want %d", count, len(stored), wantLen+count)
		}
	}
	if len(stored) != StoredHistoryMaxItems {
		t.Fatalf("len = %d, want %d", len(stored), StoredHistoryMaxItems)
	}

	// One more goes over again, and the front moves by exactly one stride.
	stored = AppendStored(stored, storedTestItem(next))
	if len(stored) != wantLen || stored[0].MessageID != strconv.Itoa(2*StoredHistoryDropStride) {
		t.Fatalf("second drop: len = %d first = %q", len(stored), stored[0].MessageID)
	}
}

func TestAppendStoredDropsWholeStrides(t *testing.T) {
	tests := []struct {
		name      string
		stored    int
		added     int
		wantLen   int
		wantFirst int
	}{
		{name: "under the ceiling", stored: 10, added: 5, wantLen: 15, wantFirst: 0},
		{name: "at the ceiling", stored: 598, added: 2, wantLen: 600, wantFirst: 0},
		{name: "one over", stored: 600, added: 1, wantLen: 501, wantFirst: 100},
		{name: "a stride over", stored: 600, added: 100, wantLen: 600, wantFirst: 100},
		{name: "a stride and one over", stored: 600, added: 101, wantLen: 501, wantFirst: 200},
		{name: "many strides over", stored: 0, added: 1450, wantLen: 550, wantFirst: 900},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := AppendStored(storedTestItems(0, tc.stored), storedTestItems(tc.stored, tc.stored+tc.added)...)
			if len(got) != tc.wantLen {
				t.Fatalf("len = %d, want %d", len(got), tc.wantLen)
			}
			if got[0].MessageID != strconv.Itoa(tc.wantFirst) {
				t.Fatalf("first = %q, want %d", got[0].MessageID, tc.wantFirst)
			}
			if last := got[len(got)-1].MessageID; last != strconv.Itoa(tc.stored+tc.added-1) {
				t.Fatalf("last = %q, want %d", last, tc.stored+tc.added-1)
			}
		})
	}
}

func TestPruneCovered(t *testing.T) {
	items := storedTestItems(0, 10)
	tests := []struct {
		name           string
		coveredThrough string
		want           []ChatHistoryItem
	}{
		{name: "no boundary", coveredThrough: "", want: items},
		{name: "blank boundary", coveredThrough: "  ", want: items},
		{name: "boundary not in the history", coveredThrough: BoundaryForItem(storedTestItem(99)), want: items},
		{name: "anchor already first", coveredThrough: BoundaryForItem(items[0]), want: items},
		{name: "anchor in the middle", coveredThrough: BoundaryForItem(items[6]), want: items[6:]},
		{name: "anchor last", coveredThrough: " " + BoundaryForItem(items[9]) + " ", want: items[9:]},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stored := append([]ChatHistoryItem(nil), items...)
			got := PruneCovered(stored, tc.coveredThrough)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("PruneCovered() kept %d items from %q, want %d from %q", len(got), got[0].MessageID, len(tc.want), tc.want[0].MessageID)
			}
			if !reflect.DeepEqual(stored, items) {
				t.Fatal("PruneCovered() changed the history it was given")
			}
		})
	}
}

func TestPruneCoveredKeepsCheckpointAnchor(t *testing.T) {
	items := storedTestItems(0, 10)
	coveredThrough := BoundaryForItem(items[6])

	pruned := PruneCovered(items, coveredThrough)
	if BoundaryForItem(pruned[0]) != coveredThrough {
		t.Fatalf("first item = %q, want the covered-through item", pruned[0].MessageID)
	}
	// The prompt is the same with and without the freed items.
	if got, want := FilterAfterBoundary(pruned, coveredThrough), FilterAfterBoundary(items, coveredThrough); !reflect.DeepEqual(got, want) {
		t.Fatalf("prompt history after pruning = %#v, want %#v", got, want)
	}
	// Later turns leave the anchor where it is.
	pruned = AppendStored(pruned, storedTestItem(10), storedTestItem(11))
	again := PruneCovered(pruned, coveredThrough)
	if !reflect.DeepEqual(again, pruned) || BoundaryForItem(again[0]) != coveredThrough {
		t.Fatal("pruning again moved the anchor")
	}
	// A later compaction moves the anchor forward.
	next := BoundaryForItem(storedTestItem(10))
	moved := PruneCovered(pruned, next)
	if len(moved) != 2 || BoundaryForItem(moved[0]) != next {
		t.Fatalf("after the next compaction kept %d items", len(moved))
	}
}

func TestTail(t *testing.T) {
	items := storedTestItems(0, 20)
	tests := []struct {
		name      string
		limit     int
		wantLen   int
		wantFirst string
	}{
		{name: "shorter than the history", limit: 8, wantLen: 8, wantFirst: "12"},
		{name: "longer than the history", limit: 30, wantLen: 20, wantFirst: "0"},
		{name: "no limit", limit: 0, wantLen: 20, wantFirst: "0"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Tail(items, tc.limit)
			if len(got) != tc.wantLen || got[0].MessageID != tc.wantFirst {
				t.Fatalf("Tail() = %d items from %q, want %d from %q", len(got), got[0].MessageID, tc.wantLen, tc.wantFirst)
			}
			if len(items) != 20 || items[0].MessageID != "0" {
				t.Fatal("Tail() changed the history")
			}
		})
	}
}
