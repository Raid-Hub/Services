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
	botChainedRunsFloor   = 120.0
	botChainedRunsCeiling = 250.0
	botActiveHoursFloor   = 12.0
	botActiveHoursCeiling = 20.0
	botMaxProbability     = 0.95

	// A smaller team doing this is harder to explain than a full one, so the run thresholds shrink by a flat
	// factor per team size, and by up to botHomogeneityMaxShrink as the runs' kills per minute become
	// identical. The clock hours threshold never shrinks: a person sleeps whatever their team size.
	botSoloShrink           = 0.5
	botDuoShrink            = 0.7
	botTrioShrink           = 0.85
	botHomogeneityMaxShrink = 0.25
)

// ChainRun is one completed run of a player.
type ChainRun struct {
	DateStarted       time.Time
	DateCompleted     time.Time
	DurationSeconds   int
	Kills             int
	TimePlayedSeconds int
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

// KillsHomogeneity is 1 when every run killed at the same rate per minute played and falls toward 0 as the
// rates spread out. The mean is offset by one so runs that barely kill anything are not scored on noise.
func (h RunHistory) KillsHomogeneity() float64 {
	if len(h) < 2 {
		return 0
	}
	rates := make([]float64, len(h))
	var sum float64
	for i, run := range h {
		rates[i] = float64(run.Kills) * 60 / math.Max(1, float64(run.TimePlayedSeconds))
		sum += rates[i]
	}
	mean := sum / float64(len(h))
	var variance float64
	for _, rate := range rates {
		variance += (rate - mean) * (rate - mean)
	}
	spread := math.Sqrt(variance/float64(len(h))) / (mean + 1)
	return 1 - math.Min(1, spread)
}

func ramp(value, floor, ceiling float64) float64 {
	return math.Min(1, math.Max(0, (value-floor)/(ceiling-floor)))
}

// botTeamShrink is the flat shrink of the run thresholds for a lowman team. A trio is a full team in
// anything but a raid.
func botTeamShrink(playerCount int, isRaid bool) float64 {
	switch {
	case playerCount == 1:
		return botSoloShrink
	case playerCount == 2:
		return botDuoShrink
	case playerCount == 3 && isRaid:
		return botTrioShrink
	default:
		return 1
	}
}

// botChainProbability is the chance that a player with this many chained runs across this many clock
// hours of the last day is a bot. Both must be high, so a long single session is not enough. The run
// thresholds shrink for lowman teams and for runs with identical kill rates.
func botChainProbability(chainedRuns, activeHours int, teamShrink, killsHomogeneity float64) float64 {
	shrink := teamShrink * (1 - botHomogeneityMaxShrink*killsHomogeneity)
	return botMaxProbability *
		ramp(float64(chainedRuns), botChainedRunsFloor*shrink, botChainedRunsCeiling*shrink) *
		ramp(float64(activeHours), botActiveHoursFloor, botActiveHoursCeiling)
}
