package instance_replication

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"time"

	"github.com/lib/pq"
)

// Advisory locks share one number space per database, so this must stay unique among the callers of pg_advisory_lock.
const outboxLockId = 1760001

// PostgresOutbox reads clickhouse_sync.instance_outbox. The lock belongs to one connection, so every outbox statement runs on it:
// losing the connection loses the lock and fails the batch together.
type PostgresOutbox struct {
	db     *sql.DB
	reader InstanceReader
	conn   *sql.Conn
}

func NewPostgresOutbox(db *sql.DB) *PostgresOutbox {
	return &PostgresOutbox{db: db, reader: NewInstanceReader(db)}
}

// Acquire takes the outbox lock, or reports false when another process has it.
func (o *PostgresOutbox) Acquire(ctx context.Context) (bool, error) {
	if o.conn != nil {
		return true, nil
	}
	conn, err := o.db.Conn(ctx)
	if err != nil {
		return false, fmt.Errorf("connecting for the outbox: %w", err)
	}
	var held bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, outboxLockId).Scan(&held); err != nil {
		conn.Close()
		return false, fmt.Errorf("locking the outbox: %w", err)
	}
	if !held {
		return false, conn.Close()
	}
	o.conn = conn
	return true, nil
}

// Release drops the connection instead of returning it to the pool, where it would keep holding the lock.
func (o *PostgresOutbox) Release() {
	if o.conn == nil {
		return
	}
	o.conn.Raw(func(any) error { return driver.ErrBadConn })
	o.conn = nil
}

// Next reads queued changes, then the current rows of their instances. Reading the rows afterwards means they include
// every change in the batch. Most of the batch is the oldest changes, and the rest is the newest, so that new runs
// do not wait behind a bulk update. Copying out of order is safe because the rows are always current.
func (o *PostgresOutbox) Next(ctx context.Context, limit int) (Batch, error) {
	batch, err := o.changes(ctx, limit)
	if err != nil || len(batch.Changes) == 0 {
		return batch, err
	}
	if err := o.conn.QueryRowContext(ctx, `SELECT nextval('clickhouse_sync.instance_replica_version')`).Scan(&batch.Version); err != nil {
		return Batch{}, fmt.Errorf("taking a replica version: %w", err)
	}
	batch.Instances, err = o.reader.Read(ctx, batch.instanceIds())
	if err != nil {
		return Batch{}, err
	}
	return batch, nil
}

func (o *PostgresOutbox) changes(ctx context.Context, limit int) (Batch, error) {
	newest := limit / 4
	rows, err := o.conn.QueryContext(ctx, `
		WITH oldest AS (SELECT * FROM clickhouse_sync.instance_outbox ORDER BY seq LIMIT $1),
			newest AS (SELECT * FROM clickhouse_sync.instance_outbox ORDER BY seq DESC LIMIT $2)
		SELECT seq, instance_id, old_date_completed, EXTRACT(EPOCH FROM NOW() - queued_at)
		FROM (SELECT * FROM oldest UNION SELECT * FROM newest) queued`, limit-newest, newest)
	if err != nil {
		return Batch{}, fmt.Errorf("loading outbox changes: %w", err)
	}
	defer rows.Close()

	var batch Batch
	for rows.Next() {
		var c Change
		var age float64
		if err := rows.Scan(&c.Seq, &c.InstanceId, &c.OldDateCompleted, &age); err != nil {
			return Batch{}, fmt.Errorf("reading an outbox change: %w", err)
		}
		batch.Changes = append(batch.Changes, c)
		batch.OldestAge = max(batch.OldestAge, time.Duration(age*float64(time.Second)))
	}
	if err := rows.Err(); err != nil {
		return Batch{}, fmt.Errorf("reading outbox changes: %w", err)
	}
	return batch, nil
}

// Clear deletes exactly the given changes. A change queued since they were read stays for the next batch.
func (o *PostgresOutbox) Clear(ctx context.Context, changes []Change) error {
	seqs := make([]int64, len(changes))
	for i, c := range changes {
		seqs[i] = c.Seq
	}
	if _, err := o.conn.ExecContext(ctx, `DELETE FROM clickhouse_sync.instance_outbox WHERE seq = ANY($1)`, pq.Array(seqs)); err != nil {
		return fmt.Errorf("clearing %d changes: %w", len(changes), err)
	}
	return nil
}
