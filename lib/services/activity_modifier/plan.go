package activity_modifier

import (
	"slices"
	"time"
)

// missedPollGrace is how long after a range ends an unchanged set still extends it.
const missedPollGrace = 24 * time.Hour

type Key struct {
	ActivityID int
	VersionID  int
}

// Range is the stored half-open interval [StartsAt, EndsAt).
type Range struct {
	StartsAt time.Time
	EndsAt   time.Time
	Hashes   []int64
}

type Observation struct {
	Key
	Hashes []int64
	EndsAt time.Time
}

type Action int

const (
	Keep Action = iota
	Open
	Extend
	CloseAndOpen
	Replace
)

type Step struct {
	Action   Action
	Boundary time.Time
}

// Plan decides how one observation changes the latest stored range of its activity version.
// Modifiers are assumed to change on the hour, or at the weekly reset when
// nothing is stored for the current week.
func Plan(latest *Range, seen Observation, now time.Time) Step {
	boundary := now.UTC().Truncate(time.Hour)
	if !seen.EndsAt.After(boundary) {
		return Step{Action: Keep}
	}
	if latest == nil {
		return Step{Action: Open, Boundary: lastReset(boundary)}
	}
	if latest.StartsAt.After(boundary) {
		return Step{Action: Keep}
	}

	if sameSet(latest.Hashes, seen.Hashes) {
		switch {
		case !seen.EndsAt.After(latest.EndsAt):
			return Step{Action: Keep}
		case boundary.Sub(latest.EndsAt) > missedPollGrace:
			return openAfter(latest, boundary)
		default:
			return Step{Action: Extend, Boundary: boundary}
		}
	}

	switch {
	case latest.StartsAt.Equal(boundary):
		return Step{Action: Replace, Boundary: boundary}
	case latest.EndsAt.After(boundary):
		return Step{Action: CloseAndOpen, Boundary: boundary}
	default:
		return openAfter(latest, boundary)
	}
}

// openAfter starts a range at the last reset without overlapping the expired one.
func openAfter(expired *Range, boundary time.Time) Step {
	start := lastReset(boundary)
	if expired.EndsAt.After(start) {
		start = expired.EndsAt
	}
	return Step{Action: Open, Boundary: start}
}

// lastReset returns the latest Tuesday 17:00 UTC that is not after t.
func lastReset(t time.Time) time.Time {
	t = t.UTC()
	reset := time.Date(t.Year(), t.Month(), t.Day(), 17, 0, 0, 0, time.UTC)
	reset = reset.AddDate(0, 0, -((int(t.Weekday()) - int(time.Tuesday) + 7) % 7))
	if reset.After(t) {
		reset = reset.AddDate(0, 0, -7)
	}
	return reset
}

func sameSet(a, b []int64) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

func (a Action) String() string {
	return [...]string{"keep", "open", "extend", "close_and_open", "replace"}[a]
}
