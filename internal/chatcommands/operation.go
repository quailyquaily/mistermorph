package chatcommands

import "strings"

// TaskOperation identifies work that runs on the topic queue. Input is the
// literal prompt for Think. Other operations have no user prompt.
type TaskOperation struct {
	Kind  OperationKind
	Input string
}

type OperationKind uint8

const (
	Prompt OperationKind = iota
	Clear
	Compact
	Init
	ForceInit
	Think
)

func ParseTaskOperation(text string) TaskOperation {
	word, args := ParseCommand(text)
	switch NormalizeCommand(word) {
	case CommandClear:
		return TaskOperation{Kind: Clear}
	case "/compact":
		if args == "" {
			return TaskOperation{Kind: Compact}
		}
	case "/init":
		switch args {
		case "":
			return TaskOperation{Kind: Init}
		case "--force":
			return TaskOperation{Kind: ForceInit}
		}
	case "/think":
		return TaskOperation{Kind: Think, Input: args}
	}
	return TaskOperation{}
}

// HistoryText keeps saved turns readable by existing history clients.
func (op TaskOperation) HistoryText() string {
	switch op.Kind {
	case Clear:
		return CommandClear
	case Compact:
		return "/compact"
	case Init:
		return "/init"
	case ForceInit:
		return "/init --force"
	case Think:
		return strings.TrimSpace("/think " + op.Input)
	default:
		return ""
	}
}
