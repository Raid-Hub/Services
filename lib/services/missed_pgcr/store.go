package missed_pgcr

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/lib/pq"
)

const batchSize = 10_000

// Store reads and writes core.missed_pgcr. It never updates or deletes a row.
type Store struct {
	db *sql.DB
}

func NewStore(db *sql.DB) *Store {
	return &Store{db: db}
}

func (s *Store) Archive(ctx context.Context, id int64, reason string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO core.missed_pgcr (instance_id, reason) VALUES ($1, $2) ON CONFLICT (instance_id) DO NOTHING`, id, reason)
	if err != nil {
		return fmt.Errorf("archive missed pgcr %d: %w", id, err)
	}
	return nil
}

func (s *Store) Archived(ctx context.Context, ids IDs) (map[int64]bool, error) {
	return s.lookup(ctx, ids, `SELECT instance_id FROM core.missed_pgcr WHERE instance_id = ANY($1::bigint[])`)
}

// Stored uses the same instance and pgcr join as the duplicate check this replaces.
func (s *Store) Stored(ctx context.Context, ids IDs) (map[int64]bool, error) {
	return s.lookup(ctx, ids,
		`SELECT instance_id FROM core.instance INNER JOIN raw.pgcr USING (instance_id) WHERE instance_id = ANY($1::bigint[])`)
}

func (s *Store) lookup(ctx context.Context, ids IDs, query string) (map[int64]bool, error) {
	found := make(map[int64]bool)
	for chunk := range slices.Chunk(ids, batchSize) {
		rows, err := s.db.QueryContext(ctx, query, pq.Array(chunk))
		if err != nil {
			return nil, fmt.Errorf("look up missed pgcr ids: %w", err)
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			found[id] = true
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return found, nil
}

// CutoffID returns the newest instance id completed at or before olderThan, or 0 if there is none. It
// binary searches the instance primary key, one index seek per probe, because date_completed has no
// plain index. A future-dated row can only lower the result, which archives fewer ids, never more.
func (s *Store) CutoffID(ctx context.Context, olderThan time.Time) (int64, error) {
	var newest int64
	err := s.db.QueryRowContext(ctx,
		`SELECT instance_id FROM core.instance WHERE instance_id < 100000000000 ORDER BY instance_id DESC LIMIT 1`).Scan(&newest)
	if err != nil {
		return 0, fmt.Errorf("find newest instance id: %w", err)
	}
	return FindCutoff(0, newest, func(id int64) (bool, error) {
		var completed time.Time
		err := s.db.QueryRowContext(ctx,
			`SELECT date_completed FROM core.instance WHERE instance_id >= $1 ORDER BY instance_id LIMIT 1`, id).Scan(&completed)
		if err == sql.ErrNoRows {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("probe instance %d: %w", id, err)
		}
		return !completed.After(olderThan), nil
	})
}

// ArchivedRow is a row of core.missed_pgcr.
type ArchivedRow struct {
	InstanceID int64
	RecordedAt time.Time
	Reason     string
}

// Report is a read-only view of the table and the spool.
type Report struct {
	TableRows int64
	SpoolIDs  int
	Rows      []ArchivedRow
	RowsShown int
	RowsLimit int
}

func (s *Store) Report(ctx context.Context, spoolIDs int, limit int) (Report, error) {
	report := Report{SpoolIDs: spoolIDs, RowsLimit: limit}
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM core.missed_pgcr`).Scan(&report.TableRows); err != nil {
		return report, fmt.Errorf("count missed pgcrs: %w", err)
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT instance_id, recorded_at, reason FROM core.missed_pgcr ORDER BY instance_id LIMIT $1`, limit)
	if err != nil {
		return report, fmt.Errorf("list missed pgcrs: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var r ArchivedRow
		if err := rows.Scan(&r.InstanceID, &r.RecordedAt, &r.Reason); err != nil {
			return report, err
		}
		report.Rows = append(report.Rows, r)
	}
	report.RowsShown = len(report.Rows)
	return report, rows.Err()
}

func (r Report) Write(w io.Writer) {
	fmt.Fprintf(w, "core.missed_pgcr rows: %d\nspool ids waiting:     %d\n", r.TableRows, r.SpoolIDs)
	fmt.Fprintf(w, "\nlowest %d rows (showing %d):\n", r.RowsLimit, r.RowsShown)
	for _, row := range r.Rows {
		fmt.Fprintf(w, "  %d  %s  %s\n", row.InstanceID, row.RecordedAt.UTC().Format(time.RFC3339), row.Reason)
	}
}
