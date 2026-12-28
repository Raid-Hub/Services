package main

import "testing"

func mountaintop(hash uint32, release int, holofoil bool) weaponVariant {
	return weaponVariant{Hash: hash, Name: "The Mountaintop", Element: 1, Slot: 1, WeaponType: "23", Release: release, Holofoil: holofoil}
}

func TestCanonicalWeaponHashes(t *testing.T) {
	tests := []struct {
		name     string
		variants []weaponVariant
		want     uint32
	}{
		{"a newer holofoil never stands for the weapon", []weaponVariant{mountaintop(1, 970, true), mountaintop(2, 410, false)}, 2},
		{"the newest release wins over a lower hash", []weaponVariant{mountaintop(1, 410, false), mountaintop(2, 970, false)}, 2},
		{"the same release falls back to the lowest hash", []weaponVariant{mountaintop(9, 730, false), mountaintop(3, 730, false)}, 3},
	}
	for _, test := range tests {
		canonical := canonicalWeaponHashes(test.variants)
		for _, variant := range test.variants {
			if canonical[variant.Hash] != test.want {
				t.Errorf("%s: hash %d points to %d, want %d", test.name, variant.Hash, canonical[variant.Hash], test.want)
			}
		}
	}
}

func TestCanonicalWeaponHashesKeepsDifferentWeaponsApart(t *testing.T) {
	solar := weaponVariant{Hash: 1, Name: "Zephyr", Element: 3, Slot: 1, WeaponType: "18"}
	void := weaponVariant{Hash: 2, Name: "Zephyr", Element: 4, Slot: 1, WeaponType: "18"}
	unnamed := []weaponVariant{{Hash: 3}, {Hash: 4}}

	canonical := canonicalWeaponHashes(append(unnamed, solar, void))

	for hash, got := range canonical {
		if got != hash {
			t.Errorf("hash %d was merged into %d", hash, got)
		}
	}
}

func TestReleaseNumberReadsTheReleaseTrait(t *testing.T) {
	got, err := releaseNumber(`["item.weapon.grenade_launcher","releases.v970.core"]`)
	if err != nil || got != 970 {
		t.Errorf("got %d, %v; want 970", got, err)
	}
}
