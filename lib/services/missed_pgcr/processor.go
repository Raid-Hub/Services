package missed_pgcr

import (
	"context"
	"sync"
)

// Resolver makes one attempt to fetch and store a missed PGCR. It is a process boundary: the production
// implementation talks to Bungie.
type Resolver interface {
	Resolve(ctx context.Context, instanceID int64) Outcome
}

// Requeuer returns an id to the spool so a later run tries it again.
type Requeuer interface {
	Requeue(instanceID int64)
}

// Ledger is the table of long-term failures plus the dataset lookup, both of which live in Postgres.
type Ledger interface {
	// Archived returns the subset of ids already recorded in core.missed_pgcr.
	Archived(ctx context.Context, ids IDs) (map[int64]bool, error)
	// Stored returns the subset of ids already in the dataset.
	Stored(ctx context.Context, ids IDs) (map[int64]bool, error)
	// Archive records an id; recording one already present is not an error.
	Archive(ctx context.Context, id int64, reason string) error
}

// Processor works through the ids a run claimed from the spool.
type Processor struct {
	ledger   Ledger
	resolver Resolver
	requeuer Requeuer
	policy   Policy
	workers  int
}

func NewProcessor(ledger Ledger, resolver Resolver, requeuer Requeuer, policy Policy, workers int) *Processor {
	return &Processor{ledger: ledger, resolver: resolver, requeuer: requeuer, policy: policy, workers: max(workers, 1)}
}

// ProcessOptions tunes one run.
type ProcessOptions struct {
	// LatestID is the newest id Bungie is expected to serve. Newer ids are returned to the spool without a
	// fetch. Zero disables the guard.
	LatestID int64
	// SkipStoredCheck fetches ids even when they are already in the dataset.
	SkipStoredCheck bool
}

func (p *Processor) Process(ctx context.Context, ids IDs, opts ProcessOptions) (Summary, error) {
	var summary Summary

	archived, err := p.ledger.Archived(ctx, ids)
	if err != nil {
		return summary, err
	}
	summary.SkippedArchived = len(archived)
	ids = ids.Without(archived)

	if !opts.SkipStoredCheck {
		stored, err := p.ledger.Stored(ctx, ids)
		if err != nil {
			return summary, err
		}
		summary.Recovered += len(stored)
		ids = ids.Without(stored)
	}

	var mu sync.Mutex
	record := func(id int64, d Disposition) {
		mu.Lock()
		defer mu.Unlock()
		switch d {
		case DispositionRecovered:
			summary.Recovered++
		case DispositionPending:
			summary.StillPending++
		case DispositionArchived:
			summary.MovedToTable++
		case DispositionFailed:
			summary.Failed++
			summary.FailedIDs = append(summary.FailedIDs, id)
		}
	}

	work := make(chan int64)
	var wg sync.WaitGroup
	wg.Add(p.workers)
	for w := 0; w < p.workers; w++ {
		go func() {
			defer wg.Done()
			for id := range work {
				p.handle(ctx, id, opts, record)
			}
		}()
	}
	for _, id := range ids {
		work <- id
	}
	close(work)
	wg.Wait()
	return summary, nil
}

func (p *Processor) handle(ctx context.Context, id int64, opts ProcessOptions, record func(int64, Disposition)) {
	if opts.LatestID > 0 && id > opts.LatestID {
		p.requeuer.Requeue(id)
		record(id, DispositionPending)
		return
	}

	disposition := p.policy.Route(id, p.resolver.Resolve(ctx, id))
	if disposition == DispositionArchived {
		if err := p.ledger.Archive(ctx, id, ReasonPGCRNotFound); err != nil {
			disposition = DispositionFailed
		}
	}
	if disposition == DispositionPending || disposition == DispositionFailed {
		p.requeuer.Requeue(id)
	}
	record(id, disposition)
}
