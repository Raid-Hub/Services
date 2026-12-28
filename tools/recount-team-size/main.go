package main

import (
	"context"
	"errors"
	"flag"

	"raidhub/lib/database/postgres"
	"raidhub/lib/services/bots"
	"raidhub/lib/services/cheat_detection"
	"raidhub/lib/utils/logging"
)

var logger = logging.NewLogger("recount-team-size")

func main() {
	account := flag.Int64("account", 0, "Recount one membership id instead of every pending one")
	apply := flag.Bool("apply", false, "Write the new team sizes; without it only report them")
	checkFlags := flag.Bool("check-flags", false, "With -account, list the runs approving it would newly flag as cheated; writes nothing")
	logging.ParseFlags()

	flushSentry, recoverSentry := logger.InitSentry()
	defer flushSentry()
	defer recoverSentry()

	postgres.Wait()
	ctx := context.Background()
	recounter := bots.NewRecounter(postgres.DB)

	if *checkFlags {
		if *account == 0 || *apply {
			logger.Fatal("BOT_FLAG_CHECK_USAGE", errors.New("-check-flags needs -account and cannot be used with -apply"), map[string]any{})
		}
		reportNewFlags(ctx, recounter, *account)
		return
	}

	accounts := []int64{*account}
	if *account == 0 {
		var err error
		if accounts, err = recounter.Pending(ctx); err != nil {
			logger.Fatal("BOT_RECOUNT_PENDING_FAILED", err, map[string]any{})
		}
	}

	for _, id := range accounts {
		result, err := recounter.Recount(ctx, id, *apply)
		if err != nil {
			logger.Fatal("BOT_RECOUNT_FAILED", err, map[string]any{logging.MEMBERSHIP_ID: id})
		}
		logger.Info("BOT_RECOUNT_DONE", map[string]any{
			logging.MEMBERSHIP_ID: id,
			"scanned":             result.Scanned,
			"changed":             result.Changed,
			"applied":             *apply,
		})
	}
}

func reportNewFlags(ctx context.Context, recounter bots.Recounter, account int64) {
	resizes, err := recounter.Preview(ctx, account)
	if err != nil {
		logger.Fatal("BOT_FLAG_CHECK_FAILED", err, map[string]any{logging.MEMBERSHIP_ID: account})
	}

	flagged := 0
	for _, resize := range resizes {
		newly, why, err := cheat_detection.NewlyFlaggedAtTeamSize(resize.InstanceId, resize.Size)
		if err != nil {
			logger.Fatal("BOT_FLAG_CHECK_FAILED", err, map[string]any{logging.INSTANCE_ID: resize.InstanceId})
		}
		if newly {
			flagged++
			logger.Info("BOT_WOULD_FLAG", map[string]any{logging.INSTANCE_ID: resize.InstanceId, "team_size": resize.Size, "reason": why})
		}
	}
	logger.Info("BOT_FLAG_CHECK_DONE", map[string]any{logging.MEMBERSHIP_ID: account, "resized": len(resizes), "newly_flagged": flagged})
}
