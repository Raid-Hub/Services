package activity_modifier

import (
	"reflect"
	"testing"
	"time"
)

const (
	rocket = int64(95459596)
	fusion = int64(2626834038)
	glaive = int64(2743796883)
)

func TestOvercharge(t *testing.T) {
	cases := []struct {
		name    string
		lists   [][]int64
		hash    int64
		listed  int
		wantErr bool
	}{
		{"the one weapon a definition lists", [][]int64{{solar, rocket}, {solar}}, rocket, 1, false},
		{"nothing listed", [][]int64{{solar}, nil}, 0, 0, false},
		{"several on one definition leaves it unrecorded", [][]int64{{fusion, glaive}}, 0, 2, false},
		{"definitions that contradict each other", [][]int64{{fusion}, {rocket}}, 0, 0, true},
	}
	for _, c := range cases {
		hash, listed, err := Overcharge(c.lists)
		if hash != c.hash || listed != c.listed || (err != nil) != c.wantErr {
			t.Errorf("%s: got %d, %d, %v", c.name, hash, listed, err)
		}
	}
}

func TestAddOverchargesGivesEachRaidItsOwnWeapon(t *testing.T) {
	shared := []int64{solar, strand}
	observations := []Observation{
		{Key: Key{ActivityID: 9, VersionID: 4}, Hashes: shared},
		{Key: Key{ActivityID: 13, VersionID: 4}, Hashes: shared},
	}

	got := AddOvercharges(observations, map[Key]int64{{ActivityID: 9, VersionID: 4}: rocket})

	want := [][]int64{{rocket, solar, strand}, {solar, strand}}
	if !reflect.DeepEqual([][]int64{got[0].Hashes, got[1].Hashes}, want) || !reflect.DeepEqual(shared, []int64{solar, strand}) {
		t.Fatalf("got %v and %v, shared %v", got[0].Hashes, got[1].Hashes, shared)
	}
}

// A range stored before overcharges were recorded must not be split part way through the week.
func TestPlanAddsAnOverchargeToTheStoredRange(t *testing.T) {
	stored := &Range{StartsAt: at("2026-12-29T00:00:00Z"), EndsAt: at("2027-01-05T00:00:00Z"), Hashes: []int64{solar, strand}}
	seen := Observation{Hashes: []int64{rocket, solar, strand}, EndsAt: stored.EndsAt}
	now, _ := time.Parse(time.RFC3339, "2026-12-30T10:03:00Z")

	if step := Plan(stored, seen, now); step.Action != Replace {
		t.Fatalf("got %s", step.Action)
	}
}

func TestPlanOpensANewRangeWhenTheOverchargeItselfChanges(t *testing.T) {
	stored := &Range{StartsAt: at("2026-12-29T00:00:00Z"), EndsAt: at("2027-01-05T00:00:00Z"), Hashes: []int64{fusion, solar}}
	seen := Observation{Hashes: []int64{rocket, solar}, EndsAt: stored.EndsAt}

	if step := Plan(stored, seen, at("2026-12-30T10:03:00Z")); step.Action != CloseAndOpen {
		t.Fatalf("got %s", step.Action)
	}
}
