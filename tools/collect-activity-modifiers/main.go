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

	overcharges, err := raidOvercharges(bungieCtx, observations, milestones, activities)
	if err != nil {
		return err
	}
	observations = activity_modifier.AddOvercharges(observations, overcharges)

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

// raidOvercharges reads each raid's overcharged weapon from its milestone, or from its activity
// definitions when Bungie does not list the raid this week.
func raidOvercharges(
	ctx context.Context,
	observations []activity_modifier.Observation,
	milestones map[string]bungie.PublicMilestone,
	activities map[uint32]activity_modifier.Activity,
) (map[activity_modifier.Key]int64, error) {
	featured := map[activity_modifier.Key][][]int64{}
	for _, milestone := range milestones {
		for _, entry := range milestone.Activities {
			if activity := activities[entry.ActivityHash]; activity.IsMasterRaid {
				featured[activity.Key] = append(featured[activity.Key], entry.ModifierHashes)
			}
		}
	}

	overcharges := map[activity_modifier.Key]int64{}
	for _, observation := range observations {
		key := observation.Key
		hash, listed, err := activity_modifier.Overcharge(featured[key])
		if err == nil && listed == 0 {
			var defined [][]int64
			if defined, err = definedModifiers(ctx, key, activities); err != nil {
				return nil, err
			}
			hash, listed, err = activity_modifier.Overcharge(defined)
		}
		if err != nil {
			return nil, fmt.Errorf("activity %d version %d: %w", key.ActivityID, key.VersionID, err)
		}
		if listed > 1 {
			logger.Info("OVERCHARGE_AMBIGUOUS", map[string]any{"activity_id": key.ActivityID, "weapons": listed})
		}
		overcharges[key] = hash
	}
	return overcharges, nil
}

func definedModifiers(ctx context.Context, key activity_modifier.Key, activities map[uint32]activity_modifier.Activity) ([][]int64, error) {
	var lists [][]int64
	for activityHash, activity := range activities {
		if activity.Key != key {
			continue
		}
		definition, err := fetch(ctx, func(ctx context.Context) (bungie.BungieHttpResult[bungie.ActivityDefinition], error) {
			return bungie.Client.GetActivityDefinition(ctx, activityHash)
		})
		if err != nil {
			return nil, fmt.Errorf("look up activity %d: %w", activityHash, err)
		}
		var list []int64
		for _, modifier := range definition.Modifiers {
			list = append(list, modifier.ActivityModifierHash)
		}
		lists = append(lists, list)
	}
	return lists, nil
}

// rejectUnknownSurges fails the run rather than store a set that is missing a surge or an overcharge.
func rejectUnknownSurges(ctx context.Context, modifiers []int64) error {
	for _, hash := range modifiers {
		definition, err := fetch(ctx, func(ctx context.Context) (bungie.BungieHttpResult[bungie.ActivityModifierDefinition], error) {
			return bungie.Client.GetActivityModifierDefinition(ctx, hash)
		})
		if err != nil {
			return fmt.Errorf("look up modifier %d: %w", hash, err)
		}
		display := definition.DisplayProperties
		if activity_modifier.IsSurge(display.Name, display.Description) || activity_modifier.IsOvercharge(display.Name) {
			return fmt.Errorf("unknown surge or overcharge %q (%d) on a master raid", display.Name, hash)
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
