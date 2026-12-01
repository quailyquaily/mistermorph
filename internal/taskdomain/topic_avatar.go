package taskdomain

import (
	"hash/fnv"
	"math/rand/v2"
	"strconv"
	"strings"

	"github.com/quailyquaily/mistermorph/internal/namesets"
)

// TopicAvatar is who works in a topic: the avatar of the agent there (docs/agents.md). Its name
// comes from a name set (internal/namesets), the one the avatars take (avatars.name_set), and is
// recorded as the set and the name's index in it: the Console puts it into words in its own language.
// A rare name ("Frost Fox", built from two parts as a rare item's in Diablo II is) records its two
// parts too, prefix and core; an avatar recorded before name sets has those alone. ProfileImageIndex
// picks one of the Morph logo's colourways, as a worker's does (agent/worker.go).
type TopicAvatar struct {
	NameSet           string `json:"name_set,omitempty"`
	NameIndex         *int   `json:"name_index,omitempty"`
	Prefix            string `json:"prefix,omitempty"`
	Core              string `json:"core,omitempty"`
	ProfileImageIndex int    `json:"profile_image_index"`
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
	_, _, ok := avatarName(*avatar)
	return ok && avatar.ProfileImageIndex >= 0 && avatar.ProfileImageIndex < AvatarProfileImageCount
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
	setA, indexA, okA := avatarName(a)
	setB, indexB, okB := avatarName(b)
	return okA && okB && setA == setB && indexA == indexB && a.ProfileImageIndex == b.ProfileImageIndex
}
