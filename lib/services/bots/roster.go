// Package bots knows which utility accounts are left out of a run's team size.
package bots

// A bot present this long or longer may be standing in as a body for a mechanic, so it counts.
const shuttleCutoffSeconds = 60

type Participant struct {
	MembershipId      int64
	Finished          bool
	TimePlayedSeconds int
}

func (p Participant) leftEarly() bool {
	return !p.Finished && p.TimePlayedSeconds < shuttleCutoffSeconds
}

// Roster is the set of approved bot accounts.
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

// With returns the roster as it would be if the account were approved.
func (r Roster) With(membershipId int64) Roster {
	approved := map[int64]bool{membershipId: true}
	for id := range r.approved {
		approved[id] = true
	}
	return Roster{approved: approved}
}

// TeamSize counts the players, leaving out approved bots that did not finish and left early.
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
