package cheat_detection

import (
	"database/sql"

	"raidhub/lib/database/postgres"

	"github.com/lib/pq"
)

type ResetCheatLevelsResult struct {
	Applied                   bool
	ResetPlayerIds            []int64
	WhitelistedPlayerIds      []int64
	HumanBlacklistedPlayerIds []int64
	BlacklistPlayersDeleted   int64
	CascadeBlacklistsDeleted  int64
}

type resetCandidate struct {
	membershipId   int64
	whitelisted    bool
	humanBlacklist bool
}

func queryResetCandidates(tx *sql.Tx, membershipIds []int64) ([]resetCandidate, error) {
	rows, err := tx.Query(`
		SELECT p.membership_id, p.is_whitelisted, `+playerHasHumanBlacklistPredicate+`
		FROM player p
		WHERE p.membership_id = ANY($1) AND p.cheat_level > 0
		ORDER BY p.membership_id
	`, pq.Array(membershipIds))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var candidates []resetCandidate
	for rows.Next() {
		var c resetCandidate
		if err := rows.Scan(&c.membershipId, &c.whitelisted, &c.humanBlacklist); err != nil {
			return nil, err
		}
		candidates = append(candidates, c)
	}
	return candidates, rows.Err()
}

// ResetCheatLevels sets the given players to cheat level 0, removes their standing on automatically blacklisted
// instances and the cascade blacklists created because of them, and records one history row per player lowered.
// Whitelisted players and players with a Manual or WebReport blacklist are left untouched and reported. Flags are
// not deleted, so the next cheat detection run can raise a level the remaining flags still justify. With apply false
// the transaction is rolled back after computing the result.
func ResetCheatLevels(membershipIds []int64, reason string, apply bool) (ResetCheatLevelsResult, error) {
	result := ResetCheatLevelsResult{Applied: apply}

	tx, err := postgres.DB.Begin()
	if err != nil {
		return result, err
	}
	defer tx.Rollback()

	candidates, err := queryResetCandidates(tx, membershipIds)
	if err != nil {
		return result, err
	}

	for _, c := range candidates {
		switch {
		case c.humanBlacklist:
			result.HumanBlacklistedPlayerIds = append(result.HumanBlacklistedPlayerIds, c.membershipId)
		case c.whitelisted:
			result.WhitelistedPlayerIds = append(result.WhitelistedPlayerIds, c.membershipId)
		default:
			result.ResetPlayerIds = append(result.ResetPlayerIds, c.membershipId)
		}
	}

	if len(result.ResetPlayerIds) == 0 {
		return result, tx.Rollback()
	}

	result.BlacklistPlayersDeleted, err = deleteAutomaticStandingForPlayers(tx, result.ResetPlayerIds)
	if err != nil {
		return result, err
	}

	result.CascadeBlacklistsDeleted, err = deleteCascadeBlacklistsForPlayers(tx, result.ResetPlayerIds)
	if err != nil {
		return result, err
	}

	if _, err := LowerCheatLevel(tx, result.ResetPlayerIds, CheatLevelChange{
		NewLevel: 0,
		Source:   SourceClearPlayer,
		Reason:   reason,
		Evidence: map[string]any{"operation": "reset_cheat_levels"},
	}); err != nil {
		return result, err
	}

	return result, finishClear(tx, apply)
}
