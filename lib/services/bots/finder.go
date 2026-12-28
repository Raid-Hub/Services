package bots

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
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

// Completed and left-early runs are counted per distinct run because ClickHouse can hold a run twice.
const recentActivityQuery = `
	SELECT pid,
		uniqExact(instance_id) AS runs,
		uniqExactIf(instance_id, player_completed = 1),
		uniqExactIf(instance_id, player_completed = 0 AND seconds_played < ?)
	FROM instance
	ARRAY JOIN players.membership_id AS pid,
		players.completed AS player_completed,
		players.time_played_seconds AS seconds_played
	WHERE date_completed >= ?
	GROUP BY pid
	HAVING runs >= ?`

// Finder proposes accounts for the registry. It reads activity from ClickHouse and only ever adds
// candidates.
type Finder struct {
	db       *sql.DB
	activity driver.Conn
}

func NewFinder(db *sql.DB, activity driver.Conn) Finder {
	return Finder{db: db, activity: activity}
}

// Find returns the unregistered accounts that look like shuttles in runs completed since the given time.
func (f Finder) Find(ctx context.Context, since time.Time, minRuns int) ([]Activity, error) {
	registered, err := f.registered(ctx)
	if err != nil {
		return nil, err
	}

	rows, err := f.activity.Query(ctx, recentActivityQuery, shuttleCutoffSeconds, since, uint64(minRuns))
	if err != nil {
		return nil, fmt.Errorf("reading recent activity: %w", err)
	}
	defer rows.Close()

	var found []Activity
	for rows.Next() {
		var membershipId int64
		var runs, completions, earlyExits uint64
		if err := rows.Scan(&membershipId, &runs, &completions, &earlyExits); err != nil {
			return nil, fmt.Errorf("reading account activity: %w", err)
		}
		a := Activity{
			MembershipId: membershipId,
			Runs:         int(runs),
			Completions:  int(completions),
			EarlyExits:   int(earlyExits),
		}
		if !registered[membershipId] && a.LooksLikeShuttle(minRuns) {
			found = append(found, a)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading recent activity: %w", err)
	}
	return found, nil
}

func (f Finder) registered(ctx context.Context) (map[int64]bool, error) {
	rows, err := f.db.QueryContext(ctx, `SELECT membership_id FROM core.bot_account`)
	if err != nil {
		return nil, fmt.Errorf("reading registered accounts: %w", err)
	}
	defer rows.Close()

	registered := map[int64]bool{}
	for rows.Next() {
		var membershipId int64
		if err := rows.Scan(&membershipId); err != nil {
			return nil, fmt.Errorf("reading a registered account: %w", err)
		}
		registered[membershipId] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading registered accounts: %w", err)
	}
	return registered, nil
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
