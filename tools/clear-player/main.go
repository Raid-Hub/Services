package main

import (
	"flag"
	"fmt"
	"strconv"

	"raidhub/lib/database/postgres"
	"raidhub/lib/services/cheat_detection"
	"raidhub/lib/utils/logging"
)

var logger = logging.NewLogger("clear-player")

func main() {
	membershipIdStr := flag.String("player", "", "Membership ID of the player to clear")
	apply := flag.Bool("apply", false, "Commit the changes; without it the tool computes and logs what would change, then rolls back")
	whitelist := flag.Bool("whitelist", false, "Also exclude the player from automated cheat detection")

	logging.ParseFlags()

	if *membershipIdStr == "" {
		logger.Fatal("MISSING_PLAYER", fmt.Errorf("player membership ID is required"), map[string]any{})
	}

	membershipId, err := strconv.ParseInt(*membershipIdStr, 10, 64)
	if err != nil {
		logger.Fatal("INVALID_PLAYER_ID", err, map[string]any{"player": *membershipIdStr})
	}

	currentVersion := cheat_detection.CheatCheckVersion

	logger.Info("VALIDATION_PASSED", map[string]any{
		"membership_id":   membershipId,
		"current_version": currentVersion,
		"whitelist":       *whitelist,
		"apply":           *apply,
	})

	postgres.Wait()

	bungieName, err := cheat_detection.GetPlayerName(membershipId)
	if err != nil {
		logger.Fatal("PLAYER_NOT_FOUND", err, map[string]any{"membership_id": membershipId})
	}

	result, err := cheat_detection.ClearPlayerFlagsAndBlacklists(membershipId, currentVersion, *whitelist, *apply)
	if err != nil {
		logger.Fatal("CLEAR_PLAYER_FLAGS_ERROR", err, map[string]any{"membership_id": membershipId})
	}

	if result.Protected {
		logger.Fatal("PLAYER_HAS_HUMAN_BLACKLIST", fmt.Errorf("player has a Manual or WebReport blacklist; nothing was changed"), map[string]any{
			"membership_id": membershipId,
			"bungie_name":   bungieName,
		})
	}

	sampleInstanceIds := result.BlacklistedInstanceIds
	if len(sampleInstanceIds) > 10 {
		sampleInstanceIds = sampleInstanceIds[:10]
	}

	event := "DRY_RUN_COMPLETE"
	if result.Applied {
		event = "CLEAR_PLAYER_COMPLETE"
	}
	logger.Info(event, map[string]any{
		"membership_id":              membershipId,
		"bungie_name":                bungieName,
		"player_flags_deleted":       result.PlayerFlagsDeleted,
		"blacklist_players_deleted":  result.BlacklistPlayersDeleted,
		"cascade_blacklists_deleted": result.CascadeBlacklistsDeleted,
		"cheat_level_before":         result.CheatLevelBefore,
		"cheat_level_reset":          result.CheatLevelReset,
		"player_whitelisted":         result.Whitelisted,
		"instances_affected":         len(result.BlacklistedInstanceIds),
		"sample_instance_ids":        sampleInstanceIds,
	})

	if !result.Applied {
		logger.Info("NO_CHANGES_COMMITTED", map[string]any{"hint": "rerun with -apply to commit"})
	}
}
