// Package namesets holds the name sets the agent's helpers are named from: its subagent and coder
// workers (agent/worker.go) and the avatars at work in its topics (internal/taskdomain). Each takes
// one set, and the two never take the same one (the Console's Persona page; agentsettings refuses
// it).
//
// A set is a pool of English names, and a recorded name keeps its set and its index in the pool, so
// every pool only grows: a name is never taken out, renamed or moved. The Console keeps the same
// pools, the same people in the same order in each of its languages
// (web/console-nsh/lib/core/worker-identity.js, rare-names.js).
package namesets

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	Scientists = "scientists"
	Musicians  = "musicians"
	Artists    = "artists"
	// Rare names are built from two parts, a prefix and a core, as a rare item's name in Diablo II
	// is ("Frost Fox"): every prefix with every core.
	Rare = "rare"
)

// Sets lists the sets in the order the Console offers them.
func Sets() []string {
	return []string{Scientists, Musicians, Artists, Rare}
}

// Known reports whether set names a set.
func Known(set string) bool {
	_, ok := pools[set]
	return ok
}

// Normalize returns the set named by value (any case, spaces trimmed), or fallback for a missing or
// unknown one.
func Normalize(value, fallback string) string {
	set := strings.ToLower(strings.TrimSpace(value))
	if Known(set) {
		return set
	}
	return fallback
}

// Pool is the English pool of a set, nil for an unknown one. Callers must not change it.
func Pool(set string) []string {
	return pools[set]
}

// RarePrefixes and RareCores are the parts of the rare names. A rare name's index in its pool is
// prefix*len(RareCores)+core.
var (
	RarePrefixes = []string{
		"amber", "silver", "golden", "crimson", "azure", "jade", "ivory", "ebony",
		"coral", "frost", "ember", "storm", "dawn", "dusk", "moon", "star",
		"river", "cloud", "rain", "snow", "wind", "thunder", "mist", "iron",
	}
	RareCores = []string{
		"fox", "crane", "heron", "wolf", "lynx", "raven", "owl", "hare",
		"otter", "swallow", "moth", "whale", "falcon", "deer", "bear", "tiger",
		"sparrow", "koi", "tortoise", "dragonfly", "kite", "badger", "seal", "wren",
	}
)

// RareParts are the prefix and core of a rare name's index; ok is false out of range.
func RareParts(index int) (prefix, core string, ok bool) {
	if index < 0 || index >= len(RarePrefixes)*len(RareCores) {
		return "", "", false
	}
	return RarePrefixes[index/len(RareCores)], RareCores[index%len(RareCores)], true
}

// RareIndex is the index of the rare name of prefix and core, or -1 for parts the lists do not have.
func RareIndex(prefix, core string) int {
	p, c := partIndex(RarePrefixes, prefix), partIndex(RareCores, core)
	if p < 0 || c < 0 {
		return -1
	}
	return p*len(RareCores) + c
}

func partIndex(parts []string, slug string) int {
	for i, part := range parts {
		if part == slug {
			return i
		}
	}
	return -1
}

// The people's pools. No name is in two of them (nor in the Console's legacy pool of first names,
// which workers carried before the scientists), so a recorded name tells which pool it came from.
var (
	scientists = []string{
		"Einstein", "Curie", "Newton", "Darwin", "Noether", "Galileo", "Turing", "Lovelace",
		"Faraday", "Maxwell", "Bohr", "Planck", "Kepler", "Pasteur", "Mendel", "Hopper",
		"Franklin", "Feynman", "Hubble", "Tesla", "Euler", "Gauss", "Lavoisier", "Mendeleev",
		"Hawking", "Meitner", "Fermi", "Dirac", "Copernicus", "Ramanujan", "Goodall", "Archimedes",
	}
	musicians = []string{
		"Bach", "Mozart", "Beethoven", "Chopin", "Vivaldi", "Handel", "Haydn", "Schubert",
		"Brahms", "Tchaikovsky", "Verdi", "Puccini", "Debussy", "Ravel", "Liszt", "Mahler",
		"Dvořák", "Grieg", "Sibelius", "Stravinsky", "Gershwin", "Ellington", "Armstrong", "Coltrane",
		"Fitzgerald", "Piaf", "Schumann", "Rachmaninoff", "Satie", "Hildegard", "Boulanger", "Sakamoto",
	}
	artists = []string{
		"Leonardo", "Michelangelo", "Raphael", "Rembrandt", "Vermeer", "Van Gogh", "Monet", "Renoir",
		"Cézanne", "Degas", "Picasso", "Matisse", "Kahlo", "Hokusai", "Hiroshige", "Klimt",
		"Dürer", "Botticelli", "Caravaggio", "Goya", "Turner", "O'Keeffe", "Kandinsky", "Mondrian",
		"Magritte", "Dalí", "Miró", "Chagall", "Warhol", "Gentileschi", "Gauguin", "Qi Baishi",
	}
	pools = map[string][]string{
		Scientists: scientists,
		Musicians:  musicians,
		Artists:    artists,
		Rare:       rareNames(),
	}
)

// rareNames is the English rare pool: "Amber Fox", "Amber Crane", …, every prefix with every core.
func rareNames() []string {
	out := make([]string, 0, len(RarePrefixes)*len(RareCores))
	for _, prefix := range RarePrefixes {
		for _, core := range RareCores {
			out = append(out, titleWord(prefix)+" "+titleWord(core))
		}
	}
	return out
}

func titleWord(slug string) string {
	if slug == "" {
		return ""
	}
	return strings.ToUpper(slug[:1]) + slug[1:]
}

// RoleHelperName is what the ordinal-th helper with one role at one time is called, for helpers on
// a role set (internal/rolesets) in place of a name set: the role's name, with "-<n>" from the
// second on ("Builder", "Builder-2"), as a pool's names repeat once the pool has run out.
func RoleHelperName(name string, ordinal int) string {
	name = strings.TrimSpace(name)
	if ordinal <= 1 {
		return name
	}
	return fmt.Sprintf("%s-%d", name, ordinal)
}

// FreeRoleOrdinal is the first ordinal no name in taken has for a role's name: 1 when nobody goes
// by the name, 2 when only "Builder" is taken, and so on.
func FreeRoleOrdinal(name string, taken []string) int {
	name = strings.TrimSpace(name)
	used := map[int]bool{}
	for _, other := range taken {
		other = strings.TrimSpace(other)
		if other == name {
			used[1] = true
			continue
		}
		if rest, ok := strings.CutPrefix(other, name+"-"); ok {
			if n, err := strconv.Atoi(rest); err == nil && n > 1 && strconv.Itoa(n) == rest {
				used[n] = true
			}
		}
	}
	ordinal := 1
	for used[ordinal] {
		ordinal++
	}
	return ordinal
}
