package instance_replication

import (
	"context"
	"raidhub/lib/monitoring/hermes_metrics"
	"raidhub/lib/utils/logging"
	"time"
)

const (
	pollInterval = 2 * time.Second
	retryDelay   = 5 * time.Second
	batchSize    = 2000
)

var logger = logging.NewLogger("INSTANCE_REPLICATION")

// Outbox is the queue of instance changes. Only one process may hold it at a time: with two, a copy read
// earlier could be given the higher version and replace a newer one.
type Outbox interface {
	Acquire(ctx context.Context) (bool, error)
	Next(ctx context.Context, limit int) (Batch, error)
	Clear(ctx context.Context, changes []Change) error
	Release()
}

// Replica is the ClickHouse copy. Writing the same batch twice must be harmless.
type Replica interface {
	Write(ctx context.Context, batch Batch) error
}

type Worker struct {
	outbox  Outbox
	replica Replica
}

func NewWorker(outbox Outbox, replica Replica) Worker {
	return Worker{outbox: outbox, replica: replica}
}

// Run copies changes until the context ends.
func (w Worker) Run(ctx context.Context) {
	defer w.outbox.Release()
	for {
		wait := pollInterval
		copied, err := w.CopyNext(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			logger.Warn("INSTANCE_REPLICATION_FAILED", err, nil)
			w.outbox.Release()
			wait = retryDelay
		} else if copied == batchSize {
			wait = 0
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// CopyNext copies one batch and returns how many changes it cleared. Changes are cleared only after ClickHouse
// has accepted them, so a failure at any point leaves them queued.
func (w Worker) CopyNext(ctx context.Context) (int, error) {
	held, err := w.outbox.Acquire(ctx)
	if err != nil {
		return 0, w.failed("read_error", err)
	}
	if !held {
		return 0, nil
	}

	batch, err := w.outbox.Next(ctx, batchSize)
	if err != nil {
		return 0, w.failed("read_error", err)
	}
	hermes_metrics.InstanceOutboxOldestAge.Set(batch.OldestAge.Seconds())
	if len(batch.Changes) == 0 {
		return 0, nil
	}

	if err := w.replica.Write(ctx, batch); err != nil {
		return 0, w.failed("write_error", err)
	}
	if err := w.outbox.Clear(ctx, batch.Changes); err != nil {
		return 0, w.failed("clear_error", err)
	}

	hermes_metrics.InstanceReplicationBatches.WithLabelValues("success").Inc()
	hermes_metrics.InstanceReplicationRows.WithLabelValues("instance").Add(float64(len(batch.Instances)))
	hermes_metrics.InstanceReplicationRows.WithLabelValues("removal").Add(float64(len(batch.Removals())))
	return len(batch.Changes), nil
}

func (w Worker) failed(status string, err error) error {
	hermes_metrics.InstanceReplicationBatches.WithLabelValues(status).Inc()
	return err
}
