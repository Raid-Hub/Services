package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"raidhub/lib/database/postgres"
	"raidhub/lib/services/activity_modifier"
	"raidhub/lib/utils/logging"
	"raidhub/lib/utils/retry"
	"raidhub/lib/web/bungie"
	"time"
)

var logger = logging.NewLogger("collect-activity-modifiers")

// bungieTimeout bounds all of one run's Bungie calls, retries included.
const bungieTimeout = 5 * time.Minute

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
	bungieCtx, cancel := context.WithTimeout(ctx, bungieTimeout)
	defer cancel()

	milestones, err := fetch(bungieCtx, bungie.Client.GetPublicMilestones)
	if err != nil {
		return err
	}
	if len(milestones) == 0 {
		return errors.New("bungie returned no milestones")
	}

	postgres.Wait()
	store := activity_modifier.NewStore(postgres.DB)
	activities, err := store.Activities(ctx)
	if err != nil {
		return err
	}

	if err := rejectUnknownSurges(bungieCtx, activity_modifier.UnlistedModifiers(milestones, activities)); err != nil {
		return err
	}

	featured, unknown := activity_modifier.Observe(milestones, activities)
	if len(unknown) > 0 {
		logger.Warn("UNKNOWN_ACTIVITY_WITH_SURGES", nil, map[string]any{"hashes": unknown})
	}
	now := time.Now()
	observations, err := activity_modifier.SpreadToMasterRaids(featured, activities, now)
	if err != nil {
		return err
	}

	steps, err := store.Apply(ctx, observations, now)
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
		definition, err := fetch(ctx, func(ctx context.Context) (bungie.BungieHttpResult[bungie.ActivityModifierDefinition], error) {
			return bungie.Client.GetActivityModifierDefinition(ctx, hash)
		})
		if err != nil {
			return fmt.Errorf("look up modifier %d: %w", hash, err)
		}
		display := definition.DisplayProperties
		if activity_modifier.IsSurge(display.Name, display.Description) {
			return fmt.Errorf("unknown surge %q (%d) on a master raid", display.Name, hash)
		}
	}
	return nil
}

// fetch retries a failed Bungie read with exponential backoff: 1s, 2s, 4s and so on up to 128s.
func fetch[T any](ctx context.Context, call func(context.Context) (bungie.BungieHttpResult[T], error)) (T, error) {
	backoff := retry.RetryConfig{
		MaxAttempts:  8,
		InitialDelay: time.Second,
		MaxDelay:     bungieTimeout,
		Multiplier:   2,
		Jitter:       0.1,
		ShouldRetry:  func(error) bool { return true },
		OnRetry: func(attempt int, err error) {
			logger.Warn("BUNGIE_READ_RETRY", err, map[string]any{logging.ATTEMPTS: attempt})
		},
	}
	return retry.WithRetryForResult(ctx, backoff, func(int) (T, error) {
		var data T
		result, err := call(ctx)
		if err == nil && result.Data == nil {
			err = errors.New("bungie returned no data")
		}
		if err == nil {
			data = *result.Data
		}
		return data, err
	})
}
