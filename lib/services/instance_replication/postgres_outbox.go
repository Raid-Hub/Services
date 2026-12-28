package instance_replication

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"raidhub/lib/dto"
	"time"

	"github.com/lib/pq"
)

// Advisory locks share one number space per database, so this must stay unique among the callers of pg_advisory_lock.
const outboxLockId = 1760001

// PostgresOutbox reads clickhouse_sync.instance_outbox. The lock belongs to one connection, so every statement runs on it:
// losing the connection loses the lock and fails the batch together.
type PostgresOutbox struct {
	db   *sql.DB
	conn *sql.Conn
}

func NewPostgresOutbox(db *sql.DB) *PostgresOutbox {
	return &PostgresOutbox{db: db}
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

// Next reads the oldest changes and the current rows of their instances from one snapshot.
func (o *PostgresOutbox) Next(ctx context.Context, limit int) (Batch, error) {
	tx, err := o.conn.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return Batch{}, fmt.Errorf("starting outbox read: %w", err)
	}
	defer tx.Rollback()

	reader := snapshotReader{ctx: ctx, tx: tx}
	batch, err := reader.changes(limit)
	if err != nil || len(batch.Changes) == 0 {
		return batch, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT nextval('clickhouse_sync.instance_replica_version')`).Scan(&batch.Version); err != nil {
		return Batch{}, fmt.Errorf("taking a replica version: %w", err)
	}
	batch.Instances, err = reader.instances(batch.Changes)
	if err != nil {
		return Batch{}, err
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

type snapshotReader struct {
	ctx context.Context
	tx  *sql.Tx
}

func (r snapshotReader) each(what string, scan func(*sql.Rows) error, query string, args ...any) error {
	rows, err := r.tx.QueryContext(r.ctx, query, args...)
	if err != nil {
		return fmt.Errorf("loading %s: %w", what, err)
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return fmt.Errorf("reading %s: %w", what, err)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("reading %s: %w", what, err)
	}
	return nil
}

func (r snapshotReader) changes(limit int) (Batch, error) {
	var batch Batch
	err := r.each("outbox changes", func(rows *sql.Rows) error {
		var c Change
		var age float64
		if err := rows.Scan(&c.Seq, &c.InstanceId, &c.OldDateCompleted, &age); err != nil {
			return err
		}
		batch.Changes = append(batch.Changes, c)
		batch.OldestAge = max(batch.OldestAge, time.Duration(age*float64(time.Second)))
		return nil
	}, `
		SELECT seq, instance_id, old_date_completed, EXTRACT(EPOCH FROM NOW() - queued_at)
		FROM clickhouse_sync.instance_outbox
		ORDER BY seq LIMIT $1`, limit)
	return batch, err
}

type playerKey struct{ instanceId, membershipId int64 }

type characterKey struct {
	playerKey
	characterId int64
}

func (r snapshotReader) instances(changes []Change) ([]Instance, error) {
	seen := make(map[int64]bool, len(changes))
	var changed []int64
	for _, c := range changes {
		if !seen[c.InstanceId] {
			seen[c.InstanceId] = true
			changed = append(changed, c.InstanceId)
		}
	}
	ids := pq.Array(changed)

	weapons := map[characterKey][]dto.InstanceCharacterWeapon{}
	err := r.each("instance weapons", func(rows *sql.Rows) error {
		var k characterKey
		var w dto.InstanceCharacterWeapon
		if err := rows.Scan(&k.instanceId, &k.membershipId, &k.characterId, &w.WeaponHash, &w.Kills, &w.PrecisionKills); err != nil {
			return err
		}
		weapons[k] = append(weapons[k], w)
		return nil
	}, `
		SELECT instance_id, membership_id, character_id, weapon_hash, kills, precision_kills
		FROM extended.instance_character_weapon
		WHERE instance_id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}

	characters := map[playerKey][]dto.InstanceCharacter{}
	err = r.each("instance characters", func(rows *sql.Rows) error {
		var k playerKey
		var c dto.InstanceCharacter
		if err := rows.Scan(&k.instanceId, &k.membershipId, &c.CharacterId, &c.ClassHash, &c.EmblemHash, &c.Completed, &c.Score,
			&c.Kills, &c.Assists, &c.Deaths, &c.PrecisionKills, &c.SuperKills, &c.GrenadeKills, &c.MeleeKills,
			&c.TimePlayedSeconds, &c.StartSeconds); err != nil {
			return err
		}
		c.Weapons = weapons[characterKey{k, c.CharacterId}]
		characters[k] = append(characters[k], c)
		return nil
	}, `
		SELECT instance_id, membership_id, character_id, class_hash, emblem_hash, completed, score,
			kills, assists, deaths, precision_kills, super_kills, grenade_kills, melee_kills,
			time_played_seconds, start_seconds
		FROM extended.instance_character
		WHERE instance_id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}

	players := map[int64][]dto.InstancePlayer{}
	err = r.each("instance players", func(rows *sql.Rows) error {
		var k playerKey
		var p dto.InstancePlayer
		if err := rows.Scan(&k.instanceId, &k.membershipId, &p.Finished, &p.TimePlayedSeconds, &p.Sherpas, &p.IsFirstClear); err != nil {
			return err
		}
		p.Player.MembershipId = k.membershipId
		p.Characters = characters[k]
		players[k.instanceId] = append(players[k.instanceId], p)
		return nil
	}, `
		SELECT instance_id, membership_id, completed, time_played_seconds, COALESCE(sherpas, 0), COALESCE(is_first_clear, false)
		FROM core.instance_player
		WHERE instance_id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}

	var instances []Instance
	err = r.each("instances", func(rows *sql.Rows) error {
		var inst Instance
		var skulls pq.Int64Array
		if err := rows.Scan(&inst.InstanceId, &inst.Hash, &inst.Completed, &inst.PlayerCount, &inst.Fresh, &inst.Flawless,
			&inst.DateStarted, &inst.DateCompleted, &inst.MembershipType, &inst.DurationSeconds, &inst.Score,
			&inst.IsWhitelisted, &inst.SeasonId, &skulls); err != nil {
			return err
		}
		inst.Players = players[inst.InstanceId]
		inst.SkullHashes = make([]uint32, len(skulls))
		for i, skull := range skulls {
			inst.SkullHashes[i] = uint32(skull)
		}
		instances = append(instances, inst)
		return nil
	}, `
		SELECT instance_id, hash, completed, player_count, fresh, flawless,
			date_started, date_completed, platform_type, duration, score,
			COALESCE(is_whitelisted, false), season_id, skull_hashes
		FROM core.instance
		WHERE instance_id = ANY($1)`, ids)
	return instances, err
}
