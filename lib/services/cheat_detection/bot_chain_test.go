package cheat_detection

import (
	"math"
	"testing"
	"time"
)

var historyStart = time.Date(2026, time.December, 20, 0, 30, 0, 0, time.UTC)

// historyOf builds count runs, oldest first, each lasting seconds and starting gap after the previous completed.
func historyOf(count, seconds, players, kills int, gap time.Duration) RunHistory {
	history := make(RunHistory, count)
	started := historyStart
	for i := range history {
		completed := started.Add(time.Duration(seconds) * time.Second)
		history[i] = ChainRun{DateStarted: started, DateCompleted: completed, DurationSeconds: seconds, PlayerCount: players, Kills: kills}
		started = completed.Add(gap)
	}
	return history
}

func TestRunHistoryChainedShare(t *testing.T) {
	spaced := historyOf(20, 150, 6, 10, 15*time.Minute)
	varied := historyOf(20, 150, 6, 10, 10*time.Second)
	for i := range varied {
		varied[i].DurationSeconds = 150 + (i%2)*200
		varied[i].DateCompleted = varied[i].DateStarted.Add(time.Duration(varied[i].DurationSeconds) * time.Second)
	}
	tests := []struct {
		name    string
		history RunHistory
		want    float64
	}{
		{"back to back identical runs all chain", historyOf(21, 150, 6, 10, 10*time.Second), 1},
		{"runs a quarter of an hour apart never chain", spaced, 0},
		{"back to back runs of alternating length never chain", varied, 0},
		{"a single run has nothing to chain onto", historyOf(1, 150, 6, 10, 0), 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.history.ChainedShare(); got != tt.want {
				t.Fatalf("chained share = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRunHistoryLowmanShare(t *testing.T) {
	tests := []struct {
		name    string
		players int
		want    float64
	}{
		{"solo counts fully", 1, botSoloWeight},
		{"duo counts a little less", 2, botDuoWeight},
		{"trio counts less again", 3, botTrioWeight},
		{"a full team does not count", 6, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := historyOf(10, 150, tt.players, 10, time.Minute).LowmanShare(); math.Abs(got-tt.want) > 1e-9 {
				t.Fatalf("lowman share = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRunHistoryKillsUniformity(t *testing.T) {
	mostlyZero := historyOf(100, 150, 6, 0, time.Minute)
	for i := 0; i < 5; i++ {
		mostlyZero[i].Kills = 400
	}
	varied := historyOf(100, 150, 6, 0, time.Minute)
	for i := range varied {
		varied[i].Kills = 20 + (i%5)*80
	}
	tests := []struct {
		name    string
		history RunHistory
		check   func(float64) bool
	}{
		{"no kills in any run", historyOf(50, 150, 6, 0, time.Minute), func(u float64) bool { return u == 1 }},
		{"the same kills every run", historyOf(50, 150, 6, 30, time.Minute), func(u float64) bool { return u > 0.99 }},
		{"no kills in almost every run, a few huge ones", mostlyZero, func(u float64) bool { return u >= 0.95 }},
		{"kill counts that vary widely", varied, func(u float64) bool { return u < 0.5 }},
		{"a single run", historyOf(1, 150, 6, 30, 0), func(u float64) bool { return u == 0 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if u := tt.history.KillsUniformity(); !tt.check(u) {
				t.Fatalf("kills uniformity = %v", u)
			}
		})
	}
}

func TestBotChainProbability(t *testing.T) {
	// Chaining is required and only counts with lowman teams or uniform kills behind it; the failures
	// guarded are a normal busy player or a high-volume human farmer being flagged, and a lowman bot or
	// a run that kills nothing back to back escaping because it is a full team.
	tests := []struct {
		name       string
		runs       int
		chained    float64
		lowman     float64
		uniformity float64
		check      func(float64) bool
	}{
		{"an ordinary busy player", 300, 0.1, 0.2, 0.1, func(p float64) bool { return p == 0 }},
		{"a full-team farmer that chains most runs but kills normally", 300, 0.9, 0, 0.2, func(p float64) bool { return p == 0 }},
		{"a lowman team that does not chain", 300, 0.2, 0.9, 0.9, func(p float64) bool { return p == 0 }},
		{"too few runs to judge", 50, 1, 1, 1, func(p float64) bool { return p == 0 }},
		{"a mostly duo account chaining most runs", 300, 0.85, 0.7, 0.3, func(p float64) bool { return p >= 0.85 }},
		{"a full team chaining most runs with no kills", 300, 0.82, 0, 0.95, func(p float64) bool { return p >= 0.85 }},
		{"half chained with mild evidence is a weak flag", 300, 0.5, 0.3, 0.3, func(p float64) bool { return p > 0 && p < 0.25 }},
		{"lowman and uniform kills together beat either alone", 300, 0.8, 0.4, 0.6, func(p float64) bool {
			return p > botChainProbability(300, 0.8, 0.4, 0) && p > botChainProbability(300, 0.8, 0, 0.6)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if p := botChainProbability(tt.runs, tt.chained, tt.lowman, tt.uniformity); !tt.check(p) {
				t.Fatalf("probability = %v", p)
			}
		})
	}
}

func TestPlayerWithABotHistoryIsMarkedBotPattern(t *testing.T) {
	instance := newInstance(1, Standard, 4, 400, true, cleanDate)
	bot := &instance.Players[0]
	bot.RecentRuns, bot.ChainedShare, bot.LowmanShare, bot.KillsUniformity = 300, 0.9, 0.8, 0.9
	normal := &instance.Players[1]
	normal.RecentRuns, normal.ChainedShare, normal.LowmanShare, normal.KillsUniformity = 300, 0.1, 0.1, 0.1

	_, players := applyHeuristic(instance)

	if got := players[bot.MembershipId]; got.Reason&BotPattern == 0 || got.Probability < 0.85 {
		t.Fatalf("bot player: reason=%b probability=%v, want BotPattern and >= 0.85", got.Reason, got.Probability)
	}
	if got := players[normal.MembershipId]; got.Reason&BotPattern != 0 {
		t.Fatalf("ordinary player was marked BotPattern (probability %v)", got.Probability)
	}
}
