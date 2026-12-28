// Package taxis knows which utility accounts are left out of a run's team size.
package taxis

// A taxi present this long or longer may be standing in as a body for a mechanic, so it counts.
const taxiCutoffSeconds = 60

type Participant struct {
	MembershipId      int64
	Finished          bool
	TimePlayedSeconds int
}

func (p Participant) leftEarly() bool {
	return !p.Finished && p.TimePlayedSeconds < taxiCutoffSeconds
}

// Roster is the set of approved taxi accounts.
type Roster struct {
	approved map[int64]bool
}

func NewRoster(membershipIds []int64) Roster {
	approved := make(map[int64]bool, len(membershipIds))
	for _, id := range membershipIds {
		approved[id] = true
	}
	return Roster{approved: approved}
}

// TeamSize counts the players, leaving out approved taxis that did not finish and left early.
func (r Roster) TeamSize(players []Participant) int {
	size := 0
	for _, p := range players {
		if !r.approved[p.MembershipId] || !p.leftEarly() {
			size++
		}
	}
	if size == 0 {
		return len(players)
	}
	return size
}
