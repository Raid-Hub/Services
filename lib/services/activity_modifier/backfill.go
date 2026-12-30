package activity_modifier

import (
	"context"
	"database/sql"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"
)

const masterVersionID = 4

var surgeNames = map[string]int64{
	"Arc":    2691200658,
	"Solar":  426976067,
	"Void":   3196075844,
	"Stasis": 3809788899,
	"Strand": 3810297122,
}

// BackfillRange is one historical range of one Master raid.
type BackfillRange struct {
	ActivityID int
	Range
}

type BackfillResult struct {
	Deleted   int
	Inserted  int
	Unchanged int
	// Moved counts stored ranges with the same modifiers whose start was moved back to the backfilled one.
	Moved int
	// Conflicts are ranges left out because a different stored range covers part of the same time.
	Conflicts []BackfillRange
}

// ParseBackfill reads ranges that all end by latestEnd and never overlap within an activity.
func ParseBackfill(r io.Reader, latestEnd time.Time) ([]BackfillRange, error) {
	records, err := csv.NewReader(r).ReadAll()
	if err != nil {
		return nil, fmt.Errorf("read csv: %w", err)
	}

	var ranges []BackfillRange
	for i, record := range records[1:] {
		parsed, err := parseRecord(record, latestEnd)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+2, err)
		}
		for _, next := range parsed {
			for _, previous := range ranges {
				if previous.ActivityID == next.ActivityID && previous.StartsAt.Before(next.EndsAt) && next.StartsAt.Before(previous.EndsAt) {
					return nil, fmt.Errorf("line %d: activity %d overlaps the range starting %s", i+2, next.ActivityID, previous.StartsAt.Format(time.RFC3339))
				}
			}
			ranges = append(ranges, next)
		}
	}
	return ranges, nil
}

func parseRecord(record []string, latestEnd time.Time) ([]BackfillRange, error) {
	if len(record) != 5 {
		return nil, fmt.Errorf("want 5 columns, got %d", len(record))
	}
	startsAt, err := time.Parse(time.RFC3339, record[0])
	if err != nil {
		return nil, fmt.Errorf("starts_at: %w", err)
	}
	endsAt, err := time.Parse(time.RFC3339, record[1])
	if err != nil {
		return nil, fmt.Errorf("ends_at: %w", err)
	}
	if !endsAt.After(startsAt) || endsAt.After(latestEnd) {
		return nil, fmt.Errorf("range must be non-empty and end by %s", latestEnd.Format(time.RFC3339))
	}

	var hashes []int64
	for _, modifier := range strings.Split(record[3], "+") {
		hash, named := surgeNames[modifier]
		if !named {
			if hash, err = strconv.ParseInt(modifier, 10, 64); err != nil {
				return nil, fmt.Errorf("unknown modifier %q", modifier)
			}
		}
		hashes = append(hashes, hash)
	}
	slices.Sort(hashes)
	if len(slices.Compact(slices.Clone(hashes))) != len(hashes) {
		return nil, errors.New("repeated modifier")
	}

	var ranges []BackfillRange
	for _, id := range strings.Split(record[2], "+") {
		activityID, err := strconv.Atoi(id)
		if err != nil {
			return nil, fmt.Errorf("activity id %q: %w", id, err)
		}
		ranges = append(ranges, BackfillRange{activityID, Range{StartsAt: startsAt, EndsAt: endsAt, Hashes: hashes}})
	}
	return ranges, nil
}

// Backfill writes historical Master ranges in one transaction, and rolls it back unless apply is set.
// With replace, every stored Master range starting before cutoff is deleted first; without it,
// stored ranges keep their modifiers and end, though one that starts inside a backfilled range with the same
// modifiers has its start moved back to it.
func (s *Store) Backfill(ctx context.Context, ranges []BackfillRange, cutoff time.Time, replace, apply bool) (BackfillResult, error) {
	var result BackfillResult
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return result, fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('definitions.activity_modifier'))`); err != nil {
		return result, fmt.Errorf("lock: %w", err)
	}
	if replace {
		if result.Deleted, err = deleteBefore(ctx, tx, cutoff); err != nil {
			return result, err
		}
	}

	for _, r := range ranges {
		var stored, identical int
		err := tx.QueryRowContext(ctx, `
			SELECT count(*), count(*) FILTER (WHERE starts_at = $3 AND ends_at >= $4 AND modifier_hashes @> $5 AND modifier_hashes <@ $5)
			FROM definitions.activity_modifier
			WHERE activity_id = $1 AND version_id = $2 AND starts_at < $4 AND ends_at > $3`,
			r.ActivityID, masterVersionID, r.StartsAt, r.EndsAt, pq.Array(r.Hashes)).Scan(&stored, &identical)
		if err != nil {
			return result, fmt.Errorf("activity %d at %s: %w", r.ActivityID, r.StartsAt.Format(time.RFC3339), err)
		}
		switch {
		case stored == 0:
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO definitions.activity_modifier (activity_id, version_id, starts_at, ends_at, modifier_hashes)
				VALUES ($1, $2, $3, $4, $5)`,
				r.ActivityID, masterVersionID, r.StartsAt, r.EndsAt, pq.Array(r.Hashes)); err != nil {
				return result, fmt.Errorf("activity %d at %s: %w", r.ActivityID, r.StartsAt.Format(time.RFC3339), err)
			}
			result.Inserted++
		case stored == 1 && identical == 1:
			result.Unchanged++
		default:
			moved := false
			if stored == 1 {
				if moved, err = moveStart(ctx, tx, r); err != nil {
					return result, fmt.Errorf("activity %d at %s: %w", r.ActivityID, r.StartsAt.Format(time.RFC3339), err)
				}
			}
			if moved {
				result.Moved++
			} else {
				result.Conflicts = append(result.Conflicts, r)
			}
		}
	}

	if !apply {
		return result, nil
	}
	return result, tx.Commit()
}

func moveStart(ctx context.Context, tx *sql.Tx, r BackfillRange) (bool, error) {
	updated, err := tx.ExecContext(ctx, `
		UPDATE definitions.activity_modifier SET starts_at = $3
		WHERE activity_id = $1 AND version_id = $2 AND starts_at > $3 AND starts_at < $4
			AND modifier_hashes @> $5 AND modifier_hashes <@ $5`,
		r.ActivityID, masterVersionID, r.StartsAt, r.EndsAt, pq.Array(r.Hashes))
	if err != nil {
		return false, err
	}
	count, err := updated.RowsAffected()
	return count == 1, err
}

// deleteBefore refuses if a range starting before cutoff runs past it, since only the collector writes such a range.
func deleteBefore(ctx context.Context, tx *sql.Tx, cutoff time.Time) (int, error) {
	var crossing int
	if err := tx.QueryRowContext(ctx, `
		SELECT count(*) FROM definitions.activity_modifier
		WHERE version_id = $1 AND starts_at < $2 AND ends_at > $2`, masterVersionID, cutoff).Scan(&crossing); err != nil {
		return 0, fmt.Errorf("check ranges crossing the cutoff: %w", err)
	}
	if crossing > 0 {
		return 0, fmt.Errorf("%d stored ranges run past %s", crossing, cutoff.Format(time.RFC3339))
	}
	deleted, err := tx.ExecContext(ctx, `
		DELETE FROM definitions.activity_modifier WHERE version_id = $1 AND starts_at < $2`, masterVersionID, cutoff)
	if err != nil {
		return 0, fmt.Errorf("delete: %w", err)
	}
	count, err := deleted.RowsAffected()
	return int(count), err
}
