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

	file, err := os.Open(filepath.Join(os.Getenv("SEEDS_DIR"), "master-raid-modifiers.csv"))
	if err != nil {
		logger.Fatal("ACTIVITY_MODIFIER_BACKFILL_NO_DATA", err, map[string]any{})
	}
	defer file.Close()
	ranges, err := activity_modifier.ParseBackfill(file, dataEnd)
	if err != nil {
		logger.Fatal("ACTIVITY_MODIFIER_BACKFILL_INVALID", err, map[string]any{})
	}

	postgres.Wait()
	result, err := activity_modifier.NewStore(postgres.DB).Backfill(context.Background(), ranges, historyEnd, *replace, *apply)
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
