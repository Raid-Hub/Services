package cheat_detection

import (
	"math"
	"time"
)

const (
	// A run chains onto the one before it when it starts within this long of that run's completion (or
	// overlaps by at most botChainMaxOverlap) and lasts about as long. Bots repeat one clear back to back.
	botChainMaxGap            = 60 * time.Second
	botChainMaxOverlap        = 5 * time.Second
	botChainDurationFloor     = 5
	botChainDurationTolerance = 0.1

	// The pattern is read over the player's most recent runs, up to botRecentRuns of them inside botRecentWindow.
	botRecentRuns   = 1000
	botKillsRuns    = 300 // kills are read only for the newest of these, and only after chaining shows
	botRecentWindow = 180 * 24 * time.Hour

	// Evidence only counts once there are botMinRuns runs and is full at botFullRuns. Chained share, lowman
	// share and kill uniformity each ramp from their floor to their ceiling. Roughly 1 in 60 players with 300
	// runs chains 40% of them, and those are overwhelmingly solo or duo teams or runs that kill nothing.
	botMinRuns                = 100
	botFullRuns               = 300
	botChainedShareFloor      = 0.35
	botChainedShareCeiling    = 0.7
	botLowmanShareFloor       = 0.25
	botLowmanShareCeiling     = 0.7
	botKillsUniformityFloor   = 0.5
	botKillsUniformityCeiling = 0.9
	botMaxProbability         = 0.95

	// A smaller team is more likely a bot's: solo most, then duo, then trio, then a full team not at all.
	botSoloWeight = 1.0
	botDuoWeight  = 0.8
	botTrioWeight = 0.4
)

// ChainRun is one completed run of a player.
type ChainRun struct {
	DateStarted     time.Time
	DateCompleted   time.Time
	DurationSeconds int
	PlayerCount     int
	Kills           int
}

func (r ChainRun) follows(previous ChainRun) bool {
	gap := r.DateStarted.Sub(previous.DateCompleted)
	if gap < -botChainMaxOverlap || gap > botChainMaxGap {
		return false
	}
	tolerance := math.Max(botChainDurationFloor, float64(r.DurationSeconds)*botChainDurationTolerance)
	return math.Abs(float64(r.DurationSeconds-previous.DurationSeconds)) <= tolerance
}

func (r ChainRun) teamWeight() float64 {
	switch r.PlayerCount {
	case 1:
		return botSoloWeight
	case 2:
		return botDuoWeight
	case 3:
		return botTrioWeight
	default:
		return 0
	}
}

// RunHistory is a player's completed runs, oldest first.
type RunHistory []ChainRun

// ChainedShare is the share of runs that chain onto the run before them.
func (h RunHistory) ChainedShare() float64 {
	if len(h) < 2 {
		return 0
	}
	chained := 0
	for i := 1; i < len(h); i++ {
		if h[i].follows(h[i-1]) {
			chained++
		}
	}
	return float64(chained) / float64(len(h)-1)
}

// LowmanShare is the team-size weighted share of runs.
func (h RunHistory) LowmanShare() float64 {
	if len(h) == 0 {
		return 0
	}
	var total float64
	for _, run := range h {
		total += run.teamWeight()
	}
	return total / float64(len(h))
}

// KillsUniformity is high when the runs kill the same amount every time: the larger of the share of runs
// with no kills at all and how closely the kill counts match each other. The mean is offset by one so
// runs that barely kill anything are not scored on noise.
func (h RunHistory) KillsUniformity() float64 {
	if len(h) < 2 {
		return 0
	}
	var sum float64
	zero := 0
	for _, run := range h {
		sum += float64(run.Kills)
		if run.Kills == 0 {
			zero++
		}
	}
	mean := sum / float64(len(h))
	var variance float64
	for _, run := range h {
		variance += (float64(run.Kills) - mean) * (float64(run.Kills) - mean)
	}
	homogeneity := 1 - math.Min(1, math.Sqrt(variance/float64(len(h)))/(mean+1))
	return math.Max(float64(zero)/float64(len(h)), homogeneity)
}

func ramp(value, floor, ceiling float64) float64 {
	return math.Min(1, math.Max(0, (value-floor)/(ceiling-floor)))
}

// botChainProbability is the chance that a player with these recent runs is a bot. Chaining is required;
// lowman teams and uniform kills each add evidence, combined like any other independent flags.
func botChainProbability(recentRuns int, chainedShare, lowmanShare, killsUniformity float64) float64 {
	evidence := 1 - (1-ramp(lowmanShare, botLowmanShareFloor, botLowmanShareCeiling))*
		(1-ramp(killsUniformity, botKillsUniformityFloor, botKillsUniformityCeiling))
	return botMaxProbability *
		ramp(float64(recentRuns), botMinRuns, botFullRuns) *
		ramp(chainedShare, botChainedShareFloor, botChainedShareCeiling) *
		evidence
}
