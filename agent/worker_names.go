package agent

import "github.com/quailyquaily/mistermorph/internal/namesets"

// The worker name sets: which pool new subagent and coder workers are named from
// (internal/namesets, shared with the avatars at work in topics, which take another set). A task
// takes the set when it starts and records it with every worker (WorkerMetadata.NameSet) and in its
// approval pause, so changing the preference never renames a worker already named, nor mixes sets
// within a task.
const (
	WorkerNameSetScientists = namesets.Scientists
	WorkerNameSetMusicians  = namesets.Musicians
	WorkerNameSetArtists    = namesets.Artists
	// WorkerNameSetRare names workers as rare items are named in Diablo II ("Frost Fox").
	WorkerNameSetRare = namesets.Rare
	// DefaultWorkerNameSet is the set workers were named from before sets existed.
	DefaultWorkerNameSet = WorkerNameSetScientists
)

// WorkerNameSets lists the sets in the order the Console offers them.
func WorkerNameSets() []string {
	return namesets.Sets()
}

// NormalizeWorkerNameSet returns the set named by value, or the default for a missing or
// unknown one.
func NormalizeWorkerNameSet(value string) string {
	return namesets.Normalize(value, DefaultWorkerNameSet)
}

// workerNames is the scientist pool, the only one before name sets existed.
var workerNames = namesets.Pool(namesets.Scientists)

// workerNamePool is the English pool of a normalized set.
func workerNamePool(set string) []string {
	return namesets.Pool(NormalizeWorkerNameSet(set))
}
