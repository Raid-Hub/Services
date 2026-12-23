package cheat_detection

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"raidhub/lib/utils/logging"
	"time"

	"raidhub/lib/database/postgres"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

// Cheat detection logging constants
const (
	CHEAT_CHECK_ERROR        = "CHEAT_CHECK_ERROR"
	CHEAT_DETECTED           = "CHEAT_DETECTED"
	PLAYER_INFO_ERROR        = "PLAYER_INFO_ERROR"
	PLAYER_PROFILE_ERROR     = "PLAYER_PROFILE_ERROR"
	PLAYER_NO_DATA           = "PLAYER_NO_DATA"
	CHEAT_LEVEL_UPDATED      = "CHEAT_LEVEL_UPDATED"
	CHEAT_LEVEL_UPDATE_ERROR = "CHEAT_LEVEL_UPDATE_ERROR"
	WEBHOOK_ERROR            = "WEBHOOK_ERROR"
	RATE_LIMITER_ERROR       = "RATE_LIMITER_ERROR"
	PLAYER_BLACKLISTED       = "PLAYER_BLACKLISTED"
)

var logger = logging.NewLogger("CHEAT_DETECTION_SERVICE")

func getInstance(instanceId int64) (*Instance, error) {
	row := postgres.DB.QueryRow(`SELECT 
		JSONB_BUILD_OBJECT(
			'instanceId', i."instance_id", 
			'activity', av."activity_id",
			'version', av."version_id",
			'score', i."score", 
			'flawless', i."flawless", 
			'completed', i."completed", 
			'fresh', i."fresh", 
			'playerCount', i."player_count", 
			'dateStarted', TO_CHAR(i."date_started" AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
			'dateCompleted', TO_CHAR(i."date_completed" AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'), 
			'daysAfterRelease', EXTRACT(EPOCH FROM (i."date_completed" - ad."release_date")) / 86400.0,
			'duration', i."duration",
			'skullHashes', i."skull_hashes",
			'platformType', i."platform_type", 
			'season', i."season_id",
			'raidPath', ad."splash_path",
			'versionPath', vd."path",
			'isRaid', ad."is_raid",
			'players', (
				SELECT 
					ARRAY_AGG(
						DISTINCT JSONB_BUILD_OBJECT(
							'membershipId', ip."membership_id",
							'finished', ip."completed",
							'timePlayedSeconds', ip."time_played_seconds",
							'sherpas', ip."sherpas",
							'isFirstClear', ip."is_first_clear",
							'characters', (
								SELECT 
									ARRAY_AGG(
										DISTINCT JSONB_BUILD_OBJECT(
											'characterId', ic."character_id",
											'classHash', ic."class_hash",
											'emblemHash', ic."emblem_hash",
											'completed', ic."completed",
											'score', ic."score",
											'kills', ic."kills",
											'assists', ic."assists",
											'deaths', ic."deaths",
											'precisionKills', ic."precision_kills",
											'superKills', ic."super_kills",
											'grenadeKills', ic."grenade_kills",
											'meleeKills', ic."melee_kills",
											'timePlayedSeconds', ic."time_played_seconds",
											'startSeconds', ic."start_seconds",
											'weapons', (
												SELECT 
													ARRAY_AGG(
														DISTINCT JSONB_BUILD_OBJECT(
															'kills', icw."kills",
															'precisionKills', icw."precision_kills",
															'name', wd."name",
															'weaponType', wd."weapon_type",
															'ammoType', wd."ammo_type",
															'slot', wd."slot",
															'element', wd."element"
														)
													)
												FROM "instance_character_weapon" icw
												JOIN "weapon_definition" wd ON icw."weapon_hash" = wd."hash"
												WHERE icw."instance_id" = ic."instance_id"
													AND icw."membership_id" = ic."membership_id"
													AND icw."character_id" = ic."character_id"
											)
										)
									)
								FROM "instance_character" ic
								WHERE ic."instance_id" = ip."instance_id"
									AND ic."membership_id" = ip."membership_id"
							)
						)
					)
				FROM "instance_player" ip
				WHERE ip."instance_id" = i."instance_id"
			)
		) AS instance_json
		FROM "instance" i
		JOIN "activity_version" av ON i."hash" = av."hash"
		JOIN "activity_definition" ad ON av."activity_id" = ad."id"
		JOIN "version_definition" vd ON av."version_id" = vd."id"
		WHERE i."instance_id" = $1;
		`, instanceId)

	var bytes []byte
	err := row.Scan(&bytes)
	if err != nil {
		return nil, err
	}

	var instance Instance
	if err = json.Unmarshal(bytes, &instance); err != nil {
		return &instance, err
	}

	return &instance, loadChainedRuns(&instance)
}

