package main

import (
	"encoding/json"
	"regexp"
	"strconv"
)

// weaponVariant is what decides which hash stands for all variants of one weapon
type weaponVariant struct {
	Hash       uint32
	Name       string
	Element    uint8
	Slot       uint32
	WeaponType string
	Holofoil   bool
	Release    int
}

type weaponGroup struct {
	name       string
	element    uint8
	slot       uint32
	weaponType string
}

func (w weaponVariant) group() weaponGroup {
	return weaponGroup{w.Name, w.Element, w.Slot, w.WeaponType}
}

// preferredOver reports whether w should represent its group instead of other
func (w weaponVariant) preferredOver(other weaponVariant) bool {
	if w.Holofoil != other.Holofoil {
		return !w.Holofoil
	}
	if w.Release != other.Release {
		return w.Release > other.Release
	}
	return w.Hash < other.Hash
}

// canonicalWeaponHashes maps every weapon hash to the hash that represents it. Unnamed weapons represent themselves.
func canonicalWeaponHashes(weapons []weaponVariant) map[uint32]uint32 {
	best := make(map[weaponGroup]weaponVariant)
	for _, w := range weapons {
		if current, ok := best[w.group()]; !ok || w.preferredOver(current) {
			best[w.group()] = w
		}
	}

	canonical := make(map[uint32]uint32, len(weapons))
	for _, w := range weapons {
		if w.Name == "" {
			canonical[w.Hash] = w.Hash
		} else {
			canonical[w.Hash] = best[w.group()].Hash
		}
	}
	return canonical
}

var releaseTrait = regexp.MustCompile(`^releases\.v(\d+)\.`)

// releaseNumber reads the newest releases.vNNN.* entry from a JSON array of trait ids, or 0 when there is none
func releaseNumber(traitIds string) (int, error) {
	var traits []string
	if err := json.Unmarshal([]byte(traitIds), &traits); err != nil {
		return 0, err
	}
	release := 0
	for _, trait := range traits {
		if match := releaseTrait.FindStringSubmatch(trait); match != nil {
			number, err := strconv.Atoi(match[1])
			if err != nil {
				return 0, err
			}
			release = max(release, number)
		}
	}
	return release, nil
}
