package cheat_detection

import "testing"

func TestBotDetectorLevelFor(t *testing.T) {
	// Level 2 removes a player from every leaderboard, so a retune of these boundaries either
	// hides a person who had a couple of unusually repetitive days or lets a sustained bot stay on the board.
	tests := []struct {
		name    string
		botDays int
		want    int
	}{
		{"no bot days", 0, 0},
		{"one repetitive day is not a bot", 1, 0},
		{"two repetitive days are not a bot", 2, 0},
		{"three bot days", 3, 2},
		{"nine bot days", 9, 2},
		{"ten bot days", 10, 3},
		{"a long run of bot days", 60, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := (BotDetector{}).LevelFor(tt.botDays); got != tt.want {
				t.Fatalf("level = %d, want %d", got, tt.want)
			}
		})
	}
}
