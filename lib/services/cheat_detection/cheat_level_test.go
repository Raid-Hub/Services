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

func TestBotCheatLevel(t *testing.T) {
	// Level 2 and up take an account off the leaderboards, so a shifted boundary hides a mild case or
	// leaves a certain bot on the board.
	tests := []struct {
		chance float64
		want   int
	}{
		{0, 0}, {0.24, 0}, {0.25, 1}, {0.49, 1}, {0.5, 2}, {0.84, 2}, {0.85, 3}, {0.95, 3},
	}
	for _, tt := range tests {
		if got := botCheatLevel(tt.chance); got != tt.want {
			t.Fatalf("botCheatLevel(%v) = %d, want %d", tt.chance, got, tt.want)
		}
	}
}

func TestMinimumCheatLevelCombinesFlagsAndBotScore(t *testing.T) {
	tests := []struct {
		name   string
		flags  PlayerInstanceFlagStats
		chance float64
		bot    float64
		want   int
	}{
		{"a bot with no flagged runs is still raised", PlayerInstanceFlagStats{}, 0, 0.95, 3},
		{"a mild bot score with no flags", PlayerInstanceFlagStats{}, 0, 0.3, 1},
		{"no bot score leaves the flag level alone", PlayerInstanceFlagStats{FlagsA: 4}, 0, 0, 2},
		{"a bot score never lowers a flag level", PlayerInstanceFlagStats{FlagsA: 100}, 0, 0.3, 4},
		{"the higher of the two wins", PlayerInstanceFlagStats{FlagsA: 4}, 0, 0.95, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := minimumCheatLevel(tt.flags, tt.chance, tt.bot); got != tt.want {
				t.Fatalf("level = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestBotAccountFlagHasALabel(t *testing.T) {
	got := GetCheaterAccountFlagsStrings(AccountFlagBot | AccountFlagAge)
	if len(got) != 2 || got[1] != "Bot" {
		t.Fatalf("labels = %v, want Age and Bot", got)
	}
}
