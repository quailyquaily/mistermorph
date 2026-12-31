package chatcmd

import (
	"strings"

	"github.com/quailyquaily/mistermorph/internal/chatcommands"
	"github.com/quailyquaily/mistermorph/internal/llmselect"
	"github.com/quailyquaily/mistermorph/internal/tui"
)

func terminalCommands(reg *chatcommands.Registry) []chatcommands.Command {
	registered := map[string]string{}
	var custom []chatcommands.Command
	if reg != nil {
		for _, c := range reg.Commands() {
			if _, ok := chatcommands.LookupSpec(c.Name); !ok {
				custom = append(custom, chatcommands.Command{Name: c.Name, Description: c.Description, Group: "Other"})
			} else {
				registered[c.Name] = c.Description
			}
		}
	}
	var out []chatcommands.Command
	for _, c := range chatcommands.Catalog(chatcommands.Terminal) {
		root, _, _ := strings.Cut(c.Name, " ")
		desc, ok := registered[root]
		if reg != nil && !ok || c.Group == "Approval" {
			continue
		}
		if c.Name == root && desc != "" && root != "/model" {
			c.Description = desc
		}
		out = append(out, c)
	}
	return append(out, custom...)
}

func chatCommandHelp(reg *chatcommands.Registry) string {
	lines := []string{"**Commands**"}
	group := ""
	for _, c := range terminalCommands(reg) {
		if group != c.Group {
			group = c.Group
			lines = append(lines, "", "**"+group+"**", "")
		}
		lines = append(lines, "- `"+strings.TrimSpace(c.Name+" "+c.Usage)+"`  "+c.Description)
	}
	return strings.Join(lines, "\n")
}

type modelOption struct {
	Name         string
	Model        string
	EvaluateOnly bool `json:"evaluate_only"`
}
type modelOptionsMsg struct {
	menu  *chatPicker
	Items []modelOption
	err   error
}

func (m *chatModel) openModelPicker() tui.Cmd {
	if m.thinking || m.approval != nil {
		m.notice = "Finish the current task before changing models."
		return nil
	}
	m.pickerIndex = 0
	m.modelMenu = &chatPicker{}
	result := modelOptionsMsg{menu: m.modelMenu}
	if m.sharedChat != nil {
		ctx, client := m.viewCtx, m.client
		return func() tui.Msg {
			result.err = client.request(ctx, "GET", "/llm/profiles", nil, &result)
			return result
		}
	}
	profiles, err := llmselect.ListProfiles(m.sess.llmValues)
	result.err = err
	for _, p := range profiles {
		result.Items = append(result.Items, modelOption{p.Name, p.ModelName, p.EvaluateOnly})
	}
	m.showModelOptions(result)
	return nil
}

func (m *chatModel) showModelOptions(msg modelOptionsMsg) {
	if m.modelMenu != msg.menu {
		return
	}
	if msg.err != nil {
		m.modelMenu = nil
		m.notice = msg.err.Error()
		return
	}
	current := m.remoteProfile
	if m.sess != nil {
		current = m.sess.sessionStore.Get().ManualProfile
	}
	items := []chatPickerItem{{value: "Automatic", description: "Use configured routing"}}
	for _, p := range msg.Items {
		if p.EvaluateOnly || p.Name == "" {
			continue
		}
		if p.Name == current {
			m.pickerIndex = len(items)
		}
		items = append(items, chatPickerItem{value: remoteLine(p.Name), description: remoteLine(p.Model), profile: p.Name})
	}
	m.modelMenu.items = items
}

func (m *chatModel) modelKey(key string) {
	items := m.modelMenu.items
	if key == "esc" || key == "ctrl+c" {
		m.modelMenu = nil
		m.pickerIndex = 0
		return
	}
	if len(items) == 0 {
		return
	}
	switch key {
	case "up":
		m.pickerIndex = (m.pickerIndex + len(items) - 1) % len(items)
	case "down":
		m.pickerIndex = (m.pickerIndex + 1) % len(items)
	case "enter":
		item := items[m.pickerIndex]
		m.modelMenu = nil
		m.pickerIndex = 0
		if m.sharedChat != nil {
			m.remoteProfile = item.profile
			m.notice = "Model: " + item.value
			return
		}
		select {
		case m.modelPicks <- item.profile:
		default:
			m.notice = "A model change is already pending."
		}
	}
}
