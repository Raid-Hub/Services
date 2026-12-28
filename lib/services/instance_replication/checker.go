package instance_replication

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/lib/pq"
)

const (
	checkBatchSize = 2000
	// maxQueued keeps the outbox short while history is being queued, so live changes behind it are still copied quickly.
	maxQueued = 5000
)

// Checker compares the runs in Postgres with their ClickHouse copies.
type Checker struct {
	db   *sql.DB
	conn driver.Conn
}

func NewChecker(db *sql.DB, conn driver.Conn) Checker {
	return Checker{db: db, conn: conn}
}

type CheckOptions struct {
	// After and Through bound the run IDs to check: above After, up to and including Through.
	After, Through int64
	// Queue sends every difference to iris through the outbox.
	Queue bool
	// ConfirmAfter is how long to wait before comparing a differing batch again. A run being copied right now differs
	// for a moment, and only differences found both times count. Zero counts them at once.
	ConfirmAfter time.Duration
}

type CheckResult struct {
	Checked, Missing, Changed, Extra int
	// Last is the highest run ID checked, to resume from.
	Last int64
}

// LastRuns returns the options' After value that covers the newest count runs.
func (c Checker) LastRuns(ctx context.Context, count int) (int64, error) {
	var after int64
	err := c.db.QueryRowContext(ctx, `
		SELECT COALESCE((SELECT instance_id FROM core.instance ORDER BY instance_id DESC OFFSET $1 LIMIT 1), 0)`, count).Scan(&after)
	if err != nil {
		return 0, fmt.Errorf("finding the newest %d runs: %w", count, err)
	}
	return after, nil
}

// Check walks the runs in ID order and calls progress after each batch.
func (c Checker) Check(ctx context.Context, options CheckOptions, progress func(CheckResult)) (CheckResult, error) {
	result := CheckResult{Last: options.After}
	for {
		if options.Queue {
			if err := c.waitForRoom(ctx); err != nil {
				return result, err
			}
		}
		ids, err := c.idsAfter(ctx, result.Last, options.Through)
		if err != nil || len(ids) == 0 {
			return result, err
		}

		differences, err := c.compare(ctx, result.Last, ids)
		if err != nil {
			return result, err
		}
		if len(differences.all()) > 0 && options.ConfirmAfter > 0 {
			select {
			case <-ctx.Done():
				return result, ctx.Err()
			case <-time.After(options.ConfirmAfter):
			}
			again, err := c.compare(ctx, result.Last, ids)
			if err != nil {
				return result, err
			}
			differences = again.foundIn(differences)
		}
		if options.Queue {
			if err := c.queue(ctx, differences.all()); err != nil {
				return result, err
			}
		}

		result.Checked += len(ids)
		result.Missing += len(differences.Missing)
		result.Changed += len(differences.Changed)
		result.Extra += len(differences.Extra)
		result.Last = ids[len(ids)-1]
		progress(result)
	}
}

func (c Checker) idsAfter(ctx context.Context, after, through int64) ([]int64, error) {
	var ids pq.Int64Array
	err := c.db.QueryRowContext(ctx, `
		SELECT ARRAY(SELECT instance_id FROM core.instance WHERE instance_id > $1 AND instance_id <= $2 ORDER BY instance_id LIMIT $3)`,
		after, through, checkBatchSize).Scan(&ids)
	if err != nil {
		return nil, fmt.Errorf("listing runs after %d: %w", after, err)
	}
	return ids, nil
}

// compare checks the given runs, and looks for ClickHouse rows Postgres does not have between after and the last of them.
func (c Checker) compare(ctx context.Context, after int64, ids []int64) (Differences, error) {
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return Differences{}, fmt.Errorf("starting check read: %w", err)
	}
	defer tx.Rollback()
	instances, err := snapshotReader{ctx: ctx, tx: tx}.instances(ids)
	if err != nil {
		return Differences{}, err
	}

	inPostgres := make([]copiedRow, len(instances))
	days := map[string]bool{}
	for i, inst := range instances {
		inPostgres[i] = newCopiedRow(inst.columns())
		for offset := -1; offset <= 1; offset++ {
			days[inst.DateCompleted.UTC().AddDate(0, 0, offset).Format(time.DateOnly)] = true
		}
	}
	inClickHouse, err := c.copies(ctx, after, ids[len(ids)-1], days)
	if err != nil {
		return Differences{}, err
	}
	return newDifferences(inPostgres, inClickHouse), nil
}

// copies reads the ClickHouse rows in an ID range. ClickHouse sorts by date, so the days keep it from reading every run.
func (c Checker) copies(ctx context.Context, after, through int64, days map[string]bool) ([]copiedRow, error) {
	dates := make([]string, 0, len(days))
	for day := range days {
		dates = append(dates, day)
	}
	rows, err := c.conn.Query(ctx, `
		SELECT * FROM instance_live
		WHERE toDate(date_completed, 'UTC') IN (SELECT toDate(arrayJoin(?))) AND instance_id > ? AND instance_id <= ?`, dates, after, through)
	if err != nil {
		return nil, fmt.Errorf("loading copies after %d: %w", after, err)
	}
	defer rows.Close()

	var copies []copiedRow
	for rows.Next() {
		var inst struct {
			id                                        int64
			hash, playerCount, duration               uint32
			completed, fresh, flawless, isWhitelisted uint8
			started, dateCompleted                    time.Time
			platformType, seasonId                    uint16
			score                                     int32
			players                                   []map[string]any
			skulls                                    []uint32
		}
		if err := rows.Scan(&inst.id, &inst.hash, &inst.completed, &inst.playerCount, &inst.fresh, &inst.flawless, &inst.started,
			&inst.dateCompleted, &inst.platformType, &inst.duration, &inst.score, &inst.players, &inst.isWhitelisted,
			&inst.seasonId, &inst.skulls); err != nil {
			return nil, fmt.Errorf("reading a copy: %w", err)
		}
		copies = append(copies, newCopiedRow([]any{inst.id, inst.hash, inst.completed, inst.playerCount, inst.fresh, inst.flawless,
			inst.started, inst.dateCompleted, inst.platformType, inst.duration, inst.score, inst.players, inst.isWhitelisted,
			inst.seasonId, inst.skulls}))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading copies: %w", err)
	}
	return copies, nil
}

func (c Checker) queue(ctx context.Context, changes []Change) error {
	if len(changes) == 0 {
		return nil
	}
	ids := make([]int64, len(changes))
	dates := make([]sql.NullString, len(changes))
	for i, change := range changes {
		ids[i] = change.InstanceId
		if change.OldDateCompleted != nil {
			dates[i] = sql.NullString{String: change.OldDateCompleted.UTC().Format(time.RFC3339), Valid: true}
		}
	}
	if _, err := c.db.ExecContext(ctx, `
		INSERT INTO clickhouse_sync.instance_outbox (instance_id, old_date_completed)
		SELECT * FROM unnest($1::bigint[], $2::timestamptz[])`, pq.Array(ids), pq.Array(dates)); err != nil {
		return fmt.Errorf("queueing %d runs: %w", len(changes), err)
	}
	return nil
}

// waitForRoom returns once iris has worked the outbox down.
func (c Checker) waitForRoom(ctx context.Context) error {
	for {
		var queued int
		if err := c.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM (SELECT FROM clickhouse_sync.instance_outbox LIMIT $1) q`, maxQueued).Scan(&queued); err != nil {
			return fmt.Errorf("measuring the outbox: %w", err)
		}
		if queued < maxQueued {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}
