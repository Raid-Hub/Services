package activity_modifier

import (
	"testing"
	"time"
)

const (
	arc    = int64(2691200658)
	solar  = int64(426976067)
	strand = int64(3810297122)
)

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestPlan(t *testing.T) {
	reset := at("2026-12-29T17:00:00Z")
	nextReset := at("2027-01-05T17:00:00Z")
	current := &Range{StartsAt: at("2026-12-22T17:00:00Z"), EndsAt: reset, Hashes: []int64{arc, strand}}

	cases := []struct {
		name   string
		latest *Range
		seen   []int64
		endsAt time.Time
		now    string
		want   Step
	}{
		{"first sighting dates from the last reset", nil, []int64{arc, strand}, reset, "2026-12-25T10:03:00Z",
			Step{Action: Open, Boundary: at("2026-12-22T17:00:00Z")}},
		{"first sighting before the Tuesday reset dates from the week before", nil, []int64{arc, strand}, reset, "2026-12-29T16:03:00Z",
			Step{Action: Open, Boundary: at("2026-12-22T17:00:00Z")}},
		{"same set mid-week writes nothing", current, []int64{strand, arc}, reset, "2026-12-25T10:03:00Z",
			Step{Action: Keep}},
		{"same set after a normal reset extends", current, []int64{arc, strand}, nextReset, "2026-12-29T17:03:00Z",
			Step{Action: Extend, Boundary: reset}},
		{"same set 24 hours after expiry extends", current, []int64{arc, strand}, nextReset, "2026-12-30T17:03:00Z",
			Step{Action: Extend, Boundary: at("2026-12-30T17:00:00Z")}},
		{"same set 25 hours after expiry opens from the reset", current, []int64{arc, strand}, nextReset, "2026-12-30T18:03:00Z",
			Step{Action: Open, Boundary: reset}},
		{"a missed week stays empty", current, []int64{arc, strand}, at("2027-01-12T17:00:00Z"), "2027-01-07T10:03:00Z",
			Step{Action: Open, Boundary: nextReset}},
		{"mid-week change closes and opens", current, []int64{solar, strand}, reset, "2026-12-28T13:03:00Z",
			Step{Action: CloseAndOpen, Boundary: at("2026-12-28T13:00:00Z")}},
		{"new set after expiry leaves the old range alone", current, []int64{solar, strand}, nextReset, "2026-12-29T19:03:00Z",
			Step{Action: Open, Boundary: reset}},
		{"second change in the starting hour replaces", current, []int64{solar, strand}, reset, "2026-12-22T17:40:00Z",
			Step{Action: Replace, Boundary: at("2026-12-22T17:00:00Z")}},
		{"response still showing the finished week writes nothing", current, []int64{solar, strand}, reset, "2026-12-29T17:03:00Z",
			Step{Action: Keep}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Plan(c.latest, Observation{Hashes: c.seen, EndsAt: c.endsAt}, at(c.now))
			if got.Action != c.want.Action || (c.want.Action != Keep && !got.Boundary.Equal(c.want.Boundary)) {
				t.Fatalf("got %+v, want %+v", got, c.want)
			}
		})
	}
}
