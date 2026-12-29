package taxis

import "testing"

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
