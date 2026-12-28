package taskdomain

import (
	"encoding/json"
	"github.com/quailyquaily/mistermorph/internal/namesets"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

func TestAvatarNamePartsAreUniqueSlugs(t *testing.T) {
	slug := regexp.MustCompile(`^[a-z]+$`)
	for name, parts := range map[string][]string{"prefixes": AvatarNamePrefixes, "cores": AvatarNameCores} {
		seen := map[string]bool{}
		for _, part := range parts {
			if !slug.MatchString(part) {
				t.Fatalf("%s: %q is not a lower-case slug", name, part)
			}
			if seen[part] {
				t.Fatalf("%s: %q twice", name, part)
			}
			seen[part] = true
		}
	}
}

// same reports whether two avatars name the same name with the same colourway, recorded alike.
func same(a, b TopicAvatar) bool {
	return SameTopicAvatar(a, b) && a.Prefix == b.Prefix && a.Core == b.Core
}

func TestDerivedTopicAvatarIsStableAndValid(t *testing.T) {
	for _, id := range []string{"_solo", "_awareness", "_cron_job_1", "01a23062-7bb8-7411-b1d2-8d74ed5064d7", " padded "} {
		first := DerivedTopicAvatar(id)
		if !ValidTopicAvatar(&first) || first.NameSet != namesets.Rare {
			t.Fatalf("DerivedTopicAvatar(%q) = %+v, not a valid rare one", id, first)
		}
		if again := DerivedTopicAvatar(id); !same(again, first) {
			t.Fatalf("DerivedTopicAvatar(%q) = %+v then %+v", id, first, again)
		}
	}
	if !same(DerivedTopicAvatar(" padded "), DerivedTopicAvatar("padded")) {
		t.Fatal("the ID's spaces change the avatar")
	}
	// The parts the ID gave before name sets: the same name now.
	if got := DerivedTopicAvatar("01a23062-7bb8-7411-b1d2-8d74ed5064d7"); got.Prefix == "" || got.Core == "" || *got.NameIndex != namesets.RareIndex(got.Prefix, got.Core) {
		t.Fatalf("derived = %+v", got)
	}
}

func TestNewTopicAvatarAvoidsTakenNames(t *testing.T) {
	for _, set := range namesets.Sets() {
		t.Run(set, func(t *testing.T) {
			all := len(namesets.Pool(set))
			var taken []TopicAvatar
			seen := map[int]bool{}
			for i := range all {
				avatar := NewTopicAvatar(taken, set)
				if !ValidTopicAvatar(&avatar) || avatar.NameSet != set {
					t.Fatalf("NewTopicAvatar(%s) = %+v, not valid", set, avatar)
				}
				if seen[*avatar.NameIndex] {
					t.Fatalf("draw %d repeats %d with %d names free", i, *avatar.NameIndex, all-i)
				}
				seen[*avatar.NameIndex] = true
				taken = append(taken, avatar)
			}
			// Every name taken: a name repeats, and is still a valid one.
			if avatar := NewTopicAvatar(taken, set); !ValidTopicAvatar(&avatar) {
				t.Fatalf("NewTopicAvatar(%s) with every name taken = %+v", set, avatar)
			}
		})
	}
	// Names of another set are not taken from this one; an unknown set is the rare names.
	people := NewTopicAvatar([]TopicAvatar{avatarOf(namesets.Rare, 0, 0)}, namesets.Scientists)
	if people.Prefix != "" || people.Core != "" {
		t.Fatalf("a scientist avatar = %+v", people)
	}
	if got := NewTopicAvatar(nil, "poets"); got.NameSet != namesets.Rare {
		t.Fatalf("unknown set = %+v", got)
	}
}

func TestNormalizeTopicAvatar(t *testing.T) {
	// A rare avatar recorded before name sets: its parts alone. It gets its set and index.
	recorded := &TopicAvatar{Prefix: "frost", Core: "fox", ProfileImageIndex: 3}
	got := NormalizeTopicAvatar("t1", recorded)
	if got == nil || got == recorded || got.NameSet != namesets.Rare || *got.NameIndex != namesets.RareIndex("frost", "fox") || got.Prefix != "frost" || got.ProfileImageIndex != 3 {
		t.Fatalf("a valid avatar = %+v, want a full copy of %+v", got, recorded)
	}
	five := 5
	scientist := &TopicAvatar{NameSet: namesets.Scientists, NameIndex: &five, ProfileImageIndex: 1}
	if got := NormalizeTopicAvatar("t1", scientist); got == nil || !same(*got, *scientist) {
		t.Fatalf("a scientist avatar = %+v", got)
	}
	out := 32
	for _, invalid := range []*TopicAvatar{
		nil,
		{Prefix: "nope", Core: "fox"},
		{Prefix: "frost", Core: "nope"},
		{Prefix: "frost", Core: "fox", ProfileImageIndex: AvatarProfileImageCount},
		{Prefix: "frost", Core: "fox", ProfileImageIndex: -1},
		{NameSet: namesets.Scientists},
		{NameSet: namesets.Scientists, NameIndex: &out},
		{NameSet: "poets", NameIndex: &five},
	} {
		want := DerivedTopicAvatar("t1")
		if got := NormalizeTopicAvatar("t1", invalid); got == nil || !same(*got, want) {
			t.Fatalf("NormalizeTopicAvatar(%+v) = %+v, want the derived %+v", invalid, got, want)
		}
	}
	if got := NormalizeTopicAvatar("", nil); got != nil {
		t.Fatalf("no ID, no avatar: got %+v", got)
	}
}

// The Console puts the slugs into words (rare-names.js): it must know every one, and know
// them under the same slugs.
func TestAvatarNamePartsMatchConsole(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	path := filepath.Join(filepath.Dir(file), "..", "..", "web", "console-nsh", "lib", "core", "rare-names.js")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	src := string(raw)
	for name, parts := range map[string][]string{"RARE_NAME_PREFIXES": AvatarNamePrefixes, "RARE_NAME_CORES": AvatarNameCores} {
		block := regexp.MustCompile(`(?s)export const ` + name + ` = Object\.freeze\(\{(.*?)\n\}\);`).FindStringSubmatch(src)
		if block == nil {
			t.Fatalf("%s not found in %s", name, path)
		}
		keys := regexp.MustCompile(`(?m)^  ([a-z]+): `).FindAllStringSubmatch(block[1], -1)
		var got []string
		for _, key := range keys {
			got = append(got, key[1])
		}
		if strings.Join(got, ",") != strings.Join(parts, ",") {
			t.Fatalf("%s in the Console = %v, want %v (the same slugs, in the same order)", name, got, parts)
		}
	}
}

// An avatar that took a role is valid by its role and name, keeps them through normalizing, and
// equals only itself; avatars recorded before roles read as they did.
func TestRoleTopicAvatars(t *testing.T) {
	builder := NewRoleTopicAvatar(nil, "engineering", AvatarRole{ID: "builder", Name: "Builder"})
	if !builder.HasRole() || builder.Name != "Builder" || builder.RoleSet != "engineering" || builder.Role != "builder" || !ValidTopicAvatar(&builder) {
		t.Fatalf("builder = %+v", builder)
	}
	second := NewRoleTopicAvatar([]TopicAvatar{builder, DerivedTopicAvatar("t1")}, "engineering", AvatarRole{ID: "builder", Name: "Builder"})
	third := NewRoleTopicAvatar([]TopicAvatar{builder, second}, "engineering", AvatarRole{ID: "builder", Name: "Builder"})
	gap := NewRoleTopicAvatar([]TopicAvatar{third, builder}, "engineering", AvatarRole{ID: "builder", Name: "Builder"})
	other := NewRoleTopicAvatar([]TopicAvatar{builder, second}, "engineering", AvatarRole{ID: "reviewer", Name: "Reviewer"})
	if second.Name != "Builder-2" || third.Name != "Builder-3" || gap.Name != "Builder-2" || other.Name != "Reviewer" {
		t.Fatalf("names = %q %q %q %q", second.Name, third.Name, gap.Name, other.Name)
	}

	raw, err := json.Marshal(second)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"role_set":"engineering"`, `"role":"builder"`, `"name":"Builder-2"`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("record %s lacks %s", raw, want)
		}
	}
	if strings.Contains(string(raw), "name_set") || strings.Contains(string(raw), "prefix") || strings.Contains(string(raw), "role_given") {
		t.Fatalf("record %s carries unexpected fields", raw)
	}
	var back TopicAvatar
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	normalized := NormalizeTopicAvatar("topic", &back)
	if normalized == nil || *normalized != second || !SameTopicAvatar(*normalized, second) || SameTopicAvatar(second, builder) {
		t.Fatalf("normalized = %+v, want %+v", normalized, second)
	}

	// Explicit RoleGiven round-trips through JSON and NormalizeTopicAvatar.
	explicit := second
	explicit.RoleGiven = true
	explicitRaw, err := json.Marshal(explicit)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(explicitRaw), `"role_given":true`) {
		t.Fatalf("explicit record %s lacks role_given", explicitRaw)
	}
	var explicitBack TopicAvatar
	if err := json.Unmarshal(explicitRaw, &explicitBack); err != nil {
		t.Fatal(err)
	}
	normExplicit := NormalizeTopicAvatar("topic", &explicitBack)
	if normExplicit == nil || !normExplicit.RoleGiven || *normExplicit != explicit || !SameTopicAvatar(*normExplicit, second) {
		t.Fatalf("normalized explicit = %+v, want %+v", normExplicit, explicit)
	}
	// A role avatar is not a name avatar, and the other way round.
	rare := DerivedTopicAvatar("topic")
	if SameTopicAvatar(rare, second) || SameTopicAvatar(second, rare) || rare.HasRole() {
		t.Fatal("a role avatar equals a named one")
	}

	// A record from before roles has none of the new fields and reads as before.
	var old TopicAvatar
	if err := json.Unmarshal([]byte(`{"prefix":"frost","core":"fox","profile_image_index":3}`), &old); err != nil {
		t.Fatal(err)
	}
	got := NormalizeTopicAvatar("topic", &old)
	if got == nil || got.HasRole() || got.NameSet != "rare" || got.Prefix != "frost" || got.Core != "fox" || got.ProfileImageIndex != 3 {
		t.Fatalf("old avatar = %+v", got)
	}
	oldRaw, _ := json.Marshal(got)
	if strings.Contains(string(oldRaw), "role") || strings.Contains(string(oldRaw), `"name":`) {
		t.Fatalf("a named avatar writes %s", oldRaw)
	}
	// A role with no name is no avatar at all: the topic gets the one its ID gives.
	broken := TopicAvatar{RoleSet: "engineering", Role: "builder", ProfileImageIndex: 1}
	if ValidTopicAvatar(&broken) || NormalizeTopicAvatar("topic", &broken).HasRole() {
		t.Fatal("an avatar with a role and no name was kept")
	}
	// A new name avatar is not kept from a name by avatars that took roles.
	if named := NewTopicAvatar([]TopicAvatar{builder, second}, "scientists"); named.HasRole() || named.NameSet != "scientists" {
		t.Fatalf("named = %+v", named)
	}
}
