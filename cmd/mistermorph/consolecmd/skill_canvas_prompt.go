package consolecmd

import (
	"path/filepath"
	"strings"

	"github.com/quailyquaily/mistermorph/agent"
	"github.com/quailyquaily/mistermorph/internal/agentsettings"
	"github.com/quailyquaily/mistermorph/internal/daemonruntime"
	"github.com/quailyquaily/mistermorph/internal/plugins"
	"github.com/quailyquaily/mistermorph/skills"
)

// consoleSkillCanvasPromptBlocks is what a Console run is told about skill canvases (see
// docs/skills.md): which skills have one and how to open it beside the chat; for the task of a
// canvas action, what the action is and where the canvas's state is kept; and, when the task
// speaks of a canvas, how to make one for a skill that ships none.
func consoleSkillCanvasPromptBlocks(roots []string, stateDir string, trigger daemonruntime.TaskTrigger, task string) []agent.PromptBlock {
	var blocks []agent.PromptBlock
	canvases := agentsettings.ListSkillCanvases(roots)
	asked := speaksOfCanvas(task)
	fromCanvas := strings.TrimSpace(trigger.Source) == agentsettings.SkillCanvasTriggerSource
	if fromCanvas {
		content := agentsettings.SkillCanvasTaskPrompt(roots, trigger.Ref)
		if content == "" {
			// An action of a plugin's page ("plugin:<name>#<action>").
			content = plugins.CanvasTaskPrompt(stateDir, trigger.Ref)
		}
		if content != "" {
			blocks = append(blocks, agent.PromptBlock{Content: content})
		}
	}
	if len(canvases) > 0 && !fromCanvas {
		names := make([]string, 0, len(canvases))
		for _, canvas := range canvases {
			names = append(names, "`"+canvas.ID+"`")
		}
		blocks = append(blocks, agent.PromptBlock{Content: strings.Join([]string{
			"## Skill Canvas",
			"",
			"Some skills have a canvas: a small page the Console shows beside this chat, where the person sees the skill's data and presses its buttons. Skills with a canvas: " + strings.Join(names, ", ") + ".",
			"When your work with one of these skills is something the person would rather see or go on with in its canvas, open it by putting this block in your final answer, as raw Markdown:",
			"",
			"```canvas",
			"skill=<skill id>",
			"```",
			"",
			"At most one canvas block per answer, and only for a skill in the list. The canvas shows the skill's state file, `" + skillCanvasDataPattern(roots) + "`: when you change what the skill keeps, write it there and the canvas follows (if the file is not there yet, start it from the `state.json` in the skill's own folder, when it has one).",
		}, "\n")})
	}
	if asked && !fromCanvas {
		blocks = append(blocks, agent.PromptBlock{Content: skillCanvasAuthoringGuide(roots)})
	}
	return blocks
}

// canvasWords are "canvas" in the Console's languages: the Skills page's "Add a canvas" writes
// its request in the person's own.
var canvasWords = []string{"canvas", "画布", "畫布", "キャンバス", "캔버스", "lienzo", "canevas"}

func speaksOfCanvas(task string) bool {
	task = strings.ToLower(task)
	for _, word := range canvasWords {
		if strings.Contains(task, word) {
			return true
		}
	}
	return false
}

func skillCanvasDataRoot(roots []string) string {
	for _, root := range roots {
		if root = strings.TrimSpace(root); root != "" {
			return filepath.Join(filepath.Dir(filepath.Clean(root)), skills.DataDirName)
		}
	}
	return skills.DataDirName
}

func skillCanvasDataPattern(roots []string) string {
	return filepath.Join(skillCanvasDataRoot(roots), "<skill id>", agentsettings.SkillCanvasStateFile)
}

