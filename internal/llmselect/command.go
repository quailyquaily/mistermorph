package llmselect

import (
	"errors"
	"regexp"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/chatcommands"
	"github.com/quailyquaily/mistermorph/internal/llmutil"
)

var slackMentionPrefixPattern = regexp.MustCompile(`^<@[^>]+>$`)

// Text-only channels can inspect the selection. Interactive clients pick a
// profile locally, without changing the process-wide selection.
func ExecuteCommandText(values llmutil.RuntimeValues, store *Store, text string) (string, bool, error) {
	fields := strings.Fields(text)
	if len(fields) > 0 && slackMentionPrefixPattern.MatchString(fields[0]) {
		fields = fields[1:]
	}
	if len(fields) == 0 || chatcommands.NormalizeCommand(fields[0]) != "/model" {
		return "", false, nil
	}
	if len(fields) != 1 {
		return "", true, errors.New("usage: /model")
	}
	view, err := GetSelection(values, store.Get())
	if err != nil {
		return "", true, err
	}
	profiles, err := ListProfiles(values)
	if err != nil {
		return "", true, err
	}
	return RenderSelectionText(view) + "\n" + RenderProfilesText(profiles), true, nil
}