// loadChainedRuns summarizes each finished player's recent runs in two layers. The first reads only
// instance rows, which is cheap, for the chained and lowman shares over their last botRecentRuns runs. The
// second reads kills from the much larger instance_character table, and only for players whose first layer
// already shows chaining, over their newest botKillsRuns runs.
func loadChainedRuns(instance *Instance) error {
	if !instance.Completed {
		return nil
	}
	for i := range instance.Players {
		player := &instance.Players[i]
		if !player.Finished {
			continue
		}
		history, instanceIds, err := loadRecentRuns(player.MembershipId, instance.DateCompleted)
		if err != nil {
			return err
		}
		player.RecentRuns = len(history)
		player.ChainedShare, player.LowmanShare = history.ChainedShare(), history.LowmanShare()
		if player.RecentRuns < botMinRuns || player.ChainedShare < botChainedShareFloor {
			continue
		}

		newest := min(len(history), botKillsRuns)
		kills, err := loadKills(player.MembershipId, instanceIds[len(instanceIds)-newest:])
		if err != nil {
			return err
		}
		withKills := make(RunHistory, newest)
		copy(withKills, history[len(history)-newest:])
		for j := range withKills {
			withKills[j].Kills = kills[instanceIds[len(instanceIds)-newest+j]]
		}
		player.KillsUniformity = withKills.KillsUniformity()
	}
	return nil
}

// loadRecentRuns returns the player's runs oldest first up to and including the given time, with the
// instance id of each in the same order.
func loadRecentRuns(membershipId int64, until time.Time) (RunHistory, []int64, error) {
	rows, err := postgres.DB.Query(`
		SELECT i.instance_id, i.date_started, i.date_completed, i.duration, i.player_count
		FROM instance_player ip
		JOIN instance i ON i.instance_id = ip.instance_id
		WHERE ip.membership_id = $1 AND ip.completed AND i.completed
			AND i.date_completed BETWEEN $2 AND $3
		ORDER BY i.date_completed DESC
		LIMIT $4`,
		membershipId, until.Add(-botRecentWindow), until, botRecentRuns)
	if err != nil {
		return nil, nil, fmt.Errorf("load runs of %d: %w", membershipId, err)
	}
	defer rows.Close()

	var newestFirst RunHistory
	var idsNewestFirst []int64
	for rows.Next() {
		var run ChainRun
		var instanceId int64
		if err := rows.Scan(&instanceId, &run.DateStarted, &run.DateCompleted, &run.DurationSeconds, &run.PlayerCount); err != nil {
			return nil, nil, fmt.Errorf("scan runs of %d: %w", membershipId, err)
		}
		newestFirst = append(newestFirst, run)
		idsNewestFirst = append(idsNewestFirst, instanceId)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("read runs of %d: %w", membershipId, err)
	}

	history := make(RunHistory, len(newestFirst))
	instanceIds := make([]int64, len(newestFirst))
	for j := range newestFirst {
		history[len(newestFirst)-1-j] = newestFirst[j]
		instanceIds[len(newestFirst)-1-j] = idsNewestFirst[j]
	}
	return history, instanceIds, nil
}