// skillCanvasAuthoringGuide says how to make a canvas for an installed skill without touching
// the skill's own folder, which an update replaces.
func skillCanvasAuthoringGuide(roots []string) string {
	dir := filepath.Join(skillCanvasDataRoot(roots), "<skill id>")
	return strings.Join([]string{
		"## Making a Skill Canvas",
		"",
		"When the person asks for a canvas for an installed skill, read the skill first (its SKILL.md and what it works with), then write these files. Never write into the skill's own folder: an update replaces it.",
		"",
		"- `" + filepath.Join(dir, skills.CanvasOverlayDirName, skills.CanvasOverlayFile) + "`: the declaration.",
		"- `" + filepath.Join(dir, skills.CanvasOverlayDirName, "index.html") + "`: the page.",
		"- `" + filepath.Join(dir, agentsettings.SkillCanvasStateFile) + "`: the data the page shows, as JSON (at most 256 KB). Start it with real data if you have some.",
		"",
		"The person usually says no more than \"make a canvas for $skill\". Do not ask what it should show: design it from the skill, and build it in this one run. They can ask for changes once they see it.",
		"",
		"- What it shows: the things the skill works on (its items, records, runs), as the person would want to see them at a glance. One screen, no settings page.",
		"- Its actions: the two to five requests the person would most often make of this skill, each small and exact. Leave out the rare and the dangerous; those stay in the chat.",
		"- Its data: when what the skill works on lives outside the state file (a repository, a service, other files), the state file is a copy. Add a `refresh` action that reads it again, have every other action leave the copy up to date, and fill the copy now by doing that reading once with the skill, so the canvas opens with real data.",
		"- What the skill needs to be told (which repository, which account): take it from this conversation or what you already know of the person. Only when it cannot be known, keep it in the state and give the page a field for it, with an action that sets it.",
		"",
		"The declaration:",
		"",
		"```yaml",
		"entry: index.html",
		"instructions: |",
		"  How a task carries out each action: what to read, what to do with the skill, and how the",
		"  state file changes. Written for you, later; be exact about the state's shape.",
		"actions:",
		"  - name: add_item          # lower-case letters, digits, underscores",
		"    confirm: false          # leave out (true) for anything that sends, spends or deletes",
		"    schema:                 # JSON Schema of the arguments; keep it strict",
		"      type: object",
		"      additionalProperties: false",
		"      required: [text]",
		"      properties:",
		"        text: {type: string, minLength: 1, maxLength: 200}",
		"```",
		"",
		"The page is one HTML file, at most 256 KB, shown in a sandbox: all its scripts and styles inline, images as data: URLs, no network, no links out, no forms that submit. It talks only to the Console:",
		"",
		"- It sends with `window.nsh.postMessage(JSON.stringify(message))` (the Console puts `window.nsh` there).",
		"- It listens with `window.addEventListener(\"message\", (event) => { const message = typeof event.data === \"string\" ? JSON.parse(event.data) : event.data; … })`.",
		"- It first sends `{\"type\":\"ready\"}` and gets `{\"type\":\"init\",\"skill\":{…},\"actions\":[names],\"state\":…,\"ui_state\":…}`.",
		"- To act it sends `{\"action\":\"add_item\",\"args\":{…}}`. Each action starts a task in this chat, which takes seconds: the answer is `{\"type\":\"action\",\"action\":…,\"ok\":true,\"task_id\":…}` when the task was started, or `ok:false` with `code` (`cancelled`, `busy`, `invalid_args`, `unknown_action`, `failed`) and `error`. Show that the change is on its way, and send one action at a time.",
		"- When the state file changes it gets `{\"type\":\"state\",\"state\":…}`: draw everything from the latest state. `{\"type\":\"refresh\"}` asks for it again.",
		"- `{\"type\":\"ui_state\",\"value\":…}` keeps small view settings on this device (they come back in `init`).",
		"",
		"The page is shown in a column about 420pt wide, in light or dark (`prefers-color-scheme`): lay it out for that, with system fonts. An action is for work that needs you (calling the skill's tools, changing the state); things like sorting or filtering the page does by itself.",
		"When the files are written, check that the YAML and the state file parse, then open the canvas with a `canvas` block (`skill=<skill id>`) in your final answer.",
	}, "\n")
}
