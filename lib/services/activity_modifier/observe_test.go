package activity_modifier

import (
	"reflect"
	"testing"

	"raidhub/lib/web/bungie"
)

func TestObserveKeepsOnlySurgesOnMasterRaids(t *testing.T) {
	reset := at("2027-01-05T17:00:00Z")
	milestones := map[string]bungie.PublicMilestone{
		"1": {EndDate: reset, Activities: []bungie.MilestoneActivity{
			{ActivityHash: 100, ModifierHashes: []int64{1783825372, strand, solar}},
			{ActivityHash: 200, ModifierHashes: []int64{arc}},
		}},
		"2": {EndDate: reset, Activities: []bungie.MilestoneActivity{
			{ActivityHash: 300, ModifierHashes: []int64{arc}},
			{ActivityHash: 400, ModifierHashes: []int64{1783825372}},
		}},
	}
	// 200 is a known non-Master activity, 300 is unknown to the definitions.
	activities := map[uint32]Activity{
		100: {Key: Key{ActivityID: 14, VersionID: 4}, IsMasterRaid: true},
		200: {Key: Key{ActivityID: 14, VersionID: 1}},
		400: {Key: Key{ActivityID: 10, VersionID: 4}, IsMasterRaid: true},
	}

	got, unknown := Observe(milestones, activities)

	want := []Observation{{Key: Key{ActivityID: 14, VersionID: 4}, Hashes: []int64{solar, strand}, EndsAt: reset}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("observations = %+v, want %+v", got, want)
	}
	if !reflect.DeepEqual(unknown, []uint32{300}) {
		t.Fatalf("unknown = %v, want [300]", unknown)
	}
}
