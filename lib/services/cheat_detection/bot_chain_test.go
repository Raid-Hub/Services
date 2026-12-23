package cheat_detection

import (
	"testing"
	"time"
)

var historyStart = time.Date(2026, time.December, 20, 0, 30, 0, 0, time.UTC)

// historyOf builds count runs, oldest first, each lasting seconds and starting gap after the previous completed.
func historyOf(count, seconds int, gap time.Duration) RunHistory {
	history := make(RunHistory, count)
	started := historyStart
	for i := range history {
		completed := started.Add(time.Duration(seconds) * time.Second)
		history[i] = ChainRun{DateStarted: started, DateCompleted: completed, DurationSeconds: seconds}
		started = completed.Add(gap)
	}
	return history
}

func TestRunHistoryChainedRuns(t *testing.T) {
	tests := []struct {
		name    string
		history func() RunHistory
		want    int
	}{
		{"back to back identical runs chain onto each other", func() RunHistory { return historyOf(31, 150, 10*time.Second) }, 30},
		{"a break of more than a minute is not chained", func() RunHistory {
			h := historyOf(31, 150, 10*time.Second)
			for i := 10; i < len(h); i++ {
				h[i].DateStarted = h[i].DateStarted.Add(5 * time.Minute)
				h[i].DateCompleted = h[i].DateCompleted.Add(5 * time.Minute)
			}
			return h
		}, 29},
		{"a run of a different length is not chained", func() RunHistory {
			h := historyOf(31, 150, 10*time.Second)
			h[4].DurationSeconds = 400
			h[4].DateCompleted = h[4].DateStarted.Add(400 * time.Second)
			return h
		}, 28},
		{"runs with a long gap between them are never chained", func() RunHistory { return historyOf(31, 150, 15*time.Minute) }, 0},
		{"a single run has nothing to chain onto", func() RunHistory { return historyOf(1, 150, 0) }, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.history().ChainedRuns(); got != tt.want {
				t.Fatalf("chained runs = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestRunHistoryActiveHours(t *testing.T) {
	// 30 runs of 150 s with 10 s gaps span about 80 minutes starting at 00:30, so they touch two clock hours.
	if got := historyOf(30, 150, 10*time.Second).ActiveHours(); got != 2 {
		t.Fatalf("active hours = %d, want 2", got)
	}
}

func TestRunHistoryKillsHomogeneity(t *testing.T) {
	uniform := historyOf(20, 150, 10*time.Second)
	varied := historyOf(20, 150, 10*time.Second)
	for i := range uniform {
		uniform[i].Kills, uniform[i].TimePlayedSeconds = 30, 150
		varied[i].TimePlayedSeconds = 150
		varied[i].Kills = 5 + (i%4)*60
	}

	if got := uniform.KillsHomogeneity(); got < 0.99 {
		t.Fatalf("identical kill rates scored %v, want ~1", got)
	}
	if got := varied.KillsHomogeneity(); got > 0.5 {
		t.Fatalf("widely varying kill rates scored %v, want <= 0.5", got)
	}
	if got := historyOf(1, 150, 0).KillsHomogeneity(); got != 0 {
		t.Fatalf("a single run scored %v, want 0", got)
	}
}

func TestBotChainProbability(t *testing.T) {
	// Real farmers do about 100 runs back to back in a session and sleep. Flagging them is the failure
	// this guards against; the other half is a bot running day and night never reaching the A tier.
	// Lowman and homogeneity only lower the run thresholds, never the clock hours one.
	tests := []struct {
		name        string
		chained     int
		hours       int
		teamShrink  float64
		homogeneity float64
		check       func(float64) bool
	}{
		{"nothing", 0, 0, 1, 0, func(p float64) bool { return p == 0 }},
		{"a farmer's 100 back to back runs in one session", 100, 6, 1, 0, func(p float64) bool { return p == 0 }},
		{"150 runs in a long evening session", 150, 11, 1, 0, func(p float64) bool { return p == 0 }},
		{"a very long single session of 300 runs in 10 hours", 300, 10, 1, 0, func(p float64) bool { return p == 0 }},
		{"a solo farmer with identical kill rates still sleeps", 300, 10, botSoloShrink, 1, func(p float64) bool { return p == 0 }},
		{"round the clock but light volume", 80, 24, 1, 0, func(p float64) bool { return p == 0 }},
		{"heavy volume across most of the day", 200, 18, 1, 0, func(p float64) bool { return p > 0.25 && p < 0.85 }},
		{"a bot's 300 runs across all 24 hours", 300, 24, 1, 0, func(p float64) bool { return p >= 0.85 }},
		{"solo raises the same day over a full team", 150, 20, botSoloShrink, 0, func(p float64) bool { return p > botChainProbability(150, 20, 1, 0) }},
		{"solo scores higher than duo", 150, 20, botSoloShrink, 0, func(p float64) bool { return p > botChainProbability(150, 20, botDuoShrink, 0) }},
		{"duo scores higher than trio", 150, 20, botDuoShrink, 0, func(p float64) bool { return p > botChainProbability(150, 20, botTrioShrink, 0) }},
		{"identical kill rates raise the same day", 150, 20, 1, 1, func(p float64) bool { return p > botChainProbability(150, 20, 1, 0) }},
		{"a solo with identical kill rates around the clock needs far fewer runs", 100, 24, botSoloShrink, 1, func(p float64) bool { return p > 0.5 && botChainProbability(100, 24, 1, 0) == 0 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if p := botChainProbability(tt.chained, tt.hours, tt.teamShrink, tt.homogeneity); !tt.check(p) {
				t.Fatalf("probability at %d chained runs over %d hours (team shrink %v, homogeneity %v) = %v",
					tt.chained, tt.hours, tt.teamShrink, tt.homogeneity, p)
			}
		})
	}
}

func TestPlayerOnABotScheduleIsMarkedBotPattern(t *testing.T) {
	instance := newInstance(1, Standard, 4, 400, true, cleanDate)
	instance.Players[0].ChainedRuns, instance.Players[0].ActiveHours = 300, 24
	instance.Players[1].ChainedRuns, instance.Players[1].ActiveHours = 100, 6

	_, players := applyHeuristic(instance)

	bot := players[instance.Players[0].MembershipId]
	if bot.Reason&BotPattern == 0 || bot.Probability < 0.85 {
		t.Fatalf("bot player: reason=%b probability=%v, want BotPattern and >= 0.85", bot.Reason, bot.Probability)
	}
	farmer := players[instance.Players[1].MembershipId]
	if farmer.Reason&BotPattern != 0 {
		t.Fatalf("farmer with 100 chained runs in 6 hours was marked BotPattern (probability %v)", farmer.Probability)
	}
}

func TestBotTeamShrink(t *testing.T) {
	// A dungeon trio is a normal team, so shrinking it would flag ordinary players; a raid trio is a lowman.
	tests := []struct {
		name        string
		playerCount int
		isRaid      bool
		want        float64
	}{
		{"solo raid", 1, true, botSoloShrink},
		{"solo dungeon", 1, false, botSoloShrink},
		{"duo raid", 2, true, botDuoShrink},
		{"trio raid", 3, true, botTrioShrink},
		{"trio dungeon is a full team", 3, false, 1},
		{"full raid team", 6, true, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := botTeamShrink(tt.playerCount, tt.isRaid); got != tt.want {
				t.Fatalf("shrink = %v, want %v", got, tt.want)
			}
		})
	}
}
