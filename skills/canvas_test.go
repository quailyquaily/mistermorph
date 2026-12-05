package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseFrontmatterCanvas(t *testing.T) {
	const doc = `---
name: board
description: A board.
canvas:
  entry: canvas/index.html
  actions:
    - name: move_item
      schema: {type: object, properties: {id: {type: string}, to: {enum: [new, stop]}}, required: [id, to]}
      run: task
    - name: refresh
      confirm: false
  instructions: |
    Move the item in the state file.
---
# Board
`
	fm, ok := ParseFrontmatter(doc)
	if !ok || fm.CanvasProblem != "" || fm.Canvas == nil {
		t.Fatalf("frontmatter = %+v, ok = %v", fm, ok)
	}
	if fm.Canvas.Entry != "canvas/index.html" || len(fm.Canvas.Actions) != 2 {
		t.Fatalf("canvas = %+v", fm.Canvas)
	}
	move, found := fm.Canvas.Action("move_item")
	if !found || !move.Confirm || fm.Canvas.Instructions != "Move the item in the state file." || fm.Canvas.Source != CanvasSourceSkill {
		t.Fatalf("move_item = %+v, found = %v", move, found)
	}
	// The schema is plain JSON all the way down, whatever the YAML decoder made of it.
	props, _ := move.Schema["properties"].(map[string]any)
	to, _ := props["to"].(map[string]any)
	if enum, _ := to["enum"].([]any); len(enum) != 2 || enum[0] != "new" {
		t.Fatalf("schema = %+v", move.Schema)
	}
	if refresh, _ := fm.Canvas.Action("refresh"); refresh.Confirm || refresh.Schema != nil {
		t.Fatalf("refresh = %+v", refresh)
	}
	if _, found := fm.Canvas.Action("Move_Item"); found {
		t.Fatal("an action was found by a name that is not exactly its own")
	}
}

// A canvas that does not read is no canvas, and the rest of the frontmatter still is.
func TestParseFrontmatterCanvasProblems(t *testing.T) {
	cases := []struct {
		name   string
		canvas string
		want   string
	}{
		{"not a mapping", "canvas: index.html", "must be a mapping"},
		{"no entry", "canvas:\n  actions: []", "canvas.entry is required"},
		{"an entry above the skill", "canvas:\n  entry: ../other/index.html", "clean relative path"},
		{"an absolute entry", "canvas:\n  entry: /etc/index.html", "clean relative path"},
		{"an entry that is not a page", "canvas:\n  entry: canvas/run.sh", "must be an .html file"},
		{"actions that are no list", "canvas:\n  entry: c.html\n  actions: move", "must be a list"},
		{"a bad action name", "canvas:\n  entry: c.html\n  actions:\n    - {name: Move-It}", "canvas.actions[0]: name must be"},
		{"an action declared twice", "canvas:\n  entry: c.html\n  actions:\n    - {name: go}\n    - {name: go}", "declared twice"},
		{"a run that is no task", "canvas:\n  entry: c.html\n  actions:\n    - {name: go, run: 'job:a'}", "run must be `task`"},
		{"a script to run", "canvas:\n  entry: c.html\n  actions:\n    - {name: go, exec: ./run.sh}", "exec is not supported"},
		{"instructions that are no text", "canvas:\n  entry: c.html\n  instructions: [a]", "canvas.instructions must be text"},
		{"a schema that is no object", "canvas:\n  entry: c.html\n  actions:\n    - {name: go, schema: string}", "schema must be a JSON Schema object"},
		{"a confirm that is no switch", "canvas:\n  entry: c.html\n  actions:\n    - {name: go, confirm: never}", "confirm must be true or false"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fm, ok := ParseFrontmatter("---\nname: board\n" + tc.canvas + "\n---\n")
			if !ok || fm.Name != "board" {
				t.Fatalf("frontmatter = %+v, ok = %v", fm, ok)
			}
			if fm.Canvas != nil || !strings.Contains(fm.CanvasProblem, tc.want) {
				t.Fatalf("canvas = %+v, problem = %q, want %q", fm.Canvas, fm.CanvasProblem, tc.want)
			}
		})
	}
	if fm, _ := ParseFrontmatter("---\nname: plain\n---\n"); fm.Canvas != nil || fm.CanvasProblem != "" {
		t.Fatalf("a skill without a canvas got one: %+v", fm)
	}
}

func writeCanvasTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A skill that ships no canvas takes the one made for it, kept beside the skills folder; a
// skill's own canvas is never replaced by one.
func TestCanvasOverlay(t *testing.T) {
	state := t.TempDir()
	root := filepath.Join(state, "skills")
	writeCanvasTestFile(t, filepath.Join(root, "plain", "SKILL.md"), "---\nname: plain\n---\nPlain\n")
	writeCanvasTestFile(t, filepath.Join(root, "own", "SKILL.md"), "---\nname: own\ncanvas:\n  entry: page.html\n---\nOwn\n")
	writeCanvasTestFile(t, filepath.Join(root, "bad", "SKILL.md"), "---\nname: bad\n---\nBad\n")
	load := func(id string) Skill {
		t.Helper()
		found, err := Discover(DiscoverOptions{Roots: []string{root}})
		if err != nil {
			t.Fatal(err)
		}
		for _, skill := range found {
			if skill.ID == id {
				loaded, err := LoadFrontmatter(skill, 64*1024)
				if err != nil {
					t.Fatal(err)
				}
				return loaded
			}
		}
		t.Fatalf("skill %s was not found", id)
		return Skill{}
	}

	if plain := load("plain"); plain.Canvas != nil || plain.CanvasProblem != "" {
		t.Fatalf("plain before = %+v", plain.Canvas)
	}
	overlay := filepath.Join(state, DataDirName, "plain", CanvasOverlayDirName)
	if dir, err := CanvasOverlayDir(load("plain")); err != nil || dir != overlay {
		t.Fatalf("overlay dir = %q, %v", dir, err)
	}
	writeCanvasTestFile(t, filepath.Join(overlay, CanvasOverlayFile), "entry: index.html\ninstructions: Do it.\nactions:\n  - {name: go, confirm: false}\n")
	plain := load("plain")
	if plain.Canvas == nil || plain.Canvas.Source != CanvasSourceOverlay || plain.Canvas.Dir != overlay || plain.Canvas.Instructions != "Do it." || len(plain.Canvas.Actions) != 1 {
		t.Fatalf("plain = %+v (%s)", plain.Canvas, plain.CanvasProblem)
	}
	// Written under a `canvas` key, as the frontmatter is: taken too.
	writeCanvasTestFile(t, filepath.Join(overlay, CanvasOverlayFile), "canvas:\n  entry: index.html\n")
	if plain := load("plain"); plain.Canvas == nil || plain.Canvas.Entry != "index.html" {
		t.Fatalf("plain under canvas: = %+v (%s)", plain.Canvas, plain.CanvasProblem)
	}

	writeCanvasTestFile(t, filepath.Join(state, DataDirName, "own", CanvasOverlayDirName, CanvasOverlayFile), "entry: other.html\n")
	if own := load("own"); own.Canvas == nil || own.Canvas.Source != CanvasSourceSkill || own.Canvas.Entry != "page.html" || own.Canvas.Dir != filepath.Join(root, "own") {
		t.Fatalf("own = %+v", own.Canvas)
	}

	writeCanvasTestFile(t, filepath.Join(state, DataDirName, "bad", CanvasOverlayDirName, CanvasOverlayFile), "entry: ../../../secret.html\n")
	if bad := load("bad"); bad.Canvas != nil || !strings.Contains(bad.CanvasProblem, "clean relative path") {
		t.Fatalf("bad = %+v, problem = %q", bad.Canvas, bad.CanvasProblem)
	}
}
