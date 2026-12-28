package bots

import "testing"

const bot, human, other = int64(1), int64(2), int64(3)

func TestTeamSize(t *testing.T) {
	roster := NewRoster([]int64{bot})
	cases := []struct {
		name    string
		players []Participant
		want    int
	}{
		{"a shuttle that left early does not make a duo a trio", []Participant{{human, true, 900}, {other, true, 900}, {bot, false, 19}}, 2},
		{"a bot kept in the run as a body counts", []Participant{{human, true, 900}, {bot, false, 60}}, 2},
		{"a registered account that finished counts", []Participant{{human, true, 900}, {bot, true, 30}}, 2},
		{"an unregistered player who left early counts", []Participant{{human, true, 900}, {other, false, 19}}, 2},
		{"a run holding only the bot keeps its size", []Participant{{bot, false, 19}}, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := roster.TeamSize(c.players); got != c.want {
				t.Fatalf("TeamSize = %d, want %d", got, c.want)
			}
		})
	}
}

func TestPreviewingAnAccountLeavesItOutBeforeItIsApproved(t *testing.T) {
	players := []Participant{{human, true, 900}, {other, true, 900}, {bot, false, 19}}

	if got := NewRoster(nil).With(bot).TeamSize(players); got != 2 {
		t.Fatalf("TeamSize = %d, want 2", got)
	}
}
