package bots

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
)

// Activity is what an account did across a window of recent runs.
type Activity struct {
	MembershipId int64 `json:"-"`
	Runs         int   `json:"runs"`
	Completions  int   `json:"completions"`
	EarlyExits   int   `json:"earlyExits"`
}

// LooksLikeShuttle reports whether the account finishes at most one run in a hundred and leaves
// most of them within the cut-off.
func (a Activity) LooksLikeShuttle(minRuns int) bool {
	return a.Runs >= minRuns && a.Completions*100 <= a.Runs && a.EarlyExits*2 > a.Runs
}

// Finder proposes accounts for the registry. It only ever adds candidates.
type Finder struct {
	db *sql.DB
}

func NewFinder(db *sql.DB) Finder {
	return Finder{db: db}
}

// Find returns the unregistered accounts that look like shuttles in the latest idWindow instance ids.
func (f Finder) Find(ctx context.Context, idWindow int64, minRuns int) ([]Activity, error) {
	rows, err := f.db.QueryContext(ctx, `
		SELECT ip.membership_id,
			COUNT(*),
			COUNT(*) FILTER (WHERE ip.completed),
			COUNT(*) FILTER (WHERE NOT ip.completed AND ip.time_played_seconds < $1)
		FROM core.instance_player ip
		WHERE ip.instance_id > (SELECT MAX(instance_id) FROM core.instance) - $2::bigint
			AND NOT EXISTS (SELECT 1 FROM core.bot_account b WHERE b.membership_id = ip.membership_id)
		GROUP BY ip.membership_id
		HAVING COUNT(*) >= $3`, shuttleCutoffSeconds, idWindow, minRuns)
	if err != nil {
		return nil, fmt.Errorf("reading recent activity: %w", err)
	}
	defer rows.Close()

	var found []Activity
	for rows.Next() {
		var a Activity
		if err := rows.Scan(&a.MembershipId, &a.Runs, &a.Completions, &a.EarlyExits); err != nil {
			return nil, fmt.Errorf("reading account activity: %w", err)
		}
		if a.LooksLikeShuttle(minRuns) {
			found = append(found, a)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading recent activity: %w", err)
	}
	return found, nil
}

// Propose adds the account as a candidate, leaving any existing row alone.
func (f Finder) Propose(ctx context.Context, a Activity) error {
	evidence, err := json.Marshal(a)
	if err != nil {
		return fmt.Errorf("encoding evidence for account %d: %w", a.MembershipId, err)
	}
	if _, err := f.db.ExecContext(ctx, `
		INSERT INTO core.bot_account (membership_id, status, evidence)
		VALUES ($1, 'candidate', $2)
		ON CONFLICT (membership_id) DO NOTHING`, a.MembershipId, evidence); err != nil {
		return fmt.Errorf("proposing account %d: %w", a.MembershipId, err)
	}
	return nil
}
