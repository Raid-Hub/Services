package activity_modifier

import (
	"cmp"
	"fmt"
	"slices"
	"time"
)

// SpreadToMasterRaids gives every Master raid the surges of the featured ones. Bungie's milestones
// list only featured raids, while every Master raid can be played and shares the week's surges.
// Ranges end at the next surge flip rather than at the milestone's reset.
func SpreadToMasterRaids(featured []Observation, activities map[uint32]Activity, now time.Time) ([]Observation, error) {
	current := slices.DeleteFunc(slices.Clone(featured), func(o Observation) bool { return !o.EndsAt.After(now) })
	if len(current) == 0 {
		return nil, nil
	}
	week := current[0]
	for _, observation := range current[1:] {
		if !sameSet(week.Hashes, observation.Hashes) {
			return nil, fmt.Errorf("featured master raids disagree on surges: activity %d has %v, activity %d has %v",
				week.ActivityID, week.Hashes, observation.ActivityID, observation.Hashes)
		}
	}
	end := lastFlip(now).AddDate(0, 0, 7)

	keys := []Key{}
	for _, activity := range activities {
		if activity.IsMasterRaid {
			keys = append(keys, activity.Key)
		}
	}
	slices.SortFunc(keys, func(a, b Key) int {
		return cmp.Or(cmp.Compare(a.ActivityID, b.ActivityID), cmp.Compare(a.VersionID, b.VersionID))
	})

	observations := []Observation{}
	for _, key := range slices.Compact(keys) {
		observations = append(observations, Observation{Key: key, Hashes: week.Hashes, EndsAt: end})
	}
	return observations, nil
}
