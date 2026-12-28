package taskdomain

import (
	"hash/fnv"
	"math/rand/v2"
	"strconv"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/namesets"
)

// TopicAvatar is who works in a topic: the avatar of the agent there (docs/arch/agents.md). Its name
// comes from a name set (internal/namesets), the one the avatars take (avatars.name_set), and is
// recorded as the set and the name's index in it: the Console puts it into words in its own language.
// A rare name ("Frost Fox", built from two parts as a rare item's in Diablo II is) records its two
// parts too, prefix and core; an avatar recorded before name sets has those alone. ProfileImageIndex
// picks one of the Morph logo's colourways, as a worker's does (agent/worker.go).
//
// An avatar on a role set (internal/rolesets, avatars.role_set) took a role in place of a name: it
// records the role set, the role's ID and the name it goes by (the role's, with "-<n>" for the n-th
// avatar with the role at work at one time), and none of the name set's fields. The record is what
// the avatar shows from then on: editing or deleting the set changes nothing of it.
type TopicAvatar struct {
	NameSet   string `json:"name_set,omitempty"`
	NameIndex *int   `json:"name_index,omitempty"`
	Prefix    string `json:"prefix,omitempty"`
	Core      string `json:"core,omitempty"`
	RoleSet   string `json:"role_set,omitempty"`
	Role      string `json:"role,omitempty"`
	Name      string `json:"name,omitempty"`
	// RoleGiven says the topic was started with an explicit role assignment (rather than taking
	// the global avatar role set's first role by default). Only an explicitly assigned role
	// constrains the topic's tool allowlist.
	RoleGiven         bool `json:"role_given,omitempty"`
	ProfileImageIndex int  `json:"profile_image_index"`
}

// AvatarRole is a role an avatar can take: its ID and the name the avatar goes by.
type AvatarRole struct {
	ID   string
	Name string
}

// AvatarRoleSet is the role set the avatars are on.
type AvatarRoleSet struct {
	ID    string
	Roles []AvatarRole
}

// Role is the set's role with id, or its first role for an ID it does not have: an avatar nobody
// chose a role for (one a schedule, a heartbeat, a webhook, a neighbor or a person starts) takes the
// first.
func (s *AvatarRoleSet) Role(id string) (AvatarRole, bool) {
	if s == nil || len(s.Roles) == 0 {
		return AvatarRole{}, false
	}
	id = strings.TrimSpace(id)
	for _, role := range s.Roles {
		if role.ID == id {
			return role, true
		}
	}
	return s.Roles[0], true
}

// HasRole reports whether avatar took a role.
func (a TopicAvatar) HasRole() bool {
	return strings.TrimSpace(a.Role) != "" && strings.TrimSpace(a.Name) != ""
}

// NewRoleTopicAvatar is the avatar of a new topic that takes role from the set with setID. working
// lists the avatars at work now: while one of them goes by the role's name, the new one is told
// apart from it with "-2", then "-3".
func NewRoleTopicAvatar(working []TopicAvatar, setID string, role AvatarRole) TopicAvatar {
	names := make([]string, 0, len(working))
	for _, avatar := range working {
		if avatar.HasRole() {
			names = append(names, avatar.Name)
		}
	}
	name := namesets.RoleHelperName(role.Name, namesets.FreeRoleOrdinal(role.Name, names))
	return TopicAvatar{
		RoleSet:           strings.TrimSpace(setID),
		Role:              strings.TrimSpace(role.ID),
		Name:              name,
		ProfileImageIndex: rand.IntN(AvatarProfileImageCount),
	}
}

// DefaultAvatarNameSet is the set avatars take unless the owner picks another: the rare names, which
// were the avatars' only names before sets.
const DefaultAvatarNameSet = namesets.Rare

// AvatarNamePrefixes and AvatarNameCores are the parts of the rare names (namesets.RarePrefixes,
// RareCores).
var (
	AvatarNamePrefixes = namesets.RarePrefixes
	AvatarNameCores    = namesets.RareCores
)

// AvatarProfileImageCount is how many colourways of the Morph logo an avatar's picture is drawn
// from: the workers' (agent/worker.go workerProfileImageCount).
const AvatarProfileImageCount = 7

// NormalizeAvatarNameSet returns the set named by value, or the avatars' default for a missing or
// unknown one.
func NormalizeAvatarNameSet(value string) string {
	return namesets.Normalize(value, DefaultAvatarNameSet)
}

