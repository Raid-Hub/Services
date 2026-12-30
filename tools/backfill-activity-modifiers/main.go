package main

import (
	"context"
	"flag"
	"os"
	"path/filepath"
	"time"

	"raidhub/lib/database/postgres"
	"raidhub/lib/services/activity_modifier"
	"raidhub/lib/utils/logging"
)

var logger = logging.NewLogger("backfill-activity-modifiers")

var (
	// historyEnd starts the first week the collector also records.
	historyEnd = time.Date(2026, time.December, 29, 0, 0, 0, 0, time.UTC)
	// dataEnd ends that week, the last one in the file.
	dataEnd = historyEnd.AddDate(0, 0, 7)
)

func main() {
	replace := flag.Bool("replace", false, "Delete the stored ranges of the file's versions from before the collector's first week first, to apply corrections")
	apply := flag.Bool("apply", false, "Write the ranges; without it only report what would change")
	logging.ParseFlags()

	flushSentry, recoverSentry := logger.InitSentry()
	defer flushSentry()
	defer recoverSentry()

	seeds := os.Getenv("SEEDS_DIR")
	rangeFile, err := os.Open(filepath.Join(seeds, "raid-modifiers.json"))
	if err != nil {
		logger.Fatal("ACTIVITY_MODIFIER_BACKFILL_NO_DATA", err, map[string]any{})
	}
	defer rangeFile.Close()
	ranges, err := activity_modifier.ParseBackfill(rangeFile, dataEnd)
	if err != nil {
		logger.Fatal("ACTIVITY_MODIFIER_BACKFILL_INVALID", err, map[string]any{})
	}
	definitionFile, err := os.Open(filepath.Join(seeds, "activity-modifier-definitions.json"))
	if err != nil {
		logger.Fatal("ACTIVITY_MODIFIER_BACKFILL_NO_DATA", err, map[string]any{})
	}
	defer definitionFile.Close()
	definitions, err := activity_modifier.ParseDefinitions(definitionFile)
	if err != nil {
		logger.Fatal("ACTIVITY_MODIFIER_BACKFILL_INVALID", err, map[string]any{})
	}

	postgres.Wait()
	store := activity_modifier.NewStore(postgres.DB)
	names, err := store.BackfillDefinitions(context.Background(), definitions, *apply)
	if err != nil {
		logger.Fatal("ACTIVITY_MODIFIER_BACKFILL_FAILED", err, map[string]any{})
	}
	logger.Info("ACTIVITY_MODIFIER_DEFINITIONS_DONE", map[string]any{
		"inserted":  names.Inserted,
		"updated":   names.Updated,
		"unchanged": names.Unchanged,
		"applied":   *apply,
	})

	result, err := store.Backfill(context.Background(), ranges, historyEnd, *replace, *apply)
	if err != nil {
		logger.Fatal("ACTIVITY_MODIFIER_BACKFILL_FAILED", err, map[string]any{})
	}
	for _, r := range result.Conflicts {
		logger.Info("ACTIVITY_MODIFIER_BACKFILL_CONFLICT", map[string]any{
			"activity_id": r.ActivityID,
			"version_id":  r.VersionID,
			"starts_at":   r.StartsAt,
		})
	}
	logger.Info("ACTIVITY_MODIFIER_BACKFILL_DONE", map[string]any{
		"deleted":   result.Deleted,
		"inserted":  result.Inserted,
		"unchanged": result.Unchanged,
		"moved":     result.Moved,
		"conflicts": len(result.Conflicts),
		"applied":   *apply,
	})
}
