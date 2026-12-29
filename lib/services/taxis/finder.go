package taxis

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

// Taxis hand over and go in about 20 seconds; players who load in to reset or look around take about a minute.
const dropInSeconds = 30

// Activity is what an account did across a window of recent runs.
type Activity struct {
	MembershipId int64 `json:"-"`
	Runs         int   `json:"runs"`
	Completions  int   `json:"completions"`
	DropIns      int   `json:"dropIns"`
}

// LooksLikeTaxi reports whether the account finishes at most one run in a hundred and, in most
// of them, leaves quickly from a run someone else was also in.
func (a Activity) LooksLikeTaxi(minRuns int) bool {
	return a.Runs >= minRuns && a.Completions*100 <= a.Runs && a.DropIns*2 > a.Runs
}

// Completed and drop-in runs are counted per distinct run because ClickHouse can hold a run twice.
const recentActivityQuery = `
	SELECT pid,
		uniqExact(instance_id) AS runs,
		uniqExactIf(instance_id, player_completed = 1),
		uniqExactIf(instance_id, player_completed = 0 AND seconds_played < ? AND length(players.membership_id) > 1)
	FROM instance
	ARRAY JOIN players.membership_id AS pid,
		players.completed AS player_completed,
		players.time_played_seconds AS seconds_played
	WHERE date_completed >= ?
	GROUP BY pid
	HAVING runs >= ?`

// registry maps each listed account to its status.
type registry map[int64]string

// compare returns the matches not yet listed, and the candidates that no longer match. Approved and
// rejected accounts are in neither.
func (r registry) compare(matches []Activity) (proposed []Activity, stale []int64) {
	matched := map[int64]bool{}
	for _, a := range matches {
		matched[a.MembershipId] = true
		if _, listed := r[a.MembershipId]; !listed {
			proposed = append(proposed, a)
		}
	}
	for id, status := range r {
		if status == "candidate" && !matched[id] {
			stale = append(stale, id)
		}
	}
	slices.Sort(stale)
	return proposed, stale
}

// Finder keeps the registry's candidates current from activity in ClickHouse. It never touches an
// account that has been approved or rejected.
type Finder struct {
	db       *sql.DB
	activity driver.Conn
}

func NewFinder(db *sql.DB, activity driver.Conn) Finder {
	return Finder{db: db, activity: activity}
}

// Find looks at runs completed since the given time. It returns the unlisted accounts that look like
// taxis, and the candidates that no longer do.
func (f Finder) Find(ctx context.Context, since time.Time, minRuns int) ([]Activity, []int64, error) {
	registered, err := f.registered(ctx)
	if err != nil {
		return nil, nil, err
	}

	rows, err := f.activity.Query(ctx, recentActivityQuery, dropInSeconds, since, uint64(minRuns))
	if err != nil {
		return nil, nil, fmt.Errorf("reading recent activity: %w", err)
	}
	defer rows.Close()

	var found []Activity
	for rows.Next() {
		var membershipId int64
		var runs, completions, dropIns uint64
		if err := rows.Scan(&membershipId, &runs, &completions, &dropIns); err != nil {
			return nil, nil, fmt.Errorf("reading account activity: %w", err)
		}
		a := Activity{
			MembershipId: membershipId,
			Runs:         int(runs),
			Completions:  int(completions),
			DropIns:      int(dropIns),
		}
		if a.LooksLikeTaxi(minRuns) {
			found = append(found, a)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("reading recent activity: %w", err)
	}
	proposed, stale := registered.compare(found)
	return proposed, stale, nil
}

func (f Finder) registered(ctx context.Context) (registry, error) {
	rows, err := f.db.QueryContext(ctx, `SELECT membership_id, status FROM core.bot_account`)
	if err != nil {
		return nil, fmt.Errorf("reading registered accounts: %w", err)
	}
	defer rows.Close()

	registered := registry{}
	for rows.Next() {
		var membershipId int64
		var status string
		if err := rows.Scan(&membershipId, &status); err != nil {
			return nil, fmt.Errorf("reading a registered account: %w", err)
		}
		registered[membershipId] = status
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

// Withdraw removes the account if it is still only a candidate.
func (f Finder) Withdraw(ctx context.Context, membershipId int64) error {
	if _, err := f.db.ExecContext(ctx, `
		DELETE FROM core.bot_account
		WHERE membership_id = $1 AND status = 'candidate'`, membershipId); err != nil {
		return fmt.Errorf("withdrawing account %d: %w", membershipId, err)
	}
	return nil
}
