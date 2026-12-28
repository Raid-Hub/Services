// Iris copies instance changes from Postgres to ClickHouse.
package main

import (
	"context"
	"os"
	"os/signal"
	"raidhub/lib/database/clickhouse"
	"raidhub/lib/database/postgres"
	"raidhub/lib/monitoring"
	"raidhub/lib/services/instance_replication"
	"raidhub/lib/utils/logging"
	"syscall"
)

var IrisLogger = logging.NewLogger("iris")

func main() {
	logging.ParseFlags()

	flushSentry, recoverSentry := IrisLogger.InitSentry()
	defer flushSentry()
	defer recoverSentry()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	monitoring.RegisterIrisMetrics()

	postgres.Wait()
	clickhouse.Wait()

	IrisLogger.Info("STARTED", nil)
	instance_replication.NewWorker(
		instance_replication.NewPostgresOutbox(postgres.DB),
		instance_replication.NewClickHouseReplica(clickhouse.DB),
	).Run(ctx)
	IrisLogger.Info("SHUTDOWN_COMPLETE", nil)
}
