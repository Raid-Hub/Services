package cheat_detection

import "testing"

func TestNewlyFlaggedAtTeamSize(t *testing.T) {
	needsThree := &ActivityHeuristic{
		RaidName:         "Test Raid",
		CheckpointName:   "Test Boss",
		CheckpointLowman: map[int][]LowmanData{Any: {{MinPlayers: 3}}},
	}
	cases := []struct {
		name          string
		stored, size  int
		wantNewlyFlag bool
	}{
		{"a trio that is really a duo drops below the minimum", 3, 2, true},
		{"a run still at the minimum stays clean", 4, 3, false},
		{"a run flagged at its stored size is not newly flagged", 2, 1, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			instance := *newInstance(9, 1, c.stored, 500, false, cleanDate)
			if got, why := newlyFlagged(needsThree, instance, c.size); got != c.wantNewlyFlag {
				t.Fatalf("newlyFlagged = %v (%q), want %v", got, why, c.wantNewlyFlag)
			}
		})
	}
}
