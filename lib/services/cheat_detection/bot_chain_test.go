package cheat_detection

import (
	"testing"
	"time"
)

var chainStart = time.Date(2026, time.December, 20, 12, 0, 0, 0, time.UTC)

// chainOf builds runs newest first, each lasting seconds and starting gap after the previous completed.
func chainOf(count, seconds int, gap time.Duration) (ChainRun, []ChainRun) {
	runs := make([]ChainRun, count+1)
	started := chainStart
	for i := count; i >= 0; i-- {
		runs[i] = ChainRun{DateStarted: started, DateCompleted: started.Add(time.Duration(seconds) * time.Second), DurationSeconds: seconds}
		started = runs[i].DateCompleted.Add(gap)
	}
	return runs[0], runs[1:]
}

func TestChainedRunsBefore(t *testing.T) {
	tests := []struct {
		name  string
		build func() (ChainRun, []ChainRun)
		want  int
	}{
		{"back to back identical runs all chain", func() (ChainRun, []ChainRun) { return chainOf(30, 150, 10*time.Second) }, 30},
		{"a break of more than a minute ends the chain", func() (ChainRun, []ChainRun) {
			current, previous := chainOf(30, 150, 10*time.Second)
			previous[9].DateCompleted = previous[9].DateCompleted.Add(-2 * time.Minute)
			previous[9].DateStarted = previous[9].DateStarted.Add(-2 * time.Minute)
			return current, previous
		}, 9},
		{"a run of a different length ends the chain", func() (ChainRun, []ChainRun) {
			current, previous := chainOf(30, 150, 10*time.Second)
			previous[4].DurationSeconds = 400
			return current, previous
		}, 4},
		{"runs with a long gap between them never chain", func() (ChainRun, []ChainRun) { return chainOf(30, 150, 15*time.Minute) }, 0},
		{"no previous runs", func() (ChainRun, []ChainRun) { return chainOf(0, 150, 0) }, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			current, previous := tt.build()
			if got := current.ChainedRunsBefore(previous); got != tt.want {
				t.Fatalf("chained runs = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestBotChainProbabilityTiers(t *testing.T) {
	// Chains of 5 to 9 are routine for busy human players, so they must stay unflagged; a long chain
	// has to reach the B and A flag tiers or a bot never accumulates the flags that set its level.
	tests := []struct {
		chained int
		check   func(float64) bool
		desc    string
	}{
		{0, func(p float64) bool { return p == 0 }, "no chain adds nothing"},
		{5, func(p float64) bool { return p <= PlayerThreshold }, "five back to back runs are not flagged"},
		{9, func(p float64) bool { return p < 0.06 }, "nine back to back runs stay at the lowest tier"},
		{40, func(p float64) bool { return p >= 0.5 }, "forty back to back runs reach the B tier"},
		{110, func(p float64) bool { return p >= 0.85 }, "110 back to back runs reach the A tier"},
	}
	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			if p := botChainProbability(tt.chained); !tt.check(p) {
				t.Fatalf("probability at %d chained runs = %v", tt.chained, p)
			}
		})
	}
}

func TestPlayerOnALongChainIsMarkedBotPattern(t *testing.T) {
	instance := newInstance(1, Standard, 4, 400, true, cleanDate)
	instance.Players[0].ChainedRuns = 60

	_, players := applyHeuristic(instance)

	botPlayer := players[instance.Players[0].MembershipId]
	if botPlayer.Reason&BotPattern == 0 || botPlayer.Probability < 0.5 {
		t.Fatalf("player on a 60 run chain: reason=%b probability=%v, want BotPattern and >= 0.5", botPlayer.Reason, botPlayer.Probability)
	}
	for _, p := range instance.Players[1:] {
		if players[p.MembershipId].Reason&BotPattern != 0 {
			t.Fatalf("player %d with no chain was marked BotPattern", p.MembershipId)
		}
	}
}
