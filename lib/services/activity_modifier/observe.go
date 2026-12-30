package activity_modifier

import (
	"cmp"
	"slices"

	"raidhub/lib/web/bungie"
)

var surgeHashes = map[int64]bool{
	2691200658: true, // Arc
	426976067:  true, // Solar
	3196075844: true, // Void
	3809788899: true, // Stasis
	3810297122: true, // Strand
}

type Activity struct {
	Key
	IsMasterRaid bool
}

// Observe returns the surges of each Master raid in the milestones, and the hashes
// that carry surges but are missing from the activity definitions.
func Observe(milestones map[string]bungie.PublicMilestone, activities map[uint32]Activity) ([]Observation, []uint32) {
	byKey := map[Key]Observation{}
	var unknown []uint32
	for _, milestone := range milestones {
		for _, entry := range milestone.Activities {
			var surges []int64
			for _, hash := range entry.ModifierHashes {
				if surgeHashes[hash] {
					surges = append(surges, hash)
				}
			}
			if len(surges) == 0 {
				continue
			}
			activity, ok := activities[entry.ActivityHash]
			if !ok {
				unknown = append(unknown, entry.ActivityHash)
				continue
			}
			if !activity.IsMasterRaid {
				continue
			}
			slices.Sort(surges)
			byKey[activity.Key] = Observation{Key: activity.Key, Hashes: slices.Compact(surges), EndsAt: milestone.EndDate}
		}
	}

	observations := make([]Observation, 0, len(byKey))
	for _, observation := range byKey {
		observations = append(observations, observation)
	}
	slices.SortFunc(observations, func(a, b Observation) int {
		return cmp.Or(cmp.Compare(a.ActivityID, b.ActivityID), cmp.Compare(a.VersionID, b.VersionID))
	})
	slices.Sort(unknown)
	return observations, slices.Compact(unknown)
}
