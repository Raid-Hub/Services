package activity_modifier

import (
	"fmt"
	"slices"
	"strings"
)

var overchargeHashes = map[int64]bool{
	95459596:   true, // Rocket Launcher
	795009574:  true, // Machine Gun
	1282934989: true, // Sniper Rifle
	1326581064: true, // Sword
	2178457119: true, // Trace Rifle
	2626834038: true, // Fusion Rifle
	2743796883: true, // Glaive
	3132780533: true, // Shotgun
	3320777106: true, // Linear Fusion Rifle
	3758645512: true, // Grenade Launcher
}

// IsOvercharge reports whether a modifier definition describes an overcharged weapon type.
func IsOvercharge(name string) bool {
	return strings.HasPrefix(name, "Overcharged ")
}

// Overcharge picks a raid's overcharged weapon from the modifier lists of its activities.
// listed is how many weapons the lists name. The hash is zero unless that is exactly one,
// since a list naming several does not say which applies.
func Overcharge(lists [][]int64) (hash int64, listed int, err error) {
	var found []int64
	for _, list := range lists {
		var weapons []int64
		for _, modifier := range list {
			if overchargeHashes[modifier] {
				weapons = append(weapons, modifier)
			}
		}
		if len(weapons) == 0 {
			continue
		}
		slices.Sort(weapons)
		weapons = slices.Compact(weapons)
		if found != nil && !slices.Equal(found, weapons) {
			return 0, 0, fmt.Errorf("activities disagree on the overcharged weapon: %v and %v", found, weapons)
		}
		found = weapons
	}
	if len(found) == 1 {
		return found[0], 1, nil
	}
	return 0, len(found), nil
}

// AddOvercharges adds each raid's own overcharged weapon to its observation.
func AddOvercharges(observations []Observation, overcharges map[Key]int64) []Observation {
	result := slices.Clone(observations)
	for i, observation := range result {
		if hash := overcharges[observation.Key]; hash != 0 {
			hashes := append(slices.Clone(observation.Hashes), hash)
			slices.Sort(hashes)
			result[i].Hashes = hashes
		}
	}
	return result
}

// onlyAddsOvercharge reports whether seen is the stored set plus an overcharge the stored set lacks.
func onlyAddsOvercharge(stored, seen []int64) bool {
	if slices.ContainsFunc(stored, func(hash int64) bool { return overchargeHashes[hash] }) {
		return false
	}
	added := slices.DeleteFunc(slices.Clone(seen), func(hash int64) bool { return overchargeHashes[hash] })
	return len(added) < len(seen) && sameSet(stored, added)
}
