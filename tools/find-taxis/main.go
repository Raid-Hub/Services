package main

import (
	"context"
	"flag"
	"time"

	"raidhub/lib/database/clickhouse"
	"raidhub/lib/database/postgres"
	"raidhub/lib/services/taxis"
	"raidhub/lib/utils/logging"
)

var logger = logging.NewLogger("find-taxis")

func main() {
	days := flag.Int("days", 30, "How many days of completed runs to look at")
	minRuns := flag.Int("min-runs", 100, "Runs an account needs in the window to be judged")
	apply := flag.Bool("apply", false, "Add the accounts found as candidates and remove stale ones; without it only report them")
	logging.ParseFlags()

	flushSentry, recoverSentry := logger.InitSentry()
	defer flushSentry()
	defer recoverSentry()

	postgres.Wait()
	clickhouse.Wait()
	ctx := context.Background()
	finder := taxis.NewFinder(postgres.DB, clickhouse.DB)

	found, stale, err := finder.Find(ctx, time.Now().AddDate(0, 0, -*days), *minRuns)
	if err != nil {
		logger.Fatal("TAXI_FIND_FAILED", err, map[string]any{})
	}
	for _, account := range found {
		if *apply {
			if err := finder.Propose(ctx, account); err != nil {
				logger.Fatal("TAXI_PROPOSE_FAILED", err, map[string]any{logging.MEMBERSHIP_ID: account.MembershipId})
			}
		}
		logger.Info("TAXI_CANDIDATE_FOUND", map[string]any{
			logging.MEMBERSHIP_ID: account.MembershipId,
			"runs":                account.Runs,
			"completions":         account.Completions,
			"drop_ins":            account.DropIns,
		})
	}
	for _, membershipId := range stale {
		if *apply {
			if err := finder.Withdraw(ctx, membershipId); err != nil {
				logger.Fatal("TAXI_WITHDRAW_FAILED", err, map[string]any{logging.MEMBERSHIP_ID: membershipId})
			}
		}
		logger.Info("TAXI_CANDIDATE_STALE", map[string]any{logging.MEMBERSHIP_ID: membershipId})
	}
	logger.Info("TAXI_FIND_DONE", map[string]any{"found": len(found), "stale": len(stale), "applied": *apply})
}
