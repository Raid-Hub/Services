package taxis

import (
	"database/sql"
	"fmt"

	"github.com/lib/pq"
)

type Querier interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

// LoadRoster returns the approved taxis among the players who left early, without a query when nobody did.
func LoadRoster(db Querier, players []Participant) (Roster, error) {
	var suspects []int64
	for _, p := range players {
		if p.leftEarly() {
			suspects = append(suspects, p.MembershipId)
		}
	}
	if len(suspects) == 0 {
		return Roster{}, nil
	}

	rows, err := db.Query(`SELECT membership_id FROM core.bot_account WHERE status = 'approved' AND membership_id = ANY($1)`, pq.Array(suspects))
	if err != nil {
		return Roster{}, fmt.Errorf("loading taxi accounts: %w", err)
	}
	defer rows.Close()

	var approved []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return Roster{}, fmt.Errorf("reading taxi account: %w", err)
		}
		approved = append(approved, id)
	}
	return NewRoster(approved), rows.Err()
}