// loadKills returns the player's total kills in each of the given instances; an instance with no
// character rows has no entry and reads as zero kills.
func loadKills(membershipId int64, instanceIds []int64) (map[int64]int, error) {
	rows, err := postgres.DB.Query(`
		SELECT ic.instance_id, SUM(ic.kills)
		FROM instance_character ic
		WHERE ic.membership_id = $1 AND ic.instance_id = ANY($2)
		GROUP BY ic.instance_id`,
		membershipId, pq.Array(instanceIds))
	if err != nil {
		return nil, fmt.Errorf("load kills of %d: %w", membershipId, err)
	}
	defer rows.Close()

	kills := make(map[int64]int, len(instanceIds))
	for rows.Next() {
		var instanceId int64
		var total int
		if err := rows.Scan(&instanceId, &total); err != nil {
			return nil, fmt.Errorf("scan kills of %d: %w", membershipId, err)
		}
		kills[instanceId] = total
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read kills of %d: %w", membershipId, err)
	}
	return kills, nil
}

type FlagInstance struct {
	InstanceId        int64
	CheatCheckVersion string
	CheatCheckBitmask uint64
	CheatProbability  float64
	Explanation       string
}

type FlagInstancePlayer struct {
	InstanceId        int64
	MembershipId      int64
	CheatCheckVersion string
	CheatCheckBitmask uint64
	CheatProbability  float64
	Explanation       string
}

func flagInstance(flag FlagInstance, tx *sql.Tx) error {
	_, err := tx.Exec(`INSERT INTO "flag_instance"
		("instance_id", "cheat_check_version", "cheat_check_bitmask", "cheat_probability")
		VALUES ($1, $2, $3, $4)
		ON CONFLICT DO NOTHING`, flag.InstanceId, flag.CheatCheckVersion, flag.CheatCheckBitmask, flag.CheatProbability)
	return err
}

func flagPlayerInstance(flag FlagInstancePlayer, tx *sql.Tx) error {
	_, err := tx.Exec(`INSERT INTO "flag_instance_player"
		("instance_id", "membership_id", "cheat_check_version", "cheat_check_bitmask", "cheat_probability")
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT DO NOTHING`, flag.InstanceId, flag.MembershipId, flag.CheatCheckVersion, flag.CheatCheckBitmask, flag.CheatProbability)
	return err
}

func GetAllInstanceFlagsByPlayer(out chan PlayerInstanceFlagStats, versionLike string) *sql.Rows {
	// Get all players who have been flagged excessively in the last 30 days
	rows, err := postgres.DB.Query(`
		WITH flags AS (
			SELECT DISTINCT ON (membership_id, instance_id)
				instance_id,
				membership_id,
				CASE
					WHEN fp.cheat_probability >= 0.85 THEN 'a'
					WHEN fp.cheat_probability >= 0.50 OR f.cheat_probability >= 0.99 THEN 'b'
					WHEN fp.cheat_probability >= 0.25 OR f.cheat_probability >= 0.50 THEN 'c'
					ELSE 'd'
				END AS flag_class
			FROM flag_instance_player fp
			LEFT JOIN flag_instance f USING (instance_id, cheat_check_version)
			JOIN instance i USING (instance_id)
			WHERE fp.flagged_at >= NOW() - INTERVAL '60 days'
				AND cheat_check_version LIKE $1
				AND NOT i.is_whitelisted
			ORDER BY membership_id, instance_id, fp.flagged_at DESC
		)
		SELECT 
			membership_id,
			COUNT(*) AS flagged_count,
			COUNT(CASE WHEN flag_class = 'a' THEN 1 END) AS flags_type_a,
			COUNT(CASE WHEN flag_class = 'b' THEN 1 END) AS flags_type_b,
			COUNT(CASE WHEN flag_class = 'c' THEN 1 END) AS flags_type_c,
			COUNT(CASE WHEN flag_class = 'd' THEN 1 END) AS flags_type_d
		FROM (
			SELECT membership_id, flag_class
			FROM flags
			JOIN player USING (membership_id)
			WHERE cheat_level < 4
				AND NOT is_whitelisted
		) AS flags
		GROUP BY membership_id
		HAVING COUNT(*) >= 3
	`, versionLike)

	if err != nil {
		logger.Warn(CHEAT_CHECK_ERROR, err, map[string]any{
			logging.OPERATION: "database_query",
		})
		panic(err)
	}

	return rows
}

