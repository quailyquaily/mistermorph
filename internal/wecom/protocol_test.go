package wecom

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"unicode"
)

// encoding/json matches a key to a struct field by simple case folding, so
// "mſgid" (U+017F) is msgid to it. A frame that spells a protected name any
// other way, or carries two keys that fold together, must not decode.
func TestFrameKeysThatFoldOntoProtectedNames(t *testing.T) {
	raw := string(fixture(t, "text"))
	if _, err := decodeFrame([]byte(raw)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, old, replacement string }{
		{"alias before", `"msgid":"message"`, `"mſgid":"forged","msgid":"message"`},
		{"alias after", `"msgid":"message"`, `"msgid":"message","mſgid":"forged"`},
		{"alias alone", `"msgid":"message"`, `"mſgid":"forged"`},
		{"escaped alias", `"msgid":"message"`, `"msgid":"message","m\u017fgid":"forged"`},
		{"sender alias", `"userid":"fixture-user"`, `"userid":"fixture-user","uſerid":"other"`},
		{"kelvin sign", `"chattype":"single"`, `"chattype":"single","chatid":"","\u212Aey":1,"key":2`},
		{"dotted capital I", `"chattype":"single"`, `"chattype":"single","chat\u0130d":"other"`},
		{"dotted capital I written out", `"chattype":"single"`, `"chattype":"single","chatİd":"other"`},
		{"unread field with a dotted capital I", `"msgid":"message"`, `"msgid":"message","info":1,"\u0130nfo":2`},
		{"header alias", `"req_id":"callback"`, `"req_id":"callback","REQ_ID":"other"`},
		{"unread field twice", `"msgid":"message"`, `"msgid":"message","extra":1,"EXTRA":2`},
		{"unread field folded", `"msgid":"message"`, `"msgid":"message","status":1,"ſtatus":2`},
	} {
		mutated := strings.Replace(raw, tc.old, tc.replacement, 1)
		if mutated == raw {
			t.Fatalf("%s: fixture has no %s", tc.name, tc.old)
		}
		if _, err := decodeFrame([]byte(mutated)); err == nil {
			t.Errorf("%s: accepted %s", tc.name, tc.replacement)
		}
	}
	// Keys that do not fold together stay distinct, in any spelling.
	plain := strings.Replace(raw, `"msgid":"message"`, `"msgid":"message","Extra":1,"extras":2,"msg_id":3`, 1)
	if _, err := decodeFrame([]byte(plain)); err != nil {
		t.Errorf("refused unrelated keys: %v", err)
	}
}

// Whatever spelling the JSON decoder reads as a protected field, the frame
// check refuses unless it is the exact name.
func TestFrameKeyCheckAgreesWithJSONFieldMatching(t *testing.T) {
	checked := 0
	for _, name := range protectedKeys {
		field := reflect.StructOf([]reflect.StructField{{
			Name: "Value", Type: reflect.TypeFor[int](), Tag: reflect.StructTag(`json:"` + name + `"`),
		}})
		for i, r := range name {
			for alias := unicode.SimpleFold(r); alias != r; alias = unicode.SimpleFold(alias) {
				key, _ := json.Marshal(name[:i] + string(alias) + name[i+1:])
				object := `{` + string(key) + `:1}`
				probe := reflect.New(field)
				if err := json.Unmarshal([]byte(object), probe.Interface()); err != nil || probe.Elem().Field(0).Int() != 1 {
					t.Fatalf("decoder does not read %s as %s: %v", key, name, err)
				}
				if _, err := decodeFrame([]byte(`{"cmd":"x","headers":{"req_id":"r"},"body":` + object + `}`)); err == nil {
					t.Errorf("accepted %s for %s", key, name)
				}
				checked++
			}
		}
	}
	if checked < len(protectedKeys) {
		t.Fatalf("only %d aliases checked", checked)
	}
}