// avatarName is the avatar's set and the index of its name there, or ok false for one that names
// nothing in the sets.
func avatarName(avatar TopicAvatar) (set string, index int, ok bool) {
	set = strings.TrimSpace(avatar.NameSet)
	if set == "" || set == namesets.Rare {
		if index = namesets.RareIndex(avatar.Prefix, avatar.Core); index >= 0 {
			return namesets.Rare, index, true
		}
		if set == "" {
			return "", 0, false
		}
	}
	if !namesets.Known(set) || avatar.NameIndex == nil {
		return "", 0, false
	}
	index = *avatar.NameIndex
	if index < 0 || index >= len(namesets.Pool(set)) {
		return "", 0, false
	}
	return set, index, true
}

// ValidTopicAvatar reports whether avatar names a name in the sets and a colourway there is.
func ValidTopicAvatar(avatar *TopicAvatar) bool {
	if avatar == nil {
		return false
	}
	if avatar.ProfileImageIndex < 0 || avatar.ProfileImageIndex >= AvatarProfileImageCount {
		return false
	}
	if avatar.HasRole() {
		return true
	}
	_, _, ok := avatarName(*avatar)
	return ok
}

// avatarOf is the avatar of the name at index in set, recorded in full: the set, the index, and a
// rare name's parts.
func avatarOf(set string, index, profileImageIndex int) TopicAvatar {
	avatar := TopicAvatar{NameSet: set, NameIndex: &index, ProfileImageIndex: profileImageIndex}
	if set == namesets.Rare {
		avatar.Prefix, avatar.Core, _ = namesets.RareParts(index)
	}
	return avatar
}

// DerivedTopicAvatar is the avatar of a topic that has none recorded (one from before avatars, or
// one a replay rebuilds without its record): a rare name taken from its ID, the same every time.
func DerivedTopicAvatar(topicID string) TopicAvatar {
	h := fnv.New64a()
	_, _ = h.Write([]byte(strings.TrimSpace(topicID)))
	sum := h.Sum64()
	prefixes, cores := uint64(len(AvatarNamePrefixes)), uint64(len(AvatarNameCores))
	index := int(sum%prefixes)*len(AvatarNameCores) + int((sum/prefixes)%cores)
	return avatarOf(namesets.Rare, index, int((sum/(prefixes*cores))%AvatarProfileImageCount))
}

// NewTopicAvatar draws the avatar of a new topic from set: a name no other topic's avatar has while
// one is left (taken lists theirs), and any colourway. With every name of the set taken, a name may
// repeat.
func NewTopicAvatar(taken []TopicAvatar, set string) TopicAvatar {
	set = NormalizeAvatarNameSet(set)
	used := make(map[string]bool, len(taken))
	for _, avatar := range taken {
		if takenSet, index, ok := avatarName(avatar); ok {
			used[avatarNameKey(takenSet, index)] = true
		}
	}
	size := len(namesets.Pool(set))
	free := make([]int, 0, size)
	for index := range size {
		if !used[avatarNameKey(set, index)] {
			free = append(free, index)
		}
	}
	index := rand.IntN(size)
	if len(free) > 0 {
		index = free[rand.IntN(len(free))]
	}
	return avatarOf(set, index, rand.IntN(AvatarProfileImageCount))
}

// NormalizeTopicAvatar returns the topic's avatar: the recorded one when it is valid (a rare one
// recorded before sets gets its set and index), else the one its ID gives.
func NormalizeTopicAvatar(topicID string, avatar *TopicAvatar) *TopicAvatar {
	if ValidTopicAvatar(avatar) {
		if avatar.HasRole() {
			return &TopicAvatar{
				RoleSet:           strings.TrimSpace(avatar.RoleSet),
				Role:              strings.TrimSpace(avatar.Role),
				Name:              strings.TrimSpace(avatar.Name),
				RoleGiven:         avatar.RoleGiven,
				ProfileImageIndex: avatar.ProfileImageIndex,
			}
		}
		set, index, _ := avatarName(*avatar)
		out := avatarOf(set, index, avatar.ProfileImageIndex)
		return &out
	}
	if strings.TrimSpace(topicID) == "" {
		return nil
	}
	derived := DerivedTopicAvatar(topicID)
	return &derived
}

func avatarNameKey(set string, index int) string {
	return set + "/" + strconv.Itoa(index)
}

// SameTopicAvatar reports whether a and b name the same name, with the same colourway.
func SameTopicAvatar(a, b TopicAvatar) bool {
	if a.HasRole() || b.HasRole() {
		return a.HasRole() && b.HasRole() && strings.TrimSpace(a.RoleSet) == strings.TrimSpace(b.RoleSet) &&
			strings.TrimSpace(a.Role) == strings.TrimSpace(b.Role) && strings.TrimSpace(a.Name) == strings.TrimSpace(b.Name) &&
			a.ProfileImageIndex == b.ProfileImageIndex
	}
	setA, indexA, okA := avatarName(a)
	setB, indexB, okB := avatarName(b)
	return okA && okB && setA == setB && indexA == indexB && a.ProfileImageIndex == b.ProfileImageIndex
}
