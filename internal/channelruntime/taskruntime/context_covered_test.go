package taskruntime

import (
	"fmt"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/chathistory"
)

func coveredTestItems(from, to int) []chathistory.ChatHistoryItem {
	items := make([]chathistory.ChatHistoryItem, 0, to-from+1)
	for id := from; id <= to; id++ {
		items = append(items, chathistory.ChatHistoryItem{
			Channel:   chathistory.ChannelTelegram,
			Kind:      chathistory.KindInboundUser,
			ChatID:    "1",
			MessageID: fmt.Sprint(id),
			Text:      fmt.Sprintf("message %d", id),
		})
	}
	return items
}

func TestAppendTurnHistory(t *testing.T) {
	max, stride := chathistory.StoredHistoryMaxItems, chathistory.StoredHistoryDropStride
	boundary := func(id int) string { return chathistory.BoundaryForItem(coveredTestItems(id, id)[0]) }
	cases := []struct {
		name      string
		stored    int
		turn      int
		covered   int
		wantFirst int
		wantLen   int
	}{
		{name: "no checkpoint under the ceiling", stored: 10, turn: 2, wantFirst: 1, wantLen: 12},
		{name: "no checkpoint over the ceiling", stored: max, turn: 2, wantFirst: stride + 1, wantLen: max + 2 - stride},
		{name: "covered items go", stored: 10, turn: 2, covered: 6, wantFirst: 6, wantLen: 7},
		// The turn takes the history over the ceiling and the run compacted through an early
		// item: what the checkpoint covers goes, its covered-through item stays.
		{name: "fresh checkpoint at the ceiling", stored: max, turn: 2, covered: 40, wantFirst: 40, wantLen: max + 2 - 39},
		// Still over the ceiling after the covered items went.
		{name: "over the ceiling after the checkpoint", stored: max + stride, turn: 2, covered: 3, wantFirst: stride + 3, wantLen: max},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			coveredThrough := ""
			if tc.covered > 0 {
				coveredThrough = boundary(tc.covered)
			}
			got := AppendTurnHistory(coveredTestItems(1, tc.stored), coveredThrough, coveredTestItems(tc.stored+1, tc.stored+tc.turn)...)
			if len(got) != tc.wantLen {
				t.Fatalf("history has %d items, want %d", len(got), tc.wantLen)
			}
			if want := fmt.Sprint(tc.wantFirst); got[0].MessageID != want {
				t.Fatalf("history starts with message %s, want %s", got[0].MessageID, want)
			}
			if want := fmt.Sprint(tc.stored + tc.turn); got[len(got)-1].MessageID != want {
				t.Fatalf("history ends with message %s, want %s", got[len(got)-1].MessageID, want)
			}
		})
	}
}
