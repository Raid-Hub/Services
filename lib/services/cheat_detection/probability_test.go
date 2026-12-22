package cheat_detection

import (
	"math"
	"testing"
)

func almostEqual(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestCumulativeProbability(t *testing.T) {
	tests := []struct {
		name string
		in   []float64
		want float64
	}{
		{"independent factors combine as at-least-one", []float64{0.5, 0.5}, 0.75},
		{"a negative factor discounts the others", []float64{0.5, -0.2}, 0.4},
		{"never goes below zero", []float64{-5}, 0},
		{"an oversized factor is clamped to certain", []float64{7}, 1},
		{"no factors is zero", nil, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cumulativeProbability(tt.in...); !almostEqual(got, tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPrbAtLeastTwo(t *testing.T) {
	tests := []struct {
		name string
		in   []float64
		want float64
	}{
		{"one certain cheater and nobody else is not two", []float64{1, 0, 0}, 0},
		{"two certain cheaters", []float64{1, 1, 0}, 1},
		{"two coin flips", []float64{0.5, 0.5}, 0.25},
		{"three coin flips", []float64{0.5, 0.5, 0.5}, 0.5},
		{"nobody", []float64{0, 0, 0}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := prbAtLeastTwo(tt.in); !almostEqual(got, tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestResultsAdjustedIfSolo(t *testing.T) {
	instance := &Instance{PlayerCount: 1}
	player := ResultTuple{MembershipId: 7, Probability: 0.5, Explanation: "p", Reason: PlayerTotalKills}
	byPlayer := map[int64]ResultTuple{7: player}

	t.Run("merges instance and player and marks Solo", func(t *testing.T) {
		result, players := resultsAdjustedIfSolo(instance, ResultTuple{Probability: 0.5, Explanation: "i", Reason: Leviathan}, byPlayer)

		if !almostEqual(result.Probability, 0.75) || result.Explanation != "Solo, i, [p]" {
			t.Fatalf("instance result = %+v", result)
		}
		if !hasBits(result.Reason, Leviathan|PlayerTotalKills|Solo) {
			t.Fatalf("reason = %b, want instance, player and Solo bits", result.Reason)
		}
		if got := players[7]; got.Probability != result.Probability || got.MembershipId != 7 {
			t.Fatalf("player result = %+v, want it to mirror the instance", got)
		}
	})

	t.Run("an empty instance explanation does not leave a stray separator", func(t *testing.T) {
		result, _ := resultsAdjustedIfSolo(instance, ResultTuple{}, byPlayer)
		if result.Explanation != "Solo, [p]" {
			t.Fatalf("explanation = %q", result.Explanation)
		}
	})

	t.Run("multiplayer instances pass through untouched", func(t *testing.T) {
		multi := &Instance{PlayerCount: 2}
		in := ResultTuple{Probability: 0.3, Reason: Leviathan}
		result, players := resultsAdjustedIfSolo(multi, in, byPlayer)

		if result != in || len(players) != 1 || hasBits(result.Reason, Solo) {
			t.Fatalf("result = %+v players = %v, want unchanged", result, players)
		}
	})
}

func TestParticipationCurveIgnoresSoloAndRewardsTheTopContributor(t *testing.T) {
	if got := participationCurve(1, 500, 500, 3600, 3600); got != 0 {
		t.Fatalf("solo participation = %v, want 0 (the instance result already covers solos)", got)
	}

	carry := participationCurve(6, 300, 600, 3600, 21600)
	passenger := participationCurve(6, 0, 600, 20, 21600)
	if carry <= passenger || passenger > Threshold {
		t.Fatalf("carry = %v passenger = %v, want the passenger near zero and below the carry", carry, passenger)
	}
}
