package cheat_detection

import (
	"fmt"

	"raidhub/lib/database/postgres"
)

type RaiseFromFlagsResult struct {
	Applied         bool
	PlayersByLevel  map[int][]int64
	PlayersRaised   int
	PlayersExamined int
}

// RaiseCheatLevelsFromFlags raises every flagged player to the level their flag counts alone guarantee, treating
// the account signals as absent, so it never raises a player above what the cheat detection job would. It only
// raises, skips whitelisted players, and records one history row per player raised. With apply false the
// transaction is rolled back after computing the result.
func RaiseCheatLevelsFromFlags(versionLike string, apply bool) (RaiseFromFlagsResult, error) {
	result := RaiseFromFlagsResult{Applied: apply, PlayersByLevel: map[int][]int64{}}

	rows := GetAllInstanceFlagsByPlayer(nil, versionLike)
	var stats []PlayerInstanceFlagStats
	for rows.Next() {
		var flag PlayerInstanceFlagStats
		if err := rows.Scan(&flag.MembershipId, &flag.FlaggedCount, &flag.FlagsA, &flag.FlagsB, &flag.FlagsC, &flag.FlagsD); err != nil {
			rows.Close()
			return result, err
		}
		stats = append(stats, flag)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return result, err
	}
	rows.Close()

	result.PlayersExamined = len(stats)
	for _, flag := range stats {
		level := GetMinimumCheatLevel(flag, 0)
		if level > 0 {
			result.PlayersByLevel[level] = append(result.PlayersByLevel[level], flag.MembershipId)
		}
	}

	tx, err := postgres.DB.Begin()
	if err != nil {
		return result, err
	}
	defer tx.Rollback()

	for level := 1; level <= 4; level++ {
		ids := result.PlayersByLevel[level]
		if len(ids) == 0 {
			continue
		}
		raised, err := RaiseCheatLevel(tx, ids, CheatLevelChange{
			NewLevel: level,
			Source:   SourceAutomaticDetection,
			Reason:   fmt.Sprintf("Flag counts in the last 60 days alone guarantee level %d, without account signals", level),
			Evidence: map[string]any{"operation": "raise_cheat_levels_from_flags", "level": level},
		})
		if err != nil {
			return result, err
		}
		result.PlayersRaised += int(raised)
	}

	return result, finishClear(tx, apply)
}
