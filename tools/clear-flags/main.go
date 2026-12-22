package main

import (
	"flag"
	"fmt"
	"strconv"
	"strings"
	"time"

	"raidhub/lib/database/postgres"
	"raidhub/lib/services/cheat_detection"
	"raidhub/lib/utils/logging"
)

var logger = logging.NewLogger("clear-flags")

func parseBitmap(bitmapStr string) (uint64, error) {
	parts := strings.Split(bitmapStr, ",")
	var bitmap uint64

	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}

		value, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid bitmap value: %s", part)
		}

		bitmap |= value
	}

	if bitmap == 0 {
		return 0, fmt.Errorf("no valid bitmap values specified")
	}

	return bitmap, nil
}

func sampleIds(ids []int64) []int64 {
	if len(ids) > 10 {
		return ids[:10]
	}
	return ids
}

func main() {
	bitmapStr := flag.String("bitmap", "", "Comma-separated bitmap values to match (e.g., 1024,2048) - values will be combined with OR")
	dateStr := flag.String("date", "", "Earliest date (RFC3339 format, e.g., 2024-01-01T00:00:00Z) - only flags on or after this date will be cleared")
	apply := flag.Bool("apply", false, "Commit the changes; without it the tool computes and logs what would change, then rolls back")

	logging.ParseFlags()

	if *bitmapStr == "" {
		logger.Fatal("MISSING_BITMAP", fmt.Errorf("bitmap is required"), map[string]any{})
	}

	if *dateStr == "" {
		logger.Fatal("MISSING_DATE", fmt.Errorf("date is required"), map[string]any{})
	}

	bitmap, err := parseBitmap(*bitmapStr)
	if err != nil {
		logger.Fatal("INVALID_BITMAP", err, map[string]any{"bitmap": *bitmapStr})
	}

	earliestDate, err := time.Parse(time.RFC3339, *dateStr)
	if err != nil {
		logger.Fatal("INVALID_DATE", err, map[string]any{"date": *dateStr})
	}

	currentVersion := cheat_detection.CheatCheckVersion

	logger.Info("VALIDATION_PASSED", map[string]any{
		"bitmap":          bitmap,
		"earliest_date":   earliestDate,
		"current_version": currentVersion,
		"apply":           *apply,
	})

	postgres.Wait()

	result, err := cheat_detection.ClearFlagsByBitmap(bitmap, earliestDate, currentVersion, *apply)
	if err != nil {
		logger.Fatal("CLEAR_FLAGS_ERROR", err, map[string]any{})
	}

	resetNames, err := cheat_detection.GetPlayerNames(result.ResetPlayerIds)
	if err != nil {
		logger.Fatal("QUERY_PLAYER_NAMES_ERROR", err, map[string]any{})
	}

	event := "DRY_RUN_COMPLETE"
	if result.Applied {
		event = "CLEAR_FLAGS_COMPLETE"
	}
	logger.Info(event, map[string]any{
		"instance_flags_deleted":      result.InstanceFlagsDeleted,
		"player_flags_deleted":        result.PlayerFlagsDeleted,
		"blacklist_instances_deleted": result.BlacklistInstancesDeleted,
		"blacklist_players_deleted":   result.BlacklistPlayersDeleted,
		"cascade_blacklists_deleted":  result.CascadeBlacklistsDeleted,
		"instances_affected":          len(result.InstanceIds),
		"sample_instance_ids":         sampleIds(result.InstanceIds),
		"players_flagged":             len(result.FlaggedPlayerIds),
		"players_reset":               len(result.ResetPlayerIds),
		"players_reset_names":         resetNames,
		"players_protected":           len(result.ProtectedPlayerIds),
		"sample_protected_player_ids": sampleIds(result.ProtectedPlayerIds),
	})

	if !result.Applied {
		logger.Info("NO_CHANGES_COMMITTED", map[string]any{"hint": "rerun with -apply to commit"})
	}
}
