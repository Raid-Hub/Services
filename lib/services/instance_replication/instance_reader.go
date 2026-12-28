package instance_replication

import (
	"context"
	"database/sql"
	"fmt"
	"raidhub/lib/dto"
	"slices"

	"github.com/lib/pq"
	"golang.org/x/sync/errgroup"
)

const (
	// Reading waits mostly on disk, so several groups at once are faster than one.
	readersAtOnce = 6
	readGroupSize = 100
)

// InstanceReader loads whole instances from Postgres.
type InstanceReader struct {
	db *sql.DB
}

func NewInstanceReader(db *sql.DB) InstanceReader {
	return InstanceReader{db: db}
}

// Read returns the current state of the given instances, leaving out any that do not exist. Each instance comes from a
// single snapshot; two instances may come from different ones.
func (r InstanceReader) Read(ctx context.Context, instanceIds []int64) ([]Instance, error) {
	// Neighbouring IDs share disk pages.
	sorted := slices.Sorted(slices.Values(instanceIds))
	groups := slices.Collect(slices.Chunk(sorted, readGroupSize))
	results := make([][]Instance, len(groups))

	readers, ctx := errgroup.WithContext(ctx)
	readers.SetLimit(readersAtOnce)
	for i, group := range groups {
		readers.Go(func() error {
			var err error
			results[i], err = r.readGroup(ctx, group)
			return err
		})
	}
	if err := readers.Wait(); err != nil {
		return nil, err
	}
	return slices.Concat(results...), nil
}

func (r InstanceReader) readGroup(ctx context.Context, instanceIds []int64) ([]Instance, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("starting instance read: %w", err)
	}
	defer tx.Rollback()
	return snapshotReader{ctx: ctx, tx: tx}.instances(instanceIds)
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

type playerKey struct{ instanceId, membershipId int64 }

type characterKey struct {
	playerKey
	characterId int64
}

func (r snapshotReader) instances(instanceIds []int64) ([]Instance, error) {
	ids := pq.Array(instanceIds)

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
