package cheat_detection

import "testing"

func TestGetMinimumCheatLevel(t *testing.T) {
	// Level 4 blacklists the player and cascades to every recent instance, so each boundary
	// here is a point where a retune would silently blacklist or spare players.
	tests := []struct {
		name   string
		flags  PlayerInstanceFlagStats
		chance float64
		want   int
	}{
		{"no flags", PlayerInstanceFlagStats{}, 1, 0},
		{"one A flag", PlayerInstanceFlagStats{FlagsA: 1}, 0, 1},
		{"two B flags", PlayerInstanceFlagStats{FlagsB: 2}, 0, 1},
		{"one B flag alone is nothing", PlayerInstanceFlagStats{FlagsB: 1}, 0, 0},
		{"five C flags", PlayerInstanceFlagStats{FlagsC: 5}, 0, 1},
		{"four C flags alone is nothing", PlayerInstanceFlagStats{FlagsC: 4}, 0, 0},
		{"thirty D flags", PlayerInstanceFlagStats{FlagsD: 30}, 0, 1},
		{"twenty nine D flags alone is nothing", PlayerInstanceFlagStats{FlagsD: 29}, 0, 0},
		{"four A flags", PlayerInstanceFlagStats{FlagsA: 4}, 0, 2},
		{"A flags count toward the B tier", PlayerInstanceFlagStats{FlagsA: 5, FlagsB: 5}, 0, 2},
		{"fifteen C flags with a suspicious account", PlayerInstanceFlagStats{FlagsC: 15}, 0.6, 2},
		{"fifteen C flags with an ordinary account", PlayerInstanceFlagStats{FlagsC: 15}, 0.59, 1},
		{"six A flags", PlayerInstanceFlagStats{FlagsA: 6}, 0, 3},
		{"thirty B flags", PlayerInstanceFlagStats{FlagsB: 30}, 0, 3},
		{"ten B flags with a very suspicious account", PlayerInstanceFlagStats{FlagsB: 10}, 0.75, 3},
		{"five A flags with a near-certain account", PlayerInstanceFlagStats{FlagsA: 5}, 0.90, 4},
		{"five A flags just under the account bar", PlayerInstanceFlagStats{FlagsA: 5}, 0.89, 2},
		{"ten A flags", PlayerInstanceFlagStats{FlagsA: 10}, 0.70, 4},
		{"twenty five A flags", PlayerInstanceFlagStats{FlagsA: 25}, 0.50, 4},
		{"fifty A flags", PlayerInstanceFlagStats{FlagsA: 50}, 0.25, 4},
		{"fifty A flags on a clean account", PlayerInstanceFlagStats{FlagsA: 50}, 0.24, 3},
		{"a hundred A flags blacklist regardless of account", PlayerInstanceFlagStats{FlagsA: 100}, 0, 4},
		{"ninety nine A flags do not", PlayerInstanceFlagStats{FlagsA: 99}, 0, 3},
		{"two bot days with no flags is nothing", PlayerInstanceFlagStats{BotDays: 2}, 0, 0},
		{"three bot days with no flags", PlayerInstanceFlagStats{BotDays: 3}, 0, 2},
		{"nine bot days with no flags", PlayerInstanceFlagStats{BotDays: 9}, 0, 2},
		{"ten bot days with no flags", PlayerInstanceFlagStats{BotDays: 10}, 0, 3},
		{"bot days never lower a flag-based level", PlayerInstanceFlagStats{FlagsA: 5, BotDays: 3}, 0.90, 4},
		{"flags and bot days take the higher level", PlayerInstanceFlagStats{FlagsA: 1, BotDays: 3}, 0, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := GetMinimumCheatLevel(tt.flags, tt.chance); got != tt.want {
				t.Fatalf("level = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestGetCheaterAccountFlagsStrings(t *testing.T) {
	got := GetCheaterAccountFlagsStrings(AccountFlagEmblem | AccountFlagAge | AccountFlagPrivateProfile)

	want := []string{"Age", "PrivateProfile", "Emblem"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	if len(GetCheaterAccountFlagsStrings(0)) != 0 {
		t.Fatal("no flags must produce no labels")
	}
}
