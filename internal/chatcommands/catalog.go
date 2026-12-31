package chatcommands

import (
	"cmp"
	"slices"
	"strings"
)

type Surface uint8

const (
	Console Surface = 1 << iota
	Terminal
	Channel
	all = Console | Terminal | Channel
)

// Command describes a slash command. Clients own the interaction and session state.
type Command struct {
	Name, Usage, Description, Group string
	Surfaces                        Surface
	Aliases                         []string
}

var catalog = []Command{
	{"/help", "", "Show available commands.", "System", all, nil},
	{"/stop", "", "Stop the current task.", "Conversation", all, nil},
	{"/model", "", "Show the current model and available profiles.", "Agent", all, nil},
	{"/skills", "", "Show available skills.", "Agent", all, nil},
	{"/context", "", "Show context window usage.", "Conversation", all, nil},
	{"/workspace", "[<dir>]", "Show or change the workspace.", "Workspace", all, nil},
	{"/think", "<task>", "Run a task with extra reasoning.", "Agent", all, nil},
	{CommandClear, "", "Clear the conversation context.", "Conversation", all, nil},
	{"/compact", "", "Compact older messages into a checkpoint.", "Conversation", all, nil},
	{"/init", "", "Read or create AGENTS.md.", "Workspace", Terminal | Console, nil},
	{"/workspace detach", "", "Detach the workspace.", "Workspace", all, nil},
	{"/init --force", "", "Regenerate and overwrite AGENTS.md.", "Workspace", Terminal | Console, nil},
	{"/new", "", "Start a new topic.", "Conversation", Terminal, nil},
	{"/history", "", "Show the conversation history.", "Conversation", Terminal, nil},
	{"/history more", "", "Load older messages.", "Conversation", Terminal, nil},
	{"/agents", "[id]", "Inspect subagent threads.", "Agent", Terminal, []string{"/agent", "/subagents"}},
	{"/steer", "<id> <message>", "Send a message to a running subagent.", "Agent", Terminal, nil},
	{"/topic", "[<id>]", "Open the topic picker or switch topics.", "Navigation", Terminal, nil},
	{"/topic list", "", "List shared topics.", "Navigation", Terminal, nil},
	{"/topic retitle", "", "Regenerate the current title.", "Navigation", Terminal, nil},
	{"/topic delete", "", "Delete the current topic.", "Navigation", Terminal, nil},
	{"/solo", "", "Open Solo.", "Navigation", Terminal, nil},
	{"/status", "", "Show session details.", "System", Terminal, nil},
	{"/exit", "", "Exit the chat session.", "System", Terminal, []string{"/quit"}},
	{"/id", "", "Show the chat and user IDs.", "System", Channel, nil},
	{"/approve", "", "Approve the pending action.", "Approval", Terminal | Channel, nil},
	{"/deny", "", "Deny the pending action.", "Approval", Terminal | Channel, nil},
}

func Catalog(surface Surface) []Command {
	var out []Command
	for _, cmd := range catalog {
		if cmd.Surfaces&surface == 0 {
			continue
		}
		if cmd.Name == "/model" && surface != Channel {
			cmd.Description = "Choose the model for this chat."
		}
		if cmd.Group == "Approval" && surface == Channel {
			cmd.Usage = "<id>"
		}
		out = append(out, cmd)
	}
	if surface == Terminal {
		groups := []string{"Conversation", "Agent", "Workspace", "Navigation", "System", "Approval"}
		slices.SortStableFunc(out, func(a, b Command) int {
			return cmp.Compare(slices.Index(groups, a.Group), slices.Index(groups, b.Group))
		})
	}
	return out
}

func LookupSpec(name string) (Command, bool) {
	for _, cmd := range catalog {
		if cmd.Name == name || slices.Contains(cmd.Aliases, name) {
			return cmd, true
		}
	}
	return Command{}, false
}

type Suggestion struct {
	Value       string `json:"value"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	InsertText  string `json:"insert_text"`
}

func Suggestions() []Suggestion {
	var items []Suggestion
	for _, cmd := range Catalog(Console) {
		items = append(items, Suggestion{Value: cmd.Name, Title: strings.TrimSpace(cmd.Name + " " + cmd.Usage), Description: cmd.Description, InsertText: cmd.Name + " "})
	}
	return items
}
