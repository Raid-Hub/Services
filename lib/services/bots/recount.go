package bots

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/lib/pq"
)

const recountBatchSize = 1000

type RecountResult struct {
	Scanned int
	Changed int
}

// Recounter rewrites the team size of the runs an account left early. It is safe to run again.
type Recounter struct {
	db *sql.DB
}

func NewRecounter(db *sql.DB) Recounter {
	return Recounter{db: db}
}

// Pending lists decided accounts not yet recounted. The delay lets runs that were being stored during the decision commit first.
func (r Recounter) Pending(ctx context.Context) ([]int64, error) {
	return r.ids(ctx, `
		SELECT membership_id FROM core.bot_account
		WHERE status <> 'candidate'
			AND decided_at < NOW() - INTERVAL '5 minutes'
			AND (recounted_at IS NULL OR recounted_at < decided_at)
		ORDER BY decided_at`)
}

// Resize is a run whose stored team size differs from what the roster gives.
type Resize struct {
	InstanceId int64
	Size       int
}

// Recount walks the runs the account left early. With apply false nothing is written.
func (r Recounter) Recount(ctx context.Context, membershipId int64, apply bool) (RecountResult, error) {
	var result RecountResult
	started := time.Now()
	err := r.walk(ctx, membershipId, func(batch []int64) error {
		changed, err := r.recountBatch(ctx, batch, apply)
		result.Scanned += len(batch)
		result.Changed += changed
		return err
	})
	if err != nil {
		return result, err
	}

	if apply {
		if _, err := r.db.ExecContext(ctx, `UPDATE core.bot_account SET recounted_at = $2 WHERE membership_id = $1`, membershipId, started); err != nil {
			return result, fmt.Errorf("marking account %d recounted: %w", membershipId, err)
		}
	}
	return result, nil
}

// Preview lists the runs that approving the account would resize, whatever its status. It writes nothing.
func (r Recounter) Preview(ctx context.Context, membershipId int64) ([]Resize, error) {
	var resizes []Resize
	err := r.walk(ctx, membershipId, func(batch []int64) error {
		found, err := r.resizes(ctx, batch, func(roster Roster) Roster { return roster.With(membershipId) })
		resizes = append(resizes, found...)
		return err
	})
	return resizes, err
}

func (r Recounter) walk(ctx context.Context, membershipId int64, visit func([]int64) error) error {
	cursor := int64(0)
	for {
		batch, err := r.ids(ctx, `
			SELECT instance_id FROM core.instance_player
			WHERE membership_id = $1 AND instance_id > $2 AND NOT completed AND time_played_seconds < $3
			ORDER BY instance_id LIMIT $4`, membershipId, cursor, shuttleCutoffSeconds, recountBatchSize)
		if err != nil {
			return fmt.Errorf("listing runs of account %d: %w", membershipId, err)
		}
		if len(batch) == 0 {
			return nil
		}
		if err := visit(batch); err != nil {
			return err
		}
		cursor = batch[len(batch)-1]
	}
}

func (r Recounter) recountBatch(ctx context.Context, instanceIds []int64, apply bool) (int, error) {
	resizes, err := r.resizes(ctx, instanceIds, func(roster Roster) Roster { return roster })
	if err != nil {
		return 0, err
	}
	var ids, sizes []int64
	for _, resize := range resizes {
		ids = append(ids, resize.InstanceId)
		sizes = append(sizes, int64(resize.Size))
	}
	if apply && len(ids) > 0 {
		if _, err := r.db.ExecContext(ctx, `
			UPDATE core.instance i SET player_count = u.size
			FROM unnest($1::bigint[], $2::int[]) AS u(instance_id, size)
			WHERE i.instance_id = u.instance_id`, pq.Array(ids), pq.Array(sizes)); err != nil {
			return 0, fmt.Errorf("updating team sizes: %w", err)
		}
	}
	return len(ids), nil
}

func (r Recounter) resizes(ctx context.Context, instanceIds []int64, adjust func(Roster) Roster) ([]Resize, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT i.instance_id, i.player_count, ip.membership_id, ip.completed, ip.time_played_seconds
		FROM core.instance i
		JOIN core.instance_player ip USING (instance_id)
		WHERE i.instance_id = ANY($1)`, pq.Array(instanceIds))
	if err != nil {
		return nil, fmt.Errorf("loading runs: %w", err)
	}
	defer rows.Close()

	stored := map[int64]int{}
	teams := map[int64][]Participant{}
	var everyone []Participant
	for rows.Next() {
		var instanceId int64
		var size int
		var p Participant
		if err := rows.Scan(&instanceId, &size, &p.MembershipId, &p.Finished, &p.TimePlayedSeconds); err != nil {
			return nil, fmt.Errorf("reading run player: %w", err)
		}
		stored[instanceId] = size
		teams[instanceId] = append(teams[instanceId], p)
		everyone = append(everyone, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading runs: %w", err)
	}

	roster, err := LoadRoster(r.db, everyone)
	if err != nil {
		return nil, err
	}
	roster = adjust(roster)
	var resizes []Resize
	for instanceId, team := range teams {
		if size := roster.TeamSize(team); size != stored[instanceId] {
			resizes = append(resizes, Resize{InstanceId: instanceId, Size: size})
		}
	}
	return resizes, nil
}

func (r Recounter) ids(ctx context.Context, query string, args ...any) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
