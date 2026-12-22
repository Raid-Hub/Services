package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"raidhub/lib/database/postgres"
	"raidhub/lib/env"
	"raidhub/lib/messaging/publishing"
	"raidhub/lib/messaging/routing"
	"raidhub/lib/services/instance"
	"raidhub/lib/services/instance_storage"
	"raidhub/lib/services/missed_pgcr"
	"raidhub/lib/services/pgcr_processing"
	"raidhub/lib/utils/logging"
	"raidhub/lib/web/discord"
)

var logger = logging.NewLogger("process-missed-pgcrs")

// notFoundAfter is how long an id may stay unfetchable before it is moved to core.missed_pgcr.
const notFoundAfter = 7 * 24 * time.Hour

// BungieResolver fetches a missed PGCR from Bungie and stores it, retrying transient failures.
type BungieResolver struct {
	maxRetries int
}

func (r *BungieResolver) Resolve(ctx context.Context, instanceID int64) missed_pgcr.Outcome {
	errors := 0
	for errors <= r.maxRetries {
		result, inst, pgcr := pgcr_processing.FetchAndProcessPGCR(ctx, instanceID, 0)

		switch result {
		case pgcr_processing.NonRaid:
			return missed_pgcr.OutcomeNonRaid
		case pgcr_processing.Success:
			_, committed, err := instance_storage.StorePGCR(ctx, inst, pgcr)
			if err != nil {
				attempt := errors + 1
				if attempt > r.maxRetries {
					logger.Error(instance_storage.FAILED_TO_STORE_INSTANCE, err, map[string]any{logging.INSTANCE_ID: instanceID, logging.ATTEMPT: attempt})
				} else {
					logger.Warn(instance_storage.FAILED_TO_STORE_INSTANCE, err, map[string]any{logging.INSTANCE_ID: instanceID, logging.ATTEMPT: attempt, logging.RETRIES: r.maxRetries})
				}
				time.Sleep(3 * time.Second)
				errors++
				continue
			}
			if committed {
				logger.Info(instance_storage.STORED_NEW_INSTANCE, map[string]any{logging.INSTANCE_ID: instanceID})
				return missed_pgcr.OutcomeStored
			}
			logger.Debug("NON_RAID_ACTIVITY", map[string]any{logging.INSTANCE_ID: instanceID})
			return missed_pgcr.OutcomeNonRaid
		case pgcr_processing.NotFound:
			return missed_pgcr.OutcomeNotFound
		case pgcr_processing.ExternalError, pgcr_processing.RateLimited:
			time.Sleep(5 * time.Second)
			errors++
		case pgcr_processing.InsufficientPrivileges:
			if err := publishing.PublishInt64Message(ctx, routing.PGCRRetry, instanceID); err != nil {
				logger.Error("FAILED_TO_PUBLISH_TO_RETRY_QUEUE", err, map[string]any{logging.INSTANCE_ID: instanceID})
				return missed_pgcr.OutcomeFailed
			}
			return missed_pgcr.OutcomeRequeued
		default:
			logger.Warn("COULD_NOT_RESOLVE_INSTANCE_ID", nil, map[string]any{logging.INSTANCE_ID: instanceID})
			return missed_pgcr.OutcomeFailed
		}
	}
	logger.Warn("FAILED_TO_FETCH_INSTANCE_ID_MULTIPLE_TIMES_SKIPPING", nil, map[string]any{logging.INSTANCE_ID: instanceID, logging.RETRIES: r.maxRetries})
	return missed_pgcr.OutcomeFailed
}

// SpoolRequeuer appends an id back to the missed spool the crawler writes to.
type SpoolRequeuer struct{}

func (SpoolRequeuer) Requeue(instanceID int64) {
	instance_storage.WriteMissedLog(instanceID)
}