type BlacklistedPlayerDTO struct {
	MembershipId int64     `json:"membership_id"`
	LastSeen     time.Time `json:"last_seen"`
}

func GetRecentlyPlayedBlacklistedPlayers(since time.Time) ([]BlacklistedPlayerDTO, error) {
	rows, err := postgres.DB.Query(`
		SELECT membership_id, last_seen
		FROM player
		WHERE cheat_level = 4
			AND last_seen >= $1
			AND NOT is_whitelisted
	`, since)
	if err != nil {
		return nil, fmt.Errorf("error querying recently blacklisted players: %w", err)
	}
	defer rows.Close()

	var players []BlacklistedPlayerDTO
	for rows.Next() {
		var player BlacklistedPlayerDTO
		if err := rows.Scan(
			&player.MembershipId,
			&player.LastSeen,
		); err != nil {
			return nil, fmt.Errorf("error scanning row: %w", err)
		}
		players = append(players, player)
	}

	return players, nil
}

func BlacklistRecentInstances(blacklistedPlayer BlacklistedPlayerDTO) (int64, int64, error) {
	tx, err := postgres.DB.Begin()
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()

	tempTableName := fmt.Sprintf("temp_tainted_instances_%s", uuid.New().String())

	_, err = tx.Exec(fmt.Sprintf(`
        CREATE TEMP TABLE "%s" ON COMMIT DROP AS
        SELECT DISTINCT ON (instance_id)
            instance_id,
            COALESCE(fi.cheat_check_version, fip.cheat_check_version) AS cheat_check_version
        FROM instance_player ip
        JOIN instance i USING (instance_id)
        LEFT JOIN flag_instance fi USING (instance_id)
        LEFT JOIN flag_instance_player fip USING (instance_id, membership_id)
		LEFT JOIN team_activity_version_leaderboard avl USING (instance_id)
		LEFT JOIN world_first_contest_leaderboard wfc USING (instance_id)
		LEFT JOIN pantheon_custom_race_snapshot pcr USING (instance_id)
        WHERE ip.membership_id = $1
            AND (
				fi.cheat_probability >= 0.75 
				OR fip.cheat_probability >= 0.5
				OR (
					(
						i.player_count = 1
						OR ip.time_played_seconds >= 300
						OR (ip.time_played_seconds::DOUBLE PRECISION / i.duration) >= 0.30
						OR ip.completed = true
						OR fi.cheat_probability >= 0.25
						OR fip.cheat_probability >= 0.10
					)
					AND (
						i.date_completed >= ($2::timestamp - INTERVAL '60 days')
						OR (
							i.date_completed >= ($2::timestamp - INTERVAL '1 year')
							AND (avl.instance_id IS NOT NULL OR wfc.instance_id IS NOT NULL OR pcr.instance_id IS NOT NULL)
						)
					)
				)
			)
        ORDER BY instance_id, COALESCE(fi.flagged_at, fip.flagged_at) DESC`, tempTableName),
		blacklistedPlayer.MembershipId, blacklistedPlayer.LastSeen)

	if err != nil {
		return 0, 0, err
	}

	r, err := tx.Exec(fmt.Sprintf(`
        INSERT INTO blacklist_instance (instance_id, report_source, cheat_check_version, reason)
        SELECT instance_id, 'BlacklistedPlayerCascade', cheat_check_version, 
               'Blacklisted player ' || $1::text || ' has played in this instance'
        FROM "%s"
        ON CONFLICT DO NOTHING`, tempTableName),
		blacklistedPlayer.MembershipId)

	if err != nil {
		return 0, 0, err
	}

	rowsAffected, err := r.RowsAffected()
	if err != nil {
		return 0, 0, fmt.Errorf("error getting rows affected: %w", err)
	}

	_, err = tx.Exec(fmt.Sprintf(`
        INSERT INTO blacklist_instance_player (instance_id, membership_id, reason)
        SELECT instance_id, $1, 'Automatic blacklist due to player standing'
        FROM "%s"
        ON CONFLICT DO NOTHING`, tempTableName),
		blacklistedPlayer.MembershipId)

	if err != nil {
		return 0, 0, err
	}

	var instancesElligible int64
	err = tx.QueryRow(fmt.Sprintf(`SELECT COUNT(*) FROM "%s"`, tempTableName)).Scan(&instancesElligible)
	if err != nil {
		return 0, 0, err
	}

	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}

	return rowsAffected, instancesElligible, nil
}

