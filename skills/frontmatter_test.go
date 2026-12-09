package skills

import "testing"

func TestParseFrontmatter_AuthProfiles(t *testing.T) {
	in := `---
name: jsonbill
description: Call JSONBill API safely.
auth_profiles: ["jsonbill", "other", "jsonbill"]
---

# rest
`
	fm, ok := ParseFrontmatter(in)
	if !ok {
		t.Fatal("expected ok=true")
	}
	if len(fm.AuthProfiles) != 2 || fm.AuthProfiles[0] != "jsonbill" || fm.AuthProfiles[1] != "other" {
		t.Fatalf("unexpected auth_profiles: %#v", fm.AuthProfiles)
	}
}

func TestParseFrontmatter_NoFrontmatter(t *testing.T) {
	_, ok := ParseFrontmatter("# hi\n")
	if ok {
		t.Fatal("expected ok=false")
	}
}

func TestParseFrontmatter_Requirements(t *testing.T) {
	in := `---
name: jsonbill
description: Call JSONBill API safely.
requirements:
  - http_client
  - file_io
  - optional: file_send (chat)
---
`
	fm, ok := ParseFrontmatter(in)
	if !ok {
		t.Fatal("expected ok=true")
	}
	if len(fm.Requirements) != 3 {
		t.Fatalf("unexpected requirements count: %#v", fm.Requirements)
	}
	if fm.Requirements[0] != "http_client" ||
		fm.Requirements[1] != "file_io" ||
		fm.Requirements[2] != "optional: file_send (chat)" {
		t.Fatalf("unexpected requirements: %#v", fm.Requirements)
	}
}

// A skill has no page of its own: a `canvas` key, which older skills may still carry, is read
// past and the rest of the frontmatter is taken.
func TestParseFrontmatter_IgnoresCanvas(t *testing.T) {
	fm, ok := ParseFrontmatter("---\nname: board\ndescription: A board.\ncanvas:\n  entry: canvas/index.html\n  actions:\n    - {name: move_item}\n---\n# Board\n")
	if !ok || fm.Name != "board" || fm.Description != "A board." {
		t.Fatalf("frontmatter = %+v, ok = %v", fm, ok)
	}
}
