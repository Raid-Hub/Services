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
	reset := at("2026-12-29T00:00:00Z")
	nextReset := at("2027-01-05T00:00:00Z")
	current := &Range{StartsAt: at("2026-12-22T00:00:00Z"), EndsAt: reset, Hashes: []int64{arc, strand}}
	// Stored while ranges still followed the 17:00 reset.
	afternoon := &Range{StartsAt: at("2026-12-29T17:00:00Z"), EndsAt: at("2027-01-05T17:00:00Z"), Hashes: []int64{solar, strand}}

	cases := []struct {
		name   string
		latest *Range
		seen   []int64
		endsAt time.Time
		now    string
		want   Step
	}{
		{"first sighting dates from Tuesday 00:00", nil, []int64{arc, strand}, reset, "2026-12-25T10:03:00Z",
			Step{Action: Open, Boundary: at("2026-12-22T00:00:00Z")}},
		{"first sighting late on Monday dates from the week before", nil, []int64{arc, strand}, reset, "2026-12-28T23:03:00Z",
			Step{Action: Open, Boundary: at("2026-12-22T00:00:00Z")}},
		{"same set mid-week writes nothing", current, []int64{strand, arc}, reset, "2026-12-25T10:03:00Z",
			Step{Action: Keep}},
		{"same set after a normal flip extends", current, []int64{arc, strand}, nextReset, "2026-12-29T00:03:00Z",
			Step{Action: Extend, Boundary: reset}},
		{"same set 24 hours after expiry extends", current, []int64{arc, strand}, nextReset, "2026-12-30T00:03:00Z",
			Step{Action: Extend, Boundary: at("2026-12-30T00:00:00Z")}},
		{"same set 25 hours after expiry opens from the flip", current, []int64{arc, strand}, nextReset, "2026-12-30T01:03:00Z",
			Step{Action: Open, Boundary: reset}},
		{"a missed week stays empty", current, []int64{arc, strand}, at("2027-01-12T00:00:00Z"), "2027-01-07T10:03:00Z",
			Step{Action: Open, Boundary: nextReset}},
		{"mid-week change closes and opens", current, []int64{solar, strand}, reset, "2026-12-27T13:03:00Z",
			Step{Action: CloseAndOpen, Boundary: at("2026-12-27T13:00:00Z")}},
		{"new set after expiry leaves the old range alone", current, []int64{solar, strand}, nextReset, "2026-12-29T02:03:00Z",
			Step{Action: Open, Boundary: reset}},
		{"second change in the starting hour replaces", current, []int64{solar, strand}, reset, "2026-12-22T00:40:00Z",
			Step{Action: Replace, Boundary: at("2026-12-22T00:00:00Z")}},
		{"response still showing the finished week writes nothing", current, []int64{solar, strand}, reset, "2026-12-29T00:03:00Z",
			Step{Action: Keep}},
		{"a range ending at 17:00 is left alone mid-week", afternoon, []int64{solar, strand}, nextReset, "2027-01-01T10:03:00Z",
			Step{Action: Keep}},
		{"a range ending at 17:00 closes at 00:00 when the new set appears", afternoon, []int64{arc, strand}, at("2027-01-12T00:00:00Z"), "2027-01-05T00:03:00Z",
			Step{Action: CloseAndOpen, Boundary: nextReset}},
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
