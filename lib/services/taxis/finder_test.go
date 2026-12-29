package taxis

import (
	"slices"
	"testing"
)

func TestLooksLikeTaxi(t *testing.T) {
	cases := []struct {
		name     string
		activity Activity
		want     bool
	}{
		{"an account that nearly always joins someone and leaves at once", Activity{Runs: 200, Completions: 1, DropIns: 180}, true},
		{"too few runs to judge", Activity{Runs: 99, Completions: 0, DropIns: 99}, false},
		{"an account that finishes runs, such as a carry or AFK farmer", Activity{Runs: 200, Completions: 3, DropIns: 180}, false},
		{"a player whose quick exits are mostly from runs they were alone in", Activity{Runs: 200, Completions: 0, DropIns: 100}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.activity.LooksLikeTaxi(100); got != c.want {
				t.Fatalf("LooksLikeTaxi = %v, want %v", got, c.want)
			}
		})
	}
}

func TestCompareRemovesOnlyUndecidedAccounts(t *testing.T) {
	listed := registry{1: "candidate", 2: "candidate", 3: "approved", 4: "rejected"}

	proposed, stale := listed.compare([]Activity{{MembershipId: 1}, {MembershipId: 5}})

	if len(proposed) != 1 || proposed[0].MembershipId != 5 {
		t.Fatalf("proposed = %v, want only account 5", proposed)
	}
	if !slices.Equal(stale, []int64{2}) {
		t.Fatalf("stale = %v, want only account 2", stale)
	}
}
