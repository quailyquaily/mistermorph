package taskdomain

import (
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

func TestDerivedTopicAvatarIsStableAndValid(t *testing.T) {
	for _, id := range []string{"_solo", "_awareness", "_cron_job_1", "01a23062-7bb8-7411-b1d2-8d74ed5064d7", " padded "} {
		first := DerivedTopicAvatar(id)
		if !ValidTopicAvatar(&first) {
			t.Fatalf("DerivedTopicAvatar(%q) = %+v, not valid", id, first)
		}
		if again := DerivedTopicAvatar(id); again != first {
			t.Fatalf("DerivedTopicAvatar(%q) = %+v then %+v", id, first, again)
		}
	}
	if DerivedTopicAvatar(" padded ") != DerivedTopicAvatar("padded") {
		t.Fatal("the ID's spaces change the avatar")
	}
}

func TestNewTopicAvatarAvoidsTakenNames(t *testing.T) {
	all := len(AvatarNamePrefixes) * len(AvatarNameCores)
	var taken []TopicAvatar
	seen := map[string]bool{}
	for i := range all {
		avatar := NewTopicAvatar(taken)
		if !ValidTopicAvatar(&avatar) {
			t.Fatalf("NewTopicAvatar() = %+v, not valid", avatar)
		}
		key := avatar.Prefix + "/" + avatar.Core
		if seen[key] {
			t.Fatalf("draw %d repeats %s with %d names free", i, key, all-i)
		}
		seen[key] = true
		taken = append(taken, avatar)
	}
	// Every name taken: a name repeats, and is still a valid one.
	if avatar := NewTopicAvatar(taken); !ValidTopicAvatar(&avatar) {
		t.Fatalf("NewTopicAvatar() with every name taken = %+v", avatar)
	}
}

func TestNormalizeTopicAvatar(t *testing.T) {
	recorded := &TopicAvatar{Prefix: "frost", Core: "fox", ProfileImageIndex: 3}
	if got := NormalizeTopicAvatar("t1", recorded); got == nil || *got != *recorded || got == recorded {
		t.Fatalf("a valid avatar = %+v, want a copy of %+v", got, recorded)
	}
	for _, invalid := range []*TopicAvatar{
		nil,
		{Prefix: "nope", Core: "fox"},
		{Prefix: "frost", Core: "nope"},
		{Prefix: "frost", Core: "fox", ProfileImageIndex: AvatarProfileImageCount},
		{Prefix: "frost", Core: "fox", ProfileImageIndex: -1},
	} {
		want := DerivedTopicAvatar("t1")
		if got := NormalizeTopicAvatar("t1", invalid); got == nil || *got != want {
			t.Fatalf("NormalizeTopicAvatar(%+v) = %+v, want the derived %+v", invalid, got, want)
		}
	}
	if got := NormalizeTopicAvatar("", nil); got != nil {
		t.Fatalf("no ID, no avatar: got %+v", got)
	}
}

// The Console puts the slugs into words (avatar-identity.js): it must know every one, and know
// them under the same slugs.
func TestAvatarNamePartsMatchConsole(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	path := filepath.Join(filepath.Dir(file), "..", "..", "web", "console-nsh", "lib", "core", "avatar-identity.js")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	src := string(raw)
	for name, parts := range map[string][]string{"AVATAR_NAME_PREFIXES": AvatarNamePrefixes, "AVATAR_NAME_CORES": AvatarNameCores} {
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
