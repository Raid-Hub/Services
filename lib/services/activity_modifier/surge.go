package activity_modifier

import (
	"slices"
	"strings"

	"raidhub/lib/web/bungie"
)

// IsSurge reports whether a modifier definition describes an elemental damage surge.
func IsSurge(name, description string) bool {
	return strings.HasSuffix(name, " Surge") && strings.Contains(description, "outgoing")
}

// UnlistedModifiers returns the modifiers on Master raids that are not known surges or overcharges.
func UnlistedModifiers(milestones map[string]bungie.PublicMilestone, activities map[uint32]Activity) []int64 {
	var unlisted []int64
	for _, milestone := range milestones {
		for _, entry := range milestone.Activities {
			if !activities[entry.ActivityHash].IsMasterRaid {
				continue
			}
			for _, hash := range entry.ModifierHashes {
				if !surgeHashes[hash] && !overchargeHashes[hash] {
					unlisted = append(unlisted, hash)
				}
			}
		}
	}
	slices.Sort(unlisted)
	return slices.Compact(unlisted)
}
