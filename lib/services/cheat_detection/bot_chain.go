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

	botChainMaxRuns  = 150
	botChainLookback = 24 * time.Hour

	// Chain length at which a run alone is 50% likely to be a bot's. Chains of 5 to 9 runs are routine
	// farming among busy players, so the curve stays under PlayerThreshold until about 7.
	botChainHalfLength = 40.0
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

// ChainedRunsBefore counts how many of the previous runs, newest first, chain unbroken into this one.
func (r ChainRun) ChainedRunsBefore(previous []ChainRun) int {
	chained := 0
	next := r
	for _, run := range previous {
		if !next.follows(run) {
			break
		}
		chained++
		next = run
	}
	return chained
}

func botChainProbability(chainedRuns int) float64 {
	n := float64(chainedRuns)
	return n * n / (n*n + botChainHalfLength*botChainHalfLength)
}
