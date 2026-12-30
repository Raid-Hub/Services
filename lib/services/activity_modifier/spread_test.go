package activity_modifier

import (
	"reflect"
	"testing"
)

var masterDefinitions = map[uint32]Activity{
	100: {Key: Key{ActivityID: 14, VersionID: 4}, IsMasterRaid: true},
	101: {Key: Key{ActivityID: 14, VersionID: 4}, IsMasterRaid: true},
	200: {Key: Key{ActivityID: 14, VersionID: 1}},
	300: {Key: Key{ActivityID: 10, VersionID: 4}, IsMasterRaid: true},
	400: {Key: Key{ActivityID: 9, VersionID: 4}, IsMasterRaid: true},
	500: {Key: Key{ActivityID: 15, VersionID: 1}},
}

func TestSpreadGivesEveryMasterRaidTheFeaturedSurges(t *testing.T) {
	reset := at("2027-01-05T17:00:00Z")
	featured := []Observation{
		{Key: Key{ActivityID: 10, VersionID: 4}, Hashes: []int64{solar, strand}, EndsAt: reset},
		{Key: Key{ActivityID: 14, VersionID: 4}, Hashes: []int64{solar, strand}, EndsAt: reset},
	}

	got, err := SpreadToMasterRaids(featured, masterDefinitions, at("2026-12-30T10:03:00Z"))

	end := at("2027-01-05T00:00:00Z")
	want := []Observation{
		{Key: Key{ActivityID: 9, VersionID: 4}, Hashes: []int64{solar, strand}, EndsAt: end},
		{Key: Key{ActivityID: 10, VersionID: 4}, Hashes: []int64{solar, strand}, EndsAt: end},
		{Key: Key{ActivityID: 14, VersionID: 4}, Hashes: []int64{solar, strand}, EndsAt: end},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v; want %+v", got, err, want)
	}
}

// Between 00:00 and 17:00 on Tuesday the milestones still end that afternoon but carry the new surges.
func TestSpreadEndsTheSurgeWeekOnTheFollowingTuesday(t *testing.T) {
	featured := []Observation{{Key: Key{ActivityID: 10, VersionID: 4}, Hashes: []int64{solar}, EndsAt: at("2027-01-05T17:00:00Z")}}

	got, err := SpreadToMasterRaids(featured, masterDefinitions, at("2027-01-05T00:03:00Z"))

	if err != nil || len(got) == 0 || !got[0].EndsAt.Equal(at("2027-01-12T00:00:00Z")) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestSpreadRefusesToGuessWhenFeaturedRaidsDisagree(t *testing.T) {
	reset := at("2027-01-05T17:00:00Z")
	featured := []Observation{
		{Key: Key{ActivityID: 10, VersionID: 4}, Hashes: []int64{solar, strand}, EndsAt: reset},
		{Key: Key{ActivityID: 14, VersionID: 4}, Hashes: []int64{arc, strand}, EndsAt: reset},
	}

	got, err := SpreadToMasterRaids(featured, masterDefinitions, at("2026-12-30T10:03:00Z"))

	if err == nil || got != nil {
		t.Fatalf("got %+v, %v; want only an error", got, err)
	}
}

func TestSpreadWritesNothingFromMilestonesThatAlreadyEnded(t *testing.T) {
	featured := []Observation{{Key: Key{ActivityID: 10, VersionID: 4}, Hashes: []int64{solar}, EndsAt: at("2027-01-05T17:00:00Z")}}

	got, err := SpreadToMasterRaids(featured, masterDefinitions, at("2027-01-05T17:03:00Z"))

	if err != nil || len(got) != 0 {
		t.Fatalf("got %+v, %v; want nothing", got, err)
	}
}
