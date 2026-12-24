package main

import (
	"flag"

	"raidhub/lib/database/postgres"
	"raidhub/lib/services/cheat_detection"
	"raidhub/lib/utils/logging"
)

var logger = logging.NewLogger("raise-cheat-levels-from-flags")

func main() {
	versionLike := flag.String("versions", "beta-2.%", "SQL LIKE pattern of the cheat check versions whose flags count")
	apply := flag.Bool("apply", false, "Commit the changes; without it the tool computes and logs what would change, then rolls back")

	logging.ParseFlags()

	postgres.Wait()

	result, err := cheat_detection.RaiseCheatLevelsFromFlags(*versionLike, *apply)
	if err != nil {
		logger.Fatal("RAISE_FROM_FLAGS_ERROR", err, map[string]any{})
	}

	event := "DRY_RUN_COMPLETE"
	if result.Applied {
		event = "RAISE_FROM_FLAGS_COMPLETE"
	}
	logger.Info(event, map[string]any{
		"players_examined": result.PlayersExamined,
		"players_raised":   result.PlayersRaised,
		"level_1_floor":    len(result.PlayersByLevel[1]),
		"level_2_floor":    len(result.PlayersByLevel[2]),
		"level_3_floor":    len(result.PlayersByLevel[3]),
		"level_4_floor":    len(result.PlayersByLevel[4]),
	})

	if !result.Applied {
		logger.Info("NO_CHANGES_COMMITTED", map[string]any{"hint": "rerun with -apply to commit"})
	}
}
