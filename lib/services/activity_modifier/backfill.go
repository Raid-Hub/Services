package activity_modifier

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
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
	// Moved counts stored ranges widened back to the backfilled start.
	Moved int
	// Conflicts are ranges left out because a different stored range covers part of the same time.
	Conflicts []BackfillRange
}

type backfillFile struct {
	Steps []struct {
		Step   int `json:"step"`
		Tables struct {
			ActivityModifier []struct {
				ActivityID int       `json:"activity_id"`
				VersionID  int       `json:"version_id"`
				StartsAt   time.Time `json:"starts_at"`
				EndsAt     time.Time `json:"ends_at"`
				Hashes     []int64   `json:"modifier_hashes"`
			} `json:"activity_modifier"`
		} `json:"tables"`
	} `json:"steps"`
}

// ParseBackfill reads ranges from a seed file. They all end by latestEnd and never overlap within an activity version.
func ParseBackfill(r io.Reader, latestEnd time.Time) ([]BackfillRange, error) {
	var file backfillFile
	decoder := json.NewDecoder(r)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return nil, fmt.Errorf("read seed file: %w", err)
	}

	var ranges []BackfillRange
	seen := map[Key][]Range{}
	for _, step := range file.Steps {
		for i, record := range step.Tables.ActivityModifier {
			next := BackfillRange{
				Key{ActivityID: record.ActivityID, VersionID: record.VersionID},
				Range{StartsAt: record.StartsAt, EndsAt: record.EndsAt, Hashes: slices.Sorted(slices.Values(record.Hashes))},
			}
			if err := next.validate(latestEnd, seen[next.Key]); err != nil {
				return nil, fmt.Errorf("record %d (activity %d, starting %s): %w", i+1, next.ActivityID, next.StartsAt.Format(time.RFC3339), err)
			}
			seen[next.Key] = append(seen[next.Key], next.Range)
			ranges = append(ranges, next)
		}
	}
	return ranges, nil
}

func (r BackfillRange) validate(latestEnd time.Time, previous []Range) error {
	if r.ActivityID <= 0 || r.VersionID <= 0 {
		return errors.New("activity_id and version_id are required")
	}
	if !r.EndsAt.After(r.StartsAt) || r.EndsAt.After(latestEnd) {
		return fmt.Errorf("range must be non-empty and end by %s", latestEnd.Format(time.RFC3339))
	}
	if len(r.Hashes) == 0 || len(slices.Compact(slices.Clone(r.Hashes))) != len(r.Hashes) {
		return errors.New("modifier_hashes must be non-empty without repeats")
	}
	for _, other := range previous {
		if other.StartsAt.Before(r.EndsAt) && r.StartsAt.Before(other.EndsAt) {
			return fmt.Errorf("overlaps the range starting %s", other.StartsAt.Format(time.RFC3339))
		}
	}
	return nil
}

// Backfill writes historical ranges in one transaction, and rolls it back unless apply is set.
// With replace, every stored range of the given versions starting before cutoff is deleted first; without it,
// stored ranges are left as they are, except that one starting inside a backfilled range, with no modifier the
// backfilled range lacks, is moved back to its start and given its modifiers. Its end is kept.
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
		UPDATE definitions.activity_modifier SET starts_at = $3, modifier_hashes = $5
		WHERE activity_id = $1 AND version_id = $2 AND starts_at > $3 AND starts_at < $4
			AND modifier_hashes <@ $5`,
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
