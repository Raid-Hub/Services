package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"raidhub/lib/database/postgres"
	"raidhub/lib/services/activity_modifier"
	"raidhub/lib/utils/logging"
	"raidhub/lib/web/bungie"
	"time"
)

var logger = logging.NewLogger("collect-activity-modifiers")

func main() {
	logging.ParseFlags()

	flushSentry, recoverSentry := logger.InitSentry()
	defer recoverSentry()

	err := collect(context.Background())
	if err != nil {
		logger.Error("ACTIVITY_MODIFIER_COLLECTION_FAILED", err, nil)
	}
	flushSentry()
	if err != nil {
		os.Exit(1)
	}
}

func collect(ctx context.Context) error {
	result, err := bungie.Client.GetPublicMilestones(ctx)
	if err != nil {
		return err
	}
	if result.Data == nil || len(*result.Data) == 0 {
		return errors.New("bungie returned no milestones")
	}

	postgres.Wait()
	store := activity_modifier.NewStore(postgres.DB)
	activities, err := store.Activities(ctx)
	if err != nil {
		return err
	}

	if err := rejectUnknownSurges(ctx, activity_modifier.UnlistedModifiers(*result.Data, activities)); err != nil {
		return err
	}

	observations, unknown := activity_modifier.Observe(*result.Data, activities)
	if len(unknown) > 0 {
		logger.Warn("UNKNOWN_ACTIVITY_WITH_SURGES", nil, map[string]any{"hashes": unknown})
	}

	steps, err := store.Apply(ctx, observations, time.Now())
	if err != nil {
		return err
	}
	for i, step := range steps {
		if step.Action != activity_modifier.Keep {
			logger.Info("ACTIVITY_MODIFIER_CHANGED", map[string]any{
				"activity_id": observations[i].ActivityID,
				"version_id":  observations[i].VersionID,
				"hashes":      observations[i].Hashes,
				"action":      step.Action.String(),
				"boundary":    step.Boundary.Format(time.RFC3339),
			})
		}
	}
	logger.Info("ACTIVITY_MODIFIERS_COLLECTED", map[string]any{"raids": len(observations)})
	return nil
}

// rejectUnknownSurges fails the run rather than store a surge set that is missing one.
func rejectUnknownSurges(ctx context.Context, modifiers []int64) error {
	for _, hash := range modifiers {
		result, err := bungie.Client.GetActivityModifierDefinition(ctx, hash)
		if err != nil {
			return fmt.Errorf("look up modifier %d: %w", hash, err)
		}
		if result.Data == nil {
			return fmt.Errorf("look up modifier %d: no definition", hash)
		}
		display := result.Data.DisplayProperties
		if activity_modifier.IsSurge(display.Name, display.Description) {
			return fmt.Errorf("unknown surge %q (%d) on a master raid", display.Name, hash)
		}
	}
	return nil
}
