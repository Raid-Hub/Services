package activity_modifier

import (
	"reflect"
	"testing"

	"raidhub/lib/web/bungie"
)

func TestIsSurge(t *testing.T) {
	cases := []struct {
		name, description string
		want              bool
	}{
		{"Stasis Surge", "{var:2189146210}% increase to outgoing Stasis damage.", true},
		{"Prismatic Surge", "{var:2189146210}% bonus to outgoing Prismatic damage.", true},
		{"Daodan Surge", "Melee abilities deal more damage and recharge much faster.", false},
		{"Accelerator: Heavy Surge", "Increases Heavy weapon damage and ammo drops.", false},
		{"Overcharged Fusion Rifle", "{var:1027206613}% bonus to Fusion Rifle damage.", false},
	}
	for _, c := range cases {
		if got := IsSurge(c.name, c.description); got != c.want {
			t.Errorf("IsSurge(%q) = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestUnlistedModifiersOnMasterRaids(t *testing.T) {
	milestones := map[string]bungie.PublicMilestone{"1": {Activities: []bungie.MilestoneActivity{
		{ActivityHash: 100, ModifierHashes: []int64{solar, 9, 7}},
		{ActivityHash: 101, ModifierHashes: []int64{7}},
		{ActivityHash: 200, ModifierHashes: []int64{5}},
	}}}
	activities := map[uint32]Activity{100: {IsMasterRaid: true}, 101: {IsMasterRaid: true}, 200: {}}

	got := UnlistedModifiers(milestones, activities)

	if want := []int64{7, 9}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
