package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"

	"raidhub/lib/database/postgres"
	"raidhub/lib/services/cheat_detection"
	"raidhub/lib/utils/logging"
)

var logger = logging.NewLogger("reset-cheat-levels")

func readMembershipIds(path string) ([]int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	var ids []int64
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		id, err := strconv.ParseInt(line, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid membership ID %q: %w", line, err)
		}
		ids = append(ids, id)
	}
	return ids, scanner.Err()
}

func sampleIds(ids []int64) []int64 {
	if len(ids) > 10 {
		return ids[:10]
	}
	return ids
}

func main() {
	filePath := flag.String("file", "", "File with one membership ID per line")
	reason := flag.String("reason", "", "Reason recorded in the cheat level history for every player lowered")
	apply := flag.Bool("apply", false, "Commit the changes; without it the tool computes and logs what would change, then rolls back")

	logging.ParseFlags()

	if *filePath == "" {
		logger.Fatal("MISSING_FILE", fmt.Errorf("file is required"), map[string]any{})
	}
	if *reason == "" {
		logger.Fatal("MISSING_REASON", fmt.Errorf("reason is required"), map[string]any{})
	}

	membershipIds, err := readMembershipIds(*filePath)
	if err != nil {
		logger.Fatal("READ_FILE_ERROR", err, map[string]any{"file": *filePath})
	}

	logger.Info("VALIDATION_PASSED", map[string]any{
		"players": len(membershipIds),
		"reason":  *reason,
		"apply":   *apply,
	})

	postgres.Wait()

	result, err := cheat_detection.ResetCheatLevels(membershipIds, *reason, *apply)
	if err != nil {
		logger.Fatal("RESET_CHEAT_LEVELS_ERROR", err, map[string]any{})
	}

	event := "DRY_RUN_COMPLETE"
	if result.Applied {
		event = "RESET_CHEAT_LEVELS_COMPLETE"
	}
	logger.Info(event, map[string]any{
		"players_requested":                   len(membershipIds),
		"players_reset":                       len(result.ResetPlayerIds),
		"players_whitelisted_skipped":         len(result.WhitelistedPlayerIds),
		"players_human_blacklisted_skipped":   len(result.HumanBlacklistedPlayerIds),
		"blacklist_players_deleted":           result.BlacklistPlayersDeleted,
		"cascade_blacklists_deleted":          result.CascadeBlacklistsDeleted,
		"sample_reset_player_ids":             sampleIds(result.ResetPlayerIds),
		"sample_human_blacklisted_player_ids": sampleIds(result.HumanBlacklistedPlayerIds),
	})

	if !result.Applied {
		logger.Info("NO_CHANGES_COMMITTED", map[string]any{"hint": "rerun with -apply to commit"})
	}
}
