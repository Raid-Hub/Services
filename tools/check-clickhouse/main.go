// check-clickhouse compares runs in Postgres with their ClickHouse copies, and with -apply queues the ones that differ
// for iris to copy. A first pass with -apply over every run copies the history.
package main

import (
	"context"
	"flag"
	"math"
	"os"
	"os/signal"
	"syscall"
	"time"

	"raidhub/lib/database/clickhouse"
	"raidhub/lib/database/postgres"
	"raidhub/lib/services/instance_replication"
	"raidhub/lib/utils/logging"
)

var logger = logging.NewLogger("check-clickhouse")

func main() {
	after := flag.Int64("after", 0, "Check runs with an ID above this one, such as the last_id of an interrupted pass")
	through := flag.Int64("through", math.MaxInt64, "Stop after this run ID")
	last := flag.Int("last", 0, "Check only this many of the newest runs, instead of -after")
	apply := flag.Bool("apply", false, "Queue the runs that differ; without it only report them")
	confirm := flag.Duration("confirm", 10*time.Second, "Wait this long and compare a differing batch again, so runs being copied right now do not count. Use 0 when copying history")
	logging.ParseFlags()

	flushSentry, recoverSentry := logger.InitSentry()
	defer flushSentry()
	defer recoverSentry()

	postgres.Wait()
	clickhouse.Wait()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	checker := instance_replication.NewChecker(postgres.DB, clickhouse.DB)
	options := instance_replication.CheckOptions{After: *after, Through: *through, Queue: *apply, ConfirmAfter: *confirm}
	if *last > 0 {
		var err error
		if options.After, err = checker.LastRuns(ctx, *last); err != nil {
			logger.Fatal("CLICKHOUSE_CHECK_FAILED", err, nil)
		}
	}

	started := time.Now()
	fields := func(result instance_replication.CheckResult) map[string]any {
		return map[string]any{
			"checked":         result.Checked,
			"missing":         result.Missing,
			"changed":         result.Changed,
			"extra":           result.Extra,
			"last_id":         result.Last,
			"applied":         *apply,
			"runs_per_second": int(float64(result.Checked) / time.Since(started).Seconds()),
		}
	}
	reported := started
	result, err := checker.Check(ctx, options, func(result instance_replication.CheckResult) {
		if time.Since(reported) >= 30*time.Second {
			reported = time.Now()
			logger.Info("CLICKHOUSE_CHECK_PROGRESS", fields(result))
		}
	})
	if err != nil {
		logger.Fatal("CLICKHOUSE_CHECK_FAILED", err, fields(result))
	}
	logger.Info("CLICKHOUSE_CHECK_DONE", fields(result))
}
