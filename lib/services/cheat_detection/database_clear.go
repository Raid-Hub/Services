package cheat_detection

import (
	"database/sql"
	"fmt"
	"time"

	"raidhub/lib/database/postgres"

	"github.com/lib/pq"
)

// Blacklist rows created by a human (Manual, WebReport) are never deleted by the clear operations.
// Only rows written by the automated checks are eligible.
const automaticBlacklistSources = `('CheatCheck', 'BlacklistedPlayerCascade')`

const humanBlacklistSources = `('Manual', 'WebReport')`

// A CheatCheck blacklist is stale only when no flag of any version still backs the instance.
const staleCheatCheckBlacklistPredicate = `
	bi.instance_id = ANY($1)
	AND bi.report_source = 'CheatCheck'
	AND NOT EXISTS (SELECT 1 FROM flag_instance fi WHERE fi.instance_id = bi.instance_id)`

const playerHasHumanBlacklistPredicate = `
	EXISTS (
		SELECT 1
		FROM blacklist_instance_player bip
		JOIN blacklist_instance bi USING (instance_id)
		WHERE bip.membership_id = p.membership_id
			AND bi.report_source IN ` + humanBlacklistSources + `
	)`

type ClearFlagsResult struct {
	Applied                   bool
	InstanceIds               []int64
	FlaggedPlayerIds          []int64
	ResetPlayerIds            []int64
	ProtectedPlayerIds        []int64
	InstanceFlagsDeleted      int64
	PlayerFlagsDeleted        int64
	BlacklistInstancesDeleted int64
	BlacklistPlayersDeleted   int64
	CascadeBlacklistsDeleted  int64
}

type ClearPlayerResult struct {
	Applied                  bool
	Protected                bool
	BlacklistedInstanceIds   []int64
	PlayerFlagsDeleted       int64
	BlacklistPlayersDeleted  int64
	CascadeBlacklistsDeleted int64
	CheatLevelBefore         int
	CheatLevelReset          bool
	Whitelisted              bool
}

func queryInt64s(tx *sql.Tx, query string, args ...any) ([]int64, error) {
	rows, err := tx.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var values []int64
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		values = append(values, v)
	}
	return values, rows.Err()
}

