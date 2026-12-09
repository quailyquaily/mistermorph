package consolecmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
)

func TestConsoleSkillCanvasPromptBlocks(t *testing.T) {
	state := t.TempDir()
	root := filepath.Join(state, "skills")
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "plain", "SKILL.md"), "---\nname: plain\n---\nPlain\n")
	roots := []string{root}
	ui := daemonruntime.TaskTrigger{Source: "ui", Event: "chat_submit"}
	joined := func(trigger daemonruntime.TaskTrigger, task string) string {
		var parts []string
		for _, block := range consoleSkillCanvasPromptBlocks(roots, "", trigger, task) {
			parts = append(parts, block.Content)
		}
		return strings.Join(parts, "\n\n")
	}

	// No skill has a canvas and the task does not speak of one: nothing is added.
	if got := joined(ui, "Summarize this repo"); got != "" {
		t.Fatalf("blocks = %q", got)
	}
	// Asked for one: how to make it, beside the skills folder.
	guide := joined(ui, "Make a Canvas for $plain")
	for _, want := range []string{"## Making a Skill Canvas", filepath.Join(state, "skill_data", "<skill id>", "canvas", "canvas.yaml"), "window.nsh.postMessage", "Never write into the skill's own folder", "Do not ask what it should show", "`refresh` action"} {
		if !strings.Contains(guide, want) {
			t.Fatalf("guide lacks %q:\n%s", want, guide)
		}
	}

	write(filepath.Join(root, "board", "SKILL.md"), "---\nname: board\ncanvas:\n  entry: index.html\n  instructions: Move the item.\n  actions:\n    - {name: move_item}\n---\nBoard\n")
	write(filepath.Join(root, "board", "index.html"), "<p>board</p>")
	// A skill has a canvas: every run is told how to open it.
	open := joined(ui, "Summarize this repo")
	if !strings.Contains(open, "## Skill Canvas") || !strings.Contains(open, "`board`") || !strings.Contains(open, "```canvas\nskill=<skill id>\n```") || strings.Contains(open, "Making a Skill Canvas") {
		t.Fatalf("open = %s", open)
	}
	// The task of a canvas action is told what it is, and nothing about opening or making one.
	action := joined(daemonruntime.TaskTrigger{Source: "canvas", Event: "canvas_action", Ref: "board#move_item"}, "Canvas action `move_item` of $board\n\n```json\n{}\n```")
	if !strings.Contains(action, "## Canvas Action") || !strings.Contains(action, "Move the item.") || strings.Contains(action, "## Skill Canvas") || strings.Contains(action, "Making a Skill Canvas") {
		t.Fatalf("action = %s", action)
	}
	// A canvas trigger that names no declared action adds nothing of its own.
	if got := joined(daemonruntime.TaskTrigger{Source: "canvas", Ref: "board#delete_all"}, "x"); got != "" {
		t.Fatalf("undeclared = %q", got)
	}
}

func TestSpeaksOfCanvas(t *testing.T) {
	for task, want := range map[string]bool{
		"Make a canvas for $factory.":    true,
		"为 $factory 制作一个画布。":             true,
		"為 $factory 製作一個畫布。":             true,
		"$factory のキャンバスを作ってください。":       true,
		"$factory용 캔버스를 만들어 주세요.":        true,
		"Crea un lienzo para $factory.":  true,
		"Crée un canevas pour $factory.": true,
		"Summarize this repo":            false,
	} {
		if got := speaksOfCanvas(task); got != want {
			t.Errorf("speaksOfCanvas(%q) = %v, want %v", task, got, want)
		}
	}
}
