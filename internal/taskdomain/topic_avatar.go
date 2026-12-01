package taskdomain

import (
	"hash/fnv"
	"math/rand/v2"
	"strings"
)

// TopicAvatar is who works in a topic: the avatar of the agent there (docs/agents.md). Its name is
// built from two parts, a prefix and a core, as a rare item's in Diablo II is ("Frost Fox"). The
// parts are slugs: the Console puts them into words in its own language, in that language's order
// (web/console-nsh/lib/core/avatar-identity.js). ProfileImageIndex picks one of the Morph logo's
// colourways, as a worker's does (agent/worker.go).
type TopicAvatar struct {
	Prefix            string `json:"prefix"`
	Core              string `json:"core"`
	ProfileImageIndex int    `json:"profile_image_index"`
}

// AvatarNamePrefixes and AvatarNameCores are the parts an avatar's name is built from. A recorded
// name names its parts, so the lists only grow: a part is never taken out, renamed or moved. The
// Console's word lists have every slug here (avatar-identity.js).
var (
	AvatarNamePrefixes = []string{
		"amber", "silver", "golden", "crimson", "azure", "jade", "ivory", "ebony",
		"coral", "frost", "ember", "storm", "dawn", "dusk", "moon", "star",
		"river", "cloud", "rain", "snow", "wind", "thunder", "mist", "iron",
	}
	AvatarNameCores = []string{
		"fox", "crane", "heron", "wolf", "lynx", "raven", "owl", "hare",
		"otter", "swallow", "moth", "whale", "falcon", "deer", "bear", "tiger",
		"sparrow", "koi", "tortoise", "dragonfly", "kite", "badger", "seal", "wren",
	}
)

// AvatarProfileImageCount is how many colourways of the Morph logo an avatar's picture is drawn
// from: the workers' (agent/worker.go workerProfileImageCount).
const AvatarProfileImageCount = 7

// ValidTopicAvatar reports whether avatar names parts the lists have and a colourway there is.
func ValidTopicAvatar(avatar *TopicAvatar) bool {
	if avatar == nil {
		return false
	}
	return avatarPartIndex(AvatarNamePrefixes, avatar.Prefix) >= 0 &&
		avatarPartIndex(AvatarNameCores, avatar.Core) >= 0 &&
		avatar.ProfileImageIndex >= 0 && avatar.ProfileImageIndex < AvatarProfileImageCount
}

// DerivedTopicAvatar is the avatar of a topic that has none recorded (one from before avatars, or
// one a replay rebuilds without its record): taken from its ID, so it is the same every time.
func DerivedTopicAvatar(topicID string) TopicAvatar {
	h := fnv.New64a()
	_, _ = h.Write([]byte(strings.TrimSpace(topicID)))
	sum := h.Sum64()
	prefixes, cores := uint64(len(AvatarNamePrefixes)), uint64(len(AvatarNameCores))
	return TopicAvatar{
		Prefix:            AvatarNamePrefixes[sum%prefixes],
		Core:              AvatarNameCores[(sum/prefixes)%cores],
		ProfileImageIndex: int((sum / (prefixes * cores)) % AvatarProfileImageCount),
	}
}

// NewTopicAvatar draws the avatar of a new topic: a name no other topic's avatar has while one is
// left (taken lists theirs), and any colourway. With every name taken, a name may repeat.
func NewTopicAvatar(taken []TopicAvatar) TopicAvatar {
	used := make(map[string]bool, len(taken))
	for _, avatar := range taken {
		used[avatarNameKey(avatar.Prefix, avatar.Core)] = true
	}
	free := make([][2]int, 0, len(AvatarNamePrefixes)*len(AvatarNameCores))
	for p, prefix := range AvatarNamePrefixes {
		for c, core := range AvatarNameCores {
			if !used[avatarNameKey(prefix, core)] {
				free = append(free, [2]int{p, c})
			}
		}
	}
	var pick [2]int
	if len(free) > 0 {
		pick = free[rand.IntN(len(free))]
	} else {
		pick = [2]int{rand.IntN(len(AvatarNamePrefixes)), rand.IntN(len(AvatarNameCores))}
	}
	return TopicAvatar{
		Prefix:            AvatarNamePrefixes[pick[0]],
		Core:              AvatarNameCores[pick[1]],
		ProfileImageIndex: rand.IntN(AvatarProfileImageCount),
	}
}

// NormalizeTopicAvatar returns the topic's avatar: the recorded one when it is valid, else the one
// its ID gives.
func NormalizeTopicAvatar(topicID string, avatar *TopicAvatar) *TopicAvatar {
	if ValidTopicAvatar(avatar) {
		out := *avatar
		return &out
	}
	if strings.TrimSpace(topicID) == "" {
		return nil
	}
	derived := DerivedTopicAvatar(topicID)
	return &derived
}

func avatarPartIndex(parts []string, slug string) int {
	for i, part := range parts {
		if part == slug {
			return i
		}
	}
	return -1
}

func avatarNameKey(prefix, core string) string {
	return prefix + "/" + core
}
