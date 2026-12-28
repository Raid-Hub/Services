package bots

import "testing"

func TestLooksLikeShuttle(t *testing.T) {
	cases := []struct {
		name     string
		activity Activity
		want     bool
	}{
		{"an account that nearly always leaves within a minute", Activity{Runs: 200, Completions: 1, EarlyExits: 180}, true},
		{"too few runs to judge", Activity{Runs: 99, Completions: 0, EarlyExits: 99}, false},
		{"an account that finishes runs, such as a carry or AFK farmer", Activity{Runs: 200, Completions: 3, EarlyExits: 180}, false},
		{"a player who often quits but whose median run is over a minute", Activity{Runs: 200, Completions: 0, EarlyExits: 100}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.activity.LooksLikeShuttle(100); got != c.want {
				t.Fatalf("LooksLikeShuttle = %v, want %v", got, c.want)
			}
		})
	}
}
