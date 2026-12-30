package activity_modifier

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/lib/pq"
)

type Store struct {
	db *sql.DB
}

func NewStore(db *sql.DB) *Store {
	return &Store{db: db}
}

// Activities maps every activity hash in the definitions to its activity version.
func (s *Store) Activities(ctx context.Context) (map[uint32]Activity, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT av.hash, av.activity_id, av.version_id, ad.is_raid AND vd.name = 'Master'
		FROM definitions.activity_version av
		JOIN definitions.activity_definition ad ON ad.id = av.activity_id
		JOIN definitions.version_definition vd ON vd.id = av.version_id`)
	if err != nil {
		return nil, fmt.Errorf("load activity versions: %w", err)
	}
	defer rows.Close()

	activities := map[uint32]Activity{}
	for rows.Next() {
		var hash int64
		var activity Activity
		if err := rows.Scan(&hash, &activity.ActivityID, &activity.VersionID, &activity.IsMasterRaid); err != nil {
			return nil, fmt.Errorf("scan activity version: %w", err)
		}
		activities[uint32(hash)] = activity
	}
	return activities, rows.Err()
}

// Apply writes every change from one poll in a single transaction and returns the step taken for each observation.
func (s *Store) Apply(ctx context.Context, observations []Observation, now time.Time) ([]Step, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('definitions.activity_modifier'))`); err != nil {
		return nil, fmt.Errorf("lock: %w", err)
	}

	steps := make([]Step, 0, len(observations))
	for _, seen := range observations {
		step, err := apply(ctx, tx, seen, now)
		if err != nil {
			return nil, fmt.Errorf("activity %d version %d: %w", seen.ActivityID, seen.VersionID, err)
		}
		steps = append(steps, step)
	}
	return steps, tx.Commit()
}

func apply(ctx context.Context, tx *sql.Tx, seen Observation, now time.Time) (Step, error) {
	latest := &Range{}
	err := tx.QueryRowContext(ctx, `
		SELECT starts_at, ends_at, modifier_hashes
		FROM definitions.activity_modifier
		WHERE activity_id = $1 AND version_id = $2
		ORDER BY starts_at DESC
		LIMIT 1`, seen.ActivityID, seen.VersionID).
		Scan(&latest.StartsAt, &latest.EndsAt, pq.Array(&latest.Hashes))
	if errors.Is(err, sql.ErrNoRows) {
		latest = nil
	} else if err != nil {
		return Step{}, fmt.Errorf("load latest range: %w", err)
	}

	step := Plan(latest, seen, now)
	switch step.Action {
	case Open:
		err = insert(ctx, tx, seen, step.Boundary)
	case Extend:
		_, err = tx.ExecContext(ctx, `
			UPDATE definitions.activity_modifier SET ends_at = $4
			WHERE activity_id = $1 AND version_id = $2 AND starts_at = $3`,
			seen.ActivityID, seen.VersionID, latest.StartsAt, seen.EndsAt)
	case CloseAndOpen:
		_, err = tx.ExecContext(ctx, `
			UPDATE definitions.activity_modifier SET ends_at = $4
			WHERE activity_id = $1 AND version_id = $2 AND starts_at = $3`,
			seen.ActivityID, seen.VersionID, latest.StartsAt, step.Boundary)
		if err == nil {
			err = insert(ctx, tx, seen, step.Boundary)
		}
	case Replace:
		_, err = tx.ExecContext(ctx, `
			UPDATE definitions.activity_modifier SET modifier_hashes = $4, ends_at = $5
			WHERE activity_id = $1 AND version_id = $2 AND starts_at = $3`,
			seen.ActivityID, seen.VersionID, latest.StartsAt, pq.Array(seen.Hashes), seen.EndsAt)
	}
	return step, err
}

func insert(ctx context.Context, tx *sql.Tx, seen Observation, startsAt time.Time) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO definitions.activity_modifier (activity_id, version_id, starts_at, ends_at, modifier_hashes)
		VALUES ($1, $2, $3, $4, $5)`,
		seen.ActivityID, seen.VersionID, startsAt, seen.EndsAt, pq.Array(seen.Hashes))
	return err
}