// ProcessMissedPGCRs is the command function for processing missed PGCRs
func ProcessMissedPGCRs() {
	fs := flag.NewFlagSet("process-missed-pgcrs", flag.ExitOnError)
	gap := fs.Bool("gap", false, "process gaps in the missed log")
	force := fs.Bool("force", false, "force processing all PGCRs, ignoring database recency check")
	report := fs.Bool("report", false, "print the spool and core.missed_pgcr contents, then exit without changing anything")
	limit := fs.Int("limit", 50, "with -report, the most core.missed_pgcr rows to list")
	numWorkers := fs.Int("workers", 1, "number of workers to spawn")
	retries := fs.Int("retries", 5, "number of retries for each PGCR")
	fs.Parse(flag.Args())

	spool := missed_pgcr.NewSpool(env.MissedPGCRLogFilePath)
	postgres.Wait()
	store := missed_pgcr.NewStore(postgres.DB)
	ctx := context.Background()

	if *report {
		spooled, err := spool.Pending()
		if err != nil {
			logger.Fatal("ERROR_READING_SPOOL", err, map[string]any{})
		}
		r, err := store.Report(ctx, len(spooled), *limit)
		if err != nil {
			logger.Fatal("ERROR_BUILDING_REPORT", err, map[string]any{})
		}
		r.Write(os.Stdout)
		return
	}

	hadesAlerting := discord.NewDiscordAlerting(env.HadesWebhookURL, logger)

	claim, err := spool.Claim()
	if err != nil {
		logger.Fatal("ERROR_CLAIMING_MISSED_LOG", err, map[string]any{})
	}
	for _, line := range claim.Invalid {
		logger.Warn("MISSED_PGCR_LINE_PARSE_ERROR", nil, map[string]any{"raw": line, logging.REASON: "invalid_integer"})
	}
	if len(claim.IDs) == 0 {
		logger.Info("NO_MISSED_PGCRS_TO_PROCESS", map[string]any{})
		if err := claim.Release(); err != nil {
			logger.Fatal("ERROR_RELEASING_MISSED_LOG", err, map[string]any{})
		}
		return
	}

	ids := claim.IDs
	if *gap {
		ids = withGap(ids)
	}
	logger.Info("READING_MISSED_PGCRS", map[string]any{logging.COUNT: len(ids)})

	var latestID int64
	if !*force {
		latestID, err = instance.GetLatestInstanceId(5_000)
		if err != nil {
			logger.Fatal("ERROR_GETTING_LATEST_INSTANCE_ID", err, map[string]any{})
		}
	}

	cutoffID, err := store.CutoffID(ctx, time.Now().Add(-notFoundAfter))
	if err != nil {
		logger.Fatal("ERROR_FINDING_CUTOFF_INSTANCE_ID", err, map[string]any{})
	}
	logger.Info("NOT_FOUND_CUTOFF_INSTANCE_ID", map[string]any{logging.INSTANCE_ID: cutoffID})

	processor := missed_pgcr.NewProcessor(store, &BungieResolver{maxRetries: *retries}, SpoolRequeuer{},
		missed_pgcr.Policy{CutoffID: cutoffID}, *numWorkers)
	summary, err := processor.Process(ctx, ids, missed_pgcr.ProcessOptions{LatestID: latestID, SkipStoredCheck: *gap})
	if err != nil {
		// Nothing was routed, and the claimed files are kept so the next run reads the same ids.
		logger.Fatal("ERROR_PROCESSING_MISSED_PGCRS", err, map[string]any{})
	}

	if err := claim.Release(); err != nil {
		logger.Fatal("ERROR_RELEASING_MISSED_LOG", err, map[string]any{})
	}

	postResults(hadesAlerting, len(ids), summary)
}

// withGap adds the 1000 ids either side of the claimed range, so ids the crawler skipped around it are tried too.
func withGap(ids missed_pgcr.IDs) missed_pgcr.IDs {
	minID, maxID := ids[0], ids[0]
	for _, id := range ids {
		minID, maxID = min(minID, id), max(maxID, id)
	}
	if maxID-minID > 200_000 {
		logger.Error("GAP_TOO_LARGE", nil, map[string]any{logging.MAX: maxID, logging.MIN: minID})
	}
	all := make(missed_pgcr.IDs, 0, maxID-minID+2001)
	for id := minID - 1000; id <= maxID+1000; id++ {
		all = append(all, id)
	}
	logger.Debug("FOUND_UNIQUE_NUMBERS_IN_FILE", map[string]any{logging.COUNT: len(ids), logging.MIN: minID, logging.MAX: maxID})
	return all
}

func postResults(hadesAlerting *discord.DiscordAlerting, count int, s missed_pgcr.Summary) {
	message := fmt.Sprintf("Info: Processed %d missing PGCR(s). Recovered %d, still pending in the spool %d, moved to the table %d, failed on %d. Skipped %d already in the table.",
		count, s.Recovered, s.StillPending, s.MovedToTable, s.Failed, s.SkippedArchived)

	fields := []discord.Field{
		{Name: "Processed", Value: fmt.Sprintf("%d", count)},
		{Name: "Recovered", Value: fmt.Sprintf("%d", s.Recovered)},
		{Name: "Still Pending", Value: fmt.Sprintf("%d", s.StillPending)},
		{Name: "Moved to Table", Value: fmt.Sprintf("%d", s.MovedToTable)},
		{Name: "Failed On", Value: fmt.Sprintf("%d", s.Failed)},
	}

	payload := map[string]any{
		"message":         message,
		"count":           count,
		"recovered":       s.Recovered,
		"stillPending":    s.StillPending,
		"movedToTable":    s.MovedToTable,
		"failed":          s.Failed,
		"skippedArchived": s.SkippedArchived,
	}

	hadesAlerting.SendInfo("Processed missing PGCRs", fields, "PROCESSED_MISSING_PGCRS", payload)
}

func main() {
	logging.ParseFlags()

	flushSentry, recoverSentry := logger.InitSentry()
	defer flushSentry()
	defer recoverSentry()

	ProcessMissedPGCRs()
}
