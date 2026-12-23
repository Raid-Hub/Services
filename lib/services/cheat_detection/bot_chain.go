package cheat_detection

import (
	"math"
	"time"
)

const (
	// A run chains into the next when the next starts within this long of its completion (or overlaps by
	// at most botChainMaxOverlap) and lasts about as long. Bots repeat one clear back to back, people do not.
	botChainMaxGap            = 60 * time.Second
	botChainMaxOverlap        = 5 * time.Second
	botChainDurationFloor     = 5
	botChainDurationTolerance = 0.1

	// The pattern is read over this long a window ending at the run being checked.
	botChainWindow = 24 * time.Hour

	// A person farming a clear does about 100 back-to-back runs in one session and then sleeps, so the
	// term is zero below botChainedRunsFloor chained runs or botActiveHoursFloor distinct clock hours
	// and only reaches full strength at the ceilings, which bots hit by running day and night.
	botChainedRunsFloor   = 120
	botChainedRunsCeiling = 250
	botActiveHoursFloor   = 12
	botActiveHoursCeiling = 20
	botMaxProbability     = 0.95
)

// ChainRun is one completed run of a player.
type ChainRun struct {
	DateStarted     time.Time
	DateCompleted   time.Time
	DurationSeconds int
}

func (r ChainRun) follows(previous ChainRun) bool {
	gap := r.DateStarted.Sub(previous.DateCompleted)
	if gap < -botChainMaxOverlap || gap > botChainMaxGap {
		return false
	}
	tolerance := math.Max(botChainDurationFloor, float64(r.DurationSeconds)*botChainDurationTolerance)
	return math.Abs(float64(r.DurationSeconds-previous.DurationSeconds)) <= tolerance
}

// RunHistory is a player's completed runs, oldest first.
type RunHistory []ChainRun

// ChainedRuns counts the runs that chain directly onto the run before them.
func (h RunHistory) ChainedRuns() int {
	chained := 0
	for i := 1; i < len(h); i++ {
		if h[i].follows(h[i-1]) {
			chained++
		}
	}
	return chained
}

// ActiveHours counts the distinct clock hours in which a run completed.
func (h RunHistory) ActiveHours() int {
	hours := make(map[time.Time]struct{})
	for _, run := range h {
		hours[run.DateCompleted.UTC().Truncate(time.Hour)] = struct{}{}
	}
	return len(hours)
}

func ramp(value, floor, ceiling int) float64 {
	return math.Min(1, math.Max(0, float64(value-floor)/float64(ceiling-floor)))
}

// botChainProbability is the chance that a player with this many chained runs across this many clock
// hours of the last day is a bot. Both must be high, so a long single session is not enough.
func botChainProbability(chainedRuns, activeHours int) float64 {
	return botMaxProbability *
		ramp(chainedRuns, botChainedRunsFloor, botChainedRunsCeiling) *
		ramp(activeHours, botActiveHoursFloor, botActiveHoursCeiling)
}