func BlacklistFlaggedInstances() (int64, error) {
	// blacklist all instances that have been flagged with cheat_probability >= 0.9
	result, err := postgres.DB.Exec(`
		INSERT INTO blacklist_instance (instance_id, report_source, cheat_check_version, reason)
		SELECT DISTINCT ON (instance_id)
		 	instance_id, 'CheatCheck', fi.cheat_check_version,
			'Flagged >= 0.95'
		FROM flag_instance fi
		JOIN instance USING (instance_id)
		WHERE fi.cheat_probability >= 0.95
			AND fi.flagged_at >= NOW() - INTERVAL '60 days'
			AND NOT instance.is_whitelisted
			AND NOT EXISTS (
				SELECT 1
				FROM instance_player ip
				JOIN player p ON p.membership_id = ip.membership_id
				WHERE ip.instance_id = fi.instance_id
					AND p.is_whitelisted
			)
		ORDER BY instance_id, fi.flagged_at DESC
		ON CONFLICT DO NOTHING;
	`)
	if err != nil {
		return 0, fmt.Errorf("error blacklisting flagged instances: %w", err)
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("error getting rows affected: %w", err)
	}

	return rowsAffected, nil
}

// FlagInstanceManually flags an instance manually with the given parameters
func FlagInstanceManually(instanceId int64, cheatCheckVersion string, cheatCheckBitmask uint64, cheatProbability float64) error {
	_, err := postgres.DB.Exec(`
		INSERT INTO flag_instance (instance_id, cheat_check_version, cheat_check_bitmask, flagged_at, cheat_probability)
		VALUES ($1, $2, $3, NOW(), $4)
		ON CONFLICT DO NOTHING
	`, instanceId, cheatCheckVersion, cheatCheckBitmask, cheatProbability)
	return err
}

// BlacklistInstanceManually blacklists an instance manually with the given parameters
func BlacklistInstanceManually(instanceId int64, cheatCheckVersion string, reason string) error {
	_, err := postgres.DB.Exec(`
		INSERT INTO blacklist_instance (instance_id, report_source, cheat_check_version, reason)
		VALUES ($1, 'Manual', $2, $3)
		ON CONFLICT (instance_id)
		DO UPDATE SET report_source = 'Manual', cheat_check_version = $2, reason = $3, created_at = NOW()
	`, instanceId, cheatCheckVersion, reason)
	return err
}

// GetPlayerName retrieves the bungie_name for a player
func GetPlayerName(membershipId int64) (string, error) {
	var bungieName string
	err := postgres.DB.QueryRow(`SELECT bungie_name FROM player WHERE membership_id = $1`, membershipId).Scan(&bungieName)
	return bungieName, err
}

// GetPlayerNames retrieves bungie_names for multiple players
func GetPlayerNames(membershipIds []int64) ([]string, error) {
	if len(membershipIds) == 0 {
		return []string{}, nil
	}
	rows, err := postgres.DB.Query(`
		SELECT COALESCE(bungie_name, membership_id::text) AS name
		FROM player
		WHERE membership_id = ANY($1)
		ORDER BY name
	`, pq.Array(membershipIds))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var playerNames []string
	for rows.Next() {
		var bungieName string
		if err := rows.Scan(&bungieName); err != nil {
			return nil, err
		}
		playerNames = append(playerNames, bungieName)
	}
	return playerNames, rows.Err()
}
