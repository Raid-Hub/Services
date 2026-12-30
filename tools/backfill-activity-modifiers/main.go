package main

import (
	"bytes"
	"context"
	_ "embed"
	"flag"
	"time"

	"raidhub/lib/database/postgres"
	"raidhub/lib/services/activity_modifier"
	"raidhub/lib/utils/logging"
)

//go:embed master-raid-modifiers.csv
var data []byte

var logger = logging.NewLogger("backfill-activity-modifiers")

// collectorStart is the reset the collector's first ranges date from.
var collectorStart = time.Date(2026, time.December, 29, 17, 0, 0, 0, time.UTC)

func main() {
	replace := flag.Bool("replace", false, "Delete the stored Master ranges from before the collector first, to apply corrections")
	apply := flag.Bool("apply", false, "Write the ranges; without it only report what would change")
	logging.ParseFlags()

	flushSentry, recoverSentry := logger.InitSentry()
	defer flushSentry()
	defer recoverSentry()

	ranges, err := activity_modifier.ParseBackfill(bytes.NewReader(data), collectorStart)
	if err != nil {
		logger.Fatal("ACTIVITY_MODIFIER_BACKFILL_INVALID", err, map[string]any{})
	}

	postgres.Wait()
	result, err := activity_modifier.NewStore(postgres.DB).Backfill(context.Background(), ranges, collectorStart, *replace, *apply)
	if err != nil {
		logger.Fatal("ACTIVITY_MODIFIER_BACKFILL_FAILED", err, map[string]any{})
	}
	for _, r := range result.Conflicts {
		logger.Info("ACTIVITY_MODIFIER_BACKFILL_CONFLICT", map[string]any{
			"activity_id": r.ActivityID,
			"starts_at":   r.StartsAt,
		})
	}
	logger.Info("ACTIVITY_MODIFIER_BACKFILL_DONE", map[string]any{
		"deleted":   result.Deleted,
		"inserted":  result.Inserted,
		"unchanged": result.Unchanged,
		"conflicts": len(result.Conflicts),
		"applied":   *apply,
	})
}
