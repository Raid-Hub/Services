package main

import (
	"context"
	"flag"

	"raidhub/lib/database/postgres"
	"raidhub/lib/services/taxis"
	"raidhub/lib/utils/logging"
)

var logger = logging.NewLogger("recount-team-size")

func main() {
	account := flag.Int64("account", 0, "Recount one membership id instead of every pending one")
	apply := flag.Bool("apply", false, "Write the new team sizes; without it only report them")
	logging.ParseFlags()

	flushSentry, recoverSentry := logger.InitSentry()
	defer flushSentry()
	defer recoverSentry()

	postgres.Wait()
	ctx := context.Background()
	recounter := taxis.NewRecounter(postgres.DB)

	accounts := []int64{*account}
	if *account == 0 {
		var err error
		if accounts, err = recounter.Pending(ctx); err != nil {
			logger.Fatal("TAXI_RECOUNT_PENDING_FAILED", err, map[string]any{})
		}
	}

	for _, id := range accounts {
		result, err := recounter.Recount(ctx, id, *apply)
		if err != nil {
			logger.Fatal("TAXI_RECOUNT_FAILED", err, map[string]any{logging.MEMBERSHIP_ID: id})
		}
		logger.Info("TAXI_RECOUNT_DONE", map[string]any{
			logging.MEMBERSHIP_ID: id,
			"scanned":             result.Scanned,
			"changed":             result.Changed,
			"applied":             *apply,
		})
	}
}
