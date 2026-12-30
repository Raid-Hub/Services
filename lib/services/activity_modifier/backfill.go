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

// BackfillRange is one historical range of one activity version.
type BackfillRange struct {
	Key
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

// ParseBackfill reads ranges that all end by latestEnd and never overlap within an activity version.
func ParseBackfill(r io.Reader, latestEnd time.Time) ([]BackfillRange, error) {
	reader := csv.NewReader(r)
	reader.Comment = '#'
	if _, err := reader.Read(); err != nil {
		return nil, fmt.Errorf("read header: %w", err)
	}

	var ranges []BackfillRange
	for {
		record, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read csv: %w", err)
		}
		line, _ := reader.FieldPos(0)
		parsed, err := parseRecord(record, latestEnd)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", line, err)
		}
		for _, next := range parsed {
			for _, previous := range ranges {
				if previous.Key == next.Key && previous.StartsAt.Before(next.EndsAt) && next.StartsAt.Before(previous.EndsAt) {
					return nil, fmt.Errorf("line %d: activity %d overlaps the range starting %s", line, next.ActivityID, previous.StartsAt.Format(time.RFC3339))
				}
			}
			ranges = append(ranges, next)
		}
	}
	return ranges, nil
}

func parseRecord(record []string, latestEnd time.Time) ([]BackfillRange, error) {
	if len(record) != 6 {
		return nil, fmt.Errorf("want 6 columns, got %d", len(record))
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
	for _, modifier := range strings.Split(record[4], "+") {
		hash, err := strconv.ParseInt(modifier, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("modifier hash %q: %w", modifier, err)
		}
		hashes = append(hashes, hash)
	}
	slices.Sort(hashes)
	if len(slices.Compact(slices.Clone(hashes))) != len(hashes) {
		return nil, errors.New("repeated modifier")
	}

	versionID, err := strconv.Atoi(record[3])
	if err != nil {
		return nil, fmt.Errorf("version id %q: %w", record[3], err)
	}

	var ranges []BackfillRange
	for _, id := range strings.Split(record[2], "+") {
		activityID, err := strconv.Atoi(id)
		if err != nil {
			return nil, fmt.Errorf("activity id %q: %w", id, err)
		}
		ranges = append(ranges, BackfillRange{Key{ActivityID: activityID, VersionID: versionID}, Range{StartsAt: startsAt, EndsAt: endsAt, Hashes: hashes}})
	}
	return ranges, nil
}

// Backfill writes historical ranges in one transaction, and rolls it back unless apply is set.
// With replace, every stored range of the given versions starting before cutoff is deleted first; without it,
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
		if result.Deleted, err = deleteBefore(ctx, tx, versions(ranges), cutoff); err != nil {
			return result, err
		}
	}

	for _, r := range ranges {
		var stored, identical int
		err := tx.QueryRowContext(ctx, `
			SELECT count(*), count(*) FILTER (WHERE starts_at = $3 AND ends_at >= $4 AND modifier_hashes @> $5 AND modifier_hashes <@ $5)
			FROM definitions.activity_modifier
			WHERE activity_id = $1 AND version_id = $2 AND starts_at < $4 AND ends_at > $3`,
			r.ActivityID, r.VersionID, r.StartsAt, r.EndsAt, pq.Array(r.Hashes)).Scan(&stored, &identical)
		if err != nil {
			return result, fmt.Errorf("activity %d at %s: %w", r.ActivityID, r.StartsAt.Format(time.RFC3339), err)
		}
		switch {
		case stored == 0:
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO definitions.activity_modifier (activity_id, version_id, starts_at, ends_at, modifier_hashes)
				VALUES ($1, $2, $3, $4, $5)`,
				r.ActivityID, r.VersionID, r.StartsAt, r.EndsAt, pq.Array(r.Hashes)); err != nil {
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
		r.ActivityID, r.VersionID, r.StartsAt, r.EndsAt, pq.Array(r.Hashes))
	if err != nil {
		return false, err
	}
	count, err := updated.RowsAffected()
	return count == 1, err
}

func versions(ranges []BackfillRange) []int64 {
	var ids []int64
	for _, r := range ranges {
		ids = append(ids, int64(r.VersionID))
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// deleteBefore refuses if a range starting before cutoff runs past it, since only the collector writes such a range.
func deleteBefore(ctx context.Context, tx *sql.Tx, versionIDs []int64, cutoff time.Time) (int, error) {
	var crossing int
	if err := tx.QueryRowContext(ctx, `
		SELECT count(*) FROM definitions.activity_modifier
		WHERE version_id = ANY($1) AND starts_at < $2 AND ends_at > $2`, pq.Array(versionIDs), cutoff).Scan(&crossing); err != nil {
		return 0, fmt.Errorf("check ranges crossing the cutoff: %w", err)
	}
	if crossing > 0 {
		return 0, fmt.Errorf("%d stored ranges run past %s", crossing, cutoff.Format(time.RFC3339))
	}
	deleted, err := tx.ExecContext(ctx, `
		DELETE FROM definitions.activity_modifier WHERE version_id = ANY($1) AND starts_at < $2`, pq.Array(versionIDs), cutoff)
	if err != nil {
		return 0, fmt.Errorf("delete: %w", err)
	}
	count, err := deleted.RowsAffected()
	return int(count), err
}
