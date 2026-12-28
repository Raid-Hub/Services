package main

import (
	"context"
	"flag"

	"raidhub/lib/database/postgres"
	"raidhub/lib/services/bots"
	"raidhub/lib/utils/logging"
)

var logger = logging.NewLogger("find-bots")

func main() {
	// Instance ids grow by roughly 1.3 million a day, so the default covers about a month.
	idWindow := flag.Int64("ids", 40_000_000, "How many of the latest instance ids to look at")
	minRuns := flag.Int("min-runs", 100, "Runs an account needs in the window to be judged")
	apply := flag.Bool("apply", false, "Add the accounts found as candidates; without it only report them")
	logging.ParseFlags()

	flushSentry, recoverSentry := logger.InitSentry()
	defer flushSentry()
	defer recoverSentry()

	postgres.Wait()
	ctx := context.Background()
	finder := bots.NewFinder(postgres.DB)

	found, err := finder.Find(ctx, *idWindow, *minRuns)
	if err != nil {
		logger.Fatal("BOT_FIND_FAILED", err, map[string]any{})
	}
	for _, account := range found {
		if *apply {
			if err := finder.Propose(ctx, account); err != nil {
				logger.Fatal("BOT_PROPOSE_FAILED", err, map[string]any{logging.MEMBERSHIP_ID: account.MembershipId})
			}
		}
		logger.Info("BOT_CANDIDATE_FOUND", map[string]any{
			logging.MEMBERSHIP_ID: account.MembershipId,
			"runs":                account.Runs,
			"completions":         account.Completions,
			"early_exits":         account.EarlyExits,
		})
	}
	logger.Info("BOT_FIND_DONE", map[string]any{"found": len(found), "applied": *apply})
}