func execRowsAffected(tx *sql.Tx, query string, args ...any) (int64, error) {
	result, err := tx.Exec(query, args...)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// finishClear commits when apply is set and rolls back otherwise, so a dry run executes the same
// statements as a real run and reports exact counts.
func finishClear(tx *sql.Tx, apply bool) error {
	if apply {
		return tx.Commit()
	}
	return tx.Rollback()
}

// deleteAutomaticStandingForPlayers removes the players' rows on instances blacklisted by the automated checks.
func deleteAutomaticStandingForPlayers(tx *sql.Tx, membershipIds []int64) (int64, error) {
	return execRowsAffected(tx, `
		DELETE FROM blacklist_instance_player bip
		USING blacklist_instance bi
		WHERE bip.instance_id = bi.instance_id
			AND bip.membership_id = ANY($1)
			AND bi.report_source IN `+automaticBlacklistSources, pq.Array(membershipIds))
}

// deleteCascadeBlacklistsForPlayers removes the instance blacklists that were created only because
// one of the given players was blacklisted.
func deleteCascadeBlacklistsForPlayers(tx *sql.Tx, membershipIds []int64) (int64, error) {
	return execRowsAffected(tx, `
		DELETE FROM blacklist_instance bi
		WHERE report_source = 'BlacklistedPlayerCascade'
			AND EXISTS (
				SELECT 1
				FROM unnest($1::bigint[]) AS mid(membership_id)
				WHERE bi.reason = 'Blacklisted player ' || mid.membership_id::text || ' has played in this instance'
			)
	`, pq.Array(membershipIds))
}

// onlyInstancesPredicate is true for every row when the $4 instance list is empty.
const onlyInstancesPredicate = `(cardinality($4::bigint[]) = 0 OR instance_id = ANY($4::bigint[]))`

// ClearFlagsByBitmap deletes flags matching the bitmap that were written by a version other than
// currentVersion on or after earliestDate. It then removes only the automatic blacklists those flags
// no longer back, and resets the cheat level only of flagged players with no remaining flag and no
// human blacklist. A non-empty onlyInstanceIds restricts every deletion to those instances; a zero bitmap then
// matches every flag on them. With apply false the transaction is rolled back after computing the result.
func ClearFlagsByBitmap(bitmap uint64, earliestDate time.Time, currentVersion string, onlyInstanceIds []int64, apply bool) (ClearFlagsResult, error) {
	result := ClearFlagsResult{Applied: apply}

	tx, err := postgres.DB.Begin()
	if err != nil {
		return result, err
	}
	defer tx.Rollback()

	result.InstanceIds, err = queryInt64s(tx, `
		SELECT instance_id FROM flag_instance
		WHERE (cheat_check_bitmask & $1) = $1 AND flagged_at >= $2 AND cheat_check_version != $3 AND `+onlyInstancesPredicate+`
		UNION
		SELECT instance_id FROM flag_instance_player
		WHERE (cheat_check_bitmask & $1) = $1 AND flagged_at >= $2 AND cheat_check_version != $3 AND `+onlyInstancesPredicate+`
		ORDER BY instance_id
	`, bitmap, earliestDate, currentVersion, pq.Array(onlyInstanceIds))
	if err != nil {
		return result, err
	}

	result.FlaggedPlayerIds, err = queryInt64s(tx, `
		SELECT DISTINCT membership_id FROM flag_instance_player
		WHERE (cheat_check_bitmask & $1) = $1 AND flagged_at >= $2 AND cheat_check_version != $3 AND `+onlyInstancesPredicate+`
		ORDER BY membership_id
	`, bitmap, earliestDate, currentVersion, pq.Array(onlyInstanceIds))
	if err != nil {
		return result, err
	}

	result.InstanceFlagsDeleted, err = execRowsAffected(tx, `
		DELETE FROM flag_instance
		WHERE (cheat_check_bitmask & $1) = $1 AND flagged_at >= $2 AND cheat_check_version != $3 AND `+onlyInstancesPredicate+`
	`, bitmap, earliestDate, currentVersion, pq.Array(onlyInstanceIds))
	if err != nil {
		return result, err
	}

	result.PlayerFlagsDeleted, err = execRowsAffected(tx, `
		DELETE FROM flag_instance_player
		WHERE (cheat_check_bitmask & $1) = $1 AND flagged_at >= $2 AND cheat_check_version != $3 AND `+onlyInstancesPredicate+`
	`, bitmap, earliestDate, currentVersion, pq.Array(onlyInstanceIds))
	if err != nil {
		return result, err
	}

	instanceIds := pq.Array(result.InstanceIds)

	staleBlacklistPlayers, err := execRowsAffected(tx, `
		DELETE FROM blacklist_instance_player bip
		USING blacklist_instance bi
		WHERE bip.instance_id = bi.instance_id AND `+staleCheatCheckBlacklistPredicate, instanceIds)
	if err != nil {
		return result, err
	}
	result.BlacklistPlayersDeleted += staleBlacklistPlayers

	result.BlacklistInstancesDeleted, err = execRowsAffected(tx, `
		DELETE FROM blacklist_instance bi WHERE `+staleCheatCheckBlacklistPredicate, instanceIds)
	if err != nil {
		return result, err
	}

	result.ResetPlayerIds, err = queryInt64s(tx, `
		SELECT p.membership_id
		FROM player p
		WHERE p.membership_id = ANY($1)
			AND p.cheat_level > 0
			AND NOT `+playerHasHumanBlacklistPredicate+`
			AND NOT EXISTS (SELECT 1 FROM flag_instance_player fip WHERE fip.membership_id = p.membership_id)
		ORDER BY p.membership_id
	`, pq.Array(result.FlaggedPlayerIds))
	if err != nil {
		return result, err
	}

	reset := make(map[int64]bool, len(result.ResetPlayerIds))
	for _, id := range result.ResetPlayerIds {
		reset[id] = true
	}
	for _, id := range result.FlaggedPlayerIds {
		if !reset[id] {
			result.ProtectedPlayerIds = append(result.ProtectedPlayerIds, id)
		}
	}

	if len(result.ResetPlayerIds) > 0 {
		standingDeleted, err := deleteAutomaticStandingForPlayers(tx, result.ResetPlayerIds)
		if err != nil {
			return result, err
		}
		result.BlacklistPlayersDeleted += standingDeleted

		result.CascadeBlacklistsDeleted, err = deleteCascadeBlacklistsForPlayers(tx, result.ResetPlayerIds)
		if err != nil {
			return result, err
		}

		if _, err := LowerCheatLevel(tx, result.ResetPlayerIds, CheatLevelChange{
			NewLevel: 0,
			Source:   SourceClearFlags,
			Reason:   fmt.Sprintf("No flags remain after clearing flags from cheat check versions other than %s", currentVersion),
			Evidence: map[string]any{"current_version": currentVersion},
		}); err != nil {
			return result, err
		}
	}

	return result, finishClear(tx, apply)
}

// ClearPlayerFlagsAndBlacklists removes one player's own non-current-version flags, their standing
// blacklist rows, and the cascade blacklists created because of them, then resets their cheat level.
// A player with a Manual or WebReport blacklist is left untouched and reported as protected.
// Whitelisting is applied only when whitelist is set. With apply false the transaction is rolled back.
func ClearPlayerFlagsAndBlacklists(membershipId int64, currentVersion string, whitelist bool, apply bool) (ClearPlayerResult, error) {
	result := ClearPlayerResult{Applied: apply}

	tx, err := postgres.DB.Begin()
	if err != nil {
		return result, err
	}
	defer tx.Rollback()

	if err := tx.QueryRow(`
		SELECT p.cheat_level, `+playerHasHumanBlacklistPredicate+`
		FROM player p
		WHERE p.membership_id = $1
	`, membershipId).Scan(&result.CheatLevelBefore, &result.Protected); err != nil {
		return result, err
	}

	if result.Protected {
		return result, tx.Rollback()
	}

	result.BlacklistedInstanceIds, err = queryInt64s(tx, `
		SELECT instance_id FROM blacklist_instance_player WHERE membership_id = $1 ORDER BY instance_id
	`, membershipId)
	if err != nil {
		return result, err
	}

	result.PlayerFlagsDeleted, err = execRowsAffected(tx, `
		DELETE FROM flag_instance_player
		WHERE membership_id = $1 AND cheat_check_version != $2
	`, membershipId, currentVersion)
	if err != nil {
		return result, err
	}

	result.BlacklistPlayersDeleted, err = execRowsAffected(tx, `
		DELETE FROM blacklist_instance_player WHERE membership_id = $1
	`, membershipId)
	if err != nil {
		return result, err
	}

	result.CascadeBlacklistsDeleted, err = deleteCascadeBlacklistsForPlayers(tx, []int64{membershipId})
	if err != nil {
		return result, err
	}

	if _, err := LowerCheatLevel(tx, []int64{membershipId}, CheatLevelChange{
		NewLevel: 0,
		Source:   SourceClearPlayer,
		Reason:   fmt.Sprintf("Player cleared of flags from cheat check versions other than %s and of automatic blacklists", currentVersion),
		Evidence: map[string]any{"current_version": currentVersion, "whitelisted": whitelist},
	}); err != nil {
		return result, err
	}
	result.CheatLevelReset = result.CheatLevelBefore > 0

	if whitelist {
		if _, err := tx.Exec(`UPDATE player SET is_whitelisted = true WHERE membership_id = $1`, membershipId); err != nil {
			return result, err
		}
		result.Whitelisted = true
	}

	return result, finishClear(tx, apply)
}
